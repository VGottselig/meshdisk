package agent

// Recovery after a loss: fetch backups of other devices of my account – decrypted, as plain
// files into a new folder restored-… in a folder the user chooses.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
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
	delete(set, "")
	return sortedSet(set)
}

// RecoverSpecs: repositories of a lost device that I download.
func (a *Agent) RecoverSpecs(nodes model.Nodes, targets map[string][]string) map[string]reconcile.Recover {
	out := map[string]reconcile.Recover{}
	for fid, r := range LoadState(a.S).Recovering {
		if r.Path == "" { // started by an older version (target /restore): start again
			continue
		}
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
		out[fid] = reconcile.Recover{Path: r.Path, Holders: sortedSet(holders)}
	}
	return out
}

// RecoveryRows: backups of other devices of my account that I can fetch.
func (a *Agent) RecoveryRows(nodes model.Nodes, states map[string]string,
	targets map[string][]string) []jsonx.Map {
	s := LoadState(a.S)
	stFolders := safeMap(a.ST.Folders())
	rows := []jsonx.Map{}
	for _, dev := range a.MyAccountDevices(nodes) {
		n := nodes[dev]
		for _, fid := range sortedKeysV(n.Repos) {
			repo := n.Repos[fid]
			if repo.Mode != model.Realtime {
				continue // archive of an older version: cannot be restored any more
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
				"status": "available", "pct": 0.0, "path": ""}
			if r, ok := s.Recovering[fid]; ok && r.Path != "" {
				row["status"], row["path"] = "downloading", r.Path
				if _, inST := stFolders[fid]; inST {
					fs := safeObj(a.ST.FolderStatus(fid))
					glob, need := st.F(fs, "globalBytes"), st.F(fs, "needBytes")
					if glob > 0 {
						row["pct"] = jsonx.Round(100*(glob-need)/glob, 1)
					}
					if glob > 0 && need == 0 && st.S(fs, "state") == "idle" {
						row["status"] = "ready"
					}
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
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

// RecoverStart: download a backup of another device of my account into a new folder in dest.
func (a *Agent) RecoverStart(fid, dest string) error {
	dev, n, err := a.myDeviceRepo(fid)
	if err != nil {
		return err
	}
	if _, err := a.Prefs.RestoreTarget(dest); err != nil {
		return &UserError{err.Error()}
	}
	state := LoadState(a.S)
	if state.Recovering == nil {
		state.Recovering = map[string]Recovering{}
	}
	if n.Repos[fid].Mode != model.Realtime {
		return uerr("This backup comes from the former archive mode and cannot be restored " +
			"with this version")
	}
	if r, ok := state.Recovering[fid]; !ok || r.Path == "" {
		path, err := a.Prefs.NewRestoreDir(dest, time.Now())
		if err != nil {
			return &UserError{err.Error()}
		}
		state.Recovering[fid] = Recovering{Owner: dev, Path: path}
		if err := SaveState(a.S, state); err != nil {
			return err
		}
		a.Log(fmt.Sprintf("Recovery: downloading %s from %s into %s", fid, n.DisplayName(), path))
	}
	a.Wake()
	return nil
}

// RecoverStop: stop the download. Files already fetched stay where they are.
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
	if r.Path != "" {
		_ = os.Remove(filepath.Join(r.Path, ".stfolder")) // Syncthing marker, only if empty
	}
	a.Log("Recovery of " + fid + " stopped, files already fetched stay in " + r.Path)
	a.Wake()
	return nil
}

// fetched: has this device completely downloaded the backup fid?
func (a *Agent) fetched(fid string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.recovery {
		if jsonx.Str(x["folder"]) == fid {
			return jsonx.Str(x["status"]) == "ready"
		}
	}
	return false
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
