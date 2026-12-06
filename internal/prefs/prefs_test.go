package prefs

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/placement"
)

type rig struct {
	tmp, src, data string
	s              *config.Settings
	p              *Prefs
}

func setup(t *testing.T) *rig {
	r := &rig{tmp: t.TempDir()}
	r.src, r.data = filepath.Join(r.tmp, "sources"), filepath.Join(r.tmp, "data")
	for _, d := range []string{filepath.Join(r.src, "Photos", "2026"), filepath.Join(r.src, "Music"),
		filepath.Join(r.data, "hold"), filepath.Join(r.data, "hold2"), filepath.Join(r.data, "repo")} {
		_ = os.MkdirAll(d, 0o755)
	}
	r.s = config.Defaults("a")
	r.s.ConfigDir = filepath.Join(r.tmp, "cfg")
	r.s.RepoDir, r.s.HoldDir = filepath.Join(r.data, "repo"), filepath.Join(r.data, "hold")
	r.p = r.fresh()
	return r
}

func (r *rig) fresh() *Prefs { return NewWithRoots(r.s, r.src, r.data) }

func m(kv ...any) jsonx.Map {
	out := jsonx.Map{}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func TestSourcesWithCopiesAndStableSlugs(t *testing.T) {
	r := setup(t)
	photos, music := filepath.Join(r.src, "Photos"), filepath.Join(r.src, "Music")
	d, err := r.p.Update(m("sources", []any{m("path", photos, "copies", 3), music}), nil)
	if err != nil || d.Sources[0].Slug != "music" || d.Sources[0].Copies != 2 ||
		d.Sources[1].Slug != "photos" || d.Sources[1].Copies != 3 { // sorted by path
		t.Fatal(d.Sources, err)
	}
	d, _ = r.p.Update(m("sources", []any{m("path", music, "copies", 1)}), nil)
	want := []Source{{Path: music, Slug: "music", Copies: 1, Mode: Realtime}}
	if !reflect.DeepEqual(d.Sources, want) {
		t.Fatal(d.Sources)
	}
	if _, err := r.p.Update(m("sources", []any{m("path", photos, "copies", 0)}), nil); err == nil {
		t.Fatal("0 copies accepted")
	}
	if _, err := r.p.Update(m("sources", []any{r.tmp}), nil); err == nil {
		t.Fatal("outside accepted")
	}
}

func TestSlugUnique(t *testing.T) {
	if s := MakeSlug("/sources/a/Photos", map[string]bool{"photos": true}); s != "photos-2" {
		t.Fatal(s)
	}
	if s := MakeSlug("/sources/Über Uns!", nil); s != "ber-uns" { // non-ASCII letters are dropped
		t.Fatal(s)
	}
}

func TestStorages(t *testing.T) {
	r := setup(t)
	h1, h2 := filepath.Join(r.data, "hold"), filepath.Join(r.data, "hold2")
	d, err := r.p.Update(m("storages", []any{m("path", h1, "offered_gb", 1), m("path", h2, "offered_gb", 2)}), nil)
	if err != nil || r.p.OfferedGB() != 3 || len(d.Storages) != 2 {
		t.Fatal(err, d.Storages)
	}
	for _, bad := range [][]any{{}, {m("path", r.tmp, "offered_gb", 1)},
		{m("path", filepath.Join(r.data, "repo"), "offered_gb", 1)},
		{m("path", h1, "offered_gb", 1e9)}} {
		if _, err := r.p.Update(m("storages", bad), nil); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := r.p.Update(m("donate_gb", 4), nil); err == nil {
		t.Fatal("donation above storage accepted")
	}
	var c []string
	for _, x := range r.p.StorageCandidates(false) {
		c = append(c, x.Path)
	}
	sort.Strings(c)
	if !reflect.DeepEqual(c, []string{h1, h2}) {
		t.Fatal(c)
	}
}

func TestBandwidth(t *testing.T) {
	r := setup(t)
	d, err := r.p.Update(m("bandwidth", m("up_mbit", 16, "down_mbit", "0", "limit_lan", 1)), nil)
	if err != nil || d.Bandwidth != (Bandwidth{16, 0, true}) {
		t.Fatal(d.Bandwidth, err)
	}
	if _, err := r.p.Update(m("bandwidth", m("up_mbit", -1)), nil); err == nil {
		t.Fatal("negative accepted")
	}
	if MbitToKiB(16) != 1953 || MbitToKiB(0.001) != 1 || MbitToKiB(0) != 0 {
		t.Fatal(MbitToKiB(16), MbitToKiB(0.001))
	}
}

func TestBandwidthMigratedFromKiB(t *testing.T) {
	r := setup(t)
	_ = os.MkdirAll(r.s.ConfigDir, 0o755)
	_ = os.WriteFile(filepath.Join(r.s.ConfigDir, "settings.json"),
		[]byte(`{"bandwidth": {"up_kbps": 2000, "down_kbps": 0, "limit_lan": false}}`), 0o644)
	if b := r.fresh().Get().Bandwidth; b != (Bandwidth{16.4, 0, false}) {
		t.Fatal(b)
	}
}

func TestAdoptedSourceKeepsFolderID(t *testing.T) {
	r := setup(t)
	music := filepath.Join(r.src, "Music")
	d, err := r.p.Update(m("sources", []any{m("path", music, "copies", 2, "slug", "rc-abc",
		"folder_id", "md-repo-old-abc", "adopted_from", "OLD")}), nil)
	want := Source{Path: music, Slug: "rc-abc", Mode: Archive, Copies: 2,
		FolderID: "md-repo-old-abc", AdoptedFrom: "OLD"}
	if err != nil || !reflect.DeepEqual(d.Sources[0], want) {
		t.Fatal(d.Sources, err)
	}
	// stays on later changes (e.g. number of copies)
	d, _ = r.p.Update(m("sources", []any{m("path", music, "copies", 3)}), nil)
	if d.Sources[0].FolderID != "md-repo-old-abc" {
		t.Fatal(d.Sources)
	}
}

func TestNoDuplicateOrNestedSources(t *testing.T) {
	r := setup(t)
	photos := filepath.Join(r.src, "Photos")
	sub := filepath.Join(photos, "2026")
	for _, bad := range [][]any{{photos, photos}, {photos, sub}, {sub, photos}} {
		if _, err := r.p.Update(m("sources", bad), nil); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := r.p.Update(m("sources", []any{photos, filepath.Join(r.src, "Music")}), nil); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationFromOldFormat(t *testing.T) {
	r := setup(t)
	_ = os.MkdirAll(r.s.ConfigDir, 0o755)
	b, _ := jsonx.Marshal(m("sources", []any{filepath.Join(r.src, "Photos")}, "offered_gb", 7))
	_ = os.WriteFile(filepath.Join(r.s.ConfigDir, "settings.json"), b, 0o644)
	p := r.fresh().Get()
	if p.Sources[0].Slug != "photos" || p.Sources[0].Mode != Archive ||
		!reflect.DeepEqual(p.Storages, []placement.Storage{{Path: r.s.HoldDir, OfferedGB: 7}}) {
		t.Fatal(p)
	}
}

func TestPersisted(t *testing.T) {
	r := setup(t)
	_, _ = r.p.Update(m("schedule", "hourly", "every_hours", 4, "keep_days", 14), nil)
	p := r.fresh().Get()
	if p.Schedule != "hourly" || p.EveryHours != 4 || p.KeepDays != 14 {
		t.Fatal(p)
	}
}

func TestValidation(t *testing.T) {
	r := setup(t)
	for _, bad := range []jsonx.Map{m("schedule", "weekly"), m("every_hours", 0),
		m("daily_time", "25:00"), m("keep_days", 0)} {
		if _, err := r.p.Update(bad, nil); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestBrowse(t *testing.T) {
	r := setup(t)
	res, err := r.p.Browse("")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range res["dirs"].([]Dir) {
		names = append(names, d.Name)
	}
	if !reflect.DeepEqual(names, []string{"Music", "Photos"}) || res["parent"] != nil {
		t.Fatal(res)
	}
	if _, err := r.p.Browse(r.tmp); err == nil {
		t.Fatal("outside allowed")
	}
}

// --- shares --------------------------------------------------------------------

const phone = "TABLETD-EVICEX2-YZ23456-7ABCDEC-FGHIJKL-MNOPQRO-STUVWXY-Z23456S"

func TestShareGetsStableIDAndRemembersFormerDevices(t *testing.T) {
	r := setup(t)
	photos := filepath.Join(r.src, "Photos")
	d, _ := r.p.Update(m("sources", []any{m("path", photos, "share", []any{"PC", "PC"})}), nil)
	fid := d.Sources[0].ShareID
	if !strings.HasPrefix(fid, SharePrefix) || !reflect.DeepEqual(d.Sources[0].Share, []string{"PC"}) {
		t.Fatal(d.Sources)
	}
	d, _ = r.p.Update(m("sources", []any{m("path", photos, "share", []any{})}), nil)
	if d.Sources[0].Share != nil || !reflect.DeepEqual(d.Sources[0].SharedBefore, []string{"PC"}) {
		t.Fatal(d.Sources)
	}
	d, _ = r.p.Update(m("sources", []any{m("path", photos, "share", []any{"PC"})}), nil)
	if d.Sources[0].ShareID != fid { // same share as before
		t.Fatal(d.Sources)
	}
}

func TestRemovingDeviceUnsharesEverywhere(t *testing.T) {
	r := setup(t)
	_ = r.p.AddShareDevice(phone, "Tablet")
	_, _ = r.p.Update(m("sources", []any{m("path", filepath.Join(r.src, "Photos"), "share", []any{phone})}), nil)
	_ = r.p.RemoveShareDevice(phone)
	src := r.p.Get().Sources[0]
	if src.Share != nil || !reflect.DeepEqual(src.SharedBefore, []string{phone}) ||
		len(r.p.Get().ShareDevices) != 0 {
		t.Fatal(src, r.p.Get().ShareDevices)
	}
}

func TestReceivedPathRules(t *testing.T) {
	r := setup(t)
	neu := filepath.Join(r.src, "Neu")
	if p, err := r.p.ReceivedPath(neu); err != nil || p != neu {
		t.Fatal(p, err)
	}
	if fi, err := os.Stat(neu); err != nil || !fi.IsDir() {
		t.Fatal("not created")
	}
	if _, err := r.p.ReceivedPath(r.src); err == nil { // not the root
		t.Fatal("root allowed")
	}
	if _, err := r.p.ReceivedPath(filepath.Join(r.data, "x")); err == nil { // only below the sources
		t.Fatal("outside allowed")
	}
	photos := filepath.Join(r.src, "Photos")
	_ = os.WriteFile(filepath.Join(photos, "a.jpg"), nil, 0o644)
	if _, err := r.p.ReceivedPath(photos); err == nil { // not empty
		t.Fatal("non-empty allowed")
	}
}
