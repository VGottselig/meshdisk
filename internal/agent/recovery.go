package agent

// Recovery after a loss: fetch and continue backups of other devices of my account.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// ReplacedDevices: devices this device replaces (their tokens are disclosed).
func (a *Agent) ReplacedDevices() []string {
	s := LoadState(a.S)
	set := map[string]bool{}
	for _, r := range s.Recovering {
		set[r.Owner] = true
	}
	for _, r := range s.Retired {
		set[r] = true
	}
	for _, src := range a.Prefs.Get().Sources {
		if src.AdoptedFrom != "" {
			set[src.AdoptedFrom] = true
		}
	}
	delete(set, "")
	return sortedSet(set)
}

// RecoverSpecs: repositories of a lost device that I download.
func (a *Agent) RecoverSpecs(nodes model.Nodes, targets map[string][]string) map[string]reconcile.Recover {
	out := map[string]reconcile.Recover{}
	for fid, r := range LoadState(a.S).Recovering {
		holders := map[string]bool{}
		for nid, n := range nodes {
			if _, ok := n.Holding[fid]; ok && nid != a.Me {
				holders[nid] = true
			}
		}
		for _, t := range targets[fid] {
			if t != a.Me {
				holders[t] = true
			}
		}
		path := a.S.RepoPath(r.Slug)
		if r.Mode == prefs.Realtime {
			path = filepath.Join(a.S.RestoreDir, r.Slug)
		}
		out[fid] = reconcile.Recover{Path: path, Holders: sortedSet(holders)}
	}
	return out
}

// RecoveryRows: backups of other devices of my account that I can fetch or adopt.
func (a *Agent) RecoveryRows(nodes model.Nodes, states map[string]string,
	targets map[string][]string) []jsonx.Map {
	s := LoadState(a.S)
	mine := map[string]prefs.Source{}
	for _, src := range a.Prefs.Get().Sources {
		if src.FolderID != "" {
			mine[src.FolderID] = src
		}
	}
	taken := map[string]bool{}
	for ad := range placement.Adopted(nodes) {
		taken[ad.Folder] = true
	}
	stFolders := safeMap(a.ST.Folders())
	rows := []jsonx.Map{}
	for _, dev := range a.MyAccountDevices(nodes) {
		n := nodes[dev]
		for _, fid := range sortedKeysV(n.Repos) {
			repo := n.Repos[fid]
			src, isMine := mine[fid]
			if taken[fid] && !isMine {
				continue // already adopted by another replacement device
			}
			state := states[dev]
			if state == "" {
				state = placement.Gone
			}
			copies := repo.Copies
			if copies == 0 {
				copies = 2
			}
			row := jsonx.Map{"folder": fid, "owner": dev, "owner_name": nodeName(nodes, dev),
				"owner_state": state, "retired": contains(s.Retired, dev),
				"size_gb": repo.SizeGB, "copies": copies, "holders": len(targets[fid]),
				"status": "available", "pct": 0.0, "slug": "", "label": ""}
			if isMine {
				row["status"], row["slug"], row["pct"], row["label"] =
					"adopted", src.Slug, 100.0, filepath.Base(src.Path)
			} else if r, ok := s.Recovering[fid]; ok {
				row["slug"], row["label"] = r.Slug, r.Label
				if _, inST := stFolders[fid]; inST {
					fs := safeObj(a.ST.FolderStatus(fid))
					glob, need := st.F(fs, "globalBytes"), st.F(fs, "needBytes")
					if glob > 0 {
						row["pct"] = jsonx.Round(100*(glob-need)/glob, 1)
					}
					rtMode := r.Mode == prefs.Realtime
					done := glob > 0 && need == 0 && st.S(fs, "state") == "idle" &&
						(rtMode || a.Backup.HasRepo(r.Slug))
					if rtMode { // already plain files
						row["mode"] = prefs.Realtime
						row["path"] = filepath.Join(a.S.RestoreDir, r.Slug)
					}
					row["status"] = "downloading"
					if done {
						row["status"] = "ready"
						if r.Label == "" && !rtMode {
							a.labelRecovered(fid, r.Slug)
						}
					}
				} else {
					row["status"] = "downloading"
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// labelRecovered: read folder names from the snapshots (only stored encrypted in the repository).
func (a *Agent) labelRecovered(fid, slug string) {
	snaps, err := a.Backup.Snapshots(slug, 1)
	if err != nil || len(snaps) == 0 || len(snaps[0].Paths) == 0 {
		return
	}
	paths := snaps[0].Paths
	label := filepath.Base(strings.TrimRight(paths[0], "/"))
	if label == "" || label == "." || label == "/" {
		return
	}
	state := LoadState(a.S)
	if r, ok := state.Recovering[fid]; ok {
		r.Label, r.Paths = label, paths
		state.Recovering[fid] = r
		_ = SaveState(a.S, state)
	}
}

func (a *Agent) myDeviceRepo(fid string) (string, model.Node, error) {
	nodes := a.ReadNodes()
	for _, dev := range a.MyAccountDevices(nodes) {
		if _, ok := nodes[dev].Repos[fid]; ok {
			return dev, nodes[dev], nil
		}
	}
	return "", model.Node{}, uerr("This backup does not belong to another device of your account")
}

func lastPart(fid string, n int) string {
	i := strings.LastIndex(fid, "-")
	s := fid[i+1:]
	if len(s) > n {
		s = s[:n]
	}
	return s
}

// RecoverStart: download a backup of another device of my account.
func (a *Agent) RecoverStart(fid string) error {
	dev, n, err := a.myDeviceRepo(fid)
	if err != nil {
		return err
	}
	state := LoadState(a.S)
	if state.Recovering == nil {
		state.Recovering = map[string]Recovering{}
	}
	if _, ok := state.Recovering[fid]; !ok {
		r := Recovering{Owner: dev, Slug: "rc-" + lastPart(fid, 12)}
		if n.Repos[fid].Mode == prefs.Realtime {
			r.Mode, r.Slug = prefs.Realtime, "restored-"+lastPart(fid, 8)
		}
		state.Recovering[fid] = r
		if err := SaveState(a.S, state); err != nil {
			return err
		}
		a.Log(fmt.Sprintf("Recovery: downloading %s from %s", fid, n.DisplayName()))
	}
	a.Wake()
	return nil
}

// RecoverStop: cancel the download, delete the local copy.
func (a *Agent) RecoverStop(fid string) error {
	state := LoadState(a.S)
	r, ok := state.Recovering[fid]
	if !ok {
		return nil
	}
	delete(state.Recovering, fid)
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	_ = a.ST.DeleteFolder(fid)
	if p := a.S.RepoPath(r.Slug); dirExists(p) {
		_ = os.RemoveAll(p)
	}
	a.Log("Recovery of " + fid + " cancelled, local copy deleted")
	a.Wake()
	return nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// RecoverAdopt: continue a downloaded repository as an own backup.
func (a *Agent) RecoverAdopt(fid, path string, copies any) error {
	state := LoadState(a.S)
	r, ok := state.Recovering[fid]
	if !ok {
		return uerr("This backup has not been downloaded yet")
	}
	if r.Mode == prefs.Realtime {
		return uerr("A real-time folder is already plain files after downloading - copy it " +
			"where it belongs and then select it again under “What to back up”")
	}
	a.mu.Lock()
	var row jsonx.Map
	for _, x := range a.recovery {
		if jsonx.Str(x["folder"]) == fid {
			row = x
		}
	}
	a.mu.Unlock()
	if row == nil || jsonx.Str(row["status"]) != "ready" {
		return uerr("Please wait until the download has finished")
	}
	c := row["copies"]
	if jsonx.Truthy(copies) {
		c = copies
	}
	var sources []any
	for _, x := range a.Prefs.Get().Sources {
		m, _ := jsonx.ToMap(x)
		sources = append(sources, m)
	}
	sources = append(sources, jsonx.Map{"path": path, "copies": c, "slug": r.Slug,
		"folder_id": fid, "adopted_from": r.Owner})
	a.mu.Lock()
	held := a.heldByPath
	a.mu.Unlock()
	if _, err := a.Prefs.Update(jsonx.Map{"sources": sources}, held); err != nil {
		return &UserError{err.Error()}
	}
	state = LoadState(a.S)
	delete(state.Recovering, fid)
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Backup " + fid + " adopted: continued from " + path + " from now on")
	a.Wake()
	return nil
}

// Retire: mark a device of my account as lost.
func (a *Agent) Retire(deviceID string) error {
	nodes := a.ReadNodes()
	if !contains(a.MyAccountDevices(nodes), deviceID) {
		return uerr("Only devices of your own account can be marked as lost")
	}
	state := LoadState(a.S)
	if !contains(state.Retired, deviceID) {
		state.Retired = append(state.Retired, deviceID)
		sort.Strings(state.Retired)
		if err := SaveState(a.S, state); err != nil {
			return err
		}
		a.Log(nodeName(nodes, deviceID) + " marked as lost: its copies for others are being " +
			"redistributed")
	}
	a.Wake()
	return nil
}
