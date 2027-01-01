package agent

// Letting go of copies: wait before deleting, and keep the old versions of a copy that has
// moved to another member until the owner's trash period is over.

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/realtime"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// removeGrace: a copy is deleted only after the reason has persisted this long without a break.
const removeGrace = time.Hour

// Kept: old versions of a copy this device no longer holds (the current files are gone).
type Kept struct {
	Path  string `json:"path"`
	Since string `json:"since"`
}

// graceFor: groups with very short deadlines (tests) do not wait longer than those.
func graceFor(g config.Group) time.Duration {
	if d := time.Duration(g.OfflineRebalanceS) * time.Second; d < removeGrace {
		return d
	}
	return removeGrace
}

// persisted: has the reason key been reported in every run for at least grace? seen collects the
// keys of this run; forgetReasons drops all others.
func (a *Agent) persisted(key string, now time.Time, grace time.Duration, seen map[string]bool) bool {
	seen[key] = true
	since, ok := a.removeSince[key]
	if !ok {
		a.removeSince[key] = now
		since = now
	}
	return now.Sub(since) >= grace
}

func (a *Agent) forgetReasons(seen map[string]bool) {
	for k := range a.removeSince {
		if !seen[k] {
			delete(a.removeSince, k)
		}
	}
}

// delayRemovals holds back deletions based on the state of the group until their reason has
// persisted: a single wrong look at the group must not cost a copy.
func (a *Agent) delayRemovals(plan *reconcile.Plan, now time.Time, grace time.Duration,
	seen map[string]bool) {
	var keep []reconcile.Removal
	for _, r := range plan.Remove {
		if r.Wait && r.DeletePath != "" {
			_, known := a.removeSince[r.ID]
			if !a.persisted(r.ID, now, grace, seen) {
				if !known {
					plan.Log = append(plan.Log, r.ID+": copy no longer needed here, deleting it after a waiting time")
				}
				continue
			}
		}
		keep = append(keep, r)
	}
	plan.Remove = keep
}

// excludedEither: one of the two devices wants nothing to do with the other.
func excludedEither(nodes model.Nodes, x, y string) bool {
	return contains(nodes[x].Excluded, y) || contains(nodes[y].Excluded, x)
}

// noteKept: remember the copies that have moved and leave old versions here. Written before the
// folder is taken out of Syncthing, so nothing is forgotten if the device stops in between.
func (a *Agent) noteKept(plan *reconcile.Plan, nodes model.Nodes, owners map[string]string,
	now time.Time) map[string]Kept {
	state, changed := LoadState(a.S), false
	for i, r := range plan.Remove {
		if !r.KeepVersions || r.DeletePath == "" {
			continue
		}
		if _, ok := rtRepo(nodes, owners, r.ID); !ok || excludedEither(nodes, a.Me, owners[r.ID]) ||
			len(realtime.ScanVersions(r.DeletePath)) == 0 {
			plan.Remove[i].KeepVersions = false
			continue
		}
		if state.Kept == nil {
			state.Kept = map[string]Kept{}
		}
		state.Kept[r.ID] = Kept{Path: r.DeletePath, Since: model.ISO(now)}
		changed = true
	}
	if changed {
		if err := SaveState(a.S, state); err != nil { // not noted: keep the copies for now
			a.Log("State not saved: " + err.Error())
			var rest []reconcile.Removal
			for _, r := range plan.Remove {
				if !r.KeepVersions {
					rest = append(rest, r)
				}
			}
			plan.Remove = rest
			return LoadState(a.S).Kept
		}
	}
	return state.Kept
}

// tendKept: delete the current files and the versions whose period is over; forget what is empty
// or in use as a copy again.
func (a *Agent) tendKept(nodes model.Nodes, pl placement.Placement, stFolders map[string]jsonx.Map,
	isolated bool, now time.Time, grace time.Duration, seen map[string]bool) {
	state, changed := LoadState(a.S), false
	for _, fid := range sortedKeysV(state.Kept) {
		k := state.Kept[fid]
		if f, ok := stFolders[fid]; ok && filepath.Clean(st.S(f, "path")) == filepath.Clean(k.Path) {
			delete(state.Kept, fid) // a normal copy again (or not taken out of Syncthing yet)
			changed = true
			continue
		}
		if contains(pl.Targets[fid], a.Me) {
			continue // about to become a copy again
		}
		repo, ok := rtRepo(nodes, pl.Owners, fid)
		if !ok || excludedEither(nodes, a.Me, pl.Owners[fid]) {
			if !isolated && a.persisted("kept:"+fid, now, grace, seen) {
				_ = os.RemoveAll(k.Path)
				delete(state.Kept, fid)
				changed = true
			}
			continue
		}
		days := repo.KeepDays
		if days < 1 {
			days = 30
		}
		limit := now.Add(-time.Duration(days) * 24 * time.Hour)
		if fi, err := os.Stat(k.Path); err != nil || !fi.IsDir() { // e.g. disk not mounted
			if since, err := model.ParseISO(k.Since); err != nil || since.Before(limit) {
				delete(state.Kept, fid)
				changed = true
			}
			continue
		}
		realtime.PruneToVersions(k.Path)
		if realtime.ExpireVersions(k.Path, limit) == 0 {
			_ = os.RemoveAll(k.Path)
			delete(state.Kept, fid)
			changed = true
			a.Log(fid + ": trash period over, old versions deleted")
		}
	}
	if changed {
		_ = SaveState(a.S, state)
	}
}

// keptPath: where versions of fid still lie, if that is in a storage location in use.
func (a *Agent) keptPath(kept map[string]Kept, fid string) string {
	k, ok := kept[fid]
	if !ok {
		return ""
	}
	for _, x := range a.Prefs.Get().Storages {
		if strings.HasPrefix(filepath.Clean(k.Path), filepath.Clean(x.Path)+string(filepath.Separator)) {
			return k.Path
		}
	}
	return ""
}

// keptBytes: {folder_id: bytes} of the versions kept without a copy.
func (a *Agent) keptBytes(stFolders map[string]jsonx.Map) map[string]int64 {
	out := map[string]int64{}
	kept := LoadState(a.S).Kept
	a.mu.Lock()
	defer a.mu.Unlock()
	for fid := range kept {
		if _, ok := stFolders[fid]; !ok {
			out[fid] = a.versionScan[fid].bytes
		}
	}
	return out
}

// orphanGrace: copies nobody remembers any more wait longer.
const orphanGrace = 24 * time.Hour

// copyDirs: folders with copies of others in the storage locations.
func (a *Agent) copyDirs() []string {
	roots := map[string]bool{filepath.Clean(a.S.HoldDir): true}
	for _, x := range a.Prefs.Get().Storages {
		roots[filepath.Clean(x.Path)] = true
	}
	var out []string
	for _, root := range sortedSet(roots) {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), config.RepoPrefix) {
				out = append(out, filepath.Join(root, e.Name()))
			}
		}
	}
	return out
}

// removeOrphans deletes copies that neither Syncthing nor MeshDisk knows any more, e.g. left
// behind by versions up to 0.6.3 when leaving a group. Only as a connected member of a group: a
// device set up again without one may hold the last copy of somebody's data.
func (a *Agent) removeOrphans(nodes model.Nodes, pl placement.Placement,
	stFolders map[string]jsonx.Map, kept map[string]Kept, now time.Time, grace time.Duration,
	seen map[string]bool) {
	used := map[string]bool{}
	for _, f := range stFolders {
		used[filepath.Clean(st.S(f, "path"))] = true
	}
	for _, k := range kept {
		used[filepath.Clean(k.Path)] = true
	}
	if grace >= removeGrace {
		grace = orphanGrace
	}
	for _, p := range a.copyDirs() {
		fid := filepath.Base(p)
		if used[p] || contains(pl.Targets[fid], a.Me) {
			continue
		}
		if owner, known := pl.Owners[fid]; known { // only if the copies in use are complete
			complete := len(pl.Targets[fid]) > 0
			for _, t := range pl.Targets[fid] {
				complete = complete && placement.ReplicaComplete(nodes[owner], fid, t)
			}
			if !complete {
				continue
			}
		}
		if a.persisted("orphan:"+p, now, grace, seen) {
			_ = os.RemoveAll(p)
			a.Log(fid + ": forgotten copy deleted")
		}
	}
}
