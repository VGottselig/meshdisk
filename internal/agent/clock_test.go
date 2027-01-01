package agent

import (
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
)

func TestDeviceWithClockAheadIsNoticedWhenGone(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "anna", "ME")
	day, start := 24*time.Hour, time.Now().UTC()
	state := func(at time.Duration, hb time.Duration) (string, int) {
		nodes := model.Nodes{"B": {ID: "B", Name: "ben", Heartbeat: model.ISO(start.Add(hb))}}
		w := a.checkClocks(nodes, start.Add(at))
		return placement.NodeState(nodes["B"], start.Add(at), config.GroupDefaults()), len(w)
	}
	// 20 days ahead and running: online, with a warning
	for _, d := range []time.Duration{0, 1, 2, 9} {
		if s, w := state(d*day, d*day+20*day); s != placement.Active || w != 1 {
			t.Fatal(d, s, w)
		}
	}
	// gone since day 9; also once the real time has passed its last heartbeat (day 29)
	for d, want := range map[time.Duration]string{11: placement.Offline, 17: placement.Gone, 29: placement.Gone, 40: placement.Gone} {
		if s, _ := state(d*day, 29*day); s != want {
			t.Fatal(d, s)
		}
	}
	// clock corrected
	if s, w := state(41*day, 41*day); s != placement.Active || w != 0 {
		t.Fatal(s, w)
	}
}
