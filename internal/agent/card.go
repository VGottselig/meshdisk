package agent

// Members for invite codes and the emergency card: the devices of the group most likely to be
// reachable when the code is used – devices that are always on first, devices of other accounts
// before my own (on the emergency card: a fire or a burglary takes my own devices along).
//
// The emergency card holds the recovery key and these device IDs. A replacement device finds the
// group with it after a total loss and is admitted with the account's signature – no invitation.
// The card on paper cannot update itself: every device of the account checks whether the devices
// on it are still there and warns when they are not.

import (
	"sort"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
)

const (
	memberRecent = 7 * 24 * time.Hour  // in a code only devices seen within this time
	cardStale    = 30 * 24 * time.Hour // a device on the card not seen for longer no longer counts
)

// ReachableMembers: up to codeMembers device IDs, the most reliable first. Devices connected right
// now come before all others: whoever joins has to reach one of them. foreignFirst: devices of other
// accounts before my own (emergency card).
func (a *Agent) ReachableMembers(nodes model.Nodes, n int, foreignFirst bool) []string {
	now := model.Now()
	acct, lost := placement.AccountGroups(nodes), placement.RetiredIDs(nodes)
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	type cand struct {
		id      string
		online  bool
		always  bool
		foreign bool
		started time.Time
	}
	var list []cand
	for id, nd := range nodes {
		hb, err := model.ParseISO(nd.Heartbeat)
		if err != nil || now.Sub(hb) > memberRecent || nd.Leaving || lost[id] {
			continue
		}
		if _, gone := a.Mesh.Removed()[id]; gone {
			continue
		}
		started, err := model.ParseISO(nd.Started)
		if err != nil {
			started = now
		}
		list = append(list, cand{id: id, online: id == a.Me || connected[id],
			always:  placement.Availability(nd) == config.Always,
			foreign: acct[id] != acct[a.Me] && id != a.Me, started: started})
	}
	sort.Slice(list, func(i, j int) bool {
		x, y := list[i], list[j]
		if x.online != y.online {
			return x.online
		}
		if x.always != y.always {
			return x.always
		}
		if foreignFirst && x.foreign != y.foreign {
			return x.foreign
		}
		if !x.started.Equal(y.started) {
			return x.started.Before(y.started) // running the longest
		}
		return x.id < y.id
	})
	var out []string
	for _, c := range list {
		if len(out) == n {
			break
		}
		out = append(out, c.id)
	}
	return out
}

// anyAlways: is one of the devices always on?
func (a *Agent) anyAlways(nodes model.Nodes, ids []string) bool {
	for _, id := range ids {
		if n, ok := nodes[id]; ok && placement.Availability(n) == config.Always {
			return true
		}
	}
	return false
}

func (a *Agent) memberNames(nodes model.Nodes, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id == a.Me {
			out = append(out, a.S.Name)
		} else {
			out = append(out, nodeName(nodes, id))
		}
	}
	return out
}

// EmergencyCard: make the emergency card – recovery key and the most reliable devices of the
// group. What is on it is remembered (and published for my other devices) to warn when it gets
// stale.
func (a *Agent) EmergencyCard() (jsonx.Map, error) {
	nodes := a.ReadNodes()
	ids := a.ReachableMembers(nodes, codeMembers, true)
	if len(ids) == 0 {
		return nil, uerr("This device is in no group yet – the emergency card names devices of the group")
	}
	code, err := config.EmergencyCode(a.S.RecoveryKey, ids)
	if err != nil {
		return nil, err
	}
	state := LoadState(a.S)
	state.Card = &model.Card{IDs: ids, Made: model.ISO(model.Now())}
	if err := SaveState(a.S, state); err != nil {
		return nil, err
	}
	a.Log("Emergency card made with " + strings.Join(a.memberNames(nodes, ids), ", "))
	a.Wake()
	return jsonx.Map{"code": code, "key": a.S.RecoveryKey, "members": a.memberNames(nodes, ids),
		"group": a.Mesh.ReadGroup().Name, "made": state.Card.Made,
		"none_always": !a.anyAlways(nodes, ids)}, nil
}

// cardStatus: the account's newest emergency card and whether its devices are still there.
// status: none (no card made), ok (2 or more devices usable), stale (1), dead (none).
func (a *Agent) cardStatus(nodes model.Nodes, state State) jsonx.Map {
	card := state.Card
	for _, id := range a.MyAccountDevices(nodes) {
		if c := nodes[id].Card; c != nil && (card == nil || c.Made > card.Made) {
			card = c
		}
	}
	if card == nil {
		return jsonx.Map{"status": "none"}
	}
	now, good := model.Now(), []string{}
	for _, id := range card.IDs {
		n, ok := nodes[id]
		if _, gone := a.Mesh.Removed()[id]; gone || !ok || n.Leaving {
			continue
		}
		if hb, err := model.ParseISO(n.Heartbeat); err == nil && now.Sub(hb) <= cardStale {
			good = append(good, id)
		}
	}
	status := "ok"
	switch {
	case len(good) == 0:
		status = "dead"
	case len(good) == 1 && len(card.IDs) > 1:
		status = "stale"
	}
	return jsonx.Map{"status": status, "made": card.Made, "members": a.memberNames(nodes, card.IDs),
		"usable": a.memberNames(nodes, good)}
}
