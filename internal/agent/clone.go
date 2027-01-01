package agent

// Duplicate operation (copied config folder). Rule: whoever is already running is the
// original. Whoever joins later with the same device ID is the copy and continues as a
// separate device of the same account: new device ID, new name, 0 GB, no folders. Nothing is deleted.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

var trailingNum = regexp.MustCompile(`-\d+$`)

// NextFreeName: emil -> emil-2, emil-3 … (at most 24 characters).
func NextFreeName(name string, taken []string) string {
	set := map[string]bool{}
	for _, t := range taken {
		set[t] = true
	}
	base := trailingNum.ReplaceAllString(name, "")
	if base == "" {
		base = "device"
	}
	for n := 2; ; n++ {
		suffix := strconv.Itoa(n)
		b := base
		if max := 24 - len(suffix) - 1; len(b) > max {
			b = b[:max]
		}
		cand := b + "-" + suffix
		if !set[cand] {
			return cand
		}
	}
}

// PrepareAccountDevice: prepare the configuration for a new device of the same account.
//
// Previous contents move to <config>/copy-<time>/ (nothing is deleted). Only these are
// written anew: recovery key, settings without folders and with 0 GB, and the state with a
// new name and joining via the original. Syncthing creates a new device ID on its next
// start.
func PrepareAccountDevice(s *config.Settings, p prefs.Data, oldID string, names []string) (string, string, error) {
	cfg := s.ConfigDir
	sec := s.ReadSecrets()
	sec.StAPIKey = "" // belongs to the old Syncthing installation
	t := true
	sec.RecoveryConfirmed = &t
	newName := NextFreeName(s.Name, append(append([]string{}, names...), s.Name))
	archive := filepath.Join(cfg, time.Now().Format("copy-20060102-150405"))
	if err := os.MkdirAll(archive, 0o755); err != nil {
		return "", "", err
	}
	entries, err := os.ReadDir(cfg)
	if err != nil {
		return "", "", err
	}
	// all or nothing: a half-moved folder (e.g. mesh moved, syncthing still locked) would leave
	// Syncthing with a group folder whose marker is gone
	var moved []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "copy-") {
			continue
		}
		if err := renameRetry(filepath.Join(cfg, e.Name()), filepath.Join(archive, e.Name())); err != nil {
			for i := len(moved) - 1; i >= 0; i-- {
				_ = renameRetry(filepath.Join(archive, moved[i]), filepath.Join(cfg, moved[i]))
			}
			_ = os.Remove(archive) // only if empty
			return "", "", err
		}
		moved = append(moved, e.Name())
	}
	p.Sources = []prefs.Source{}
	storages := []placement.Storage{}
	for _, x := range p.Storages {
		storages = append(storages, placement.Storage{Path: x.Path, OfferedGB: 0})
	}
	p.Storages, p.DonateGB = storages, 0
	if err := jsonx.WriteDurable(filepath.Join(cfg, "settings.json"), p, 0o644); err != nil {
		return "", "", err
	}
	if err := s.SaveSecrets(sec); err != nil {
		return "", "", err
	}
	err = SaveState(s, State{Name: newName, SetupDone: boolp(true), AccountJoin: true,
		Bootstrap:  []reconcile.Bootstrap{{ID: oldID}},
		CopiedFrom: &CopiedFrom{ID: oldID, Name: s.Name, Archive: archive}})
	return newName, archive, err
}

// renameRetry: Windows keeps files locked for a moment after a process ended – try for up to
// 10 seconds.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return err
}

func (a *Agent) cloneMargin() float64 { return maxF(30, 2*float64(a.S.IntervalS)) }

func (a *Agent) rejectAfter() float64 { return maxF(90, 3*float64(a.S.IntervalS)) }

func (a *Agent) setClone(c *Clone, persist bool) {
	a.mu.Lock()
	a.Clone = c
	a.mu.Unlock()
	if persist {
		state := LoadState(a.S)
		state.Clone = c
		_ = SaveState(a.S, state)
	}
}

// CheckClone: detect and classify a second container with the same device ID.
//
// Every process has its own instance ID and records its start time. Syncthing also
// distributes the other container's node file to me (same ID, newer version), or a conflict
// copy appears. Only what was written after my start counts, and only from two different
// heartbeats on: an old process or a file transferred late does not trigger an alarm.
func (a *Agent) CheckClone() {
	if a.cloneActive() || a.Me == "" {
		return
	}
	var otherStarted []time.Time
	for _, n := range a.Mesh.ReadNodeVersions(a.Me) {
		if n.Instance == "" || n.Instance == a.instance {
			continue
		}
		hb, err := model.ParseISO(n.Heartbeat)
		if err != nil || !hb.After(a.cloneAfter) {
			continue
		}
		a.cloneSeen[[2]string{n.Instance, n.Heartbeat}] = true
		if t, err := model.ParseISO(n.Started); err == nil {
			otherStarted = append(otherStarted, t)
		}
	}
	if len(a.cloneSeen) < 2 {
		return
	}
	set := map[string]bool{}
	for k := range a.cloneSeen {
		set[k[0]] = true
	}
	others := sortedSet(set)
	diff := 0.0
	if len(otherStarted) > 0 {
		sort.Slice(otherStarted, func(i, j int) bool { return otherStarted[i].Before(otherStarted[j]) })
		diff = a.started.Sub(otherStarted[0]).Seconds()
	}
	if len(otherStarted) > 0 && diff < -a.cloneMargin() {
		// I ran first: I am the original and simply keep running.
		if !a.cloneOriginalLogged {
			a.Log("A second container with this device ID appeared - it continues as a " +
				"separate device")
			a.cloneOriginalLogged = true
		}
		a.cloneSeen = map[[2]string]bool{}
		a.cloneAfter = model.Now()
		return
	}
	if len(otherStarted) > 0 && diff > a.cloneMargin() && a.StProcess != nil {
		a.setClone(&Clone{Since: model.ISO(model.Now()), Other: others, Auto: true}, false)
		a.Log("WARN This device ID already runs in another container - this one continues " +
			"as a separate device")
		a.BecomeAccountDevice()
		return
	}
	// unclear (started almost simultaneously, old version, foreign Syncthing): pause, ask
	a.setClone(&Clone{Since: model.ISO(model.Now()), Other: others}, true)
	a.Log("WARN Device ID is used by a second container (copied config folder?) - syncing " +
		"and backups paused")
	a.HoldClone()
}

// parseSTTime: Syncthing returns nanoseconds and a time zone.
func parseSTTime(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }

// CheckRejected: detect a copy that nobody lets in.
//
// If the original is already running, the members keep its connection and abort mine during
// the hello exchange. A network that is merely down looks different (the connection never
// comes about). Whoever has never been connected since the start and has been rejected for
// a while by all reachable members – at least two, or the only one – is the copy according
// to the rule "whoever is already running stays".
func (a *Agent) CheckRejected() {
	if a.cloneActive() || a.Me == "" {
		return
	}
	joining := !a.wasMember()
	if a.everConnected && !joining {
		return
	}
	msgs, _ := a.ST.LogMessages()
	for _, m := range msgs {
		when, err := parseSTTime(st.S(m, "when"))
		if err != nil {
			continue
		}
		if rc := remoteCloseRE.FindStringSubmatch(st.S(m, "message")); rc != nil && !when.Before(a.started) {
			if a.joinRejected[rc[1]] == nil {
				a.joinRejected[rc[1]] = map[int64]bool{}
			}
			a.joinRejected[rc[1]][when.UnixNano()] = true
		}
		hit := helloRE.FindStringSubmatch(st.S(m, "message"))
		if hit == nil || a.everConnected {
			continue
		}
		if !when.Before(a.started) {
			if a.rejected[hit[1]] == nil {
				a.rejected[hit[1]] = map[int64]bool{}
			}
			a.rejected[hit[1]][when.UnixNano()] = true
		}
	}
	if joining || a.everConnected {
		return // joining: rejections are collected for JoinRejectedWarning, no proof of a copy
	}
	ext := map[string]bool{}
	for _, x := range a.Prefs.Get().ShareDevices {
		ext[x.ID] = true
	}
	peers := map[string]bool{}
	for d := range safeMap(a.ST.Devices()) {
		if d != a.Me && !ext[d] {
			peers[model.Short(d)] = true
		}
	}
	if len(peers) == 0 {
		return
	}
	need := 2
	if len(peers) == 1 {
		need = 1
	}
	long := 0
	for k, ts := range a.rejected {
		if !peers[k] || len(ts) < 3 {
			continue
		}
		var lo, hi int64
		first := true
		for t := range ts {
			if first || t < lo {
				lo = t
			}
			if first || t > hi {
				hi = t
			}
			first = false
		}
		if float64(hi-lo)/1e9 >= a.rejectAfter() {
			long++
		}
	}
	if long < need {
		return
	}
	a.Log(fmt.Sprintf("WARN No member lets this device in (%d of %d reject it) - this device "+
		"ID already runs elsewhere", long, len(peers)))
	if a.StProcess != nil {
		a.setClone(&Clone{Since: model.ISO(model.Now()), Other: []string{}, Auto: true}, false)
		a.BecomeAccountDevice()
	} else {
		a.setClone(&Clone{Since: model.ISO(model.Now()), Other: []string{}}, true)
		a.HoldClone()
	}
}

// wasMember: has this device ever been admitted to a group with others? The member list only
// arrives after admission. While joining, the inviter rejects the device until it is admitted –
// that is no proof of a copy.
func (a *Agent) wasMember() bool {
	for id := range a.ReadNodes() {
		if id != a.Me {
			return true
		}
	}
	return false
}

// JoinRejectedWarning: the device asked to join, but the inviter keeps closing the connection –
// usually the invite code was used already or has expired. Without this the user sees nothing.
func (a *Agent) JoinRejectedWarning() string {
	if a.wasMember() {
		return ""
	}
	state := LoadState(a.S)
	since := int64(0)
	if t, err := model.ParseISO(state.JoinRequested); err == nil {
		since = t.UnixNano()
	}
	for _, b := range state.Bootstrap {
		var ts []int64
		for t := range a.joinRejected[model.Short(b.ID)] {
			if t >= since {
				ts = append(ts, t)
			}
		}
		if len(ts) < 3 {
			continue
		}
		var lo, hi int64
		first := true
		for _, t := range ts {
			if first || t < lo {
				lo = t
			}
			if first || t > hi {
				hi = t
			}
			first = false
		}
		if float64(hi-lo)/1e9 >= 20 {
			return "The invitation was not accepted – the code was probably used already or has expired. " +
				"Ask for a new invite code and enter it again."
		}
	}
	return ""
}

// HoldClone: keep all connections paused while running twice.
func (a *Agent) HoldClone() {
	for did, d := range safeMap(a.ST.Devices()) {
		if did != a.Me && !st.B(d, "paused") {
			_ = a.ST.PauseAll()
			return
		}
	}
}

// CloneKeep: user – this is the right device (the other container is shut down).
func (a *Agent) CloneKeep() error {
	if !a.cloneActive() {
		return uerr("No duplicate was detected")
	}
	a.mu.Lock()
	a.Clone = nil
	a.mu.Unlock()
	a.cloneAfter = model.Now()
	a.cloneSeen = map[[2]string]bool{}
	state := LoadState(a.S)
	state.Clone = nil
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	_ = a.ST.ResumeAll()
	a.Log("Duplicate resolved: this device keeps running")
	a.Wake()
	return nil
}

// CloneReset: user – this is the copy; continue as a separate device of the same account.
func (a *Agent) CloneReset() error {
	if !a.cloneActive() {
		return uerr("No duplicate was detected")
	}
	if a.StProcess == nil {
		return uerr("Syncthing runs outside MeshDisk - reset it there")
	}
	a.BecomeAccountDevice()
	return nil
}

func (a *Agent) becomeAccountDevice() {
	time.Sleep(time.Second) // the answer to the web UI still goes out
	var names []string
	for _, n := range a.ReadNodes() {
		names = append(names, n.Name)
	}
	for _, i := range a.ReadInvites() {
		names = append(names, i.Name)
	}
	oldID := a.Me
	if a.StProcess != nil {
		a.StProcess.Stop(30 * time.Second)
	}
	newName, archive, err := PrepareAccountDevice(a.S, a.Prefs.Get(), oldID, names)
	if err != nil {
		// nothing was moved (rolled back): keep the old state, paused, and let the user decide
		a.Log("Turning into a separate device failed: " + err.Error())
		a.setClone(&Clone{Since: model.ISO(model.Now()), Other: []string{}}, true)
		if a.Restart != nil {
			a.Restart()
		}
		return
	}
	Log(fmt.Sprintf("Copy of %s: old state in %s, restarting as separate device '%s'",
		a.S.Name, archive, newName))
	if a.Restart != nil {
		a.Restart()
	}
}

// DoubledPeers: notice when another node's instance ID jumps back and forth.
func (a *Agent) DoubledPeers(nodes model.Nodes) []string {
	now := time.Now()
	for _, nid := range sortedNodeIDs(nodes) {
		inst := nodes[nid].Instance
		if nid == a.Me || inst == "" {
			continue
		}
		seen := a.peerInstances[nid]
		if len(seen) == 0 || seen[len(seen)-1] != inst {
			if contains(seen, inst) {
				a.peerDoubled[nid] = now
			}
			seen = append(seen, inst)
			if len(seen) > 4 {
				seen = seen[len(seen)-4:]
			}
			a.peerInstances[nid] = seen
		}
	}
	var out []string
	for _, nid := range sortedKeysV(a.peerDoubled) {
		if _, ok := nodes[nid]; ok && now.Sub(a.peerDoubled[nid]) < time.Hour {
			out = append(out, nodeName(nodes, nid)+" apparently runs twice (two containers "+
				"with the same device ID)")
		}
	}
	return out
}
