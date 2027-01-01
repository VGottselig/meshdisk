package heal

// Damaged copies: files of a held copy that vanished or were changed on this disk (disk error,
// deleted by hand). Syncthing only notes them as local changes and never fetches them again.
// Dropping local changes fetches changed files again but leaves deleted ones out – so an empty
// placeholder takes their place first. Files that are all right are not touched.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// RepairAPI: what repairing needs from Syncthing.
type RepairAPI interface {
	FolderStatus(id string) (jsonx.Map, error)
	LocalChanged(id string, limit int) ([]jsonx.Map, error)
	Scan(id string, subs ...string) error
	Revert(id string) error
}

const (
	repairMax  = 5000 // files per attempt
	repairScan = 50   // files per scan request (they are in the URL)
)

// Repair looks for held copies with local damage that persists and repairs them. possible: copies
// whose owner can send the files right now.
func (h *Healer) Repair(api RepairAPI, folders map[string]jsonx.Map, log func(string),
	possible map[string]bool) []string {
	now := h.Clock()
	var repaired []string
	ids := make([]string, 0, len(folders))
	for id := range folders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, fid := range ids {
		f := folders[fid]
		if !strings.HasPrefix(fid, config.RepoPrefix) || st.S(f, "type") != encrypted ||
			st.B(f, "paused") || !possible[fid] {
			delete(h.damaged, fid)
			continue
		}
		s, err := api.FolderStatus(fid)
		// only at rest: not while files arrive, and not if the disk itself is missing
		if err != nil || st.S(s, "state") != "idle" || st.I(s, "receiveOnlyTotalItems") == 0 {
			delete(h.damaged, fid)
			continue
		}
		since, seen := h.damaged[fid]
		if !seen {
			h.damaged[fid] = now
			continue
		}
		last, done := h.lastRepair[fid]
		if now-since < h.StuckAfter || (done && now-last < h.Cooldown) {
			continue
		}
		h.lastRepair[fid] = now
		delete(h.damaged, fid)
		n, err := repair(api, fid, st.S(f, "path"))
		if err != nil {
			log(fmt.Sprintf("%s: repairing the copy failed: %v", fid, err))
			continue
		}
		log(fmt.Sprintf("%s: %d damaged or missing file(s) in the copy - fetching them again", fid, n))
		h.Heals[fid]++
		repaired = append(repaired, fid)
	}
	for fid := range h.damaged {
		if _, ok := folders[fid]; !ok {
			delete(h.damaged, fid)
		}
	}
	return repaired
}

func repair(api RepairAPI, fid, root string) (int, error) {
	files, err := api.LocalChanged(fid, repairMax)
	if err != nil {
		return 0, err
	}
	var placed []string
	for _, f := range files {
		name := filepath.FromSlash(st.S(f, "name"))
		if !st.B(f, "deleted") || !filepath.IsLocal(name) {
			continue
		}
		p := filepath.Join(root, name)
		if strings.HasSuffix(st.S(f, "type"), "DIRECTORY") {
			err = os.MkdirAll(p, 0o755)
		} else if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			var fh *os.File
			fh, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if os.IsExist(err) { // came back meanwhile
				err = nil
			} else if err == nil {
				err = fh.Close()
			}
		}
		if err != nil {
			return 0, err
		}
		placed = append(placed, st.S(f, "name"))
	}
	for len(placed) > 0 {
		n := min(len(placed), repairScan)
		if err := api.Scan(fid, placed[:n]...); err != nil {
			return 0, err
		}
		placed = placed[n:]
	}
	return len(files), api.Revert(fid)
}
