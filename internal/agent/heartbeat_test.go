package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/model"
)

// The own entry is only written when needed: every write goes to the whole group.
func TestOwnEntryIsOnlyWrittenWhenNeeded(t *testing.T) {
	real := model.Now
	defer func() { model.Now = real }()
	base := real()
	at := func(s int) { model.Now = func() time.Time { return base.Add(time.Duration(s) * time.Second) } }

	cfg := t.TempDir()
	a, _ := cloneAgent(t, cfg)
	if err := a.Mesh.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	node := func(warnings ...string) model.Node {
		return model.Node{ID: "ME", Instance: a.instance, Heartbeat: model.ISO(model.Now()), Warnings: warnings}
	}
	step := func(what string, sec int, n func() model.Node, want bool) {
		t.Helper()
		at(sec)
		mine := n()
		if err := a.writeOwnNode(mine); err != nil {
			t.Fatal(what, err)
		}
		disk, err := a.Mesh.ReadNode("ME")
		if err != nil {
			t.Fatal(what, err)
		}
		if got := disk.Heartbeat == mine.Heartbeat && disk.Instance == a.instance; got != want {
			t.Fatalf("%s: written = %v, want %v", what, got, want)
		}
	}
	same := func() model.Node { return node() }
	changed := func() model.Node { return node("w") }

	step("first run", 0, same, true)
	step("nothing changed", 30, same, false)
	step("just before the interval", 899, same, false)
	step("interval over", 900, same, true)
	step("changed", 930, changed, true)
	step("unchanged again", 960, changed, false)
	step("clock set back", 100, changed, true)

	writeNode(t, cfg, "other", base.Add(110*time.Second), "ME.json", nil)
	step("written by another instance", 130, changed, true)
	step("quiet again", 160, changed, false)

	writeNode(t, cfg, a.instance, base, "ME.json", nil)
	step("an older entry of mine came back", 190, changed, true)

	if err := os.Remove(filepath.Join(a.Mesh.Dir, "nodes", "ME.json")); err != nil {
		t.Fatal(err)
	}
	step("missing", 220, changed, true)
}

// Two containers with the same device ID still notice each other within a few runs although
// neither has anything new to report.
func TestCloneIsNoticedQuicklyDespiteRareHeartbeats(t *testing.T) {
	real := model.Now
	defer func() { model.Now = real }()
	base := real()
	cfg := t.TempDir() // one shared folder stands for the group's sync
	a, _ := cloneAgent(t, cfg)
	b, _ := cloneAgent(t, cfg)
	if err := a.Mesh.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		for j, x := range []*Agent{a, b} {
			now := base.Add(time.Duration(i*30+j*10) * time.Second)
			model.Now = func() time.Time { return now }
			x.CheckClone()
			if x.Clone != nil {
				return
			}
			if err := x.writeOwnNode(model.Node{ID: "ME", Instance: x.instance,
				Started: model.ISO(x.started), Heartbeat: model.ISO(now)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Fatal("not noticed within 4 runs")
}
