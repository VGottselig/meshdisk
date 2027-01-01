package agent

import (
	"time"

	"github.com/vgottselig/meshdisk/internal/model"
)

// clockTolerance: differences up to this are normal.
const clockTolerance = 10 * time.Minute

// clockSeen: a heartbeat from the future and when it was seen first by the clock of this device.
type clockSeen struct {
	heartbeat string
	at        string
	ahead     time.Duration
}

// checkClocks: a device whose clock is ahead would count as online until the real time has caught up
// with its last heartbeat. For such a heartbeat the time counts at which it was seen first. Changes
// nodes and returns warnings.
func (a *Agent) checkClocks(nodes model.Nodes, now time.Time) []string {
	var out []string
	for _, id := range sortedNodeIDs(nodes) {
		n := nodes[id]
		hb, err := model.ParseISO(n.Heartbeat)
		if err != nil || id == a.Me {
			continue
		}
		seen, known := a.clocks[id]
		if !known || seen.heartbeat != n.Heartbeat {
			ahead := hb.Sub(now)
			if ahead <= clockTolerance {
				delete(a.clocks, id)
				continue
			}
			seen = clockSeen{n.Heartbeat, model.ISO(now), ahead}
			a.clocks[id] = seen
		}
		n.Heartbeat = seen.at
		nodes[id] = n
		out = append(out, "The clocks of "+n.DisplayName()+" and this device differ by "+
			seen.ahead.Round(time.Minute).String()+" - please check date and time on both")
	}
	return out
}
