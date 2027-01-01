package agent

// Storage locations for copies of others that are not available (disk not connected, broken) or
// full. Syncthing still tells the owner that such a copy is complete, so the holder publishes since
// when it is missing: it no longer counts, and after the deadline for lost devices another member
// takes over (placement).

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

const dataFullText = "The disk with the data of MeshDisk itself is full - nothing is synced or backed up until there is space again"

// spaceError: Syncthing stops all folders if the disk with its database (MeshDisk's configuration
// folder) is full. The copies can still be read.
func spaceError(status jsonx.Map) bool {
	return st.S(status, "state") == "error" && strings.Contains(st.S(status, "error"), "insufficient space")
}

// missingSince: since when a held copy is not available ("" = it is there). before: the value
// published last, which also survives a restart.
func (a *Agent) missingSince(f, status jsonx.Map, before string) string {
	marker := st.S(f, "markerName")
	if marker == "" {
		marker = defaultMarker
	}
	_, err := os.Stat(filepath.Join(st.S(f, "path"), marker))
	stopped := st.S(status, "state") == "error" && !spaceError(status)
	if err == nil && !stopped {
		a.mu.Lock()
		delete(a.rescanned, st.S(f, "id"))
		a.mu.Unlock()
		return ""
	}
	if fid := st.S(f, "id"); err == nil && a.lookAgain(fid) {
		// Probably back. A scan is not enough: if Syncthing started without the disk, it does not
		// know the encryption token of the copy and would not share it with the owner any more.
		_ = a.ST.PatchFolder(fid, jsonx.Map{"paused": true})
		_ = a.ST.PatchFolder(fid, jsonx.Map{"paused": false})
	}
	if before != "" {
		return before
	}
	return model.ISO(model.Now())
}

// storageOf: the storage location a path lies in ("" = none in use).
func (a *Agent) storageOf(path string) string {
	best := ""
	for _, x := range a.Prefs.Get().Storages {
		root := strings.TrimRight(filepath.Clean(x.Path), string(filepath.Separator))
		if strings.HasPrefix(filepath.Clean(path), root+string(filepath.Separator)) && len(x.Path) > len(best) {
			best = x.Path
		}
	}
	return best
}

// deletedCopies: the folder of a copy is gone, but the disk is there (another copy on it has data).
// Waiting is pointless, the copy is fetched again.
func (a *Agent) deletedCopies(holding map[string]model.Holding) map[string]bool {
	there := map[string]bool{}
	for _, h := range holding {
		if h.MissingSince == "" && h.Bytes > 0 {
			there[a.storageOf(h.Path)] = true
		}
	}
	out := map[string]bool{}
	for fid, h := range holding {
		if h.MissingSince != "" && there[a.storageOf(h.Path)] {
			if _, err := os.Stat(h.Path); os.IsNotExist(err) {
				out[fid] = true
			}
		}
	}
	return out
}

// missingStorages: storage locations with copies that are not available.
func (a *Agent) missingStorages(holding map[string]model.Holding) map[string]bool {
	out, deleted := map[string]bool{}, a.deletedCopies(holding)
	for fid, h := range holding {
		if root := a.storageOf(h.Path); root != "" && h.MissingSince != "" && !deleted[fid] {
			out[root] = true
		}
	}
	return out
}

// missingCopiesHere: held copies that are not available. false: no use waiting – the user has
// removed the storage location or set it to 0 GB, or only this copy was deleted.
func (a *Agent) missingCopiesHere(holding map[string]model.Holding) map[string]bool {
	offered := map[string]float64{}
	for _, x := range a.Prefs.Get().Storages {
		offered[x.Path] = x.OfferedGB
	}
	out, deleted := map[string]bool{}, a.deletedCopies(holding)
	for fid, h := range holding {
		if h.MissingSince != "" {
			out[fid] = offered[a.storageOf(h.Path)] > 0 && !deleted[fid]
		}
	}
	return out
}

// noteFull: storage locations where copies cannot be completed because the disk is full. lacking:
// bytes still missing per copy.
func (a *Agent) noteFull(holding map[string]model.Holding, lacking map[string]int64) {
	full := map[string]bool{}
	for fid := range lacking {
		h := holding[fid]
		root := a.storageOf(h.Path)
		if root == "" || h.MissingSince != "" || full[root] {
			continue
		}
		// Syncthing stops when less than 1 % would be left
		d := fsx.Disk(h.Path)
		spare := d.FreeGB - d.TotalGB/100
		if d.TotalGB > 0 && (spare <= 0 || h.PullErrors > 0 && spare < float64(lacking[fid])/gb) {
			full[root] = true
		}
	}
	a.mu.Lock()
	a.full = sortedSet(full)
	a.mu.Unlock()
}

// storageWarnings name paths, so they are shown here only and never published in the group.
func (a *Agent) storageWarnings(missing map[string]bool) []string {
	var out []string
	for _, root := range sortedSet(missing) {
		out = append(out, "Storage location "+root+" is not available (disk not connected?) - the copies "+
			"of others on it do not count at the moment. If the disk is lost, remove the storage location or "+
			"set it to 0 GB")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, root := range a.full {
		out = append(out, "Storage location "+root+" is full - copies of others cannot be completed")
	}
	return out
}

// missingCopies: holders whose disk with a copy of mine is not available.
func missingCopies(own map[string]prefs.Source, targets map[string][]string, nodes model.Nodes) []string {
	names := map[string]bool{}
	for fid := range own {
		for _, t := range targets[fid] {
			if nodes[t].Holding[fid].MissingSince != "" {
				names[nodeName(nodes, t)] = true
			}
		}
	}
	var out []string
	for _, n := range sortedSet(names) {
		out = append(out, "The disk with your copies at "+n+" is not available - they do not count at the moment")
	}
	return out
}
