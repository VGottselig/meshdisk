package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/reconcile"
)

// A whole cycle with everything that can be wrong with disks at once: are the single parts
// connected, and does nothing private get into the group?
func TestCycleWithDiskProblems(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "anna", "ME")
	src, hold := filepath.Join(t.TempDir(), "sources"), a.S.HoldDir
	withSources(a, src)
	photos := filepath.Join(src, "Photos")
	for _, d := range []string{photos, filepath.Join(hold, "md-repo-damaged", defaultMarker), filepath.Join(hold, "md-repo-orphan")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "copies": 1}},
		"storages": []any{jsonx.Map{"path": hold, "offered_gb": 0.01}}}); err != nil {
		t.Fatal(err)
	}
	var own string
	for fid := range a.OwnRepos() {
		own = fid
	}
	held := func(fid string) jsonx.Map {
		return jsonx.Map{"id": fid, "type": reconcile.Encrypted, "path": filepath.Join(hold, fid),
			"devices": []any{jsonx.Map{"deviceID": "B"}}}
	}
	f.folders = map[string]jsonx.Map{own: {"id": own, "type": "sendonly", "path": photos},
		"md-repo-damaged": held("md-repo-damaged"), "md-repo-missing": held("md-repo-missing")}
	f.status = map[string]jsonx.Map{
		own:               {"state": "error", "error": "folder marker missing (…)"},
		"md-repo-damaged": {"state": "idle", "receiveOnlyTotalItems": 2, "needBytes": 1 << 60, "pullErrors": 1},
		"md-repo-missing": {"state": "idle"}}
	f.connections = map[string]jsonx.Map{"B": {"connected": true}}
	now := model.ISO(model.Now())
	a.ReadNodes = func() model.Nodes {
		return model.Nodes{
			"ME": {ID: "ME", Name: "anna", Heartbeat: now, OfferedGB: 0.01, Repos: map[string]model.Repo{own: {Copies: 1}}},
			"B": {ID: "B", Name: "ben", Heartbeat: model.ISO(model.Now().Add(2 * time.Hour)), OfferedGB: 1,
				Repos:   map[string]model.Repo{"md-repo-damaged": {Copies: 1}, "md-repo-missing": {Copies: 1}},
				Holding: map[string]model.Holding{own: {MissingSince: now}}}}
	}
	a.Healer.StuckAfter, a.Healer.Sleep = 0, func(float64) {}
	a.removeSince["orphan:"+filepath.Join(hold, "md-repo-orphan")] = time.Now().Add(-48 * time.Hour)
	if err := a.Mesh.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	a.Mesh.Trust.Data.Removed["GONE"] = jsonx.Map{"removed": true}
	state := LoadState(a.S)
	state.Bootstrap = []reconcile.Bootstrap{{ID: "GONE"}, {ID: "B"}}
	if err := SaveState(a.S, state); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // the warnings of the first cycle are published in the second
		if err := a.RunOnce(); err != nil {
			t.Fatal(err)
		}
	}

	all := strings.Join(a.warnings, "\n")
	for _, w := range []string{"Folder Photos is not available", "Storage location " + hold + " is not available",
		"Storage location " + hold + " is full", "The disk with your copies at ben is not available", "The clocks of ben"} {
		if !strings.Contains(all, w) {
			t.Errorf("no warning %q in\n%s", w, all)
		}
	}
	n, err := a.Mesh.ReadNode("ME")
	if err != nil || len(n.Warnings) == 0 || !n.Repos[own].Unavailable || n.Holding["md-repo-damaged"].Damaged != 2 ||
		n.Holding["md-repo-missing"].MissingSince == "" {
		t.Fatalf("published: %v %+v", err, n)
	}
	if w := strings.Join(n.Warnings, "\n"); strings.Contains(w, "Photos") || strings.Contains(w, hold) {
		t.Fatal("private names published:\n" + w)
	}
	if len(f.reverted) == 0 || f.reverted[0] != "md-repo-damaged" {
		t.Error("damaged copy not repaired", f.reverted)
	}
	if contains(f.putDevices, "GONE") || !contains(f.putDevices, "B") {
		t.Error("devices", f.putDevices)
	}
	if exists(filepath.Join(hold, "md-repo-orphan")) {
		t.Error("forgotten copy still there")
	}
	if exists(filepath.Join(hold, "md-repo-missing")) {
		t.Error("created on the wrong disk")
	}
	// the user gives the storage location up
	if _, err := a.UpdatePrefs(jsonx.Map{"storages": []any{jsonx.Map{"path": hold, "offered_gb": 0}}}); err != nil {
		t.Fatal(err)
	}
	if err := a.RunOnce(); err != nil || !contains(f.deletedFolders, "md-repo-missing") || contains(f.deletedFolders, "md-repo-damaged") {
		t.Error("given up", err, f.deletedFolders)
	}
}

func TestFullDataDiskIsNamedOnce(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	p := filepath.Join(src, "Photos")
	_ = os.MkdirAll(p, 0o755)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": p, "copies": 1}}}); err != nil {
		t.Fatal(err)
	}
	full := jsonx.Map{"state": "error", "error": "insufficient space on disk for database (/config): current 0 %"}
	held := jsonx.Map{"id": "md-repo-x", "type": reconcile.Encrypted, "path": filepath.Join(a.S.HoldDir, "md-repo-x")}
	_ = os.MkdirAll(filepath.Join(a.S.HoldDir, "md-repo-x", defaultMarker), 0o755)
	f.status = map[string]jsonx.Map{"meshdisk-mesh": full, "md-repo-x": full}
	f.folders = map[string]jsonx.Map{"md-repo-x": held}
	for fid := range a.OwnRepos() {
		f.folders[fid], f.status[fid] = jsonx.Map{"id": fid}, full
	}
	if err := a.RunOnce(); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(a.warnings, "\n")
	if a.warnings[0] != dataFullText || strings.Contains(all, "Photos") || strings.Contains(all, "Storage location") {
		t.Fatal(all)
	}
}

// The guard must run before Syncthing does: it scans as soon as it starts.
func TestGuardRunsBeforeSyncthingStarts(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	file := filepath.Join(a.S.StHome(), "config.xml")
	_ = os.MkdirAll(a.S.StHome(), 0o700)
	cfg := `<folder id="f" path="/does/not/exist" type="sendonly"><markerName>.</markerName></folder>`
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	a.S.SyncthingBin = filepath.Join(a.S.ConfigDir, "no-such-program")
	p := NewProcess(a.S)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop(time.Second)
	for i := 0; i < 100; i++ {
		if b, _ := os.ReadFile(file); strings.Contains(string(b), "<markerName>.stfolder<") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("not guarded")
}
