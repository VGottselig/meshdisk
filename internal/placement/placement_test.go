package placement_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/model"
	. "github.com/vgottselig/meshdisk/internal/placement"
	. "github.com/vgottselig/meshdisk/internal/testutil"
)

func TestStates(t *testing.T) {
	if s := NodeState(N("a"), Now, G); s != Active {
		t.Fatal(s)
	}
	if s := NodeState(N("a", Age(2*86400)), Now, G); s != Offline {
		t.Fatal(s)
	}
	if s := NodeState(N("a", Age(8*86400)), Now, G); s != Gone {
		t.Fatal(s)
	}
}

func TestIrregularHostsGetLongerDeadlines(t *testing.T) {
	for age, want := range map[int]string{2 * 86400: Active, 8 * 86400: Offline, 31 * 86400: Gone} {
		if s := NodeState(N("a", Age(age), Irregular()), Now, G); s != want {
			t.Fatalf("%d: %s", age, s)
		}
	}
}

func TestOneCopyOnAlwaysOnHost(t *testing.T) {
	var list []model.Node
	for i := 0; i < 8; i++ {
		list = append(list, N("n"+string(rune('0'+i)), Folders("docs", "photos", "music"), Irregular()))
	}
	list = append(list, N("nas", Offered(1000), Folders()))
	p := Compute(Nodes(list...), G, Now)
	if len(p.Warnings) != 0 {
		t.Fatal(p.Warnings)
	}
	for f, tgts := range p.Targets {
		if len(tgts) != 2 || !contains(tgts, "ID-NAS") {
			t.Fatal(f, tgts)
		}
	}
}

func TestWarnsIfAlwaysOnHostIsFull(t *testing.T) {
	ns := Nodes(N("a", Irregular()), N("b", Irregular()), N("c", Irregular()),
		N("nas", Offered(1), Folders()))
	p := Compute(ns, G, Now)
	if !anyContains(p.Warnings, "no 24/7 device") {
		t.Fatal(p.Warnings)
	}
}

func TestTwoReplicasNeverOnOwner(t *testing.T) {
	p := Compute(Nodes(N("a"), N("b"), N("c"), N("d")), G, Now)
	if len(p.Warnings) != 0 {
		t.Fatal(p.Warnings)
	}
	for f, tgts := range p.Targets {
		if len(tgts) != 2 || contains(tgts, p.Owners[f]) {
			t.Fatal(f, tgts)
		}
	}
}

func TestCopiesPerFolder(t *testing.T) {
	a := N("a", Folders(), Edit(func(n *model.Node) {
		n.Repos = map[string]model.Repo{
			FID("a", "photos"): {SizeGB: 1, Copies: 3},
			FID("a", "music"):  {SizeGB: 1, Copies: 1}}
	}))
	p := Compute(Nodes(a, N("b"), N("c"), N("d")), G, Now)
	if len(p.Targets[FID("a", "photos")]) != 3 || len(p.Targets[FID("a", "music")]) != 1 ||
		len(p.Warnings) != 0 {
		t.Fatal(p)
	}
}

func TestMoreCopiesThanMembersWarns(t *testing.T) {
	p := Compute(Nodes(N("a", Copies(5)), N("b"), N("c")), G, Now)
	if !anyContains(p.Warnings, "only 2 of 5") {
		t.Fatal(p.Warnings)
	}
}

func TestDeterministic(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"), N("d"))
	a := Compute(ns, G, Now).Targets
	for i := 0; i < 20; i++ {
		if b := Compute(ns, G, Now).Targets; !reflect.DeepEqual(a, b) {
			t.Fatal("not deterministic")
		}
	}
}

func TestGoneNodeOnlyMovesItsReplicas(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"), N("d"), N("e"))
	before := Compute(ns, G, Now).Targets
	c := ns["ID-C"]
	c.Heartbeat = model.ISO(Now.Add(-8 * 24 * time.Hour))
	ns["ID-C"] = c
	after := Compute(ns, G, Now).Targets
	for f, tgts := range before {
		if !contains(tgts, "ID-C") && !reflect.DeepEqual(tgts, after[f]) {
			t.Fatal(f)
		}
		if contains(after[f], "ID-C") {
			t.Fatal(f)
		}
	}
}

func TestCapacityRespected(t *testing.T) {
	p := Compute(Nodes(N("a", Offered(5)), N("b", Offered(5)), N("c", Offered(100))), G, Now)
	if len(p.Warnings) == 0 {
		t.Fatal("warning missing")
	}
	for _, tgts := range p.Targets {
		for _, x := range tgts {
			if x != "ID-C" {
				t.Fatal(tgts)
			}
		}
	}
}

func TestQuotaCountsCopiesPerFolder(t *testing.T) {
	if q := QuotaCheck(Nodes(N("a", Size(50))), "ID-A", G); q != "" {
		t.Fatal(q)
	}
	if q := QuotaCheck(Nodes(N("a", Size(34), Copies(3))), "ID-A", G); q == "" {
		t.Fatal("warning missing")
	}
}

func TestChooseStorage(t *testing.T) {
	sto := []Storage{{"/data/hold", 10}, {"/data/hold2", 50}}
	cases := []struct {
		used map[string]float64
		want string
	}{
		{map[string]float64{}, "/data/hold2"},
		{map[string]float64{"/data/hold2": 48}, "/data/hold"},
		{map[string]float64{"/data/hold": 10, "/data/hold2": 49}, "/data/hold2"}, // most space left
	}
	for _, c := range cases {
		if got := ChooseStorage(sto, c.used, 5); got != c.want {
			t.Fatal(got, c.want)
		}
	}
	if ChooseStorage(nil, nil, 1) != "" {
		t.Fatal("empty expected")
	}
}

// linked: two devices of one account that confirm each other.
func linked(pc, nas model.Node, acc string) (model.Node, model.Node) {
	pc.Account, pc.AccountDevices = acc, []string{nas.ID}
	nas.Account, nas.AccountDevices = acc, []string{pc.ID}
	return pc, nas
}

func TestAccountMutualConfirmationRequired(t *testing.T) {
	pc, nas := linked(N("vpc"), N("vnas", Folders()), "acc-x")
	g := AccountGroups(Nodes(pc, nas, N("b")))
	if g["ID-VPC"] != g["ID-VNAS"] || g["ID-B"] == g["ID-VPC"] {
		t.Fatal(g)
	}
	// a one-sided claim (a stranger copies the account ID) is not enough
	fake := N("evil", Edit(func(n *model.Node) {
		n.Account, n.AccountDevices = "acc-x", []string{"ID-VPC"}
	}))
	g = AccountGroups(Nodes(pc, nas, fake))
	if g["ID-EVIL"] == g["ID-VPC"] {
		t.Fatal(g)
	}
}

func TestNoCopyOnOwnAccountAndSpreadOverAccounts(t *testing.T) {
	pc, nas := linked(N("vpc", Offered(0)), N("vnas", Offered(1000), Folders()), "acc-x")
	bpc, bnas := linked(N("bpc", Offered(0)), N("bnas", Offered(1000), Folders()), "acc-b")
	ns := Nodes(pc, nas, bpc, bnas, N("c", Offered(1000)))
	p := Compute(ns, G, Now)
	g := AccountGroups(ns)
	for f, tgts := range p.Targets {
		accts := map[string]bool{}
		for _, x := range tgts {
			if g[x] == g[p.Owners[f]] {
				t.Fatal(f, tgts)
			}
			accts[g[x]] = true
		}
		if len(accts) != len(tgts) { // one per account
			t.Fatal(f, tgts)
		}
	}
}

func TestQuotaPooledOverAccount(t *testing.T) {
	pc, nas := linked(N("vpc", Offered(0), Size(50)), N("vnas", Offered(100), Folders()), "acc-x")
	if q := QuotaCheck(Nodes(pc, nas), "ID-VPC", G); q != "" { // 50*2 <= 100 from the NAS
		t.Fatal(q)
	}
	if q := QuotaCheck(Nodes(N("vpc", Offered(0), Size(50))), "ID-VPC", G); q == "" {
		t.Fatal("warning missing")
	}
}

// --- total loss: the replacement device discloses the old device's token ---------

func recoveryNodes() model.Nodes {
	tok := func(dev string) string { return config.RecoveryToken(TestKey, dev) }
	old := N("vpc", Age(10*86400), Edit(func(n *model.Node) { // lost, already "gone"
		n.RecoveryCommit = config.RecoveryCommit(tok("ID-VPC"))
	}))
	nw := N("vpc2", Offered(0), Folders(), Edit(func(n *model.Node) {
		n.RecoveryTokens = map[string]string{"ID-VPC": tok("ID-VPC")}
		n.Recovering = []string{FID("vpc", "docs")}
	}))
	return Nodes(old, nw, N("b"), N("c"))
}

func TestTokenAndRecoverers(t *testing.T) {
	ns := recoveryNodes()
	f := FID("vpc", "docs")
	if !TokenValid(ns, "ID-VPC2", "ID-VPC") ||
		!reflect.DeepEqual(Recoverers(ns, f, "ID-VPC"), []string{"ID-VPC2"}) {
		t.Fatal("token invalid")
	}
	n := ns["ID-VPC2"]
	n.RecoveryTokens = map[string]string{"ID-VPC": "wrong"} // another key does not count
	ns["ID-VPC2"] = n
	if TokenValid(ns, "ID-VPC2", "ID-VPC") || len(Recoverers(ns, f, "ID-VPC")) != 0 {
		t.Fatal("wrong token accepted")
	}
}

func TestGoneOwnerStaysPlacedAndReplacementInSameAccount(t *testing.T) {
	ns := recoveryNodes()
	f := FID("vpc", "docs")
	p := Compute(ns, G, Now)
	if p.Owners[f] != "ID-VPC" || len(p.Targets[f]) != 2 { // data stays available
		t.Fatal(p)
	}
	g := AccountGroups(ns)
	if g["ID-VPC"] != g["ID-VPC2"] {
		t.Fatal(g)
	}
}

func TestRetiredCountsAsGone(t *testing.T) {
	ns := recoveryNodes()
	old := ns["ID-VPC"]
	old.Heartbeat = model.ISO(Now)
	ns["ID-VPC"] = old
	if NodeStates(ns, Now, G)["ID-VPC"] != Active {
		t.Fatal("active expected")
	}
	nw := ns["ID-VPC2"]
	nw.Retired = []string{"ID-VPC"}
	ns["ID-VPC2"] = nw
	if NodeStates(ns, Now, G)["ID-VPC"] != Gone {
		t.Fatal("gone expected")
	}
}

func TestAdoptionMovesOwnership(t *testing.T) {
	ns := recoveryNodes()
	f := FID("vpc", "docs")
	nw := ns["ID-VPC2"]
	nw.Repos = map[string]model.Repo{f: {SizeGB: 10, Copies: 2, AdoptedFrom: "ID-VPC"}}
	ns["ID-VPC2"] = nw
	p := Compute(ns, G, Now)
	if p.Owners[f] != "ID-VPC2" || contains(p.Targets[f], "ID-VPC") {
		t.Fatal(p)
	}
}

func TestExcludedGetsNothingAndGivesNothing(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"), N("d"))
	p := Compute(ns, G, Now)
	var holders []string
	for f, ts := range p.Targets {
		if p.Owners[f] == "ID-A" {
			holders = append(holders, ts...)
		}
	}
	sort.Strings(holders)
	victim := holders[0]
	a := ns["ID-A"]
	a.Excluded = []string{victim}
	ns["ID-A"] = a
	p = Compute(ns, G, Now)
	for f, ts := range p.Targets {
		if p.Owners[f] == "ID-A" && contains(ts, victim) {
			t.Fatal(f, ts)
		}
		if p.Owners[f] == victim && contains(ts, "ID-A") {
			t.Fatal(f, ts)
		}
	}
}

func contains(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

func anyContains(list []string, sub string) bool {
	for _, x := range list {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}
