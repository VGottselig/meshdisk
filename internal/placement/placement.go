// Package placement: deterministic calculations – node state, placement (HRW), accounts,
// quota. All functions are pure: same input -> same result on every node.
package placement

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/model"
)

const (
	Active  = "active"
	Offline = "offline"
	Gone    = "gone"
)

// Availability: older nodes without a value count as always on (stricter deadlines = more careful).
func Availability(n model.Node) string {
	if n.Availability == config.Irregular {
		return config.Irregular
	}
	return config.Always
}

// Thresholds: (warn after s, consider lost after s) depending on availability.
func Thresholds(n model.Node, g config.Group) (int, int) {
	if Availability(n) == config.Irregular {
		w, r := g.IrregularWarnS, g.IrregularRebalanceS
		if w == 0 {
			w = g.OfflineWarnS
		}
		if r == 0 {
			r = g.OfflineRebalanceS
		}
		return w, r
	}
	return g.OfflineWarnS, g.OfflineRebalanceS
}

// NodeState: active, offline or gone – by the age of the last sign of life.
func NodeState(n model.Node, now time.Time, g config.Group) string {
	hb, err := model.ParseISO(n.Heartbeat)
	if err != nil {
		return Gone
	}
	age := now.Sub(hb).Seconds()
	warn, rebalance := Thresholds(n, g)
	if age < float64(warn) {
		return Active
	}
	if age < float64(rebalance) {
		return Offline
	}
	return Gone
}

// AccountValid: does the device provably belong to the account in its entry (the account's
// signature over its ID)? Anyone can check this without the recovery key.
func AccountValid(n model.Node, id string) bool {
	if n.Account == "" || n.AccountSig == "" {
		return false
	}
	k := [4]string{n.Account, n.AccountKey, id, n.AccountSig}
	if v, ok := verified.Load(k); ok {
		return v.(bool)
	}
	ok := config.AccountVerify(n.Account, n.AccountKey, id, n.AccountSig)
	verified.Store(k, ok)
	return ok
}

// verified: signatures checked before (the same entries are checked in every cycle).
var verified sync.Map

// SameAccount: do both devices provably belong to the same account?
func SameAccount(nodes model.Nodes, a, b string) bool {
	na, okA := nodes[a]
	nb, okB := nodes[b]
	return okA && okB && a != b && na.Account == nb.Account && AccountValid(na, a) && AccountValid(nb, b)
}

// RetiredIDs: devices another device of the same account has marked as lost.
func RetiredIDs(nodes model.Nodes) map[string]bool {
	out := map[string]bool{}
	for a, n := range nodes {
		for _, t := range n.Retired {
			if SameAccount(nodes, a, t) {
				out[t] = true
			}
		}
	}
	return out
}

// NodeStates: state of all devices (those marked as lost count as gone).
func NodeStates(nodes model.Nodes, now time.Time, g config.Group) map[string]string {
	retired := RetiredIDs(nodes)
	out := make(map[string]string, len(nodes))
	for id, n := range nodes {
		if retired[id] {
			out[id] = Gone
		} else {
			out[id] = NodeState(n, now, g)
		}
	}
	return out
}

// Recoverers: devices allowed to fetch the repository fid of the (lost) owner – devices of the
// same account that asked for it.
func Recoverers(nodes model.Nodes, fid, owner string) []string {
	var out []string
	for r, n := range nodes {
		if contains(n.Recovering, fid) && SameAccount(nodes, r, owner) {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

func contains(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

// AccountGroups: {node_id: account_key}. Devices belong to one account if they carry a valid
// signature of the same account; the key is the smallest device ID of the account. Without one
// every device is an account of its own.
func AccountGroups(nodes model.Nodes) map[string]string {
	first := map[string]string{} // account ID -> smallest device ID
	for _, id := range sortedIDs(nodes) {
		n := nodes[id]
		if AccountValid(n, id) {
			if _, ok := first[n.Account]; !ok {
				first[n.Account] = id
			}
		}
	}
	out := make(map[string]string, len(nodes))
	for id, n := range nodes {
		out[id] = id
		if AccountValid(n, id) {
			out[id] = first[n.Account]
		}
	}
	return out
}

func sortedIDs(nodes model.Nodes) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AccountMembers: all devices in nid's account.
func AccountMembers(nodes model.Nodes, nid string, groups map[string]string) []string {
	if groups == nil {
		groups = AccountGroups(nodes)
	}
	mine, ok := groups[nid]
	if !ok {
		mine = nid
	}
	var out []string
	for n := range nodes {
		if groups[n] == mine {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// HRWScore: rank of a device for a folder (rendezvous hashing).
func HRWScore(folderID, nodeID string) uint64 {
	h := sha256.Sum256([]byte(folderID + "|" + nodeID))
	v, _ := strconv.ParseUint(hex.EncodeToString(h[:8]), 16, 64)
	return v
}

// RepoCopies: desired number of copies (at least 1, otherwise the group default).
func RepoCopies(r model.Repo, g config.Group) int {
	c := r.Copies
	if c == 0 {
		c = g.Replicas
	}
	if c < 1 {
		return 1
	}
	return c
}

// missingTooLong: has the disk with this copy been unavailable for as long as it takes to consider
// a device lost?
func missingTooLong(h model.Holding, n model.Node, now time.Time, g config.Group) bool {
	if h.MissingSince == "" {
		return false
	}
	since, err := model.ParseISO(h.MissingSince)
	_, lost := Thresholds(n, g)
	return err == nil && now.Sub(since).Seconds() >= float64(lost)
}

// canHold: false if the holder's disk with the copy is lost. A device with such a disk gets no
// further copies either – its storage is not what it offers.
func canHold(n model.Node, fid string, now time.Time, g config.Group) bool {
	if h, holds := n.Holding[fid]; holds {
		return !missingTooLong(h, n, now, g)
	}
	for _, h := range n.Holding {
		if missingTooLong(h, n, now, g) {
			return false
		}
	}
	return true
}

// Placement: targets and owners per repository.
type Placement struct {
	Targets  map[string][]string // folder_id -> target IDs
	Owners   map[string]string   // folder_id -> owner
	Warnings []string
}

// Compute: every folder of a member is a repository of its own with its own number of
// copies. At least one copy goes – if possible – to an always-on device; the
// rest by HRW rank. Never on a device of the same account (it would be in the same house),
// and if possible every copy at a different account.
func Compute(nodes model.Nodes, g config.Group, now time.Time) Placement {
	acct := AccountGroups(nodes)
	states := NodeStates(nodes, now, g)
	// "excluded for me only": whoever excludes X holds nothing for X and stores nothing at X
	excl := map[string]map[string]bool{}
	for id, n := range nodes {
		excl[id] = map[string]bool{}
		for _, x := range n.Excluded {
			excl[id][x] = true
		}
	}
	// only reachable devices that are not leaving and offer any storage can be targets
	var candidates []string
	remaining := map[string]float64{}
	for _, id := range sortedIDs(nodes) {
		n := nodes[id]
		if states[id] != Gone && !n.Leaving && n.OfferedGB > 0 {
			candidates = append(candidates, id)
			remaining[id] = n.OfferedGB
		}
	}
	type folder struct{ fid, owner string }
	var folders []folder
	for id, n := range nodes {
		if n.Leaving {
			continue
		}
		for fid := range n.Repos {
			folders = append(folders, folder{fid, id})
		}
	}
	sort.Slice(folders, func(i, j int) bool {
		if folders[i].fid != folders[j].fid {
			return folders[i].fid < folders[j].fid
		}
		return folders[i].owner < folders[j].owner
	})

	p := Placement{Targets: map[string][]string{}, Owners: map[string]string{}}
	for _, f := range folders {
		fid, owner := f.fid, f.owner
		p.Owners[fid] = owner
		repo := nodes[owner].Repos[fid]
		r := RepoCopies(repo, g)
		size := repo.SizeGB
		var ranked []string
		for _, c := range candidates {
			if acct[c] != acct[owner] && !excl[c][owner] && !excl[owner][c] &&
				canHold(nodes[c], fid, now, g) {
				ranked = append(ranked, c)
			}
		}
		sort.SliceStable(ranked, func(i, j int) bool {
			si, sj := HRWScore(fid, ranked[i]), HRWScore(fid, ranked[j])
			if si != sj {
				return si > sj
			}
			return ranked[i] > ranked[j]
		})
		var targets []string
		for _, c := range ranked { // first: the best-ranked always-on device with enough space
			if Availability(nodes[c]) == config.Always && remaining[c] >= size {
				targets = append(targets, c)
				remaining[c] -= size
				break
			}
		}
		for _, distinct := range []bool{true, false} { // first one copy per account, then more if needed
			for _, c := range ranked {
				if len(targets) >= r {
					break
				}
				if contains(targets, c) || remaining[c] < size {
					continue
				}
				if distinct {
					dup := false
					for _, t := range targets {
						if acct[t] == acct[c] {
							dup = true
							break
						}
					}
					if dup {
						continue
					}
				}
				targets = append(targets, c)
				remaining[c] -= size
			}
		}
		name := nodes[owner].DisplayName()
		anyAlways := func(list []string) bool {
			for _, c := range list {
				if Availability(nodes[c]) == config.Always {
					return true
				}
			}
			return false
		}
		if len(targets) > 0 && !anyAlways(targets) && anyAlways(ranked) {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s/%s: no always-on device with enough "+
				"free space – all copies are on devices that are sometimes off", name, fid))
		}
		if len(targets) < r {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s/%s: only %d of %d copies can be placed",
				name, fid, len(targets), r))
		}
		if targets == nil {
			targets = []string{}
		}
		p.Targets[fid] = targets
	}
	return p
}

// UsedQuotaGB: size × copies of all folders of a device.
func UsedQuotaGB(n model.Node, g config.Group) float64 {
	total := 0.0
	for _, r := range n.Repos {
		total += r.SizeGB * float64(RepoCopies(r, g))
	}
	return total
}

// AccountQuota: (used, quota) in GB, summed over all devices of the account.
func AccountQuota(nodes model.Nodes, nid string, g config.Group) (float64, float64) {
	var members []string
	if _, ok := nodes[nid]; ok {
		members = AccountMembers(nodes, nid, nil)
	}
	used, quota := 0.0, 0.0
	for _, m := range members {
		used += UsedQuotaGB(nodes[m], g)
		quota += nodes[m].OfferedGB - nodes[m].DonateGB
	}
	return used, quota
}

// QuotaCheck: warning if the account uses more than it provides ("" otherwise).
func QuotaCheck(nodes model.Nodes, nid string, g config.Group) string {
	used, quota := AccountQuota(nodes, nid, g)
	if used > quota+1e-9 {
		return fmt.Sprintf("Quota exceeded: %.2f GB used > %.2f GB", used, quota)
	}
	return ""
}

// ReplicaComplete: does the holder have the complete copy?
func ReplicaComplete(owner model.Node, folderID, holderID string) bool {
	rep, ok := owner.Repos[folderID].Replicas[holderID]
	return ok && rep.Valid && rep.Pct >= 100
}

// Storage: a storage location for copies of others.
type Storage struct {
	Path      string  `json:"path"`
	OfferedGB float64 `json:"offered_gb"`
}

// ChooseStorage: the storage location with the most free quota that can take sizeGB. If it
// fits nowhere, the location with the most space left is taken. "" without locations.
func ChooseStorage(storages []Storage, usedGB map[string]float64, sizeGB float64) string {
	if len(storages) == 0 {
		return ""
	}
	type rest struct {
		free float64
		path string
	}
	rs := make([]rest, 0, len(storages))
	for _, s := range storages {
		rs = append(rs, rest{s.OfferedGB - usedGB[s.Path], s.Path})
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].free != rs[j].free {
			return rs[i].free > rs[j].free
		}
		return rs[i].path > rs[j].path
	})
	for _, r := range rs {
		if r.free >= sizeGB {
			return r.path
		}
	}
	return rs[0].path
}
