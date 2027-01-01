package reconcile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	. "github.com/vgottselig/meshdisk/internal/reconcile"
	. "github.com/vgottselig/meshdisk/internal/testutil"
)

func base(me string, ns model.Nodes, pl placement.Placement) Input {
	return Input{Me: me, StPassword: "secret", MeshDir: "/data/mesh",
		OwnRepos: map[string]OwnRepo{}, HoldPaths: map[string]string{},
		HoldRoots: []string{"/data/hold"}, StFolders: map[string]jsonx.Map{},
		StDevices: map[string]jsonx.Map{}, Nodes: ns, Invites: map[string]model.Invite{},
		Placement: pl.Targets, Owners: pl.Owners}
}

// plan as in the agent: own folders from the node, held copies under /data/hold.
func plan(meName string, ns model.Nodes, st map[string]jsonx.Map, pw string,
	gone map[string]bool) (Plan, placement.Placement) {
	pl := placement.Compute(ns, G, Now)
	me := "ID-" + strings.ToUpper(meName)
	in := base(me, ns, pl)
	in.StPassword, in.Gone = pw, gone
	if st != nil {
		in.StFolders = st
	}
	for f, r := range ns[me].Repos {
		in.OwnRepos[f] = OwnRepo{Path: "/sources/" + r.Slug, Label: r.Label}
	}
	for f, tgts := range pl.Targets {
		if contains(tgts, me) {
			p := "/data/hold/" + f
			if cur, ok := in.StFolders[f]; ok && jsonx.Str(cur["path"]) != "" {
				p = jsonx.Str(cur["path"])
			}
			in.HoldPaths[f] = p
		}
	}
	return Make(in), pl
}

func specs(p Plan) map[string]FolderSpec {
	out := map[string]FolderSpec{}
	for _, f := range p.Folders {
		out[f.ID] = f
	}
	return out
}

func folder(id, typ, path string, devs ...any) jsonx.Map {
	list := []any{}
	for _, d := range devs {
		list = append(list, d)
	}
	return jsonx.Map{"id": id, "type": typ, "path": path, "devices": list}
}

func dev(id, pw string) jsonx.Map { return jsonx.Map{"deviceID": id, "encryptionPassword": pw} }

func TestInitialPlan(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"))
	p, _ := plan("a", ns, nil, "secret", nil)
	ids := map[string]bool{}
	for _, d := range p.Devices {
		ids[d.ID] = true
	}
	if !reflect.DeepEqual(ids, map[string]bool{"ID-B": true, "ID-C": true}) {
		t.Fatal(ids)
	}
	s := specs(p)
	if len(s[config.MeshFolderID].Devices) != 2 {
		t.Fatal(s[config.MeshFolderID])
	}
	own := s[FID("a", "docs")]
	if own.Type != "sendonly" || own.Path != "/sources/docs" {
		t.Fatal(own)
	}
	for _, pw := range own.Devices {
		if pw != "secret" {
			t.Fatal(own.Devices)
		}
	}
	for _, f := range []string{FID("b", "docs"), FID("c", "docs")} {
		if s[f].Type != Encrypted {
			t.Fatal(f, s[f])
		}
	}
}

func TestOneFolderPerSource(t *testing.T) {
	p, _ := plan("a", Nodes(N("a", Folders("docs", "photos")), N("b"), N("c")), nil, "secret", nil)
	got := map[string]bool{}
	for _, f := range p.Folders {
		if f.Type == "sendonly" {
			got[f.ID] = true
		}
	}
	if !reflect.DeepEqual(got, map[string]bool{FID("a", "docs"): true, FID("a", "photos"): true}) {
		t.Fatal(got)
	}
}

func TestNoPasswordNoShare(t *testing.T) {
	p, _ := plan("a", Nodes(N("a"), N("b"), N("c")), nil, "", nil)
	if len(specs(p)[FID("a", "docs")].Devices) != 0 {
		t.Fatal("shared without a password")
	}
	found := false
	for _, l := range p.Log {
		found = found || strings.Contains(strings.ToLower(l), "password")
	}
	if !found {
		t.Fatal(p.Log)
	}
}

func TestPlaintextForeignRepoRemoved(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"))
	bad := map[string]jsonx.Map{FID("b", "docs"): folder(FID("b", "docs"), "receiveonly", "/x",
		dev("ID-B", ""))}
	p, _ := plan("a", ns, bad, "secret", nil)
	if len(p.Remove) != 1 || p.Remove[0].ID != FID("b", "docs") || p.Remove[0].DeletePath != "" {
		t.Fatal(p.Remove) // never delete data outside the storage locations
	}
}

func TestDeselectedOwnFolderUnsharedButDataKept(t *testing.T) {
	old := map[string]jsonx.Map{FID("a", "old"): folder(FID("a", "old"), "sendonly", "/sources/old")}
	p, _ := plan("a", Nodes(N("a"), N("b"), N("c")), old, "secret", nil)
	want := []Removal{{FID("a", "old"), "", "folder is no longer backed up - share stopped", false, false}}
	if !reflect.DeepEqual(p.Remove, want) {
		t.Fatal(p.Remove)
	}
}

func TestDrainUntilNewTargetsComplete(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"), N("d"), N("e"))
	pl := placement.Compute(ns, G, Now)
	f := FID("a", "docs")
	outsider := ""
	for _, n := range []string{"b", "c", "d", "e"} {
		if !contains(pl.Targets[f], "ID-"+strings.ToUpper(n)) {
			outsider = n
			break
		}
	}
	held := map[string]jsonx.Map{f: folder(f, Encrypted, "/data/hold/"+f, dev("ID-A", ""))}
	p, _ := plan(outsider, ns, held, "secret", nil)
	if len(p.Remove) != 0 { // new targets not finished yet
		t.Fatal(p.Remove)
	}
	a := ns["ID-A"]
	r := a.Repos[f]
	r.Replicas = map[string]model.Replica{}
	for _, tg := range pl.Targets[f] {
		r.Replicas[tg] = model.Replica{Pct: 100, Valid: true}
	}
	a.Repos[f] = r
	ns["ID-A"] = a
	p, _ = plan(outsider, ns, held, "secret", nil)
	if len(p.Remove) == 0 || p.Remove[0].ID != f || p.Remove[0].DeletePath != "/data/hold/"+f ||
		!p.Remove[0].Wait || !p.Remove[0].KeepVersions {
		t.Fatal(p.Remove)
	}
}

func TestOwnerKeepsSharingWithDrainingHolder(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"), N("d"), N("e"))
	pl := placement.Compute(ns, G, Now)
	f := FID("a", "docs")
	old := ""
	for _, n := range []string{"ID-B", "ID-C", "ID-D", "ID-E"} {
		if !contains(pl.Targets[f], n) {
			old = n
			break
		}
	}
	o := ns[old]
	o.Holding = map[string]model.Holding{f: {}}
	ns[old] = o
	cur := map[string]jsonx.Map{f: folder(f, "sendonly", "/sources/docs", dev(old, "secret"))}
	p, _ := plan("a", ns, cur, "secret", nil)
	if _, ok := specs(p)[f].Devices[old]; !ok {
		t.Fatal("old holder missing")
	}
	p, _ = plan("a", ns, cur, "secret", map[string]bool{old: true})
	if _, ok := specs(p)[f].Devices[old]; ok {
		t.Fatal("lost holder still included")
	}
}

func TestStableWhenInSync(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"))
	p, pl := plan("a", ns, nil, "secret", nil)
	st := map[string]jsonx.Map{}
	for _, f := range p.Folders {
		var devs []any
		for d, pw := range f.Devices {
			devs = append(devs, dev(d, pw))
		}
		st[f.ID] = folder(f.ID, f.Type, f.Path, devs...)
	}
	devices := map[string]jsonx.Map{}
	for _, d := range p.Devices {
		addrs := []any{}
		for _, a := range d.Addresses {
			addrs = append(addrs, a)
		}
		devices[d.ID] = jsonx.Map{"deviceID": d.ID, "name": d.Name, "addresses": addrs}
	}
	in := base("ID-A", ns, pl)
	in.StFolders, in.StDevices = st, devices
	for f, r := range ns["ID-A"].Repos {
		in.OwnRepos[f] = OwnRepo{Path: "/sources/" + r.Slug, Label: r.Label}
	}
	for f, tgts := range pl.Targets {
		if contains(tgts, "ID-A") {
			in.HoldPaths[f] = jsonx.Str(st[f]["path"])
		}
	}
	if p2 := Make(in); !p2.Empty() {
		t.Fatalf("%+v", p2)
	}
}

func TestPausedFolderIsResumed(t *testing.T) {
	ns := Nodes(N("a"), N("b"), N("c"))
	p, _ := plan("a", ns, nil, "secret", nil)
	var own FolderSpec
	for _, f := range p.Folders {
		if f.Type == "sendonly" {
			own = f
		}
	}
	devs := []any{jsonx.Map{"deviceID": "ID-A"}}
	for d, pw := range own.Devices {
		devs = append(devs, dev(d, pw))
	}
	cur := folder(own.ID, "sendonly", own.Path, devs...)
	cur["paused"] = true
	p2, _ := plan("a", ns, map[string]jsonx.Map{own.ID: cur}, "secret", nil)
	if _, ok := specs(p2)[own.ID]; !ok {
		t.Fatal("paused folder not resumed")
	}
	cur["paused"] = false
	p3, _ := plan("a", ns, map[string]jsonx.Map{own.ID: cur}, "secret", nil)
	if _, ok := specs(p3)[own.ID]; ok {
		t.Fatal("unnecessary change")
	}
}

func TestSharedLabelIsGeneric(t *testing.T) {
	p, _ := plan("a", Nodes(N("a"), N("b"), N("c")), nil, "secret", nil)
	n := 0
	for _, f := range p.Folders {
		if f.Type == "sendonly" {
			n++
			if f.Label != "MeshDisk backup" {
				t.Fatal(f.Label)
			}
		}
	}
	if n == 0 {
		t.Fatal("no own folders")
	}
}

// --- recovery ------------------------------------------------------------------

func recoveryNodes() model.Nodes {
	old := N("vpc", Age(10*86400), Account(TestKey))
	nw := N("vpc2", Offered(0), Folders(), Account(TestKey), Edit(func(n *model.Node) {
		n.Recovering = []string{FID("vpc", "docs")}
	}))
	return Nodes(old, nw, N("b"), N("c"))
}

func TestHolderSharesWithReplacementAndReplacementReceives(t *testing.T) {
	ns := recoveryNodes()
	f := FID("vpc", "docs")
	pl := placement.Compute(ns, G, Now)
	holder := pl.Targets[f][0]
	p, _ := plan(ns[holder].Name, ns, nil, "secret", nil)
	s := specs(p)[f]
	if _, ok := s.Devices["ID-VPC2"]; s.Type != Encrypted || ok { // not without ShareWith
		t.Fatal(s)
	}
	in := base(holder, ns, pl)
	in.StPassword, in.MeshDir = "pw", "/m"
	in.HoldPaths = map[string]string{f: "/data/hold/x"}
	in.ShareWith = map[string][]string{f: {"ID-VPC2"}}
	s = specs(Make(in))[f]
	if !reflect.DeepEqual(s.Devices, map[string]string{"ID-VPC": "", "ID-VPC2": ""}) {
		t.Fatal(s.Devices)
	}
	// replacement device: receive only, with the folder password for the holders
	in = base("ID-VPC2", ns, pl)
	in.StPassword, in.MeshDir = "pw", "/m"
	in.Recover = map[string]Recover{f: {"/sources/home/restored-x", pl.Targets[f]}}
	s = specs(Make(in))[f]
	want := map[string]string{}
	for _, h := range pl.Targets[f] {
		want[h] = "pw"
	}
	if s.Type != "receiveonly" || !reflect.DeepEqual(s.Devices, want) {
		t.Fatal(s)
	}
	// ...and is not cleaned up as "unencrypted"
	devs := []any{jsonx.Map{"deviceID": "ID-VPC2"}}
	for _, h := range pl.Targets[f] {
		devs = append(devs, dev(h, "pw"))
	}
	in.StFolders = map[string]jsonx.Map{f: folder(f, "receiveonly", "/sources/home/restored-x", devs...)}
	for _, r := range Make(in).Remove {
		if r.ID == f {
			t.Fatal(r)
		}
	}
	// if I was an encrypted holder before, the copy goes away first
	in.StFolders = map[string]jsonx.Map{f: folder(f, Encrypted, "/data/hold/x")}
	rm := Make(in).Remove
	if len(rm) != 1 || rm[0].ID != f || rm[0].DeletePath != "/data/hold/x" {
		t.Fatal(rm)
	}
}

// --- real-time -----------------------------------------------------------------

func TestOwnerSharesFolderItselfEncryptedAndPlainToOwnDevices(t *testing.T) {
	in := Input{Me: "ME", StPassword: "pw", MeshDir: "/m", HoldRoots: []string{"/h"},
		OwnRepos: map[string]OwnRepo{"md-repo-a": {Path: "/sources/Photos", Label: "Photos",
			Type: "sendreceive", Plain: []string{"PC", "STRANGER"},
			Extra: jsonx.Map{"markerName": ".stfolder"}}},
		Nodes:      model.Nodes{"HOLDER": {ID: "HOLDER"}},
		Placement:  map[string][]string{"md-repo-a": {"HOLDER"}},
		Owners:     map[string]string{"md-repo-a": "ME"},
		OwnDevices: map[string]bool{"PC": true}}
	s := specs(Make(in))["md-repo-a"]
	if s.Path != "/sources/Photos" || s.Type != "sendreceive" ||
		!reflect.DeepEqual(s.Devices, map[string]string{"HOLDER": "pw", "PC": ""}) { // never STRANGER
		t.Fatal(s)
	}
}

func TestHolderVersionsRealtimeCopy(t *testing.T) {
	ext := jsonx.Map{"versioning": jsonx.Map{"type": "staggered",
		"params": jsonx.Map{"maxAge": "2592000", "cleanInterval": "3600"}}}
	in := Input{Me: "H", StPassword: "pw", MeshDir: "/m",
		HoldPaths: map[string]string{"md-repo-a": "/h/md-repo-a"}, HoldRoots: []string{"/h"},
		Nodes:     model.Nodes{"O": {ID: "O", Name: "o"}},
		Placement: map[string][]string{"md-repo-a": {"H"}}, Owners: map[string]string{"md-repo-a": "O"},
		HoldExtra: map[string]jsonx.Map{"md-repo-a": ext}}
	s := specs(Make(in))["md-repo-a"]
	if s.Type != Encrypted || !reflect.DeepEqual(s.Extra, ext) {
		t.Fatal(s)
	}
	// Syncthing adds its own fields -> stable anyway
	cur := folder("md-repo-a", Encrypted, "/h/md-repo-a", jsonx.Map{"deviceID": "H"}, dev("O", ""))
	var full jsonx.Map
	_ = jsonx.Decode([]byte(`{"type":"staggered","fsType":"basic","cleanupIntervalS":3600,
		"params":{"maxAge":"2592000","cleanInterval":"3600"}}`), &full)
	cur["versioning"] = full
	in.StFolders = map[string]jsonx.Map{"md-repo-a": cur}
	if _, ok := specs(Make(in))["md-repo-a"]; ok {
		t.Fatal("unnecessary change")
	}
}

// --- shares --------------------------------------------------------------------

const shareFID = prefs.SharePrefix + "0123456789abcdef"
const phone = "TABLETD-EVICEX2-YZ23456-7ABCDEC-FGHIJKL-MNOPQRO-STUVWXY-Z23456S"

func sharePlan(shares map[string]Share, own []string, st map[string]jsonx.Map,
	ext map[string]string) Plan {
	in := Input{Me: "ME", StPassword: "secret", MeshDir: "/data/mesh",
		HoldRoots: []string{"/data/hold"}, StFolders: st, Shares: shares,
		OwnDevices: map[string]bool{}, ExtDevices: ext}
	for _, d := range own {
		in.OwnDevices[d] = true
	}
	return Make(in)
}

func TestShareOnlyToOwnDevices(t *testing.T) {
	p := sharePlan(map[string]Share{shareFID: {"/sources/Photos", "Photos", "sendreceive",
		[]string{"PC", "STRANGER"}}}, []string{"PC"}, nil, nil)
	s := specs(p)[shareFID]
	if s.Type != "sendreceive" || s.Path != "/sources/Photos" || s.Label != "Photos" ||
		!reflect.DeepEqual(s.Devices, map[string]string{"PC": ""}) { // never to foreign devices
		t.Fatal(s)
	}
}

func TestReadonlyShareOnlySends(t *testing.T) {
	p := sharePlan(map[string]Share{shareFID: {"/sources/Photos", "Photos", "sendonly",
		[]string{"PC"}}}, []string{"PC"}, nil, nil)
	if specs(p)[shareFID].Type != "sendonly" {
		t.Fatal(specs(p)[shareFID])
	}
}

func TestEndedShareIsUnsharedButFilesStay(t *testing.T) {
	st := map[string]jsonx.Map{shareFID: folder(shareFID, "sendreceive", "/sources/Photos")}
	p := sharePlan(nil, []string{"PC"}, st, nil)
	if len(p.Remove) != 1 || p.Remove[0].ID != shareFID || p.Remove[0].DeletePath != "" {
		t.Fatal(p.Remove)
	}
}

func TestShareStableWhenInSync(t *testing.T) {
	cur := folder(shareFID, "sendreceive", "/sources/Photos", jsonx.Map{"deviceID": "ME"},
		dev("PC", ""))
	cur["markerName"] = ".stfolder"
	p := sharePlan(map[string]Share{shareFID: {"/sources/Photos", "Photos", "sendreceive",
		[]string{"PC"}}}, []string{"PC"}, map[string]jsonx.Map{shareFID: cur}, nil)
	if _, ok := specs(p)[shareFID]; ok || len(p.Remove) != 0 {
		t.Fatal(p)
	}
}

func TestSyncthingOnlyDeviceGetsShareButNotMesh(t *testing.T) {
	p := sharePlan(map[string]Share{shareFID: {"/sources/Photos", "Photos", "sendreceive",
		[]string{phone}}}, []string{phone}, nil, map[string]string{phone: "Tablet"})
	found := false
	for _, d := range p.Devices {
		found = found || (d.ID == phone && d.Name == "Tablet" &&
			reflect.DeepEqual(d.Addresses, []string{"dynamic"}))
	}
	s := specs(p)
	if !found || !reflect.DeepEqual(s[shareFID].Devices, map[string]string{phone: ""}) {
		t.Fatal(p)
	}
	if _, ok := s[config.MeshFolderID].Devices[phone]; ok {
		t.Fatal("device with Syncthing only in the group folder")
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

// A leaving holder lets go once enough complete copies exist at members that stay, even if a
// new target never comes online. Without leaving, it waits for the targets as before.
func TestLeavingReleasesWhenEnoughCopiesElsewhere(t *testing.T) {
	fid := config.RepoPrefix + "carla-x"
	full := model.Replica{Pct: 100, Valid: true}
	nodes := func(leaving bool) model.Nodes {
		return model.Nodes{
			"ME": {ID: "ME", Leaving: leaving},
			"CARLA": {ID: "CARLA", Repos: map[string]model.Repo{fid: {Copies: 2, Replicas: map[string]model.Replica{
				"ME": full, "BERND": full, "DORA": full, "OLD": {}}}}},
			"BERND": {ID: "BERND"}, "DORA": {ID: "DORA"}, "OLD": {ID: "OLD"},
		}
	}
	run := func(ns model.Nodes, tgts []string) Plan {
		in := base("ME", ns, placement.Placement{Targets: map[string][]string{fid: tgts},
			Owners: map[string]string{fid: "CARLA"}})
		in.StFolders = map[string]jsonx.Map{fid: {"id": fid, "type": Encrypted, "path": "/data/hold/" + fid}}
		return Make(in)
	}
	released := func(p Plan) bool {
		for _, r := range p.Remove {
			if r.ID == fid {
				return true
			}
		}
		return false
	}
	if released(run(nodes(false), []string{"BERND", "OLD"})) {
		t.Fatal("not leaving: must wait for the new target")
	}
	if !released(run(nodes(true), []string{"BERND", "OLD"})) {
		t.Fatal("leaving: BERND and DORA hold 2 of 2 complete copies – release")
	}
	ns := nodes(true)
	d := ns["DORA"]
	d.Leaving = true // a leaver does not count: only 1 copy stays
	ns["DORA"] = d
	if released(run(ns, []string{"BERND", "OLD"})) {
		t.Fatal("leaving: DORA leaves too, only BERND stays")
	}
}

// A device that holds the encrypted copy of a folder it subscribed to (an own device, placed
// there before the accounts were confirmed) drops the copy once it is no longer assigned; while
// it is, the share waits.
func TestShareReplacesHeldEncryptedCopy(t *testing.T) {
	const fid = "md-repo-pc-abc"
	st := map[string]jsonx.Map{fid: folder(fid, Encrypted, "/data/hold/md-repo-pc-abc")}
	shares := map[string]Share{fid: {"/sources/Fotos", "Fotos", "sendreceive", []string{"PC"}}}
	in := Input{Me: "ME", StPassword: "secret", MeshDir: "/data/mesh", HoldRoots: []string{"/data/hold"},
		StFolders: st, Shares: shares, OwnDevices: map[string]bool{"PC": true},
		Placement: map[string][]string{fid: {"ME"}}}
	p := Make(in)
	if _, ok := specs(p)[fid]; ok || len(p.Remove) != 0 {
		t.Fatalf("assigned copy touched: %+v %+v", specs(p)[fid], p.Remove)
	}
	in.Placement = map[string][]string{fid: {}}
	p = Make(in)
	if _, ok := specs(p)[fid]; ok || len(p.Remove) != 1 || p.Remove[0].ID != fid ||
		p.Remove[0].DeletePath != "/data/hold/md-repo-pc-abc" {
		t.Fatalf("copy not replaced: %+v", p.Remove)
	}
	delete(st, fid) // next run: the share is set up
	if s := specs(Make(in))[fid]; s.Type != "sendreceive" || s.Path != "/sources/Fotos" {
		t.Fatalf("share not set up: %+v", s)
	}
}

// Joined through a device (invite code, emergency card) that has left the group since.
func TestRemovedBootstrapDeviceIsNotAddedAgain(t *testing.T) {
	in := base("ME", model.Nodes{}, placement.Placement{})
	in.Bootstrap = []Bootstrap{{ID: "GONE"}, {ID: "THERE"}}
	in.ExtDevices = map[string]string{"GONE": "old"}
	in.Removed = map[string]bool{"GONE": true}
	p := Make(in)
	if len(p.Devices) != 1 || p.Devices[0].ID != "THERE" {
		t.Fatal(p.Devices)
	}
	if devs := specs(p)[config.MeshFolderID].Devices; len(devs) != 1 {
		t.Fatal(devs)
	}
}

func TestCopyOnMissingDisk(t *testing.T) {
	fid := "md-repo-pc-abc"
	plan := func(targets []string, missing map[string]bool) Plan {
		return Make(Input{Me: "ME", MeshDir: "/data/mesh", HoldRoots: []string{"/data/hold"},
			StFolders: map[string]jsonx.Map{fid: folder(fid, Encrypted, "/data/hold/"+fid)},
			Nodes: model.Nodes{"PC": {ID: "PC", Repos: map[string]model.Repo{fid: {Copies: 1,
				Replicas: map[string]model.Replica{"NEW": {Pct: 100, Valid: true}}}}}},
			Placement: map[string][]string{fid: targets}, Owners: map[string]string{fid: "PC"},
			Missing: missing})
	}
	if p := plan([]string{"NEW"}, nil); len(p.Remove) != 1 {
		t.Fatal("moved copy not released", p)
	}
	if p := plan([]string{"NEW"}, map[string]bool{fid: true}); len(p.Remove) != 0 {
		t.Fatal("the disk may come back", p.Remove)
	}
	for _, targets := range [][]string{{"NEW"}, {"ME"}} {
		p := plan(targets, map[string]bool{fid: false})
		if len(p.Remove) != 1 || p.Remove[0].DeletePath != "" {
			t.Fatal("given up", p.Remove)
		}
	}
}
