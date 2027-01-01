package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
)

func TestUnavailableFolderIsReportedHereOnly(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	p := filepath.Join(src, "Photos")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": p, "copies": 2}}}); err != nil {
		t.Fatal(err)
	}
	var fid string
	for id := range a.OwnRepos() {
		fid = id
	}
	if a.checkSource(fid, p, jsonx.Map{"state": "idle"}) || len(a.sourceWarnings()) != 0 {
		t.Fatal("available")
	}
	if !a.checkSource(fid, p, jsonx.Map{"state": "error", "error": "folder marker missing (this …)"}) {
		t.Fatal("empty mount point")
	}
	if w := a.sourceWarnings(); len(w) != 1 || !strings.Contains(w[0], "Folder Photos is not available") {
		t.Fatal(w)
	}
	_ = os.RemoveAll(p)
	if !a.checkSource(fid, p, jsonx.Map{"state": "idle"}) {
		t.Fatal("missing, Syncthing has not noticed yet")
	}
	a.forgetProblems(map[string]prefs.Source{})
	if len(a.sourceWarnings()) != 0 {
		t.Fatal("no longer backed up")
	}
}

func TestEmptyOrMissingFolderKeepsMarker(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	p := filepath.Join(src, "Photos")
	_ = os.MkdirAll(p, 0o755)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": p, "copies": 2}}}); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(p) // not writable either: must not turn into "the folder itself is the marker"
	for _, r := range a.PlanOwnRepos(nil) {
		if r.Extra["markerName"] != ".stfolder" {
			t.Fatal(r.Extra)
		}
	}
}

func TestDamagedCopyIsNotComplete(t *testing.T) {
	for _, c := range []struct {
		pct, want float64
		damaged   int
		total     int64
	}{{100, 100, 0, 36}, {100, 94.44, 2, 36}, {50, 50, 2, 36}, {100, 99.99, 1, 1e6}, {100, 99.99, 1, 0}, {100, 0, 50, 36}} {
		if got := lessDamaged(c.pct, c.damaged, c.total); got != c.want {
			t.Fatal(c, got)
		}
	}
}

func TestRepairOnlyIfOwnerCanSend(t *testing.T) {
	nodes := model.Nodes{"A": {ID: "A", Repos: map[string]model.Repo{"f": {}, "g": {Unavailable: true}}}}
	owners := map[string]string{"f": "A", "g": "A"}
	if got := repairable(nodes, owners, map[string]bool{"A": true}); !got["f"] || got["g"] {
		t.Fatal(got)
	}
	if got := repairable(nodes, owners, nil); len(got) != 0 {
		t.Fatal("owner not connected", got)
	}
}

func TestLostKeyMustBeEnteredAgain(t *testing.T) {
	cfg := t.TempDir()
	a, _ := newAgent(t, cfg, "anna", "ME")
	key := a.S.RecoveryKey
	if err := a.FinishSetup(); err != nil {
		t.Fatal(err)
	}
	if err := a.Mesh.WriteNode(a.Report(nil)); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"secrets.json", "secrets.backup.json"} {
		if err := os.WriteFile(filepath.Join(cfg, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b, f := newAgent(t, cfg, "anna", "ME")
	if !b.S.KeyMissing || b.S.RecoveryKey != "" {
		t.Fatal("a new key was created silently")
	}
	if err := b.RunOnce(); err != nil || !jsonx.Truthy(b.Snapshot()["key_missing"]) {
		t.Fatal(err, b.Snapshot())
	}
	if len(f.patchedDevices)+len(f.deletedDevices) > 0 {
		t.Fatal("changed something in Syncthing")
	}
	if err := b.RestoreKey(config.NewRecoveryKey(), false); err == nil {
		t.Fatal("foreign key accepted")
	}
	if err := b.RestoreKey(strings.ToLower(key), false); err != nil {
		t.Fatal(err)
	}
	if b.S.KeyMissing || b.S.RecoveryKey != key || b.S.StPassword != config.FolderPassword(key) {
		t.Fatal("key not restored")
	}
	if c, _ := newAgent(t, cfg, "anna", "ME"); c.S.RecoveryKey != key {
		t.Fatal("not saved")
	}
}

func TestUnreadableFilesAreReported(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	p := filepath.Join(src, "Photos")
	_ = os.MkdirAll(p, 0o755)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": p, "copies": 1}}}); err != nil {
		t.Fatal(err)
	}
	var fid string
	for id := range a.OwnRepos() {
		fid = id
	}
	folders := map[string]jsonx.Map{fid: {"id": fid}}
	f.status = map[string]jsonx.Map{fid: {"state": "idle", "errors": 3, "pullErrors": 3}}
	f.errors = []jsonx.Map{{"path": "x", "error": "syncing: no space left"},
		{"path": "a.jpg", "error": "hashing: open /sources/Photos/a.jpg: permission denied"},
		{"path": "private", "error": "scan: open /sources/Photos/private: permission denied"}}
	a.Report(folders)
	if w := a.sourceWarnings(); len(w) != 1 || !strings.Contains(w[0], "Folder Photos: 2 file(s)") ||
		!strings.HasSuffix(w[0], "e.g. a.jpg (permission denied)") {
		t.Fatal(w)
	}
	f.status[fid] = jsonx.Map{"state": "idle"}
	a.Report(folders)
	if w := a.sourceWarnings(); len(w) != 0 {
		t.Fatal(w)
	}
}

func TestIgnoreRules(t *testing.T) {
	d := t.TempDir()
	for text, want := range map[string]bool{"": false, "// only a comment\n\n": false, "// x\n*.tmp\n": true} {
		_ = os.WriteFile(filepath.Join(d, ".stignore"), []byte(text), 0o644)
		if ignoreRules(d) != want {
			t.Fatal(text)
		}
	}
	if ignoreRules(filepath.Join(d, "missing")) {
		t.Fatal("no file")
	}
}
