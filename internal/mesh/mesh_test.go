package mesh

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/sign"
)

func TestRoundtripAndConflictsIgnored(t *testing.T) {
	d := t.TempDir()
	m := New(d, nil, nil)
	_ = m.EnsureLayout()
	_ = m.InitGroup(jsonx.Map{"replicas": 3})
	_ = m.InitGroup(jsonx.Map{"replicas": 9}) // only once
	_ = m.WriteNode(model.Node{ID: "X", Name: "x"})
	_ = os.WriteFile(filepath.Join(d, "nodes", "X.sync-conflict-1.json"), []byte("{}"), 0o644)
	if m.ReadGroup().Replicas != 3 {
		t.Fatal(m.ReadGroup())
	}
	nodes := m.ReadNodes()
	if len(nodes) != 1 || nodes["X"].Name != "x" {
		t.Fatal(nodes)
	}
	if _, err := os.Stat(filepath.Join(d, ".stignore")); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	t             *testing.T
	dir, meshDir  string
	a, b, c       *sign.Signer
	ida, idb, idc string
}

func setup(t *testing.T) *env {
	e := &env{t: t, dir: t.TempDir()}
	e.meshDir = filepath.Join(e.dir, "mesh")
	var err error
	for _, x := range []struct {
		s **sign.Signer
		n string
	}{{&e.a, "a"}, {&e.b, "b"}, {&e.c, "c"}} {
		if *x.s, err = sign.MakeTestHome(filepath.Join(e.dir, x.n)); err != nil {
			t.Fatal(err)
		}
	}
	e.ida, e.idb, e.idc = e.a.DeviceID(), e.b.DeviceID(), e.c.DeviceID()
	return e
}

func (e *env) mesh(s *sign.Signer, trust string) *Mesh {
	m := New(e.meshDir, s, sign.NewTrust(filepath.Join(e.dir, trust)))
	_ = m.EnsureLayout()
	return m
}

func entry(id string, ageS int, extra jsonx.Map) jsonx.Map {
	d := jsonx.Map{"id": id, "name": id[:3],
		"heartbeat": model.ISO(model.Now().Add(-time.Duration(ageS) * time.Second))}
	for k, v := range extra {
		d[k] = v
	}
	return d
}

func TestDeviceIDFormat(t *testing.T) {
	e := setup(t)
	if !regexp.MustCompile(`^([A-Z2-7]{7}-){7}[A-Z2-7]{7}$`).MatchString(e.ida) || e.ida == e.idb {
		t.Fatal(e.ida)
	}
	if !sign.DeviceIDOK(e.ida) || sign.DeviceIDOK(strings.Repeat("ABCDEFG-", 7)+"ABCDEFG") {
		t.Fatal("check characters")
	}
}

func TestSignAndVerify(t *testing.T) {
	e := setup(t)
	doc := e.a.Sign(entry(e.ida, 0, nil))
	if why := sign.Verify(doc, e.ida); why != "" {
		t.Fatal(why)
	}
	if why := sign.Verify(doc, e.idb); !strings.Contains(why, "does not belong") { // foreign certificate
		t.Fatal(why)
	}
	doc["name"] = "anders"
	if why := sign.Verify(doc, e.ida); why != "signature invalid" {
		t.Fatal(why)
	}
	if why := sign.Verify(jsonx.Map{"id": "x"}, e.ida); why != "not signed" {
		t.Fatal(why)
	}
}

func TestNoKeyYetStaysUnsigned(t *testing.T) {
	s := sign.NewSigner(filepath.Join(t.TempDir(), "leer"))
	if _, ok := s.Sign(jsonx.Map{"id": "x"})["sig"]; ok {
		t.Fatal("signed without a key")
	}
}

func TestSignatureSurvivesFileRoundtrip(t *testing.T) {
	e := setup(t)
	ma, mc := e.mesh(e.a, "ta.json"), e.mesh(e.c, "tc.json")
	n := model.Node{ID: e.ida, Name: "a", Heartbeat: model.ISO(model.Now()), OfferedGB: 12.5,
		Repos: map[string]model.Repo{"md-repo-a-x": {Copies: 2, SizeGB: 0.000123,
			Replicas: map[string]model.Replica{"P": {Pct: 99.5, Valid: true}}}},
		Warnings: []string{"<umlauts & special characters: äöü>"}}
	if err := ma.WriteNode(n); err != nil {
		t.Fatal(err)
	}
	got := mc.ReadNodes()
	if len(mc.Rejected()) != 0 || got[e.ida].Repos["md-repo-a-x"].SizeGB != 0.000123 {
		t.Fatal(mc.Rejected(), got)
	}
}

func TestForgedEntryKeepsLastGood(t *testing.T) {
	e := setup(t)
	ma, mb := e.mesh(e.a, "ta.json"), e.mesh(e.b, "tb.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, jsonx.Map{"leaving": false}))
	if _, ok := mb.ReadNodes()[e.ida]; !ok {
		t.Fatal("fehlt")
	}
	// B writes A leaving in A's name – with its own signature
	_ = New(e.meshDir, nil, nil).WriteNodeMap(e.b.Sign(entry(e.ida, 0, jsonx.Map{"leaving": true})))
	got := mb.ReadNodes()
	if got[e.ida].Leaving || len(mb.Rejected()) == 0 { // last good state
		t.Fatal(got[e.ida], mb.Rejected())
	}
}

// Only a signed removal ends a membership – not a file that is missing or half written.
func TestMissingEntryKeepsLastGood(t *testing.T) {
	e := setup(t)
	ma, mb := e.mesh(e.a, "ta.json"), e.mesh(e.b, "tb.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	mb.ReadNodes()
	file := filepath.Join(e.meshDir, "nodes", e.ida+".json")
	_ = os.WriteFile(file, []byte(`{"id": "`), 0o644)
	if _, ok := mb.ReadNodes()[e.ida]; !ok {
		t.Fatal("half written: member lost")
	}
	_ = os.Remove(file)
	if _, ok := mb.ReadNodes()[e.ida]; !ok {
		t.Fatal("missing: member lost")
	}
	if _, ok := e.mesh(e.b, "tb.json").ReadNodes()[e.ida]; !ok {
		t.Fatal("missing after a restart: member lost")
	}
	_ = ma.WriteRemoval(e.ida, e.ida, "a")
	if _, ok := mb.ReadNodes()[e.ida]; ok {
		t.Fatal("removed, but still there")
	}
}

func TestUnsignedAfterSignedIsRejected(t *testing.T) {
	e := setup(t)
	ma, mb := e.mesh(e.a, "ta.json"), e.mesh(nil, "tb.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	reader := e.mesh(e.c, "tc.json")
	reader.ReadNodes()
	_ = mb.WriteNodeMap(entry(e.ida, 0, jsonx.Map{"leaving": true})) // unsigned, e.g. forged
	got := reader.ReadNodes()
	if got[e.ida].Leaving || reader.Rejected()[0].Why != "not signed" {
		t.Fatal(got, reader.Rejected())
	}
}

func TestUnsignedFromOldVersionAccepted(t *testing.T) {
	e := setup(t)
	_ = New(e.meshDir, nil, nil).WriteNodeMap(entry("ALT", 0, nil))
	if _, ok := e.mesh(e.c, "tc.json").ReadNodes()["ALT"]; !ok {
		t.Fatal("alter Eintrag abgelehnt")
	}
}

func TestReplayOfOlderEntryRejected(t *testing.T) {
	e := setup(t)
	ma, mc := e.mesh(e.a, "ta.json"), e.mesh(e.c, "tc.json")
	old := e.a.Sign(entry(e.ida, 600, jsonx.Map{"leaving": true}))
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	mc.ReadNodes()
	_ = New(e.meshDir, nil, nil).WriteNodeMap(old) // genuinely signed, but old
	got := mc.ReadNodes()
	if got[e.ida].Leaving || !strings.Contains(mc.Rejected()[0].Why, "older") {
		t.Fatal(got, mc.Rejected())
	}
}

func TestOldUnsignedInviteOnlyForKnownMembers(t *testing.T) {
	e := setup(t)
	ma, mc := e.mesh(e.a, "ta.json"), e.mesh(e.c, "tc.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	old := New(e.meshDir, nil, nil)
	_ = old.WriteNodeMap(entry("OLDMEMBER", 0, nil))
	mc.ReadNodes()
	_ = old.WriteInvite("OLDMEMBER", "old", e.ida, "", "")     // from before signatures
	_ = old.WriteInvite("STRANGER", "stranger", e.ida, "", "") // forged
	inv := mc.ReadInvites()
	if _, ok := inv["OLDMEMBER"]; !ok || len(inv) != 1 {
		t.Fatal(inv)
	}
}

// acct: entry of a device of the account with key K (signed by the account).
func acct(id string) jsonx.Map {
	const k = "KKKK-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"
	return entry(id, 0, jsonx.Map{"account": config.AccountID(k), "account_key": config.AccountPublicKey(k),
		"account_sig": config.AccountSign(k, id)})
}

func TestSelfRemoval(t *testing.T) {
	e := setup(t)
	ma, mc := e.mesh(e.a, "ta.json"), e.mesh(e.c, "tc.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	mc.ReadNodes()
	_ = ma.WriteRemoval(e.ida, e.ida, "a")
	if _, ok := mc.ReadNodes()[e.ida]; ok {
		t.Fatal("still there")
	}
	if _, ok := mc.Removed()[e.ida]; !ok {
		t.Fatal("not removed")
	}
}

func TestSiblingMayRemoveStrangerMayNot(t *testing.T) {
	e := setup(t)
	ma, mb, mc := e.mesh(e.a, "ta.json"), e.mesh(e.b, "tb.json"), e.mesh(e.c, "tc.json")
	_ = ma.WriteNodeMap(acct(e.ida))
	_ = mb.WriteNodeMap(acct(e.idb))
	_ = mc.WriteNodeMap(entry(e.idc, 0, nil))
	reader := e.mesh(e.c, "tr.json")
	reader.ReadNodes()
	_ = mc.WriteRemoval(e.ida, e.idc, "a") // Fremder: abgelehnt
	if _, ok := reader.ReadNodes()[e.ida]; !ok {
		t.Fatal("removed by a stranger")
	}
	if !strings.Contains(reader.Rejected()[0].Why, "same account") {
		t.Fatal(reader.Rejected())
	}
	_ = os.Remove(filepath.Join(e.meshDir, "removed", e.ida+".json"))
	_ = mb.WriteRemoval(e.ida, e.idb, "a") // own account: allowed
	if _, ok := reader.ReadNodes()[e.ida]; ok {
		t.Fatal("not removed")
	}
}

func TestUnsignedRemovalRejected(t *testing.T) {
	e := setup(t)
	ma, mc := e.mesh(e.a, "ta.json"), e.mesh(e.c, "tc.json")
	_ = ma.WriteNodeMap(entry(e.ida, 0, nil))
	mc.ReadNodes()
	_ = New(e.meshDir, nil, nil).WriteRemoval(e.ida, e.ida, "")
	if _, ok := mc.ReadNodes()[e.ida]; !ok {
		t.Fatal("unsigniert entfernt")
	}
}
