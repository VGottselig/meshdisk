package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
)

func TestReadOnlyMarker(t *testing.T) {
	dir := t.TempDir()
	if m := readOnlyMarker(filepath.Join(dir, "gone"), "."); m != defaultMarker {
		t.Fatal("missing", m)
	}
	if m := readOnlyMarker(dir, "a.txt"); m != "a.txt" {
		t.Fatal("disk away: the marker in use stays", m)
	}
	for _, f := range []string{"b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for cur, want := range map[string]string{".": "b.txt", "": "b.txt", "a.txt": "b.txt", "c.txt": "c.txt", defaultMarker: "b.txt"} {
		if m := readOnlyMarker(dir, cur); m != want {
			t.Fatal(cur, m)
		}
	}
}

func TestGuardSourcesBeforeStart(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	full, empty := t.TempDir(), filepath.Join(t.TempDir(), "A & B")
	_ = os.MkdirAll(empty, 0o755)
	_ = os.WriteFile(filepath.Join(full, "x"), nil, 0o644)
	folder := func(path, typ string) string {
		return `    <folder id="f" label="l" path="` + strings.ReplaceAll(path, "&", "&amp;") + `" type="` + typ + `">
        <device id="D"></device>
        <markerName>.</markerName>
    </folder>
`
	}
	cfg := "<configuration>\n" + folder(full, "sendonly") + folder(empty, "sendonly") + folder(empty, "receiveonly") + "</configuration>\n"
	_ = os.MkdirAll(a.S.StHome(), 0o700)
	file := filepath.Join(a.S.StHome(), "config.xml")
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	guardSources(a.S)
	got, _ := os.ReadFile(file)
	want := "<configuration>\n" + folder(full, "sendonly") +
		strings.Replace(folder(empty, "sendonly"), "<markerName>.<", "<markerName>.stfolder<", 1) +
		folder(empty, "receiveonly") + "</configuration>\n"
	if string(got) != want {
		t.Fatal(string(got))
	}
}

func TestMissingDiskWithCopies(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	root := a.S.HoldDir
	p := filepath.Join(root, "md-repo-x")
	f := jsonx.Map{"id": "md-repo-x", "path": p}
	_ = os.MkdirAll(filepath.Join(p, defaultMarker), 0o755)
	if _, err := a.UpdatePrefs(jsonx.Map{"storages": []any{jsonx.Map{"path": root, "offered_gb": 0.01}}}); err != nil {
		t.Fatal(err)
	}
	if s := a.missingSince(f, jsonx.Map{"state": "idle"}, "before"); s != "" {
		t.Fatal(s)
	}
	if s := a.missingSince(f, jsonx.Map{"state": "error", "error": "insufficient space on disk"}, ""); s != "" {
		t.Fatal("full, but readable", s)
	}
	_ = os.RemoveAll(p)
	if s := a.missingSince(f, jsonx.Map{"state": "idle"}, ""); s == "" {
		t.Fatal("not noticed")
	}
	if s := a.missingSince(f, jsonx.Map{"state": "error"}, "before"); s != "before" {
		t.Fatal("deadline starts again", s)
	}
	held := map[string]model.Holding{"md-repo-x": {Path: p, MissingSince: "before"}}
	nodes := model.Nodes{"B": {ID: "B", Repos: map[string]model.Repo{"md-repo-x": {}, "md-repo-y": {}}}}
	pl := placement.Placement{Targets: map[string][]string{"md-repo-x": {"ME"}, "md-repo-y": {"ME"}},
		Owners: map[string]string{"md-repo-x": "B", "md-repo-y": "B"}}
	st := map[string]jsonx.Map{"md-repo-x": f}
	if got := a.HoldPaths(pl, nodes, st, held); len(got) != 1 || got["md-repo-x"] != p {
		t.Fatal("new copy on a missing disk", got)
	}
	if w := a.storageWarnings(a.missingStorages(held)); len(w) != 1 || !strings.Contains(w[0], "is not available") {
		t.Fatal(w)
	}
	if got := a.missingCopiesHere(held); !got["md-repo-x"] {
		t.Fatal(got)
	}
	if _, err := a.UpdatePrefs(jsonx.Map{"storages": []any{jsonx.Map{"path": root, "offered_gb": 0}}}); err != nil {
		t.Fatal(err)
	}
	if keep, missing := a.missingCopiesHere(held)["md-repo-x"]; keep || !missing {
		t.Fatal("given up")
	}
}

func TestFullStorageIsReported(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	_ = os.MkdirAll(a.S.HoldDir, 0o755)
	held := map[string]model.Holding{"md-repo-x": {Path: filepath.Join(a.S.HoldDir, "md-repo-x"), PullErrors: 3}}
	a.noteFull(held, map[string]int64{"md-repo-x": 1})
	if w := a.storageWarnings(nil); len(w) != 0 {
		t.Fatal(w)
	}
	a.noteFull(held, map[string]int64{"md-repo-x": 1 << 60})
	if w := a.storageWarnings(nil); len(w) != 1 || !strings.Contains(w[0], "is full") {
		t.Fatal(w)
	}
}

func TestCopyBackAfterStartWithoutDisk(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "anna", "ME")
	p := filepath.Join(a.S.HoldDir, "md-repo-x")
	_ = os.MkdirAll(filepath.Join(p, defaultMarker), 0o755)
	stopped := jsonx.Map{"state": "error", "error": "folder path missing"}
	for i := 0; i < 3; i++ { // a scan alone would leave the copy unshared; not in every run
		if s := a.missingSince(jsonx.Map{"id": "md-repo-x", "path": p}, stopped, "before"); s != "before" {
			t.Fatal(s)
		}
	}
	if len(f.patchedFolders) != 2 || f.patchedFolders[0]["paused"] != true || f.patchedFolders[1]["paused"] != false {
		t.Fatal(f.patchedFolders)
	}
}

func TestSingleDeletedCopyIsFetchedAgain(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	_ = os.MkdirAll(a.S.HoldDir, 0o755)
	if _, err := a.UpdatePrefs(jsonx.Map{"storages": []any{jsonx.Map{"path": a.S.HoldDir, "offered_gb": 0.01}}}); err != nil {
		t.Fatal(err)
	}
	held := map[string]model.Holding{"x": {Path: filepath.Join(a.S.HoldDir, "x"), MissingSince: "s"},
		"y": {Path: filepath.Join(a.S.HoldDir, "y")}}
	if got := a.missingCopiesHere(held); !got["x"] || len(a.missingStorages(held)) != 1 {
		t.Fatal("an empty copy does not prove that the disk is there", got)
	}
	held["y"] = model.Holding{Path: held["y"].Path, Bytes: 5}
	if keep, missing := a.missingCopiesHere(held)["x"]; keep || !missing || len(a.missingStorages(held)) != 0 {
		t.Fatal("only this copy was deleted")
	}
}

// the whole way through Report: what the owner, the holder and the group get to see
func TestReportWithMissingDisks(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	photos := filepath.Join(src, "Photos")
	_ = os.MkdirAll(photos, 0o755)
	_ = os.WriteFile(filepath.Join(photos, "a.jpg"), nil, 0o644)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "copies": 1}}}); err != nil {
		t.Fatal(err)
	}
	var own string
	for fid := range a.OwnRepos() {
		own = fid
	}
	f.completion = jsonx.Map{"completion": 100, "remoteState": "valid"}
	f.status = map[string]jsonx.Map{own: {"state": "idle"}, "md-repo-x": {"state": "idle"}}
	f.folders = map[string]jsonx.Map{
		own:         {"id": own, "devices": []any{jsonx.Map{"deviceID": "B", "encryptionPassword": "pw"}}},
		"md-repo-x": {"id": "md-repo-x", "type": "receiveencrypted", "path": filepath.Join(a.S.HoldDir, "md-repo-x")}}
	h := model.Holding{}
	a.ReadNodes = func() model.Nodes {
		return model.Nodes{"B": {ID: "B", Name: "ben", Holding: map[string]model.Holding{own: h}}}
	}
	if r := a.Report(f.folders); r.Repos[own].Replicas["B"].Pct != 100 || r.Holding["md-repo-x"].MissingSince == "" {
		t.Fatal(r)
	}
	f.status[own]["localTotalItems"], h.Damaged = 10, 1
	if r := a.Report(f.folders).Repos[own].Replicas["B"]; r.Pct != 90 {
		t.Fatal("damaged copy counts as complete", r)
	}
	h.MissingSince = "2027-01-01T00:00:00Z"
	if r := a.Report(f.folders).Repos[own].Replicas["B"]; r.Pct != 0 || !r.Valid {
		t.Fatal("copy on a missing disk still counts", r)
	}
	w := missingCopies(a.OwnRepos(), map[string][]string{own: {"B"}}, a.ReadNodes())
	if len(w) != 1 || !strings.Contains(w[0], "ben") {
		t.Fatal(w)
	}
}

func TestReadOnlySourceIsNeverItsOwnMarker(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write everywhere")
	}
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	src := filepath.Join(t.TempDir(), "sources")
	withSources(a, src)
	p := filepath.Join(src, "Photos")
	_ = os.MkdirAll(p, 0o755)
	_ = os.WriteFile(filepath.Join(p, "a.jpg"), nil, 0o644)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": p, "copies": 1}}}); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(p, 0o555)
	defer os.Chmod(p, 0o755)
	for fid, r := range a.PlanOwnRepos(nil) {
		if r.Extra["markerName"] != "a.jpg" {
			t.Fatal(r.Extra)
		}
		st := jsonx.Map{"state": "error", "error": "folder marker missing (…)"}
		if a.checkSource(fid, p, st) { // the user renamed a.jpg: the next plan picks another entry
			t.Fatal("false alarm")
		}
	}
}
