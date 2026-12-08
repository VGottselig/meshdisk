package agent

// Status for the web UI.

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/version"
)

func (a *Agent) updateSnapshot(group config.Group, nodes model.Nodes,
	invites map[string]model.Invite, states map[string]string, pl placement.Placement,
	mine model.Node, state State) {
	now := model.Now()
	acct := placement.AccountGroups(nodes)
	var siblings []string
	for m := range nodes {
		if m != a.Me && acct[m] == acct[a.Me] {
			siblings = append(siblings, m)
		}
	}
	sort.Strings(siblings)
	usedAll, quotaAll := placement.AccountQuota(nodes, a.Me, group)
	ownAcct := map[string]bool{}
	for _, d := range a.MyAccountDevices(nodes) {
		ownAcct[d] = true
	}
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()

	ids := sortedNodeIDs(nodes)
	sort.SliceStable(ids, func(i, j int) bool { return nodes[ids[i]].Name < nodes[ids[j]].Name })
	nodeRows := []jsonx.Map{}
	for _, nid := range ids {
		n := nodes[nid]
		var age any
		if hb, err := model.ParseISO(n.Heartbeat); err == nil {
			age = int(now.Sub(hb).Seconds())
		}
		repoGB, heldGB, storedGB := 0.0, 0.0, 0.0
		for f, r := range n.Repos {
			repoGB += r.SizeGB
			// backs up at others: data × actual copies
			storedGB += r.SizeGB * float64(len(pl.Targets[f]))
		}
		holds := map[string]bool{}
		for f, h := range n.Holding {
			// used: what others store with it
			heldGB += float64(h.Bytes)
			owner := pl.Owners[f]
			if _, ok := nodes[owner]; ok {
				holds[nodeName(nodes, owner)] = true
			} else {
				holds["?"] = true
			}
		}
		for _, b := range n.Kept {
			heldGB += float64(b)
		}
		peers := []string{}
		for _, m := range sortedNodeIDs(nodes) {
			if m != nid && acct[m] == acct[nid] {
				peers = append(peers, nodeName(nodes, m))
			}
		}
		_, excluded := state.Excluded[nid]
		nodeRows = append(nodeRows, jsonx.Map{
			"id": nid, "name": nodeName(nodes, nid), "state": states[nid], "me": nid == a.Me,
			"last_seen_s": age, "offered_gb": n.OfferedGB,
			"repo_gb":       jsonx.Round(repoGB, 6),
			"holds":         sortedSet(holds),
			"held_gb":       jsonx.Round(heldGB/gb, 6),
			"stored_gb":     jsonx.Round(storedGB, 6),
			"leaving":       n.Leaving,
			"availability":  placement.Availability(n),
			"version":       n.AgentVersion,
			"account_peers": peers,
			"connected":     nid == a.Me || connected[nid],
			"excluded":      excluded,
			"excludes_me":   contains(n.Excluded, a.Me),
			"own_account":   ownAcct[nid],
		})
	}
	own := a.OwnRepos()
	fids := make([]string, 0, len(own))
	for fid := range own {
		fids = append(fids, fid)
	}
	sort.Slice(fids, func(i, j int) bool { return own[fids[i]].Path < own[fids[j]].Path })
	folders := []jsonx.Map{}
	repoTotal := 0.0
	for _, fid := range fids {
		src := own[fid]
		r := mine.Repos[fid]
		targets := pl.Targets[fid]
		set := map[string]bool{}
		for _, t := range targets {
			set[t] = true
		}
		for t := range r.Replicas {
			set[t] = true
		}
		reps := make([]string, 0, len(set))
		for t := range set {
			reps = append(reps, t)
		}
		sort.Slice(reps, func(i, j int) bool { return nodeName(nodes, reps[i]) < nodeName(nodes, reps[j]) })
		replicas := []jsonx.Map{}
		for _, t := range reps {
			replicas = append(replicas, jsonx.Map{"id": t, "name": nodeName(nodes, t),
				"pct": r.Replicas[t].Pct, "target": contains(targets, t)})
		}
		repoTotal += r.SizeGB
		folders = append(folders, jsonx.Map{
			"folder_id": fid, "slug": src.Slug, "path": src.Path,
			"label": filepath.Base(src.Path), "copies": src.Copies,
			"writable": writableDir(src.Path), "size_gb": r.SizeGB, "replicas": replicas,
			"unavailable": r.Unavailable, "ignore_rules": ignoreRules(src.Path),
		})
	}
	holding := []jsonx.Map{}
	for _, f := range sortedKeysV(mine.Holding) {
		h := mine.Holding[f]
		owner := "?"
		if _, ok := nodes[pl.Owners[f]]; ok {
			owner = nodeName(nodes, pl.Owners[f])
		}
		holding = append(holding, jsonx.Map{"folder": f, "owner": owner,
			"gb": jsonx.Round(float64(h.Bytes)/gb, 6), "state": h.State, "path": h.Path,
			"pull_errors": h.PullErrors, "heals": a.Healer.Heals[f], "missing": h.MissingSince != ""})
	}
	for _, f := range sortedKeysV(mine.Kept) { // copy moved, only its old versions are still here
		owner := "?"
		if _, ok := nodes[pl.Owners[f]]; ok {
			owner = nodeName(nodes, pl.Owners[f])
		}
		holding = append(holding, jsonx.Map{"folder": f, "owner": owner,
			"gb": jsonx.Round(float64(mine.Kept[f])/gb, 6), "state": "versions",
			"path": state.Kept[f].Path, "pull_errors": 0, "heals": 0})
	}
	a.mu.Lock()
	heldByPath := a.heldByPath
	heldGB := a.heldGB
	a.mu.Unlock()
	p := a.Prefs.Get()
	storages := []jsonx.Map{}
	for _, x := range p.Storages {
		d := fsx.Disk(x.Path)
		storages = append(storages, jsonx.Map{"path": x.Path, "offered_gb": x.OfferedGB,
			"total_gb": d.TotalGB, "free_gb": d.FreeGB, "used_gb": d.UsedGB,
			"held_gb": jsonx.Round(heldByPath[x.Path], 6)})
	}
	pending := []jsonx.Map{}
	for _, id := range sortedKeysV(invites) {
		if _, member := nodes[id]; !member {
			pending = append(pending, jsonx.Map{"id": invites[id].ID, "name": invites[id].Name})
		}
	}
	sibNames := []string{}
	sibOffered, sibDonate := 0.0, 0.0
	for _, m := range siblings {
		sibNames = append(sibNames, nodeName(nodes, m))
		sibOffered += nodes[m].OfferedGB
		sibDonate += nodes[m].DonateGB
	}
	sort.Strings(sibNames)
	accounts := map[string]bool{}
	for _, v := range acct {
		accounts[v] = true
	}
	maxCopies := len(accounts) - 1 // copies only possible at other accounts
	if maxCopies < 1 {
		maxCopies = 1
	}
	excludedAway := jsonx.Map{}
	for d, name := range state.Excluded {
		if _, ok := nodes[d]; !ok {
			excludedAway[d] = name
		}
	}
	bootstrap := state.Bootstrap
	confirmed := a.S.ReadSecrets().Confirmed()
	a.mu.Lock()
	events := make([]Event, 0, 20)
	for i := len(a.events) - 1; i >= 0 && len(events) < 20; i-- {
		events = append(events, a.events[i])
	}
	var clone any
	if a.Clone != nil {
		clone = *a.Clone
	}
	var removedSelf any
	if a.removedSelf != nil {
		removedSelf = a.removedSelf
	}
	warnings := append([]string{}, a.warnings...)
	recovery := append([]jsonx.Map{}, a.recovery...)
	shares := append([]jsonx.Map{}, a.shares...)
	stVersion := a.stVersion
	a.mu.Unlock()
	snap := jsonx.Map{
		"ready": true, "version": version.Version, "updated": model.ISO(now),
		"prefs":         p,
		"storages":      storages,
		"held_gb":       jsonx.Round(heldGB, 6),
		"used_quota_gb": jsonx.Round(usedAll, 4),
		// account: other own devices and their share of the quota
		"account": jsonx.Map{"devices": sibNames,
			"offered_gb": jsonx.Round(sibOffered, 2), "donate_gb": jsonx.Round(sibDonate, 2),
			"used_gb":  jsonx.Round(usedAll-placement.UsedQuotaGB(nodes[a.Me], group), 4),
			"quota_gb": jsonx.Round(quotaAll, 2)},
		"max_copies": maxCopies,
		"me": jsonx.Map{"id": a.Me, "name": a.S.Name, "address": a.S.Address,
			"name_source": a.S.NameSource, "offered_gb": a.Prefs.OfferedGB(),
			"donate_gb": p.DonateGB, "repo_gb": jsonx.Round(repoTotal, 6),
			"leaving": mine.Leaving},
		"removed_self":       removedSelf,
		"excluded_away":      excludedAway,
		"group":              group,
		"nodes":              nodeRows,
		"folders":            folders,
		"holding":            holding,
		"pending_invites":    pending,
		"bootstrap":          bootstrap,
		"alone":              len(nodes) <= 1 && len(state.Bootstrap) == 0,
		"warnings":           warnings,
		"recovery_confirmed": confirmed,
		"setup_done":         state.Setup(),
		// wizard only without a stored recovery key
		"needs_setup":       !state.Setup() && !confirmed,
		"founder":           a.Founder(),
		"syncthing_version": stVersion,
		"key_changeable":    a.KeyChangeable(),
		"clone":             clone,
		"syncthing_gui":     false, // live demo build: never offered
		"live_demo":         true,  // live demo build: the web UI is always the public demo
		"desktop":           a.S.Desktop,
		"home":              desktopHome(a.S.Desktop),
		"lan_search":        a.lanSearching(),
		"card":              a.cardStatus(nodes, state),
		"has_group":         a.Mesh.HasGroup() || len(state.Bootstrap) > 0,
		"switching":         state.Switching,
		"join":              a.joinStatus(nodes, state, connected),
		"events":            events,
		"recovery":          recovery,
		"shares":            shares,
		"share_offers":      a.ShareOffers(nodes),
		"share_devices":     a.ShareDeviceRows(nodes),
		"rt_requests":       a.RTRequestRows(),
	}
	norm, err := jsonx.ToMap(snap)
	if err != nil {
		a.Log("Status not created: " + err.Error())
		return
	}
	a.mu.Lock()
	a.snapshot = norm
	a.mu.Unlock()
}

// Snapshot: current status. Settings always fresh: the snapshot is only created in the next
// run, otherwise the web UI would show the old values right after saving.
func (a *Agent) Snapshot() jsonx.Map {
	a.mu.Lock()
	snap := jsonx.Clone(a.snapshot)
	a.mu.Unlock()
	if a.Updates != nil {
		snap["update"] = a.Updates.Info()
	}
	snap["platform"] = jsonx.Map{"os": runtime.GOOS, "arch": runtime.GOARCH,
		"portable": os.Getenv("MESHDISK_PORTABLE") == "1", "msix": os.Getenv("MESHDISK_MSIX") == "1"}
	if _, ok := snap["prefs"]; !ok {
		return snap
	}
	p := a.Prefs.Get()
	pm, _ := jsonx.ToMap(p)
	snap["prefs"] = pm
	offered := map[string]float64{}
	for _, x := range p.Storages {
		offered[x.Path] = x.OfferedGB
	}
	var storages []any
	list, _ := snap["storages"].([]any)
	for _, x := range list {
		m, ok := x.(jsonx.Map)
		if !ok {
			continue
		}
		if v, ok := offered[jsonx.Str(m["path"])]; ok {
			m["offered_gb"] = v
			storages = append(storages, m)
		}
	}
	if storages == nil {
		storages = []any{}
	}
	snap["storages"] = storages
	if me, ok := snap["me"].(jsonx.Map); ok {
		total := 0.0
		for _, v := range offered {
			total += v
		}
		me["offered_gb"] = jsonx.Round(total, 2)
		me["donate_gb"] = p.DonateGB
	}
	return snap
}

// SetSnapshotForTest: set the status directly (tests).
func (a *Agent) SetSnapshotForTest(m jsonx.Map) {
	a.mu.Lock()
	a.snapshot = m
	a.mu.Unlock()
}

// desktopHome: the user's home folder in the desktop app (default place for folders taken over
// from other devices); "" in the container.
func desktopHome(desktop bool) string {
	if !desktop {
		return ""
	}
	h, _ := os.UserHomeDir()
	return h
}
