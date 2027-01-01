package heal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vgottselig/meshdisk/internal/jsonx"
)

type damagedST struct {
	state   string
	files   []jsonx.Map
	scanned []string
	reverts int
	root    string
	atScan  map[string]bool // placeholder there when scanned?
}

func (d *damagedST) FolderStatus(string) (jsonx.Map, error) {
	return jsonx.Map{"state": d.state, "receiveOnlyTotalItems": len(d.files)}, nil
}
func (d *damagedST) LocalChanged(string, int) ([]jsonx.Map, error) { return d.files, nil }
func (d *damagedST) Scan(_ string, subs ...string) error {
	for _, s := range subs {
		_, err := os.Stat(filepath.Join(d.root, s))
		d.atScan[s] = err == nil
	}
	d.scanned = append(d.scanned, subs...)
	return nil
}
func (d *damagedST) Revert(string) error { d.reverts++; d.files = nil; return nil }

func damagedRig(t *testing.T) (*rig, *damagedST, func(at float64, possible bool) []string) {
	r, root := newRig(), t.TempDir()
	d := &damagedST{state: "idle", root: root, atScan: map[string]bool{}, files: []jsonx.Map{
		{"name": "a.syncthing-enc/b/gone", "type": "FILE_INFO_TYPE_FILE", "deleted": true},
		{"name": "c.syncthing-enc/dir", "type": "FILE_INFO_TYPE_DIRECTORY", "deleted": true},
		{"name": "changed", "type": "FILE_INFO_TYPE_FILE", "deleted": false},
		{"name": "../outside", "type": "FILE_INFO_TYPE_FILE", "deleted": true},
	}}
	f := map[string]jsonx.Map{"md-repo-x": {"type": "receiveencrypted", "path": root},
		"md-repo-own": {"type": "sendonly", "path": root}}
	return r, d, func(at float64, possible bool) []string {
		r.t = at
		return r.h.Repair(d, f, func(s string) { r.log = append(r.log, s) },
			map[string]bool{"md-repo-x": possible})
	}
}

func TestDamagedCopyIsRepaired(t *testing.T) {
	_, d, run := damagedRig(t)
	if run(0, true) != nil || run(60, true) != nil {
		t.Fatal("too early")
	}
	if got := run(100, true); len(got) != 1 || d.reverts != 1 {
		t.Fatal(got, d.reverts)
	}
	if len(d.scanned) != 2 || !d.atScan["a.syncthing-enc/b/gone"] || !d.atScan["c.syncthing-enc/dir"] {
		t.Fatal("placeholders for deleted entries only, before the scan", d.scanned, d.atScan)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(d.root), "outside")); err == nil {
		t.Fatal("wrote outside the copy")
	}
}

func TestDamagedCopyUntouchedWithoutOwnerOrAtWork(t *testing.T) {
	_, d, run := damagedRig(t)
	for _, at := range []float64{0, 100, 1000} {
		if run(at, false) != nil {
			t.Fatal("the owner cannot send the files")
		}
	}
	d.state = "error" // disk of the copies not connected
	for _, at := range []float64{2000, 2100, 3000} {
		if run(at, true) != nil {
			t.Fatal("folder stopped")
		}
	}
	if d.reverts != 0 {
		t.Fatal(d.reverts)
	}
}

func TestRepairCooldown(t *testing.T) {
	_, d, run := damagedRig(t)
	files := d.files
	run(0, true)
	run(100, true)
	d.files = files // did not help
	run(110, true)
	if run(300, true) != nil {
		t.Fatal("cooldown")
	}
	if run(800, true) == nil {
		t.Fatal("next attempt")
	}
}
