package agent

// Own folders that cannot be read right now – typically an external disk that is not connected.
// Syncthing stops such a folder, so the copies at the others stay as they are; the user has to
// know that nothing is being backed up meanwhile.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// rescanEvery: how often a stopped folder is looked at again although it seems to be back.
const rescanEvery = 5 * time.Minute

// emptyDir: nothing in there, or not readable at all.
func emptyDir(p string) bool {
	d, err := os.Open(p)
	if err != nil {
		return true
	}
	defer d.Close()
	names, _ := d.Readdirnames(1)
	return len(names) == 0
}

// checkSource notes whether an own folder is stopped and why.
func (a *Agent) checkSource(fid, path string, status jsonx.Map) bool {
	fi, err := os.Stat(path)
	there := err == nil && fi.IsDir()
	why := ""
	if st.S(status, "state") == "error" {
		if why = st.S(status, "error"); why == "" {
			why = "unknown error"
		}
	} else if !there {
		why = "folder path missing"
	}
	if why == "" {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.problems, fid)
		delete(a.rescanned, fid)
		return false
	}
	back := there && !emptyDir(path)
	if back {
		a.rescan(fid)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if back && !writableDir(path) && strings.Contains(why, "marker missing") {
		delete(a.problems, fid) // read-only: only the entry used as the marker is gone
		return false
	}
	a.problems[fid] = why
	return true
}

// rescan: look at a stopped folder again right away. Syncthing itself would only notice at the
// next hourly scan that it is back.
func (a *Agent) rescan(fid string) {
	if a.lookAgain(fid) {
		go func() { _ = a.ST.Scan(fid) }() // returns only after the scan
	}
}

// lookAgain: has enough time passed since the last attempt?
func (a *Agent) lookAgain(fid string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(a.rescanned[fid]) < rescanEvery {
		return false
	}
	a.rescanned[fid] = time.Now()
	return true
}

// unreadable: files and folders Syncthing cannot read, e.g. without permission. They are missing in
// the backup, although the copies count as complete.
type unreadable struct {
	n       int
	example string
	why     string
}

func (a *Agent) checkReadable(fid string, status jsonx.Map) {
	var u unreadable
	if st.I(status, "errors") > 0 || st.I(status, "pullErrors") > 0 {
		list, _ := a.ST.FolderErrors(fid)
		for _, e := range list {
			why := st.S(e, "error")
			if !strings.HasPrefix(why, "scan: ") && !strings.HasPrefix(why, "hashing: ") {
				continue // two-way share: trouble with writing, nothing missing in the backup
			}
			if u.n++; u.n == 1 {
				u.example, u.why = st.S(e, "path"), why[strings.LastIndex(why, ": ")+2:]
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if u.n == 0 {
		delete(a.unreadable, fid)
	} else {
		a.unreadable[fid] = u
	}
}

// ignoreRules: does a .stignore in the folder exclude files from the backup?
func ignoreRules(path string) bool {
	b, _ := os.ReadFile(filepath.Join(path, ".stignore"))
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "//") {
			return true
		}
	}
	return false
}

func (a *Agent) forgetProblems(own map[string]prefs.Source) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for fid := range a.unreadable {
		if _, ok := own[fid]; !ok {
			delete(a.unreadable, fid)
		}
	}
	for fid := range a.problems {
		if _, ok := own[fid]; !ok {
			delete(a.problems, fid)
			delete(a.rescanned, fid)
		}
	}
}

// sourceWarnings: own folders that are not being backed up. They name folders, so they are
// shown here only and never published in the group.
func (a *Agent) sourceWarnings() []string {
	own := a.OwnRepos()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, fid := range sortedKeysV(a.problems) {
		label, why := filepath.Base(own[fid].Path), a.problems[fid]
		if strings.Contains(why, "insufficient space on disk for database") {
			continue // concerns everything: dataFullText
		}
		if strings.Contains(why, "marker missing") || strings.Contains(why, "path missing") {
			out = append(out, "Folder "+label+" is not available (disk not connected?) - it is not "+
				"being backed up at the moment, the existing copies are kept")
		} else {
			out = append(out, "Folder "+label+" is not being backed up: "+why)
		}
	}
	for _, fid := range sortedKeysV(a.unreadable) {
		if u := a.unreadable[fid]; a.problems[fid] == "" {
			out = append(out, fmt.Sprintf("Folder %s: %d file(s) or folder(s) cannot be read and are not "+
				"being backed up, e.g. %s (%s)", filepath.Base(own[fid].Path), u.n, u.example, u.why))
		}
	}
	return out
}

// lessDamaged: Syncthing counts a copy as complete even if files have vanished or changed on the
// holder's disk; the holder reports their number.
func lessDamaged(pct float64, damaged int, total int64) float64 {
	if damaged <= 0 {
		return pct
	}
	most := 99.99
	if total > 0 {
		most = math.Min(most, math.Floor(1e4*(1-float64(damaged)/float64(total)))/100)
	}
	return math.Max(0, math.Min(pct, most))
}

// repairable: held copies whose owner is connected and can send its files right now. Otherwise a
// damaged copy stays untouched – it may be the last one.
func repairable(nodes model.Nodes, owners map[string]string, connected map[string]bool) map[string]bool {
	out := map[string]bool{}
	for fid, owner := range owners {
		if r, ok := nodes[owner].Repos[fid]; ok && connected[owner] && !r.Unavailable {
			out[fid] = true
		}
	}
	return out
}
