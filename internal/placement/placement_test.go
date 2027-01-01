package placement_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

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
	if !anyContains(p.Warnings, "no always-on device") {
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

const keyX, keyB = "XXXX-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH", "BBBB-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"

// linked: two devices of one account.
func linked(pc, nas model.Node, key string) (model.Node, model.Node) {
	return N(pc.Name, Edit(func(n *model.Node) { *n = pc }), Account(key)),
		N(nas.Name, Edit(func(n *model.Node) { *n = nas }), Account(key))
}

func TestAccountBySignature(t *testing.T) {
	pc, nas := linked(N("vpc"), N("vnas", Folders()), keyX)
	g := AccountGroups(Nodes(pc, nas, N("b")))
	if g["ID-VPC"] != g["ID-VNAS"] || g["ID-B"] == g["ID-VPC"] {
		t.Fatal(g)
	}
	// copying the account fields of another device is not enough: the signature is bound to the ID
	fake := N("evil", Edit(func(n *model.Node) {
		n.Account, n.AccountKey, n.AccountSig = pc.Account, pc.AccountKey, pc.AccountSig
	}))
	// nor is a key of one's own under the account ID
	fake2 := N("evil2", Account(keyB), Edit(func(n *model.Node) { n.Account = pc.Account }))
	g = AccountGroups(Nodes(pc, nas, fake, fake2))
	if g["ID-EVIL"] == g["ID-VPC"] || g["ID-EVIL2"] == g["ID-VPC"] {
		t.Fatal(g)
	}
	if !SameAccount(Nodes(pc, nas), "ID-VPC", "ID-VNAS") || SameAccount(Nodes(pc, fake), "ID-VPC", "ID-EVIL") {
		t.Fatal("SameAccount")
	}
}

func TestNoCopyOnOwnAccountAndSpreadOverAccounts(t *testing.T) {
	pc, nas := linked(N("vpc", Offered(0)), N("vnas", Offered(1000), Folders()), keyX)
	bpc, bnas := linked(N("bpc", Offered(0)), N("bnas", Offered(1000), Folders()), keyB)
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
	pc, nas := linked(N("vpc", Offered(0), Size(50)), N("vnas", Offered(100), Folders()), keyX)
	if q := QuotaCheck(Nodes(pc, nas), "ID-VPC", G); q != "" { // 50*2 <= 100 from the NAS
		t.Fatal(q)
	}
	if q := QuotaCheck(Nodes(N("vpc", Offered(0), Size(50))), "ID-VPC", G); q == "" {
		t.Fatal("warning missing")
	}
}

// --- total loss: the replacement device signs with the same account key ---------

func recoveryNodes() model.Nodes {
	old := N("vpc", Age(10*86400), Account(TestKey)) // lost, already "gone"
	nw := N("vpc2", Offered(0), Folders(), Account(TestKey), Edit(func(n *model.Node) {
		n.Recovering = []string{FID("vpc", "docs")}
	}))
	return Nodes(old, nw, N("b"), N("c"))
}

func TestRecoverers(t *testing.T) {
	ns := recoveryNodes()
	f := FID("vpc", "docs")
	if !reflect.DeepEqual(Recoverers(ns, f, "ID-VPC"), []string{"ID-VPC2"}) {
		t.Fatal("replacement may not fetch")
	}
	n := N("vpc2", Offered(0), Folders(), Account(keyB), Edit(func(n *model.Node) { // another account
		n.Recovering = []string{f}
	}))
	ns["ID-VPC2"] = n
	if len(Recoverers(ns, f, "ID-VPC")) != 0 {
		t.Fatal("another account may fetch")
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

func TestLostDiskWithCopies(t *testing.T) {
	list := []model.Node{N("a", Folders("docs")), N("b", Folders()), N("c", Folders()), N("d", Folders())}
	before := Compute(Nodes(list...), G, Now)
	var fid string
	for f := range before.Targets {
		fid = f
	}
	holder := before.Targets[fid][0]
	with := func(age time.Duration) []string {
		ns := Nodes(list...)
		n := ns[holder]
		n.Holding = map[string]model.Holding{fid: {MissingSince: model.ISO(Now.Add(-age))}}
		ns[holder] = n
		return Compute(ns, G, Now).Targets[fid]
	}
	if got := with(time.Hour); !reflect.DeepEqual(got, before.Targets[fid]) {
		t.Fatal("moved too early", got)
	}
	if got := with(8 * 24 * time.Hour); contains(got, holder) || len(got) != 2 {
		t.Fatal("no replacement", got)
	}
	// nothing else goes to that device either
	ns := Nodes(list...)
	n := ns[holder]
	n.Holding = map[string]model.Holding{"md-repo-other": {MissingSince: model.ISO(Now.Add(-8 * 24 * time.Hour))}}
	ns[holder] = n
	if got := Compute(ns, G, Now).Targets[fid]; contains(got, holder) {
		t.Fatal("new copy on a lost disk", got)
	}
}
