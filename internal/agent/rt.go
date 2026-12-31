package agent

// Real-time: list versions at the holders, request them, decrypt them.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/mesh"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/realtime"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

type realtimeItem = realtime.Version

// rtRepo: repository details of a real-time folder (ok=false otherwise).
func rtRepo(nodes model.Nodes, owners map[string]string, fid string) (model.Repo, bool) {
	r, ok := nodes[owners[fid]].Repos[fid]
	return r, ok && r.Mode == model.Realtime
}

// HoldExtra: held real-time folders – staggered versioning, as long as the owner's trash
// period.
func (a *Agent) HoldExtra(nodes model.Nodes, pl placement.Placement) map[string]jsonx.Map {
	out := map[string]jsonx.Map{}
	for fid, tgts := range pl.Targets {
		repo, ok := rtRepo(nodes, pl.Owners, fid)
		if !ok || !contains(tgts, a.Me) {
			continue
		}
		days := repo.KeepDays
		if days < 1 {
			days = 30
		}
		out[fid] = jsonx.Map{"versioning": jsonx.Map{"type": "staggered",
			"params": jsonx.Map{"maxAge": strconv.Itoa(days * 86400), "cleanInterval": "3600"}}}
	}
	return out
}

func (a *Agent) outboxDir(owner string) string {
	root := a.S.HoldDir
	if s := a.Prefs.Get().Storages; len(s) > 0 {
		root = s[0].Path
	}
	return filepath.Join(root, ".outbox", model.Short(owner))
}

// inboxDir: requested versions arrive here encrypted; emptied once they are decrypted.
func (a *Agent) inboxDir(holder string) string {
	return filepath.Join(a.S.ConfigDir, "inbox", model.Short(holder))
}

// RTHeld: {folder_id: owner} of the real-time folders whose versions I have: assigned copies,
// copies still held until the new holders are complete, and versions kept after that.
func (a *Agent) RTHeld(nodes model.Nodes, pl placement.Placement,
	stFolders map[string]jsonx.Map) map[string]string {
	out := map[string]string{}
	add := func(fid string) {
		if _, ok := rtRepo(nodes, pl.Owners, fid); ok && pl.Owners[fid] != a.Me &&
			!excludedEither(nodes, a.Me, pl.Owners[fid]) {
			out[fid] = pl.Owners[fid]
		}
	}
	for fid, f := range stFolders {
		if st.S(f, "type") == reconcile.Encrypted {
			add(fid)
		}
	}
	for fid := range LoadState(a.S).Kept {
		add(fid)
	}
	for fid, tgts := range pl.Targets {
		if _, ok := rtRepo(nodes, pl.Owners, fid); ok && contains(tgts, a.Me) {
			out[fid] = pl.Owners[fid]
		}
	}
	return out
}

// RTHolders: devices that (still) hold copies of my real-time folders.
func (a *Agent) RTHolders(nodes model.Nodes, pl placement.Placement) map[string]bool {
	out := map[string]bool{}
	for fid := range a.OwnRepos() {
		for _, t := range pl.Targets[fid] {
			out[t] = true
		}
		for nid, n := range nodes {
			_, holds := n.Holding[fid]
			if _, kept := n.Kept[fid]; holds || kept {
				out[nid] = true
			}
		}
	}
	delete(out, a.Me)
	return out
}

// RTFolders: outboxes (as holder) and inboxes (as owner) for requested versions. The content
// is already encrypted by Syncthing – hence without a password.
func (a *Agent) RTFolders(nodes model.Nodes, pl placement.Placement,
	stFolders map[string]jsonx.Map) []reconcile.FolderSpec {
	var specs []reconcile.FolderSpec
	owners := map[string]bool{}
	for _, o := range a.RTHeld(nodes, pl, stFolders) {
		owners[o] = true
	}
	for _, owner := range sortedSet(owners) {
		path := a.outboxDir(owner)
		_ = os.MkdirAll(path, 0o755)
		specs = append(specs, reconcile.FolderSpec{ID: realtime.OutboxFolderID(a.Me, owner),
			Path: path, Type: "sendonly", Devices: map[string]string{owner: ""},
			Label: "MeshDisk: requested versions"})
	}
	for _, holder := range sortedSet(a.RTHolders(nodes, pl)) {
		path := a.inboxDir(holder)
		_ = os.MkdirAll(path, 0o755)
		specs = append(specs, reconcile.FolderSpec{ID: realtime.OutboxFolderID(holder, a.Me),
			Path: path, Type: "receiveonly", Devices: map[string]string{holder: ""},
			Label: "MeshDisk: requested versions"})
	}
	return specs
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameItems(a, b []realtime.Version) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// RTHolderDuties: as a holder, publish version lists and put requests into the outbox.
func (a *Agent) RTHolderDuties(nodes model.Nodes, pl placement.Placement,
	stFolders map[string]jsonx.Map) {
	held := a.RTHeld(nodes, pl, stFolders)
	kept := LoadState(a.S).Kept
	pathOf := func(fid string) string {
		if p := st.S(stFolders[fid], "path"); p != "" {
			return p
		}
		return kept[fid].Path
	}
	now := time.Now()
	for fid := range held {
		path := pathOf(fid)
		if fi, err := os.Stat(path); path == "" || err != nil || !fi.IsDir() {
			continue
		}
		seq := jsonx.Str(safeObj(a.ST.FolderStatus(fid))["sequence"])
		a.mu.Lock()
		last, had := a.versionScan[fid]
		a.mu.Unlock()
		if had && last.seq == seq && now.Sub(last.at) < versionsScan {
			continue
		}
		items := realtime.ScanVersions(path)
		vbytes := realtime.DirBytes(filepath.Join(path, realtime.VersionsDir))
		if !had || !sameItems(last.items, items) {
			list := make([][]any, len(items))
			for i, v := range items {
				list[i] = []any{v.Enc, v.Tag, v.Size}
			}
			_ = a.Mesh.WriteVersions(a.Me, fid, mesh.VersionsDoc{Folder: fid, Holder: a.Me,
				Updated: model.ISO(model.Now()), Items: list})
		}
		a.mu.Lock()
		a.versionScan[fid] = versionScanHit{now, seq, items, vbytes}
		a.mu.Unlock()
	}
	for _, fid := range a.Mesh.ListedVersions(a.Me) {
		if _, ok := held[fid]; !ok {
			a.Mesh.RemoveVersions(a.Me, fid)
			a.mu.Lock()
			delete(a.versionScan, fid)
			a.mu.Unlock()
		}
	}
	// requests: only from the folder's owner, only for folders I hold
	owners := map[string]bool{}
	for _, o := range held {
		owners[o] = true
	}
	for _, owner := range sortedSet(owners) {
		outRoot := a.outboxDir(owner)
		reqs := a.Mesh.ReadRequests(owner)
		for rid, req := range reqs {
			if req.Holder != a.Me || held[req.Folder] != owner {
				continue
			}
			if _, err := realtime.SafeRel(rid); err != nil || strings.Contains(rid, "/") {
				continue
			}
			dest := filepath.Join(outRoot, rid)
			if _, err := os.Stat(filepath.Join(dest, "status.json")); err == nil {
				continue
			}
			holdPath := pathOf(req.Folder)
			missing := []int{}
			for n, it := range req.Items {
				if len(it) < 2 {
					missing = append(missing, n)
					continue
				}
				if _, err := realtime.CopyVersion(holdPath, it[0], it[1],
					filepath.Join(dest, strconv.Itoa(n))); err != nil {
					missing = append(missing, n)
				}
			}
			_ = os.MkdirAll(dest, 0o755)
			_ = jsonx.WriteAtomic(filepath.Join(dest, "status.json"),
				jsonx.Map{"missing": missing}, 0o644)
			a.Log(fmt.Sprintf("Versions prepared for %s (%d file(s))",
				nodeName(nodes, owner), len(req.Items)-len(missing)))
		}
		// finished requests: empty the outbox (the owner has decrypted)
		if entries, err := os.ReadDir(outRoot); err == nil {
			for _, e := range entries {
				if _, open := reqs[e.Name()]; !strings.HasPrefix(e.Name(), ".") && !open {
					_ = os.RemoveAll(filepath.Join(outRoot, e.Name()))
				}
			}
		}
	}
}

// RTVersions: for the web UI – versions of an own real-time folder at all holders.
func (a *Agent) RTVersions(fid string) (jsonx.Map, error) {
	src, ok := a.OwnRepos()[fid]
	if !ok {
		return nil, uerr("Not a backed-up folder")
	}
	nodes := a.ReadNodes()
	key := realtime.FolderKey(fid, a.S.StPassword)
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	type ver struct {
		Tag     string      `json:"tag"`
		Size    int64       `json:"size"`
		Holders []jsonx.Map `json:"holders"`
		Time    string      `json:"time"`
	}
	files := map[string]map[string]*ver{}
	docs := a.ReadVersions(fid)
	for _, holder := range sortedKeysV(docs) {
		if _, member := nodes[holder]; !member {
			continue
		}
		for _, item := range docs[holder].Items {
			if len(item) < 3 {
				continue
			}
			enc, tag := jsonx.Str(item[0]), jsonx.Str(item[1])
			size, err := jsonx.Int(item[2])
			if err != nil {
				continue
			}
			name, err := realtime.DecryptName(enc, key)
			if err != nil {
				continue // not created with my key, or broken
			}
			if _, err := realtime.SafeRel(name); err != nil {
				continue
			}
			if files[name] == nil {
				files[name] = map[string]*ver{}
			}
			v, ok := files[name][tag]
			if !ok {
				v = &ver{Tag: tag, Size: int64(size), Holders: []jsonx.Map{}}
				files[name][tag] = v
			}
			v.Holders = append(v.Holders, jsonx.Map{"id": holder, "name": nodeName(nodes, holder),
				"connected": connected[holder]})
		}
	}
	out := []jsonx.Map{}
	for _, name := range sortedKeysV(files) {
		var vs []*ver
		for _, v := range files[name] {
			t := v.Tag
			if len(t) == 15 {
				v.Time = t[:4] + "-" + t[4:6] + "-" + t[6:8] + "T" + t[9:11] + ":" + t[11:13] + ":" + t[13:15]
			}
			vs = append(vs, v)
		}
		sort.Slice(vs, func(i, j int) bool { return vs[i].Tag > vs[j].Tag })
		_, err := os.Stat(filepath.Join(src.Path, filepath.FromSlash(name)))
		out = append(out, jsonx.Map{"path": name, "versions": vs, "deleted": os.IsNotExist(err)})
	}
	return jsonx.Map{"folder": fid, "label": filepath.Base(src.Path), "path": src.Path,
		"files": out}, nil
}

func sortedKeysV[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RTRestore: request a version from the holder. It ends up decrypted in a new folder in dest.
func (a *Agent) RTRestore(fid, path, tag, dest string) (string, error) {
	dest, err := a.Prefs.RestoreTarget(dest)
	if err != nil {
		return "", &UserError{err.Error()}
	}
	listing, err := a.RTVersions(fid)
	if err != nil {
		return "", err
	}
	var holders []jsonx.Map
	var vtime string
	for _, f := range listing["files"].([]jsonx.Map) {
		if jsonx.Str(f["path"]) != path {
			continue
		}
		b, _ := jsonx.Marshal(f["versions"])
		var vs []struct {
			Tag     string      `json:"tag"`
			Time    string      `json:"time"`
			Holders []jsonx.Map `json:"holders"`
		}
		_ = jsonx.Decode(b, &vs)
		for _, v := range vs {
			if v.Tag == tag {
				holders, vtime = v.Holders, v.Time
			}
		}
	}
	if len(holders) == 0 {
		return "", uerr("This version is not (or no longer) available at any holder")
	}
	sort.SliceStable(holders, func(i, j int) bool {
		return jsonx.Truthy(holders[i]["connected"]) && !jsonx.Truthy(holders[j]["connected"])
	})
	holder := holders[0]
	hid := jsonx.Str(holder["id"])
	key := realtime.FolderKey(fid, a.S.StPassword)
	enc := ""
	for _, it := range a.ReadVersions(fid)[hid].Items {
		if len(it) >= 2 && jsonx.Str(it[1]) == tag {
			if n, err := realtime.DecryptName(jsonx.Str(it[0]), key); err == nil && n == path {
				enc = jsonx.Str(it[0])
				break
			}
		}
	}
	if enc == "" {
		return "", uerr("This version is not (or no longer) available at any holder")
	}
	rid := time.Now().Format("20060102-150405-") + randHex(3)
	if err := a.Mesh.WriteRequest(a.Me, rid, mesh.Request{ID: rid, Folder: fid, Holder: hid,
		Items: [][]string{{enc, tag}}, At: model.ISO(model.Now())}); err != nil {
		return "", err
	}
	state := LoadState(a.S)
	if state.RTRequests == nil {
		state.RTRequests = map[string]RTRequest{}
	}
	state.RTRequests[rid] = RTRequest{Folder: fid, Label: jsonx.Str(listing["label"]),
		Holder: hid, HolderName: jsonx.Str(holder["name"]),
		Items: []RTItem{{Path: path, Tag: tag, Enc: enc}}, Dest: dest, Status: "requested",
		At: model.ISO(model.Now())}
	if err := SaveState(a.S, state); err != nil {
		return "", err
	}
	a.Log(fmt.Sprintf("Version %s (%s) requested from %s", path, vtime, jsonx.Str(holder["name"])))
	a.Wake()
	return rid, nil
}

// RTOwnerDuties: as the owner, decrypt arrived versions and store them.
func (a *Agent) RTOwnerDuties() {
	state := LoadState(a.S)
	changed := false
	for _, rid := range sortedKeysV(state.RTRequests) {
		r := state.RTRequests[rid]
		if r.Status != "requested" && r.Status != "transferring" {
			continue
		}
		inbox := filepath.Join(a.inboxDir(r.Holder), rid)
		var status struct {
			Missing []int `json:"missing"`
		}
		if jsonx.ReadFile(filepath.Join(inbox, "status.json"), &status) != nil {
			continue
		}
		missing := map[int]bool{}
		for _, n := range status.Missing {
			missing[n] = true
		}
		complete := true
		for n, it := range r.Items {
			if missing[n] {
				continue
			}
			p := filepath.Join(inbox, strconv.Itoa(n), filepath.FromSlash(it.Enc))
			if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
				complete = false
			}
		}
		if !complete {
			if r.Status != "transferring" {
				r.Status, changed = "transferring", true
				state.RTRequests[rid] = r
			}
			continue
		}
		var target string
		var err error
		if len(missing) < len(r.Items) { // something arrived: new folder in the chosen target
			if r.Dest == "" { // request of an older version
				err = errors.New("no target folder - please request the version again")
			} else {
				target, err = a.Prefs.NewRestoreDir(r.Dest, time.Now())
			}
		}
		for n := range r.Items {
			if err != nil {
				break
			}
			if !missing[n] {
				// keeps the path inside the folder, e.g. restored-…/2026/holiday.jpg
				err = realtime.DecryptTree(a.S.SyncthingBin,
					filepath.Join(inbox, strconv.Itoa(n)), target, r.Folder, a.S.StPassword)
			}
		}
		if err != nil {
			msg := err.Error()
			if len(msg) > 200 {
				msg = msg[:200]
			}
			r.Status, r.Error = "error", msg
			a.Log("Decryption failed: " + err.Error())
		} else {
			r.Status, r.Target, r.Missing = "done", target, nil
			if len(missing) > 0 {
				r.Status = "partial"
				for _, n := range sortedInts(missing) {
					if n < len(r.Items) {
						r.Missing = append(r.Missing, r.Items[n].Path)
					}
				}
				a.Log("Version no longer at the holder: " + strings.Join(r.Missing, ", "))
			} else {
				a.Log("Version restored to " + target)
			}
		}
		state.RTRequests[rid] = r
		a.Mesh.RemoveRequest(a.Me, rid) // the holder then empties the outbox
		changed = true
	}
	if changed {
		ids := sortedKeysV(state.RTRequests)
		for len(ids) > 50 {
			delete(state.RTRequests, ids[0])
			ids = ids[1:]
		}
		_ = SaveState(a.S, state)
	}
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// RTRequestRows: latest requests for the web UI.
func (a *Agent) RTRequestRows() []jsonx.Map {
	reqs := LoadState(a.S).RTRequests
	ids := sortedKeysV(reqs)
	out := []jsonx.Map{}
	for i := len(ids) - 1; i >= 0 && len(out) < 20; i-- {
		r := reqs[ids[i]]
		row := jsonx.Map{"id": ids[i], "label": r.Label, "holder_name": r.HolderName,
			"items": r.Items, "status": r.Status, "at": r.At, "target": nil, "error": nil,
			"missing": nil}
		if r.Target != "" {
			row["target"] = r.Target
		}
		if r.Error != "" {
			row["error"] = r.Error
		}
		if r.Missing != nil {
			row["missing"] = r.Missing
		}
		out = append(out, row)
	}
	return out
}
