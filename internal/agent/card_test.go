package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
)

func member(id, name, avail string, seen time.Duration, started time.Duration) model.Node {
	now := model.Now()
	return model.Node{ID: id, Name: name, Availability: avail, Heartbeat: model.ISO(now.Add(-seen)),
		Started: model.ISO(now.Add(-started))}
}

func signedBy(n model.Node, key string) model.Node {
	n.Account, n.AccountKey, n.AccountSig = config.AccountID(key), config.AccountPublicKey(key), config.AccountSign(key, n.ID)
	return n
}

var (
	idNAS  = strings.Repeat("A", 56) // mine, always on
	idOra  = strings.Repeat("O", 56) // foreign, always on, running long
	idVM   = strings.Repeat("V", 56) // foreign, always on
	idLap  = strings.Repeat("L", 56) // foreign, sometimes off
	idGone = strings.Repeat("G", 56) // foreign, always on, not seen for 10 days
)

func groupNodes(a *Agent) model.Nodes {
	h := time.Hour
	return model.Nodes{
		"ME":   signedBy(member("ME", "pc", config.Irregular, 0, h), a.S.RecoveryKey),
		idNAS:  signedBy(member(idNAS, "nas", config.Always, 0, 900*h), a.S.RecoveryKey),
		idOra:  member(idOra, "oracle", config.Always, 0, 500*h),
		idVM:   member(idVM, "docker", config.Always, 0, 10*h),
		idLap:  member(idLap, "laptop", config.Irregular, 0, 1000*h),
		idGone: member(idGone, "old", config.Always, 240*h, 2000*h),
	}
}

// Always-on devices first; on the card devices of other accounts before my own.
func TestReachableMembers(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "pc", "ME")
	nodes := groupNodes(a)
	a.connected = map[string]bool{idNAS: true, idOra: true, idVM: true, idLap: true}
	if got := a.ReachableMembers(nodes, 3, false); strings.Join(got, ",") != idNAS+","+idOra+","+idVM {
		t.Errorf("invite: %v", got)
	}
	if got := a.ReachableMembers(nodes, 3, true); strings.Join(got, ",") != idOra+","+idVM+","+idNAS {
		t.Errorf("card: %v", got)
	}
	if !a.anyAlways(nodes, []string{idLap, idVM}) || a.anyAlways(nodes, []string{idLap, "ME"}) {
		t.Error("anyAlways")
	}
}

// Dead devices, however long they had been running, must not crowd out the ones that are there.
func TestReachableMembersPrefersConnected(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "pc", "ME")
	nodes := groupNodes(a)
	a.connected = map[string]bool{idLap: true}
	for _, card := range []bool{false, true} {
		got := a.ReachableMembers(nodes, 3, card)
		if len(got) != 3 || !contains(got[:2], "ME") || !contains(got[:2], idLap) {
			t.Error(card, got)
		}
	}
	me := nodes["ME"]
	me.Retired = []string{idNAS} // my old device, marked as lost
	nodes["ME"] = me
	if got := a.ReachableMembers(nodes, 9, false); contains(got, idNAS) || contains(got, idGone) || len(got) != 4 {
		t.Error("lost devices", got)
	}
}

// The emergency code makes a replacement device join through the devices on it, as a device of
// the account; the card warns once its devices are gone.
func TestEmergencyCardAndStaleness(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "pc", "ME")
	nodes := groupNodes(a)
	a.connected = map[string]bool{idNAS: true, idOra: true, idVM: true}
	a.ReadNodes = func() model.Nodes { return nodes }
	_ = a.Mesh.EnsureLayout()
	_ = a.Mesh.InitGroup(nil)
	card, err := a.EmergencyCard()
	if err != nil {
		t.Fatal(err)
	}
	code := jsonx.Str(card["code"])
	if !config.IsEmergencyCode(code) || card["none_always"] != false {
		t.Fatal(card)
	}
	if s := a.cardStatus(nodes, LoadState(a.S)); s["status"] != "ok" {
		t.Fatal(s)
	}
	// two of three gone: stale; all gone: dead
	delete(nodes, idOra)
	old := nodes[idVM]
	old.Heartbeat = model.ISO(model.Now().Add(-40 * 24 * time.Hour))
	nodes[idVM] = old
	if s := a.cardStatus(nodes, LoadState(a.S)); s["status"] != "stale" {
		t.Fatal(s)
	}
	delete(nodes, idNAS)
	if s := a.cardStatus(nodes, LoadState(a.S)); s["status"] != "dead" {
		t.Fatal(s)
	}

	// replacement device after a total loss: only the code
	nw, _ := newAgent(t, t.TempDir(), "pc2", strings.Repeat("N", 56))
	if err := nw.SetRecoveryKey(code); err != nil {
		t.Fatal(err)
	}
	st := LoadState(nw.S)
	if nw.S.RecoveryKey != a.S.RecoveryKey || !st.AccountJoin || len(st.Bootstrap) != 3 ||
		!strings.HasPrefix(strings.ReplaceAll(st.Bootstrap[0].ID, "-", ""), idOra[:13]) { // test IDs lack check characters
		t.Fatalf("state = %+v", st)
	}
	if err := nw.SetRecoveryKey(code[:len(code)-1] + "X"); err == nil && !strings.HasSuffix(code, "X") {
		t.Fatal("broken code accepted")
	}
}

// The inviter can be offline: another member admits the device with the published code key –
// once.
func TestAnyMemberAdmitsWithInviteCode(t *testing.T) {
	inviter, _ := newAgent(t, t.TempDir(), "anna", idNAS)
	_ = inviter.Mesh.EnsureLayout()
	r, err := inviter.CreateInviteCode("bernd", "Family")
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := ParseInviteCode(jsonx.Str(r["code"]))
	if err != nil {
		t.Fatal(err)
	}
	// what anna publishes in her entry
	var pub string
	for k := range LoadState(inviter.S).InviteCodes {
		pub = k
	}
	if pub != config.InvitePublicKey(secret) || strings.Contains(jsonx.Str(r["code"]), pub) {
		t.Fatal("the group gets the public key only")
	}
	anna := member(idNAS, "anna", config.Always, 0, time.Hour)
	anna.OpenInvites = []model.OpenInvite{{Key: pub, Name: "bernd", Expires: LoadState(inviter.S).InviteCodes[pub].Expires}}
	nodes := model.Nodes{idNAS: anna}

	carla, cf := newAgent(t, t.TempDir(), "carla", "ME") // anna is offline, carla admits
	_ = carla.Mesh.EnsureLayout()
	_ = carla.Mesh.InitGroup(nil)
	nw, other := strings.Repeat("N", 56), strings.Repeat("M", 56)
	proof := func(dev string) string {
		return inviteTag + config.CompactKey(pub) + "." + config.InviteSign(secret, dev) + "]"
	}
	cf.pendingDevices = map[string]jsonx.Map{
		nw:    {"name": "x " + proof(nw)},
		other: {"name": "y " + proof(nw)}} // copied proof: bound to the other ID
	carla.AcceptPendingDevices(nodes, nil)
	inv := carla.Mesh.ReadInvites()
	if len(inv) != 1 || inv[nw].Name != "bernd" || inv[nw].Code != pub {
		t.Fatal(inv)
	}
	// used: a second device with the same code stays out
	cf.pendingDevices = map[string]jsonx.Map{other: {"name": "y " + proof(other)}}
	carla.AcceptPendingDevices(nodes, inv)
	if _, ok := carla.Mesh.ReadInvites()[other]; ok {
		t.Fatal("code used twice")
	}
	// anna forgets the used code
	inviter.pruneInviteCodes(inv)
	if len(LoadState(inviter.S).InviteCodes) != 0 {
		t.Fatal(LoadState(inviter.S).InviteCodes)
	}
}

// The node entry carries the account's signature – every member can check it.
func TestReportSignsAccount(t *testing.T) {
	a, _ := newAgent(t, t.TempDir(), "pc", "ME")
	n := a.Report(map[string]jsonx.Map{})
	if n.Account != config.AccountID(a.S.RecoveryKey) ||
		!config.AccountVerify(n.Account, n.AccountKey, "ME", n.AccountSig) {
		t.Fatalf("%+v", n)
	}
}
