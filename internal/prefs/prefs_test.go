package prefs

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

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
		filepath.Join(r.data, "hold"), filepath.Join(r.data, "hold2")} {
		_ = os.MkdirAll(d, 0o755)
	}
	r.s = config.Defaults("a")
	r.s.ConfigDir = filepath.Join(r.tmp, "cfg")
	r.s.HoldDir = filepath.Join(r.data, "hold")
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
	want := []Source{{Path: music, Slug: "music", Copies: 1}}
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

func TestArchiveSettingsOfOlderVersionsAreDropped(t *testing.T) {
	r := setup(t)
	_ = os.MkdirAll(r.s.ConfigDir, 0o755)
	music := filepath.Join(r.src, "Music")
	b, _ := jsonx.Marshal(m("sources", []any{m("path", music, "slug", "rc-abc", "copies", 3,
		"mode", "archive", "folder_id", "md-repo-old-abc", "adopted_from", "OLD",
		"share_id", "md-share-1")}, "schedule", "hourly", "excludes", []any{"*.tmp"}))
	_ = os.WriteFile(filepath.Join(r.s.ConfigDir, "settings.json"), b, 0o644)
	p := r.fresh()
	want := []Source{{Path: music, Slug: "rc-abc", Copies: 3}}
	if !reflect.DeepEqual(p.Get().Sources, want) {
		t.Fatal(p.Get().Sources)
	}
	// the slug stays on later changes (it is part of the folder ID)
	d, _ := p.Update(m("sources", []any{m("path", music, "copies", 2)}), nil)
	if d.Sources[0].Slug != "rc-abc" {
		t.Fatal(d.Sources)
	}
	saved, _ := os.ReadFile(filepath.Join(r.s.ConfigDir, "settings.json"))
	for _, old := range []string{"schedule", "excludes", "folder_id", "mode"} {
		if strings.Contains(string(saved), `"`+old+`"`) {
			t.Fatal(old, string(saved))
		}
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
	if p.Sources[0].Slug != "photos" ||
		!reflect.DeepEqual(p.Storages, []placement.Storage{{Path: r.s.HoldDir, OfferedGB: 7}}) {
		t.Fatal(p)
	}
}

func TestPersisted(t *testing.T) {
	r := setup(t)
	_, _ = r.p.Update(m("keep_days", 14, "availability", "irregular"), nil)
	p := r.fresh().Get()
	if p.KeepDays != 14 || p.Availability != "irregular" {
		t.Fatal(p)
	}
}

func TestValidation(t *testing.T) {
	r := setup(t)
	for _, bad := range []jsonx.Map{m("keep_days", 0), m("keep_days", 3651),
		m("availability", "sometimes")} {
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

func TestShareRemembersFormerDevices(t *testing.T) {
	r := setup(t)
	photos := filepath.Join(r.src, "Photos")
	d, _ := r.p.Update(m("sources", []any{m("path", photos, "share", []any{"PC", "PC"})}), nil)
	if !reflect.DeepEqual(d.Sources[0].Share, []string{"PC"}) {
		t.Fatal(d.Sources)
	}
	d, _ = r.p.Update(m("sources", []any{m("path", photos, "share", []any{})}), nil)
	if d.Sources[0].Share != nil || !reflect.DeepEqual(d.Sources[0].SharedBefore, []string{"PC"}) {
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
	nw := filepath.Join(r.src, "New")
	if p, err := r.p.ReceivedPath(nw); err != nil || p != nw {
		t.Fatal(p, err)
	}
	if fi, err := os.Stat(nw); err != nil || !fi.IsDir() {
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

func TestRestoreTargetAndNewFolder(t *testing.T) {
	r := setup(t)
	photos := filepath.Join(r.src, "Photos")
	if _, err := r.p.RestoreTarget(r.tmp); err == nil { // only below the sources
		t.Fatal("outside allowed")
	}
	if _, err := r.p.RestoreTarget(filepath.Join(r.src, "missing")); err == nil {
		t.Fatal("missing folder allowed")
	}
	now := time.Date(2026, 12, 7, 13, 5, 0, 0, time.Local)
	a, err := r.p.NewRestoreDir(photos, now)
	if err != nil || a != filepath.Join(photos, "restored-2026-12-07-1305") {
		t.Fatal(a, err)
	}
	b, _ := r.p.NewRestoreDir(photos, now) // same minute: never the same folder
	if b != a+"-2" {
		t.Fatal(b)
	}
	if fi, err := os.Stat(b); err != nil || !fi.IsDir() {
		t.Fatal("not created")
	}
	if os.Geteuid() != 0 { // root may write anyway
		_ = os.Chmod(photos, 0o555)
		defer os.Chmod(photos, 0o755)
		if _, err := r.p.RestoreTarget(photos); err == nil || !strings.Contains(err.Error(), "not writable") {
			t.Fatal(err)
		}
	}
}

// Desktop: no roots – any folder can be backed up, restored into and used as storage.
func TestDesktopAnyFolder(t *testing.T) {
	r := setup(t)
	p := NewWithRoots(r.s, "", "")
	top, err := p.Browse("")
	if err != nil || top["path"] != "" || top["parent"] != nil {
		t.Fatal(top, err)
	}
	photos := filepath.Join(r.src, "Photos")
	if _, err := p.Update(m("sources", []any{photos}), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(m("sources", []any{"relative/folder"}), nil); err == nil {
		t.Fatal("relative path accepted")
	}
	if _, err := p.Update(m("storages", []any{m("path", filepath.Join(r.data, "hold2"), "offered_gb", 0)}), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RestoreTarget(photos); err != nil {
		t.Fatal(err)
	}
	if len(p.StorageCandidates(true)) != 0 {
		t.Fatal("candidates on the desktop")
	}
	b, err := p.Browse(photos)
	if err != nil || b["parent"] != filepath.Dir(photos) {
		t.Fatal(b, err)
	}
	if b, _ := p.Browse("/"); b["parent"] != "" { // from / back to the list of drives
		t.Fatal(b)
	}
}

func TestMissingSourcesRootExplained(t *testing.T) {
	r := setup(t)
	p := NewWithRoots(r.s, filepath.Join(r.tmp, "nonexistent"), r.data)
	if _, err := p.Browse(""); err == nil || !strings.Contains(err.Error(), "desktop mode") {
		t.Fatal(err)
	}
}

func TestDesktopDefaultsToSometimesOff(t *testing.T) {
	r := setup(t)
	if a := NewWithRoots(r.s, r.src, r.data).Get().Availability; a != config.Always {
		t.Fatal("container:", a)
	}
	s := *r.s
	s.Desktop, s.ConfigDir = true, t.TempDir()
	if a := NewWithRoots(&s, "", "").Get().Availability; a != config.Irregular {
		t.Fatal("desktop:", a)
	}
}
