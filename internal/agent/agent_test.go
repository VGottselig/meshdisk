package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/mesh"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/realtime"
	"github.com/vgottselig/meshdisk/internal/reconcile"
)

// --- members: leaving, excluding, removing ---------------------------------------

// Leaving does not wait for the copies held for others: the others may be gone for good.
func TestLeaveRightAwayDespiteHeldCopies(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}, "B": {ID: "B"}} }
	removed := 0
	a.WriteRemoval = func(id, by, name string) error { removed++; return nil }
	a.lastHolding = map[string]model.Holding{"f": {}}
	if err := a.Leave(); err != nil {
		t.Fatal(err)
	}
	if sw := LoadState(a.S).Switching; sw == nil || sw.ID != "" { // leave only, no new group
		t.Fatal(sw)
	}
	if err := a.Leave(); err != nil || removed != 1 { // a second click changes nothing
		t.Fatal(err, removed)
	}
}

// A device an older version left stuck in "leaving" leaves on the next run.
func TestStuckLeavingFromOlderVersionLeaves(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}, "B": {ID: "B"}} }
	a.WriteRemoval = func(id, by, name string) error { return nil }
	st := LoadState(a.S)
	st.Leaving = true
	_ = SaveState(a.S, st)
	_ = a.RunOnce()
	if st := LoadState(a.S); st.Leaving || st.Switching != nil {
		t.Fatal(st) // nobody connected: left within the same run
	}
}

// After leaving, nothing of the group is left – as before joining.
func TestLeavingLeavesNoTraces(t *testing.T) {
	cfg := t.TempDir()
	a, f := newAgent(t, cfg, "a", "ME")
	src := filepath.Join(cfg, "sources")
	photos := filepath.Join(src, "Photos")
	_ = os.MkdirAll(photos, 0o755)
	withSources(a, src)
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}, "SIB": {ID: "SIB"}, "OLD": {ID: "OLD"}} }
	a.ReadInvites = func() map[string]model.Invite { return nil }
	a.SiblingsFn = func(model.Nodes) []string { return []string{"SIB"} }
	a.WriteRemoval = func(id, by, name string) error { return nil }
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(jsonx.Map{"name": "Old group"})
	if err := a.ShareDeviceAdd(phone, "Tablet"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "share": []any{"SIB", phone}}}}); err != nil {
		t.Fatal(err)
	}
	_ = a.Prefs.AddReceived(prefs.Received{ID: "md-repo-sib-x", Path: filepath.Join(src, "FromSib"), Label: "x"})
	inbox := filepath.Join(cfg, "inbox", "OLD")
	outbox := filepath.Join(a.S.HoldDir, ".outbox", "OLD")
	copyOf := filepath.Join(a.S.HoldDir, "md-repo-old-x")
	_ = os.MkdirAll(inbox, 0o755)
	_ = os.MkdirAll(outbox, 0o755)
	_ = os.MkdirAll(copyOf, 0o755)
	st := LoadState(a.S)
	st.Founder = true
	st.InviteCodes = map[string]InviteCode{"c": {}}
	st.RTRequests = map[string]RTRequest{"r": {}}
	_ = SaveState(a.S, st)
	if err := a.Leave(); err != nil {
		t.Fatal(err)
	}
	a.Mesh.Trust.Data.Removed["ME"] = jsonx.Map{"removed": true}
	a.finishSwitch(LoadState(a.S))

	st = LoadState(a.S)
	if st.Switching != nil || st.Leaving || st.Removed || st.Founder || len(st.Bootstrap) != 0 ||
		st.JoinCode != "" || len(st.InviteCodes) != 0 || len(st.RTRequests) != 0 {
		t.Fatal(st)
	}
	if a.Mesh.HasGroup() || len(a.Mesh.Removed()) != 0 {
		t.Fatal("group or removal left")
	}
	for _, p := range []string{inbox, outbox, copyOf} {
		if _, err := os.Stat(p); err == nil {
			t.Fatal(p, "left")
		}
	}
	p := a.Prefs.Get()
	if len(p.Received) != 0 || !reflect.DeepEqual(p.Sources[0].Share, []string{phone}) || len(p.ShareDevices) != 1 {
		t.Fatal(p.Received, p.Sources[0].Share, p.ShareDevices) // the tablet (Syncthing only) stays
	}
	if !reflect.DeepEqual(sortedStrings(f.deletedDevices), []string{"OLD", "SIB"}) {
		t.Fatal(f.deletedDevices)
	}
}

// Removed by another device of the account (or the "removed" state of an older version):
// cleaned up right away.
func TestRemovedByOwnDeviceCleansUp(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}} }
	a.ReadInvites = func() map[string]model.Invite { return nil }
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(jsonx.Map{"name": "Old group"})
	a.Mesh.Trust.Data.Removed["ME"] = jsonx.Map{"removed": true, "removed_by": "SIB"}
	if !a.leftByOthers(LoadState(a.S)) || a.Mesh.HasGroup() || len(a.Mesh.Removed()) != 0 {
		t.Fatal("not cleaned up")
	}
	if a.leftByOthers(LoadState(a.S)) { // nothing left to do
		t.Fatal("again")
	}
	st := LoadState(a.S)
	st.Removed = true // older version
	_ = SaveState(a.S, st)
	if !a.leftByOthers(LoadState(a.S)) || LoadState(a.S).Removed {
		t.Fatal("old removed state kept")
	}
}

func TestExcludeRules(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {}, "X": {ID: "X", Name: "x"}} }
	a.SiblingsFn = func(model.Nodes) []string { return nil }
	if a.SetExcluded("ME", true) == nil {
		t.Fatal("excluded oneself")
	}
	_ = a.SetExcluded("X", true)
	if !reflect.DeepEqual(LoadState(a.S).Excluded, map[string]string{"X": "x"}) {
		t.Fatal(LoadState(a.S).Excluded)
	}
	_ = a.SetExcluded("X", false)
	if len(LoadState(a.S).Excluded) != 0 {
		t.Fatal(LoadState(a.S).Excluded)
	}
	a.SiblingsFn = func(model.Nodes) []string { return []string{"X"} }
	if a.SetExcluded("X", true) == nil {
		t.Fatal("own device excluded")
	}
}

func TestRemoveDeviceOnlyOwnAndWithoutOpenRepos(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes {
		return model.Nodes{"X": {ID: "X", Name: "x", Repos: map[string]model.Repo{
			"r1": {Mode: model.Realtime}, "old-archive": {}}}}
	}
	a.SiblingsFn = func(model.Nodes) []string { return nil }
	if a.RemoveDevice("X") == nil {
		t.Fatal("foreign device removed")
	}
	a.SiblingsFn = func(model.Nodes) []string { return []string{"X"} }
	// only r1 blocks: the archive of an older version cannot be fetched any more
	if err := a.RemoveDevice("X"); err == nil || !strings.Contains(err.Error(), "1 backup(s) that have not been fetched") {
		t.Fatal(err)
	}
	var calls [][3]string
	a.WriteRemoval = func(id, by, name string) error {
		calls = append(calls, [3]string{id, by, name})
		return nil
	}
	a.recovery = []jsonx.Map{{"folder": "r1", "status": "ready"}}
	if err := a.RemoveDevice("X"); err != nil || !reflect.DeepEqual(calls, [][3]string{{"X", "ME", "x"}}) {
		t.Fatal(err, calls)
	}
}

// --- duplicate operation ---------------------------------------------------------

func cloneAgent(t *testing.T, cfg string) (*Agent, *fakeST) {
	a, f := newAgent(t, cfg, "a", "ME")
	f.devices = map[string]jsonx.Map{"ME": {}, "PEER": {"paused": false}}
	return a, f
}

func writeNode(t *testing.T, cfg, inst string, when time.Time, fn string, started *time.Time) {
	d := filepath.Join(cfg, "mesh", "nodes")
	_ = os.MkdirAll(d, 0o755)
	n := jsonx.Map{"id": "ME", "instance": inst, "heartbeat": model.ISO(when)}
	if started != nil {
		n["started"] = model.ISO(*started)
	}
	b, _ := jsonx.Marshal(n)
	if err := os.WriteFile(filepath.Join(d, fn), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func twoWrites(t *testing.T, cfg string, started time.Time) {
	for _, sec := range []int{1, 11} {
		writeNode(t, cfg, "other", model.Now().Add(time.Duration(sec)*time.Second),
			fmt.Sprintf("ME%d.json", sec), &started)
	}
}

func TestOwnAndOldWritesAreNoClone(t *testing.T) {
	cfg := t.TempDir()
	a, _ := cloneAgent(t, cfg)
	writeNode(t, cfg, a.instance, model.Now(), "ME.json", nil)
	a.CheckClone()
	writeNode(t, cfg, "oldprocess", model.Now().Add(-5*time.Minute), "ME.json", nil) // before my start
	a.CheckClone()
	if a.Clone != nil {
		t.Fatal(a.Clone)
	}
}

func TestSecondLiveWriterIsDetectedAndHeld(t *testing.T) {
	cfg := t.TempDir()
	a, f := cloneAgent(t, cfg)
	writeNode(t, cfg, "other", model.Now().Add(time.Second), "ME.json", nil)
	a.CheckClone()
	if a.Clone != nil { // a single heartbeat is not enough
		t.Fatal(a.Clone)
	}
	writeNode(t, cfg, "other", model.Now().Add(11*time.Second),
		"ME.sync-conflict-20261202-120000-ABCDEFG.json", nil) // conflict copies too
	a.CheckClone()
	if a.Clone == nil || !reflect.DeepEqual(a.Clone.Other, []string{"other"}) || f.pauseAll != 1 {
		t.Fatal(a.Clone, f.pauseAll)
	}
	b, _ := cloneAgent(t, cfg) // survives a restart
	if b.Clone == nil {
		t.Fatal("forgotten after restart")
	}
}

func TestKeepResolvesAndOldFilesDoNotRetrigger(t *testing.T) {
	cfg := t.TempDir()
	a, f := cloneAgent(t, cfg)
	writeNode(t, cfg, "other", model.Now().Add(time.Second), "ME1.json", nil)
	writeNode(t, cfg, "other", model.Now().Add(11*time.Second), "ME2.json", nil)
	a.CheckClone()
	if a.Clone == nil {
		t.Fatal("not detected")
	}
	real := model.Now
	model.Now = func() time.Time { return real().Add(30 * time.Second) }
	err := a.CloneKeep()
	model.Now = real
	if err != nil || f.resumeAll != 1 {
		t.Fatal(err, f.resumeAll)
	}
	a.CheckClone()
	if a.Clone != nil || LoadState(a.S).Clone != nil {
		t.Fatal(a.Clone)
	}
}

func TestResetNeedsDetectedCloneAndOwnSyncthing(t *testing.T) {
	a, _ := cloneAgent(t, t.TempDir())
	if a.CloneReset() == nil {
		t.Fatal("without duplicate")
	}
	a.Clone = &Clone{Since: model.ISO(model.Now()), Other: []string{"x"}}
	if a.CloneReset() == nil { // Syncthing not started by MeshDisk
		t.Fatal("without own Syncthing")
	}
}

func TestPeerFlippingBetweenInstancesIsReported(t *testing.T) {
	a, _ := cloneAgent(t, t.TempDir())
	nodes := func(inst string) model.Nodes {
		return model.Nodes{"P": {ID: "P", Name: "bernd", Instance: inst}}
	}
	if a.DoubledPeers(nodes("x")) != nil || a.DoubledPeers(nodes("y")) != nil { // restart: normal
		t.Fatal("reported too early")
	}
	if got := a.DoubledPeers(nodes("x")); len(got) != 1 || !strings.Contains(got[0], "bernd") {
		t.Fatal(got)
	}
}

func TestRunningOneStaysNewcomerBecomesOwnDevice(t *testing.T) {
	cfg := t.TempDir()
	a, f := cloneAgent(t, cfg)
	a.StProcess = &Process{}
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	twoWrites(t, cfg, a.started.Add(5*time.Minute)) // started later
	a.CheckClone()
	if a.Clone != nil || called != 0 || f.pauseAll != 0 { // I ran first: original, carry on
		t.Fatal(a.Clone, called)
	}
	b, _ := cloneAgent(t, cfg)
	b.StProcess = &Process{}
	b.BecomeAccountDevice = func() { called++ }
	twoWrites(t, cfg, b.started.Add(-72*time.Hour)) // running for days
	b.CheckClone()
	if called != 1 || b.Clone == nil || !b.Clone.Auto {
		t.Fatal(called, b.Clone)
	}
}

func TestStartedTogetherPausesAndAsks(t *testing.T) {
	cfg := t.TempDir()
	a, f := cloneAgent(t, cfg)
	a.StProcess = &Process{}
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	twoWrites(t, cfg, a.started.Add(3*time.Second))
	a.CheckClone()
	if called != 0 || f.pauseAll != 1 {
		t.Fatal(called, f.pauseAll)
	}
}

func TestPrepareAccountDeviceMovesNothingOutAndResetsContents(t *testing.T) {
	cfg := t.TempDir()
	a, _ := cloneAgent(t, cfg)
	if _, err := a.Prefs.Update(jsonx.Map{"keep_days": 14}, nil); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(cfg, "syncthing"), 0o755)
	_ = os.WriteFile(filepath.Join(cfg, "syncthing", "cert.pem"), nil, 0o644)
	key := a.S.RecoveryKey
	p := a.Prefs.Get()
	p.Sources = []prefs.Source{{Path: "/x"}}
	name, archive, err := PrepareAccountDevice(a.S, p, "OLDID", []string{"a-2", "bernd"})
	if err != nil || name != "a-3" {
		t.Fatal(name, err)
	}
	if _, err := os.Stat(filepath.Join(archive, "syncthing", "cert.pem")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "syncthing")); err == nil { // new ID
		t.Fatal("old Syncthing folder still there")
	}
	st := LoadState(a.S)
	if st.Name != "a-3" || !st.Setup() || st.Bootstrap[0].ID != "OLDID" || st.CopiedFrom.Name != "a" {
		t.Fatal(st)
	}
	sec := a.S.ReadSecrets()
	if sec.RecoveryKey != key || !sec.Confirmed() {
		t.Fatal(sec)
	}
	var np prefs.Data
	_ = jsonx.ReadFile(filepath.Join(cfg, "settings.json"), &np)
	if len(np.Sources) != 0 || np.KeepDays != 14 || np.DonateGB != 0 {
		t.Fatal(np)
	}
	for _, x := range np.Storages {
		if x.OfferedGB != 0 {
			t.Fatal(np.Storages)
		}
	}
}

func TestNextFreeName(t *testing.T) {
	if n := NextFreeName("emil", []string{"emil"}); n != "emil-2" {
		t.Fatal(n)
	}
	if n := NextFreeName("emil-2", []string{"emil", "emil-2"}); n != "emil-3" {
		t.Fatal(n)
	}
	if n := NextFreeName(strings.Repeat("x", 24), nil); len(n) > 24 {
		t.Fatal(n)
	}
}

func TestAccountDeviceIsInvitedOnlyWithValidProof(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(nil)
	good, bad := strings.Repeat("N", 56), strings.Repeat("F", 56)
	proof := accountTag + config.CompactKey(config.AccountPublicKey(a.S.RecoveryKey)) + "." +
		config.AccountSign(a.S.RecoveryKey, good) + "]"
	f.pendingDevices = map[string]jsonx.Map{
		good:                    {"name": "a-2 " + proof},
		bad:                     {"name": "x " + proof}, // signature of another device
		strings.Repeat("O", 56): {"name": "irgendwer"}}
	a.AcceptPendingDevices(model.Nodes{}, nil)
	inv := a.Mesh.ReadInvites()
	if len(inv) != 1 || inv[good].Name != "a-2" {
		t.Fatal(inv)
	}
}

// Any member admits a device of an account in the group – no recovery key, no invitation.
// The device of an account that is not in the group stays out.
func TestMemberAdmitsDeviceOfAnotherAccount(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "carla", "ME")
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(nil)
	const annaKey, evilKey = "ANNA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH", "EVIL-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"
	annaPC, annaNew, stranger := strings.Repeat("P", 56), strings.Repeat("N", 56), strings.Repeat("S", 56)
	nodes := model.Nodes{annaPC: {ID: annaPC, Name: "anna", Account: config.AccountID(annaKey),
		AccountKey: config.AccountPublicKey(annaKey), AccountSig: config.AccountSign(annaKey, annaPC)}}
	tag := func(key, dev string) string {
		return accountTag + config.CompactKey(config.AccountPublicKey(key)) + "." + config.AccountSign(key, dev) + "]"
	}
	f.pendingDevices = map[string]jsonx.Map{
		annaNew:  {"name": "anna-neu " + tag(annaKey, annaNew)},
		stranger: {"name": "evil " + tag(evilKey, stranger)}}
	a.AcceptPendingDevices(nodes, nil)
	inv := a.Mesh.ReadInvites()
	if len(inv) != 1 || inv[annaNew].Name != "anna-neu" {
		t.Fatal(inv)
	}
	// removed for good stays out, signature or not
	_ = a.Mesh.WriteRemoval(annaNew, annaPC, "anna-neu")
	a.Mesh.Trust.Data.Removed[annaNew] = jsonx.Map{"removed": true}
	_ = os.Remove(filepath.Join(a.S.MeshDir(), "invites", annaNew+".json"))
	a.AcceptPendingDevices(nodes, nil)
	if _, ok := a.Mesh.ReadInvites()[annaNew]; ok {
		t.Fatal("removed device admitted again")
	}
}

func TestNewDeviceAdvertisesProofUntilJoined(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	f.devices = map[string]jsonx.Map{"ME": {"name": "x"}}
	state := State{AccountJoin: true}
	_ = SaveState(a.S, state)
	a.AdvertiseJoin(state, model.Nodes{}, nil)
	if n := jsonx.Str(f.patchedDevices[len(f.patchedDevices)-1]["name"]); !strings.Contains(n, "[meshdisk-account:") {
		t.Fatal(n)
	}
	f.devices["ME"]["name"] = jsonx.Str(f.patchedDevices[len(f.patchedDevices)-1]["name"])
	a.AdvertiseJoin(state, model.Nodes{"ME": {}, "P": {}}, nil)
	if n := jsonx.Str(f.patchedDevices[len(f.patchedDevices)-1]["name"]); n != "a" {
		t.Fatal(n)
	}
	if LoadState(a.S).AccountJoin {
		t.Fatal("flag not cleared")
	}
}

func helloLogs(start time.Time, peers []string, n int, step time.Duration) []jsonx.Map {
	var out []jsonx.Map
	for i := 0; i < n; i++ {
		for _, p := range peers {
			when := start.Add(10*time.Second + time.Duration(i)*step)
			out = append(out, jsonx.Map{"when": when.Format("2006-01-02T15:04:05.000000123Z07:00"),
				"message": "Failed to exchange Hello messages (device=" + p + " address=x error=EOF)"})
		}
	}
	return out
}

// admitted: this device was already admitted – the member list contains another device.
func admitted(t *testing.T, a *Agent) {
	_ = a.Mesh.EnsureLayout()
	if err := a.Mesh.WriteNodeMap(jsonx.Map{"id": "BBBBBBBX", "name": "b"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.ReadNodes()["BBBBBBBX"]; !ok {
		t.Fatal("member not readable")
	}
}

func TestRejectedWhileJoiningIsNoCopy(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir()) // not admitted yet: the inviter rejects until it admits me
	a.StProcess = &Process{}
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	f.devices = map[string]jsonx.Map{"ME": {}, "BBBBBBBX": {}}
	f.logs = helloLogs(a.started, []string{"BBBBBBB"}, 5, time.Minute)
	a.CheckRejected()
	if called != 0 || a.Clone != nil {
		t.Fatal(called, a.Clone)
	}
}

func TestEnsureLayoutRestoresFolderMarker(t *testing.T) {
	a, _ := cloneAgent(t, t.TempDir())
	_ = a.Mesh.EnsureLayout()
	_ = os.RemoveAll(filepath.Join(a.S.MeshDir(), ".stfolder"))
	_ = a.Mesh.EnsureLayout()
	if fi, err := os.Stat(filepath.Join(a.S.MeshDir(), ".stfolder")); err != nil || !fi.IsDir() {
		t.Fatal("marker not restored", err)
	}
}

func TestRejectedByEveryoneMeansCopy(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	admitted(t, a)
	a.StProcess = &Process{}
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	f.devices = map[string]jsonx.Map{"ME": {}, "BBBBBBBX": {}, "CCCCCCCX": {}, "DDDDDDDX": {}}
	f.logs = helloLogs(a.started, []string{"BBBBBBB"}, 3, time.Minute)
	a.CheckRejected()
	if called != 0 { // only one rejects: not yet
		t.Fatal(called)
	}
	a.rejected = map[string]map[int64]bool{}
	f.logs = helloLogs(a.started, []string{"BBBBBBB", "CCCCCCC"}, 2, time.Minute)
	a.CheckRejected()
	if called != 0 { // too short / too few attempts
		t.Fatal(called)
	}
	f.logs = helloLogs(a.started, []string{"BBBBBBB", "CCCCCCC"}, 3, time.Minute)
	a.CheckRejected()
	if called != 1 || a.Clone == nil || !a.Clone.Auto {
		t.Fatal(called, a.Clone)
	}
}

func TestConnectedOnceIsNeverACopy(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	admitted(t, a)
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	a.everConnected = true
	f.devices = map[string]jsonx.Map{"ME": {}, "BBBBBBBX": {}}
	f.logs = helloLogs(a.started, []string{"BBBBBBB"}, 5, time.Minute)
	a.CheckRejected()
	if called != 0 {
		t.Fatal(called)
	}
}

func TestOldRejectionsBeforeStartDoNotCount(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	admitted(t, a)
	called := 0
	a.BecomeAccountDevice = func() { called++ }
	f.devices = map[string]jsonx.Map{"ME": {}, "BBBBBBBX": {}}
	f.logs = helloLogs(a.started, []string{"BBBBBBB"}, 5, -time.Minute)[1:] // everything before the start
	a.CheckRejected()
	if called != 0 {
		t.Fatal(called)
	}
}

// --- invite code -----------------------------------------------------------------

func TestCodeLetsNewDeviceInOnce(t *testing.T) {
	root := t.TempDir()
	member, mf := newAgent(t, filepath.Join(root, "anna"), "anna", strings.Repeat("A", 56))
	nw, nf := newAgent(t, filepath.Join(root, "new"), "new", strings.Repeat("N", 56))
	if _, err := member.CreateInviteCode("bernd", ""); err == nil || member.Mesh.HasGroup() {
		t.Fatal("founded without a group name")
	}
	r, err := member.CreateInviteCode("bernd", "Family")
	if err != nil || !strings.HasPrefix(jsonx.Str(r["code"]), "meshdisk:") || !member.Mesh.HasGroup() ||
		member.Mesh.ReadGroup().Name != "Family" || !member.Founder() {
		t.Fatal(r, err) // the first invitation founds
	}
	if err := nw.Join(jsonx.Str(r["code"]), ""); err != nil { // only the code goes from anna to the new device
		t.Fatal(err)
	}
	st := LoadState(nw.S)
	if st.Bootstrap[0].ID != strings.Repeat("A", 56) {
		t.Fatal(st)
	}
	nf.devices = map[string]jsonx.Map{strings.Repeat("N", 56): {"name": "new"}}
	nw.AdvertiseJoin(st, model.Nodes{}, nil)
	advertised := jsonx.Str(nf.patchedDevices[len(nf.patchedDevices)-1]["name"])
	if !strings.Contains(advertised, "[meshdisk-invite:") {
		t.Fatal(advertised)
	}
	mf.pendingDevices = map[string]jsonx.Map{strings.Repeat("N", 56): {"name": advertised},
		strings.Repeat("F", 56): {"name": advertised}} // foreign ID
	member.AcceptPendingDevices(model.Nodes{}, nil)
	inv := member.Mesh.ReadInvites()
	if len(inv) != 1 || inv[strings.Repeat("N", 56)].Name != "bernd" { // name from the code
		t.Fatal(inv)
	}
	if len(LoadState(member.S).InviteCodes) != 0 { // valid only once
		t.Fatal(LoadState(member.S).InviteCodes)
	}
}

func TestExpiredOrBadCode(t *testing.T) {
	member, mf := newAgent(t, t.TempDir(), "anna", strings.Repeat("A", 56))
	if _, err := member.CreateInviteCode("", "Family"); err != nil {
		t.Fatal(err)
	}
	r, _ := member.CreateInviteCode("", "")
	_, secret, err := ParseInviteCode(jsonx.Str(r["code"]))
	if err != nil {
		t.Fatal(err)
	}
	real := model.Now
	model.Now = func() time.Time { return real().Add(8 * 24 * time.Hour) }
	mf.pendingDevices = map[string]jsonx.Map{strings.Repeat("N", 56): {"name": "x " + inviteTag +
		config.CompactKey(config.InvitePublicKey(secret)) + "." + config.InviteSign(secret, strings.Repeat("N", 56)) + "]"}}
	member.AcceptPendingDevices(model.Nodes{}, nil)
	model.Now = real
	if len(member.Mesh.ReadInvites()) != 0 {
		t.Fatal("expired code accepted")
	}
	if member.Join("meshdisk:kaputt", "") == nil {
		t.Fatal("broken code accepted")
	}
}

// --- status, setup, founding -----------------------------------------------------

func TestSnapshotShowsSavedPrefs(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	_ = os.MkdirAll(a.S.HoldDir, 0o755)
	if _, err := a.Prefs.Update(jsonx.Map{"storages": []any{jsonx.Map{"path": a.S.HoldDir,
		"offered_gb": 0.5}}}, nil); err != nil {
		t.Fatal(err)
	}
	a.SetSnapshotForTest(jsonx.Map{"prefs": jsonx.Map{"storages": []any{jsonx.Map{"path": a.S.HoldDir,
		"offered_gb": 0.1}}}, "storages": []any{jsonx.Map{"path": a.S.HoldDir, "offered_gb": 0.1,
		"free_gb": 9}}})
	snap := a.Snapshot()
	sto := snap["storages"].([]any)[0].(jsonx.Map)
	if sto["offered_gb"] != 0.5 || jsonx.Str(sto["free_gb"]) != "9" {
		t.Fatal(sto)
	}
}

func TestFreshContainerRunsWizard(t *testing.T) {
	cfg := t.TempDir()
	a, _ := newAgent(t, cfg, "a", "ME")
	if LoadState(a.S).Setup() {
		t.Fatal("new, but set up")
	}
	b, _ := newAgent(t, cfg, "a", "ME") // restart: key not confirmed yet
	if LoadState(b.S).Setup() {
		t.Fatal("restart skips the wizard")
	}
}

func TestRestartAfterKeyStoredSkipsWizard(t *testing.T) {
	cfg := t.TempDir()
	a, _ := newAgent(t, cfg, "a", "ME")
	_ = a.ConfirmRecovery()
	b, _ := newAgent(t, cfg, "a", "ME")
	if !LoadState(b.S).Setup() {
		t.Fatal("wizard despite the key")
	}
}

func TestFounderOnlyFromEnvFlag(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.S.Founder = true
	b, _ := newAgent(t, t.TempDir(), "b", "ME")
	if !a.Founder() || b.Founder() {
		t.Fatal(a.Founder(), b.Founder())
	}
}

func TestFoundInWizard(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	if err := a.FoundGroup("  The   Millers "); err != nil {
		t.Fatal(err)
	}
	if !a.Founder() || a.Mesh.ReadGroup().Name != "The Millers" {
		t.Fatal(a.Mesh.ReadGroup())
	}
	if a.FoundGroup("") == nil {
		t.Fatal("empty name")
	}
}

func TestFirstInviteFounds(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	if a.Mesh.HasGroup() {
		t.Fatal("group already exists")
	}
	_ = a.Invite(strings.Repeat("B", 56), "bernd", "")
	if !a.Founder() || !a.Mesh.HasGroup() {
		t.Fatal("not founded")
	}
}

func TestJoinerDoesNotFoundByInviting(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	_ = a.Join(strings.Repeat("C", 56), "")
	_ = a.Invite(strings.Repeat("B", 56), "bernd", "") // e.g. a second own device
	if a.Founder() {
		t.Fatal("joining device founds")
	}
}

// --- shares ----------------------------------------------------------------------

const shareFID = prefs.SharePrefix + "0123456789abcdef"
const phone = "TABLETD-EVICEX2-YZ23456-7ABCDEC-FGHIJKL-MNOPQRO-STUVWXY-Z23456S"

type shareRig struct {
	a      *Agent
	f      *fakeST
	src    string
	photos string
	nodes  model.Nodes
}

func newShareRig(t *testing.T) *shareRig {
	cfg := t.TempDir()
	a, f := newAgent(t, cfg, "nas", "NAS")
	r := &shareRig{a: a, f: f, src: filepath.Join(cfg, "sources")}
	r.photos = filepath.Join(r.src, "Photos")
	_ = os.MkdirAll(r.photos, 0o755)
	withSources(a, r.src)
	f.pendingFolders = map[string]jsonx.Map{shareFID: {"offeredBy": jsonx.Map{"PC": jsonx.Map{"label": "Photos"}}}}
	r.nodes = model.Nodes{"NAS": {ID: "NAS", Name: "nas"},
		"PC":       {ID: "PC", Name: "pc", Shares: map[string]model.ShareEntry{shareFID: {Devices: []string{"NAS"}}}},
		"STRANGER": {ID: "STRANGER", Name: "stranger", Shares: map[string]model.ShareEntry{prefs.SharePrefix + strings.Repeat("f", 16): {Devices: []string{"NAS"}}}}}
	a.SiblingsFn = func(model.Nodes) []string { return []string{"PC"} }
	a.ReadNodes = func() model.Nodes { return r.nodes }
	a.ReadInvites = func() map[string]model.Invite { return nil }
	return r
}

func TestShareOnlyWithOwnDevices(t *testing.T) {
	r := newShareRig(t)
	a := r.a
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": r.photos,
		"share": []any{"STRANGER"}}}}); err == nil {
		t.Fatal("foreign device accepted")
	}
	if err := a.ShareDeviceAdd(phone, "Tablet"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": r.photos,
		"share": []any{"PC", phone}}}}); err != nil {
		t.Fatal(err)
	}
	// the share runs in the backed-up folder itself
	own := a.PlanOwnRepos(nil)
	if len(own) != 1 {
		t.Fatal(own)
	}
	var fid string
	for k, s := range own {
		fid = k
		if s.Path != r.photos || s.Label != "Photos" || s.Type != "sendreceive" ||
			!reflect.DeepEqual(s.Plain, []string{"PC", phone}) {
			t.Fatal(s)
		}
	}
	if a.ShareFID(a.Prefs.Get().Sources[0]) != fid {
		t.Fatal("share in a separate folder")
	}
	// the group only learns about account devices, not about the device with Syncthing only
	pub := a.PublishedShares()
	if !reflect.DeepEqual(pub[fid].Devices, []string{"PC"}) {
		t.Fatal(pub)
	}
	// name readable only for devices of the account, bound to the folder ID
	key := realtime.AccountNameKey(a.S.RecoveryKey)
	if strings.Contains(pub[fid].Name, "Photos") || realtime.OpenName(pub[fid].Name, fid, key) != "Photos" ||
		realtime.OpenName(pub[fid].Name, "other-id", key) != "" ||
		realtime.OpenName(pub[fid].Name, fid, realtime.AccountNameKey("x")) != "" {
		t.Fatal(pub[fid])
	}
}

func TestDeviceIDChecks(t *testing.T) {
	r := newShareRig(t)
	for _, bad := range []string{"", "kurz", strings.Repeat("ABCDEF1-", 7) + "ABCDEF1",
		strings.Repeat("ABCDEFG-", 7) + "ABCDEFG"} {
		if r.a.ShareDeviceAdd(bad, "x") == nil {
			t.Fatal(bad)
		}
	}
	if r.a.ShareDeviceAdd(phone, "") == nil {
		t.Fatal("without name")
	}
	r.nodes[phone] = model.Node{ID: phone, Name: "someone"} // member of another account
	if r.a.ShareDeviceAdd(phone, "Tablet") == nil {
		t.Fatal("foreign member accepted")
	}
}

func TestDeviceThatJoinsOtherAccountIsBlocked(t *testing.T) {
	r := newShareRig(t)
	_ = r.a.ShareDeviceAdd(phone, "Tablet")
	if _, err := r.a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": r.photos,
		"share": []any{phone}}}}); err != nil {
		t.Fatal(err)
	}
	if !contains(r.a.ShareAllowed(r.nodes), phone) {
		t.Fatal("own device not allowed")
	}
	r.nodes[phone] = model.Node{ID: phone, Name: "someone"}
	// the reconciliation only shares in plain text with allowed devices (OwnDevices)
	if contains(r.a.ShareAllowed(r.nodes), phone) {
		t.Fatal("device of another account still allowed")
	}
}

func TestOfferAcceptAndLeave(t *testing.T) {
	r := newShareRig(t)
	offers := r.a.ShareOffers(r.nodes)
	if len(offers) != 1 || offers[0].ID != shareFID || offers[0].Label != "Photos" ||
		!reflect.DeepEqual(offers[0].From, []string{"pc"}) { // nothing from the foreign account
		t.Fatal(offers)
	}
	target := filepath.Join(r.src, "Photos-from-PC")
	if err := r.a.ShareAccept(shareFID, target); err != nil {
		t.Fatal(err)
	}
	if len(r.a.ShareOffers(r.nodes)) != 0 {
		t.Fatal("still offered")
	}
	s := r.a.ShareSpecs(r.nodes)[shareFID]
	if s.Path != target || s.Label != "Photos" || s.Type != "sendreceive" ||
		!reflect.DeepEqual(s.Devices, []string{"PC"}) {
		t.Fatal(s)
	}
	f := filepath.Join(target, "image.jpg")
	_ = os.WriteFile(f, nil, 0o644)
	if err := r.a.ShareLeave(shareFID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil || len(r.a.ShareSpecs(r.nodes)) != 0 {
		t.Fatal("file gone or share still there")
	}
}

func TestConflictsFound(t *testing.T) {
	r := newShareRig(t)
	for _, fn := range []string{"letter.txt", "letter.sync-conflict-20261204-101010-ABCDEFG.txt"} {
		_ = os.WriteFile(filepath.Join(r.photos, fn), nil, 0o644)
	}
	got := r.a.ShareConflicts(shareFID, r.photos, "")
	if !reflect.DeepEqual(got, []string{"letter.sync-conflict-20261204-101010-ABCDEFG.txt"}) {
		t.Fatal(got)
	}
}

// --- real-time -------------------------------------------------------------------

func rtRig(t *testing.T) (*Agent, string) {
	cfg := t.TempDir()
	a, _ := newAgent(t, cfg, "anna", "ANNA")
	src := filepath.Join(cfg, "sources")
	photos := filepath.Join(src, "Photos")
	_ = os.MkdirAll(photos, 0o755)
	withSources(a, src)
	a.SiblingsFn = func(model.Nodes) []string { return nil }
	a.ReadNodes = func() model.Nodes {
		return model.Nodes{"ANNA": {ID: "ANNA", Name: "anna"}, "CARLA": {ID: "CARLA", Name: "carla"}}
	}
	a.ReadInvites = func() map[string]model.Invite { return nil }
	return a, photos
}

func TestNewFolderIsSharedDirectly(t *testing.T) {
	a, photos := rtRig(t)
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "copies": 1}}}); err != nil {
		t.Fatal(err)
	}
	own := a.OwnRepos()
	if len(own) != 1 {
		t.Fatal(own)
	}
	var fid string
	for k := range own {
		fid = k
		if !strings.HasPrefix(fid, "md-repo-anna-") {
			t.Fatal(fid)
		}
	}
	info := a.PlanOwnRepos(nil)[fid]
	if info.Path != photos || info.Type != "sendonly" {
		t.Fatal(info)
	}
	if r := a.Report(nil).Repos[fid]; r.Mode != model.Realtime || r.KeepDays != 30 {
		t.Fatal(r) // holders keep versions only for folders marked like this
	}
}

func TestVersionsListingDecryptedAndForgedEntriesDropped(t *testing.T) {
	a, photos := rtRig(t)
	_, _ = a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": photos, "copies": 1}}})
	var fid string
	for k := range a.OwnRepos() {
		fid = k
	}
	enc := realtime.EncryptName("2026/holiday.jpg", realtime.FolderKey(fid, a.S.StPassword))
	a.ReadVersions = func(string) map[string]mesh.VersionsDoc {
		return map[string]mesh.VersionsDoc{"CARLA": {Items: [][]any{
			{enc, "20261205-195346", 400}, {"A.syncthing-enc/XX/GEFAELSCHT", "20261205-195346", 1}}}}
	}
	r, err := a.RTVersions(fid)
	if err != nil {
		t.Fatal(err)
	}
	var files []struct {
		Path     string `json:"path"`
		Deleted  bool   `json:"deleted"`
		Versions []struct {
			Tag  string `json:"tag"`
			Time string `json:"time"`
		} `json:"versions"`
	}
	_ = jsonx.Convert(r["files"], &files)
	if len(files) != 1 || files[0].Path != "2026/holiday.jpg" || !files[0].Deleted ||
		len(files[0].Versions) != 1 || files[0].Versions[0].Tag != "20261205-195346" ||
		files[0].Versions[0].Time != "2026-12-05T19:53:46" {
		t.Fatal(files)
	}
}

// --- switching groups --------------------------------------------------------------

func TestJoinWhileInGroupSwitches(t *testing.T) {
	cfg := t.TempDir()
	a, f := newAgent(t, cfg, "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}, "OLD": {ID: "OLD", Name: "old"}} }
	a.ReadInvites = func() map[string]model.Invite { return nil }
	var removals []string
	a.WriteRemoval = func(id, by, name string) error { removals = append(removals, id+"/"+by); return nil }
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(jsonx.Map{"name": "Old group"})
	st := LoadState(a.S)
	st.Founder, st.Excluded = true, map[string]string{"X": "x"}
	_ = SaveState(a.S, st)
	newID := strings.Repeat("N", 56)
	if err := a.Join(newID, "tcp://new:22000"); err != nil {
		t.Fatal(err)
	}
	st = LoadState(a.S)
	if st.Switching == nil || st.Switching.ID != newID || st.Switching.From != "Old group" ||
		!reflect.DeepEqual(removals, []string{"ME/ME"}) || len(st.Bootstrap) != 0 {
		t.Fatal(st.Switching, removals, st.Bootstrap)
	}
	if !a.switchReady(st.Switching) { // nobody connected: right away
		t.Fatal("not ready")
	}
	a.Mesh.Trust.Data.Removed["ME"] = jsonx.Map{"removed": true} // my removal from the old group
	a.finishSwitch(st)
	if len(a.Mesh.Removed()) != 0 {
		t.Fatal("still removed")
	}
	st = LoadState(a.S)
	if st.Switching != nil || st.Founder || a.Founder() || len(st.Excluded) != 0 ||
		!reflect.DeepEqual(st.Bootstrap, []reconcile.Bootstrap{{ID: newID, Address: "tcp://new:22000"}}) {
		t.Fatal(st)
	}
	if !reflect.DeepEqual(f.deletedDevices, []string{"OLD"}) || a.Mesh.HasGroup() {
		t.Fatal(f.deletedDevices, a.Mesh.HasGroup())
	}
	if _, err := os.Stat(filepath.Join(a.S.MeshDir(), "nodes")); err != nil {
		t.Fatal("group folder not recreated")
	}
}

func TestJoinWhileAloneDoesNotSwitch(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}} }
	a.WriteRemoval = func(id, by, name string) error { t.Fatal("removal written"); return nil }
	if err := a.Join(strings.Repeat("N", 56), ""); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(a.S); st.Switching != nil || len(st.Bootstrap) != 1 {
		t.Fatal(st)
	}
	if a.Join("ME", "") == nil {
		t.Fatal("own ID accepted")
	}
}

// Disconnect only once an old member has the removal (or nobody is connected, or after 2 min).
func TestSwitchWaitsForRemovalAtOldMember(t *testing.T) {
	a, f := newAgent(t, t.TempDir(), "a", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{"ME": {ID: "ME"}, "OLD": {ID: "OLD"}} }
	sw := &Switching{Since: model.ISO(model.Now())}
	f.connections = map[string]jsonx.Map{"OLD": {"connected": true}}
	f.file = jsonx.Map{"availability": []any{jsonx.Map{"id": "ME"}}}
	if a.switchReady(sw) {
		t.Fatal("ready although only I have the removal")
	}
	f.file = jsonx.Map{"availability": []any{jsonx.Map{"id": "ME"}, jsonx.Map{"id": "OLD"}}}
	if !a.switchReady(sw) {
		t.Fatal("not ready although OLD has it")
	}
	f.file, f.connections = nil, nil
	if !a.switchReady(sw) {
		t.Fatal("nobody connected: must not wait")
	}
	f.connections = map[string]jsonx.Map{"OLD": {"connected": true}}
	sw.Since = model.ISO(model.Now().Add(-3 * time.Minute))
	if !a.switchReady(sw) {
		t.Fatal("no timeout")
	}
}

func TestLeaveWithoutWaiting(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	if a.Leave() == nil {
		t.Fatal("left although in no group")
	}
	admitted(t, a)
	if err := a.Leave(); err != nil {
		t.Fatal(err)
	}
	st := LoadState(a.S)
	if st.Switching == nil || st.Switching.ID != "" {
		t.Fatal(st.Switching)
	}
	f.connections = map[string]jsonx.Map{"BBBBBBBX": {"connected": true}}
	if a.switchReady(st.Switching) { // a member is connected and has no removal yet: wait …
		t.Fatal("ready right away")
	}
	st.Switching.Since = model.ISO(model.Now().Add(-switchWait - time.Second))
	if !a.switchReady(st.Switching) { // … but at most switchWait (10 s)
		t.Fatal("waits longer than switchWait")
	}
}

func TestUsedCodeIsReportedAndRejoinDoesNotLeave(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	inviter := strings.Repeat("B", 56)
	if err := a.Join(inviter, ""); err != nil {
		t.Fatal(err)
	}
	a.started = model.Now().Add(-10 * time.Minute) // the join was a while ago …
	st := LoadState(a.S)
	st.JoinRequested = model.ISO(model.Now().Add(-5 * time.Minute))
	_ = SaveState(a.S, st)
	f.devices = map[string]jsonx.Map{"ME": {}, inviter: {}}
	a.everConnected = true // the connection comes about, then the inviter closes it
	f.logs = nil
	for i := 0; i < 3; i++ {
		f.logs = append(f.logs, jsonx.Map{"when": model.Now().Add(-4*time.Minute + time.Duration(i)*15*time.Second).Format(time.RFC3339Nano),
			"message": `Lost device connection (kind=primary device=BBBBBBB connection="x" error="reading length: Application error 0x0 (remote): closing" log.pkg=model)`})
	}
	a.CheckRejected()
	if a.JoinRejectedWarning() == "" {
		t.Fatal("no warning although the inviter rejects the join")
	}
	if a.Clone != nil {
		t.Fatal("joining device taken for a copy")
	}
	other := strings.Repeat("C", 56)
	if err := a.Join(other, ""); err != nil { // a new code: replaces the pending join, no leaving
		t.Fatal(err)
	}
	st = LoadState(a.S)
	if st.Switching != nil || len(st.Bootstrap) != 2 || st.Bootstrap[1].ID != other {
		t.Fatal(st.Switching, st.Bootstrap)
	}
	if a.JoinRejectedWarning() != "" { // rejections of the old code do not count for the new one
		t.Fatal("old rejections still reported")
	}
}

func TestJoinProgressAndCancel(t *testing.T) {
	a, f := cloneAgent(t, t.TempDir())
	if a.joinStatus(a.ReadNodes(), LoadState(a.S), nil) != nil {
		t.Fatal("progress without a join")
	}
	if err := a.CancelJoin(); err == nil {
		t.Fatal("cancelled a join that does not exist")
	}
	inviter := strings.Repeat("B", 56)
	if err := a.Join(inviter, ""); err != nil {
		t.Fatal(err)
	}
	j := a.joinStatus(a.ReadNodes(), LoadState(a.S), map[string]bool{})
	if j == nil || j["phase"] != "connecting" || j["since"] == "" {
		t.Fatal(j)
	}
	j = a.joinStatus(a.ReadNodes(), LoadState(a.S), map[string]bool{inviter: true})
	if j == nil || j["phase"] != "admitting" {
		t.Fatal(j)
	}
	if err := a.CancelJoin(); err != nil {
		t.Fatal(err)
	}
	st := LoadState(a.S)
	if len(st.Bootstrap) != 0 || st.JoinCode != "" || st.JoinRequested != "" || st.Switching != nil {
		t.Fatal(st)
	}
	if !slices.Contains(f.deletedDevices, inviter) {
		t.Fatal("inviter still configured in Syncthing")
	}
	if a.joinStatus(a.ReadNodes(), st, nil) != nil {
		t.Fatal("progress after cancelling")
	}
}

// Every step can be skipped: setup finishes without confirming the recovery key, which then
// stays unconfirmed (the web UI keeps reminding).
func TestFinishSetupWithoutRecoveryConfirmation(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "A", "AAA")
	if a.S.ReadSecrets().Confirmed() {
		t.Fatal("a new device starts with an unconfirmed recovery key")
	}
	if err := a.FinishSetup(); err != nil {
		t.Fatalf("FinishSetup without confirmation: %v", err)
	}
	if !LoadState(a.S).Setup() {
		t.Fatal("setup not marked as done")
	}
	if a.S.ReadSecrets().Confirmed() {
		t.Fatal("finishing the setup must not confirm the recovery key")
	}
}

// Every backed-up folder is offered to the devices of the account without any setting; it is
// shared with a device once that device accepted it, and no longer when it stops.
func TestFolderOfferedToAccountAndSharedOnSubscription(t *testing.T) {
	r := newShareRig(t)
	a := r.a
	if _, err := a.UpdatePrefs(jsonx.Map{"sources": []any{jsonx.Map{"path": r.photos}}}); err != nil {
		t.Fatal(err)
	}
	fid := a.ShareFID(a.Prefs.Get().Sources[0])
	if e, ok := a.PublishedShares()[fid]; !ok || !reflect.DeepEqual(e.Devices, []string{"PC"}) || e.Name == "" {
		t.Fatalf("not offered: %+v", e)
	}
	if own := a.PlanOwnRepos(nil)[fid]; len(own.Plain) != 0 || own.Type != "sendonly" {
		t.Fatalf("shared before anyone accepted: %+v", own)
	}
	// PC accepts: it lists the folder among its shares
	pc := r.nodes["PC"]
	pc.Shares = map[string]model.ShareEntry{fid: {Devices: []string{}}}
	r.nodes["PC"] = pc
	if own := a.PlanOwnRepos(nil)[fid]; !reflect.DeepEqual(own.Plain, []string{"PC"}) || own.Type != "sendreceive" {
		t.Fatalf("not shared after accepting: %+v", own)
	}
	if rows := a.ShareRows(r.nodes); len(rows) == 0 || jsonx.Str(rows[0]["kind"]) != "source" {
		t.Fatalf("share not listed: %v", rows)
	}
	// a stranger listing the folder gets nothing
	r.nodes["STRANGER"] = model.Node{ID: "STRANGER", Shares: map[string]model.ShareEntry{fid: {}}}
	if own := a.PlanOwnRepos(nil)[fid]; !reflect.DeepEqual(own.Plain, []string{"PC"}) {
		t.Fatalf("stranger subscribed: %+v", own)
	}
	// PC stops
	pc.Shares = nil
	r.nodes["PC"] = pc
	if own := a.PlanOwnRepos(nil)[fid]; len(own.Plain) != 0 {
		t.Fatalf("still shared after stopping: %+v", own)
	}
}

// A device that took over the recovery key joins through a device of its account it hears in
// the local network – only with a valid proof, and only while it is in no group.
func TestLANAnnouncementJoinsAccountDevice(t *testing.T) {
	other := strings.Repeat("B", 56)
	a, _ := newAgent(t, t.TempDir(), "laptop", "ME")
	a.ReadNodes = func() model.Nodes { return model.Nodes{} }
	key := a.S.RecoveryKey
	packet := func(dev, sig, account string) []byte {
		b, _ := json.Marshal(lanAnnouncement{MeshDisk: lanVersion, Account: account, Device: dev, Name: "pc", Sig: sig})
		return b
	}
	good := packet(other, config.AccountSign(key, other), config.AccountID(key))
	if a.HandleLANAnnouncement(good) {
		t.Fatal("joined without having taken over a key")
	}
	if err := a.SetRecoveryKey(key); err != nil {
		t.Fatal(err)
	}
	if !a.lanSearching() {
		t.Fatal("not searching after taking over the key")
	}
	for _, bad := range [][]byte{
		packet(other, config.AccountSign(key, "SOMEONEELSE"), config.AccountID(key)), // signature of another device
		packet(other, "forged", config.AccountID(key)),
		packet(other, config.AccountSign("ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH", other), config.AccountID(key)), // another key
		packet("ME", config.AccountSign(key, "ME"), config.AccountID(key)),                                         // myself
		[]byte("garbage"),
	} {
		if a.HandleLANAnnouncement(bad) {
			t.Fatalf("accepted %s", bad)
		}
	}
	if !a.HandleLANAnnouncement(good) {
		t.Fatal("device of the account not taken")
	}
	st := LoadState(a.S)
	if !st.AccountJoin || len(st.Bootstrap) != 1 || st.Bootstrap[0].ID != other || a.lanSearching() {
		t.Fatalf("state = %+v", st)
	}
	if a.HandleLANAnnouncement(good) { // already joining: nothing more
		t.Fatal("taken twice")
	}
}
