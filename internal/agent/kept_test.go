package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/realtime"
	"github.com/vgottselig/meshdisk/internal/reconcile"
)

const keptFID = "md-repo-anna-x"

type keptRig struct {
	a     *Agent
	path  string
	nodes model.Nodes
	pl    placement.Placement
	now   time.Time
}

// newKeptRig: ME held a copy for ANNA (with one version made age ago); it moved to BERND.
func newKeptRig(t *testing.T, age time.Duration) *keptRig {
	cfg := t.TempDir()
	a, _ := newAgent(t, cfg, "me", "ME")
	r := &keptRig{a: a, path: filepath.Join(a.S.HoldDir, keptFID), now: time.Now()}
	for _, f := range []string{"1.syncthing-enc/AB/CUR",
		".stversions/1.syncthing-enc/AB/OLD~" + r.now.Add(-age).Format("20060102-150405")} {
		p := filepath.Join(r.path, filepath.FromSlash(f))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.nodes = model.Nodes{"ME": {ID: "ME"}, "BERND": {ID: "BERND"}, "ANNA": {ID: "ANNA",
		Repos: map[string]model.Repo{keptFID: {Mode: model.Realtime, KeepDays: 30}}}}
	r.pl = placement.Placement{Targets: map[string][]string{keptFID: {"BERND"}},
		Owners: map[string]string{keptFID: "ANNA"}}
	return r
}

func (r *keptRig) release() reconcile.Plan {
	p := reconcile.Plan{Remove: []reconcile.Removal{{ID: keptFID, DeletePath: r.path, Why: "moved",
		Wait: true, KeepVersions: true}}}
	r.a.noteKept(&p, r.nodes, r.pl.Owners, r.now)
	reconcile.Apply(r.a.ST, p, "ME", func(string) {})
	return p
}

func (r *keptRig) tend(now time.Time, st map[string]jsonx.Map, isolated bool) {
	seen := map[string]bool{}
	r.a.tendKept(r.nodes, r.pl, st, isolated, now, time.Hour, seen)
	r.a.forgetReasons(seen)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestRemovalWaitsForPersistentReason(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "me", "ME")
	t0 := time.Now()
	run := func(at time.Duration, wanted bool) int {
		p, seen := reconcile.Plan{}, map[string]bool{}
		if wanted {
			p.Remove = []reconcile.Removal{{ID: "f", DeletePath: "/x", Wait: true}}
		}
		a.delayRemovals(&p, t0.Add(at), time.Hour, seen)
		a.forgetReasons(seen)
		return len(p.Remove)
	}
	if run(0, true) != 0 || run(50*time.Minute, true) != 0 {
		t.Fatal("deleted too early")
	}
	run(55*time.Minute, false) // reason gone in between: starts again
	if run(65*time.Minute, true) != 0 || run(120*time.Minute, true) != 0 {
		t.Fatal("interruption ignored")
	}
	if run(126*time.Minute, true) != 1 {
		t.Fatal("never deleted")
	}
}

func TestMovedCopyKeepsVersionsUntilTrashPeriodIsOver(t *testing.T) {
	r := newKeptRig(t, 10*24*time.Hour)
	r.release()
	r.tend(r.now, nil, false)
	if exists(filepath.Join(r.path, "1.syncthing-enc")) || len(realtime.ScanVersions(r.path)) != 1 {
		t.Fatal("current files must go, versions must stay")
	}
	if r.a.RTHeld(r.nodes, r.pl, nil)[keptFID] != "ANNA" {
		t.Fatal("versions not offered to the owner")
	}
	// published like those of a copy, and the owner fetches from here
	r.a.RTHolderDuties(r.nodes, r.pl, nil)
	if len(r.a.Mesh.ReadVersions(keptFID)["ME"].Items) != 1 {
		t.Fatal("version list missing")
	}
	mine := r.a.Report(nil)
	if mine.Kept[keptFID] != 4 || len(mine.Holding) != 0 {
		t.Fatal(mine.Kept, mine.Holding)
	}
	r.tend(r.now.Add(21*24*time.Hour), nil, false)
	if exists(r.path) || len(LoadState(r.a.S).Kept) != 0 {
		t.Fatal("not deleted after the trash period")
	}
}

func TestOwnerFetchesFromDeviceWithVersionsOnly(t *testing.T) {
	a, photos := rtRig(t)
	_, _ = a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "copies": 1}}})
	for fid := range a.OwnRepos() {
		nodes := model.Nodes{a.Me: {ID: a.Me}, "OLD": {ID: "OLD", Kept: map[string]int64{fid: 4}}}
		if !a.RTHolders(nodes, placement.Placement{})["OLD"] {
			t.Fatal("no inbox for the former holder")
		}
	}
}

func TestNothingKeptWithoutVersionsOrWhenExcluded(t *testing.T) {
	r := newKeptRig(t, time.Hour)
	_ = os.RemoveAll(filepath.Join(r.path, realtime.VersionsDir))
	r.release()
	if exists(r.path) || len(LoadState(r.a.S).Kept) != 0 {
		t.Fatal("copy without versions not deleted")
	}
	r = newKeptRig(t, time.Hour)
	r.nodes["ANNA"] = model.Node{ID: "ANNA", Repos: r.nodes["ANNA"].Repos, Excluded: []string{"ME"}}
	r.release()
	if exists(r.path) {
		t.Fatal("kept despite exclusion")
	}
}

func TestKeptVersionsGoWhenOwnerLeaves(t *testing.T) {
	r := newKeptRig(t, time.Hour)
	r.release()
	delete(r.nodes, "ANNA")
	r.pl = placement.Placement{}
	r.tend(r.now, nil, false)
	r.tend(r.now.Add(2*time.Hour), nil, true) // no connection: starts again
	r.tend(r.now.Add(3*time.Hour), nil, false)
	if !exists(r.path) {
		t.Fatal("deleted too early")
	}
	r.tend(r.now.Add(4*time.Hour), nil, false)
	if exists(r.path) {
		t.Fatal("never deleted")
	}
}

func TestReturningCopyReusesPlaceWithVersions(t *testing.T) {
	r := newKeptRig(t, time.Hour)
	other := filepath.Join(r.a.S.ConfigDir, "hold2")
	_ = os.MkdirAll(other, 0o755)
	if _, err := r.a.UpdatePrefs(jsonx.Map{"storages": []any{
		jsonx.Map{"path": r.a.S.HoldDir, "offered_gb": 1}, jsonx.Map{"path": other, "offered_gb": 5}}}); err != nil {
		t.Fatal(err)
	}
	r.release()
	r.pl.Targets[keptFID] = []string{"ME"}
	if got := r.a.HoldPaths(r.pl, r.nodes, nil, nil)[keptFID]; got != r.path {
		t.Fatal(got)
	}
	r.tend(r.now, nil, false) // assigned, not set up yet: stays noted
	if len(LoadState(r.a.S).Kept) != 1 {
		t.Fatal("forgotten too early")
	}
	r.tend(r.now, map[string]jsonx.Map{keptFID: {"path": r.path}}, false)
	if len(LoadState(r.a.S).Kept) != 0 || len(realtime.ScanVersions(r.path)) != 1 {
		t.Fatal("copy again: versions must stay, note must go")
	}
}

func TestForgottenCopiesAreDeletedCarefully(t *testing.T) {
	r := newKeptRig(t, time.Hour)
	mk := func(name string) string {
		p := filepath.Join(r.a.S.HoldDir, name)
		_ = os.MkdirAll(p, 0o755)
		return p
	}
	old, used, mine, other := mk("md-repo-old-x"), mk("md-repo-used-x"), mk("md-repo-mine-x"), mk("holiday")
	r.pl.Targets["md-repo-mine-x"] = []string{"ME"}
	run := func(at time.Duration) {
		seen := map[string]bool{}
		r.a.removeOrphans(r.nodes, r.pl, map[string]jsonx.Map{"md-repo-used-x": {"path": used}}, nil,
			r.now.Add(at), time.Hour, seen)
		r.a.forgetReasons(seen)
	}
	run(0)
	run(23 * time.Hour)
	if !exists(old) {
		t.Fatal("too early")
	}
	run(24 * time.Hour)
	if exists(old) {
		t.Fatal("forgotten copy still there")
	}
	// r.path: the copy moved, but BERND is not complete yet
	for _, p := range []string{used, mine, other, r.path} {
		if !exists(p) {
			t.Fatal(p, "deleted")
		}
	}
}

func TestCancelledJoinKeepsCopies(t *testing.T) {
	r := newKeptRig(t, time.Hour)
	st := LoadState(r.a.S)
	st.Bootstrap = []reconcile.Bootstrap{{ID: "X"}}
	_ = SaveState(r.a.S, st)
	if err := r.a.CancelJoin(); err != nil {
		t.Fatal(err)
	}
	if !exists(r.path) {
		t.Fatal("copies deleted")
	}
}
