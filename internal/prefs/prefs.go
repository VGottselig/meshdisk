// Package prefs: user settings (config/settings.json), set in the web UI.
//
// Deliberately no environment variables: what is backed up and how changes in everyday use
// – there is exactly one place for that, the web UI. The values survive restarts.
package prefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/placement"
)

const (
	SharePrefix = "md-share-" // Syncthing folder ID of a share (plain text, own devices)
	Realtime    = "realtime"  // backup mode per folder: real-time
	Archive     = "archive"   // … or archive (restic)
	MaxCopies   = 9
)

var schedules = []string{"manual", "hourly", "daily"}

// Source: a backed-up folder.
type Source struct {
	Path         string   `json:"path"`
	Slug         string   `json:"slug"`
	Copies       int      `json:"copies"`
	Mode         string   `json:"mode"`
	FolderID     string   `json:"folder_id,omitempty"`
	AdoptedFrom  string   `json:"adopted_from,omitempty"`
	Share        []string `json:"share,omitempty"`
	ShareID      string   `json:"share_id,omitempty"`
	SharedBefore []string `json:"shared_before,omitempty"`
}

// IsRealtime: folder in real-time mode (otherwise archive).
func (s Source) IsRealtime() bool { return s.Mode == Realtime }

// Bandwidth in Mbit/s (0 = unlimited) – applies to Syncthing.
type Bandwidth struct {
	UpMbit   float64 `json:"up_mbit"`
	DownMbit float64 `json:"down_mbit"`
	LimitLAN bool    `json:"limit_lan"`
}

// ShareDevice: own device running Syncthing only.
type ShareDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Received: share accepted from another MeshDisk device of my account.
type Received struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Label string `json:"label"`
}

// Data: settings.json.
type Data struct {
	Sources      []Source            `json:"sources"`
	Excludes     []string            `json:"excludes"`
	Schedule     string              `json:"schedule"`    // manual | hourly | daily
	EveryHours   int                 `json:"every_hours"` // for hourly
	DailyTime    string              `json:"daily_time"`  // for daily (local time)
	KeepDays     int                 `json:"keep_days"`   // trash period / retention
	Storages     []placement.Storage `json:"storages"`    // storage locations for copies of others
	DonateGB     float64             `json:"donate_gb"`
	Availability string              `json:"availability"` // always | irregular
	Bandwidth    Bandwidth           `json:"bandwidth"`
	ShareDevices []ShareDevice       `json:"share_devices"`
	Received     []Received          `json:"received"`
}

func defaults(s *config.Settings) Data {
	return Data{
		Sources:      []Source{},
		Excludes:     []string{"*.tmp", "Thumbs.db", ".DS_Store"},
		Schedule:     "daily",
		EveryHours:   6,
		DailyTime:    "02:00",
		KeepDays:     30,
		Storages:     []placement.Storage{{Path: s.HoldDir, OfferedGB: 0}},
		Availability: "always",
		ShareDevices: []ShareDevice{},
		Received:     []Received{},
	}
}

// MbitToKiB: Mbit/s -> KiB/s (Syncthing unit); any limit > 0 stays > 0.
func MbitToKiB(mbit float64) int {
	if mbit <= 0 {
		return 0
	}
	v := int(mbit*1e6/8/1024 + 0.5)
	if v < 1 {
		return 1
	}
	return v
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// MakeSlug: short name of a folder, unique with respect to taken.
func MakeSlug(p string, taken map[string]bool) string {
	base := filepath.Base(strings.TrimRight(p, `/\`))
	base = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(base), "-"), "-")
	if base == "" {
		base = "ordner"
	}
	if len(base) > 24 {
		base = base[:24]
	}
	slug := base
	for i := 2; taken[slug]; i++ {
		slug = fmt.Sprintf("%s-%d", base, i)
	}
	return slug
}

// migrate takes over older settings formats.
func migrate(raw jsonx.Map, s *config.Settings) jsonx.Map {
	if list, ok := raw["sources"].([]any); ok {
		var srcs []jsonx.Map
		taken := map[string]bool{}
		for _, x := range list {
			m, ok := x.(jsonx.Map)
			if !ok {
				m = jsonx.Map{"path": jsonx.Str(x)}
			}
			if slug := jsonx.Str(m["slug"]); slug != "" {
				taken[slug] = true
			}
			srcs = append(srcs, m)
		}
		for _, m := range srcs {
			if jsonx.Str(m["slug"]) == "" {
				m["slug"] = MakeSlug(jsonx.Str(m["path"]), taken)
				taken[jsonx.Str(m["slug"])] = true
			}
			c, _ := jsonx.Int(m["copies"])
			if c == 0 {
				c = 2
			}
			m["copies"] = c
			if jsonx.Str(m["mode"]) == "" {
				m["mode"] = Archive // before real-time there was only the archive
			}
		}
		out := make([]any, len(srcs))
		for i, m := range srcs {
			out[i] = m
		}
		raw["sources"] = out
	}
	if gb, ok := raw["offered_gb"]; ok {
		if _, has := raw["storages"]; !has {
			raw["storages"] = []any{jsonx.Map{"path": s.HoldDir, "offered_gb": gb}}
		}
		delete(raw, "offered_gb")
	}
	if bw, ok := raw["bandwidth"].(jsonx.Map); ok {
		if _, old := bw["up_kbps"]; old { // formerly KiB/s
			up, _ := jsonx.Float(bw["up_kbps"])
			down, _ := jsonx.Float(bw["down_kbps"])
			raw["bandwidth"] = jsonx.Map{"up_mbit": jsonx.Round(up*8192/1e6, 1),
				"down_mbit": jsonx.Round(down*8192/1e6, 1), "limit_lan": jsonx.Truthy(bw["limit_lan"])}
		}
	}
	return raw
}

// Prefs: settings with validation and storage.
type Prefs struct {
	S           *config.Settings
	SourcesRoot string
	StorageRoot string
	path        string
	mu          sync.Mutex
	data        Data
}

// New loads the settings (roots from the Settings).
func New(s *config.Settings) *Prefs { return NewWithRoots(s, s.SourcesRoot, s.StorageRoot) }

// NewWithRoots: with custom roots (tests).
func NewWithRoots(s *config.Settings, sourcesRoot, storageRoot string) *Prefs {
	p := &Prefs{S: s, SourcesRoot: filepath.Clean(sourcesRoot),
		StorageRoot: filepath.Clean(storageRoot),
		path:        filepath.Join(s.ConfigDir, "settings.json"), data: defaults(s)}
	var raw jsonx.Map
	if err := jsonx.ReadFile(p.path, &raw); err == nil && raw != nil {
		_ = jsonx.Convert(migrate(raw, s), &p.data)
	}
	p.fixNil()
	return p
}

func (p *Prefs) fixNil() {
	if p.data.Sources == nil {
		p.data.Sources = []Source{}
	}
	if p.data.Excludes == nil {
		p.data.Excludes = []string{}
	}
	if p.data.Storages == nil {
		p.data.Storages = []placement.Storage{}
	}
	if p.data.ShareDevices == nil {
		p.data.ShareDevices = []ShareDevice{}
	}
	if p.data.Received == nil {
		p.data.Received = []Received{}
	}
}

func (p *Prefs) save() error {
	p.mu.Lock()
	d := jsonx.Clone(p.data)
	p.mu.Unlock()
	return jsonx.WriteAtomic(p.path, d, 0o644)
}

// Get: copy of all settings.
func (p *Prefs) Get() Data {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := jsonx.Clone(p.data)
	if d.Sources == nil {
		d.Sources = []Source{}
	}
	return d
}

// OfferedGB: sum of the GB provided on all storage locations.
func (p *Prefs) OfferedGB() float64 {
	total := 0.0
	for _, x := range p.Get().Storages {
		total += x.OfferedGB
	}
	return jsonx.Round(total, 2)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func uniqSorted(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range list {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func strList(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s := strings.TrimSpace(jsonx.Str(x)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (p *Prefs) sources(items []any) ([]Source, error) {
	old := map[string]Source{}
	taken := map[string]bool{}
	for _, x := range p.Get().Sources {
		old[x.Path] = x
		taken[x.Slug] = true
	}
	var out []Source
	seen := map[string]bool{}
	for _, raw := range items {
		it, ok := raw.(jsonx.Map)
		if !ok {
			it = jsonx.Map{"path": jsonx.Str(raw)}
		}
		pth := filepath.Clean(jsonx.Str(it["path"]))
		if seen[pth] {
			return nil, fmt.Errorf("%s is selected twice", pth)
		}
		if !fsx.Inside(pth, p.SourcesRoot) {
			return nil, fmt.Errorf("%s: only folders under %s are possible", pth, p.SourcesRoot)
		}
		if fi, err := os.Stat(pth); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("%s: folder not found", pth)
		}
		copies := 2
		if it["copies"] != nil {
			c, err := jsonx.Int(it["copies"])
			if err != nil {
				return nil, fmt.Errorf("%s: copies: %v", pth, err)
			}
			copies = c
		}
		if copies < 1 || copies > MaxCopies {
			return nil, fmt.Errorf("%s: copies must be between 1 and %d", pth, MaxCopies)
		}
		// mode: newly selected folders in real-time, existing ones keep their mode
		prev, had := old[pth]
		mode := jsonx.Str(it["mode"])
		if mode == "" && had {
			mode = prev.Mode
		}
		if mode == "" {
			if jsonx.Str(it["folder_id"]) != "" {
				mode = Archive
			} else {
				mode = Realtime
			}
		}
		if mode != Realtime && mode != Archive {
			return nil, fmt.Errorf("%s: unknown mode %q", pth, mode)
		}
		e := Source{Path: pth, Copies: copies, Mode: mode}
		switch {
		case had: // keep adopted backup / share
			e.Slug = prev.Slug
			e.FolderID, e.AdoptedFrom = prev.FolderID, prev.AdoptedFrom
			e.ShareID, e.SharedBefore = prev.ShareID, prev.SharedBefore
		case jsonx.Str(it["folder_id"]) != "": // adoption: continue an existing repository
			e.Slug = jsonx.Str(it["slug"])
			e.FolderID = jsonx.Str(it["folder_id"])
			e.AdoptedFrom = jsonx.Str(it["adopted_from"])
		default:
			e.Slug = MakeSlug(pth, taken)
		}
		// share with own devices (plain text, both directions). Which devices are allowed is
		// checked by the agent; here only form and bookkeeping.
		share := uniqSorted(strList(it["share"]))
		if len(share) > 0 {
			e.Share = share
			if e.ShareID == "" {
				e.ShareID = SharePrefix + randHex(8)
			}
		}
		gone := map[string]bool{}
		for _, d := range prev.Share {
			gone[d] = true
		}
		for _, d := range share {
			delete(gone, d)
		}
		if len(gone) > 0 { // ticking again = reconnecting -> notice in the web UI
			before := append([]string(nil), e.SharedBefore...)
			for d := range gone {
				before = append(before, d)
			}
			e.SharedBefore = uniqSorted(before)
		}
		taken[e.Slug] = true
		seen[pth] = true
		out = append(out, e)
	}
	for i, a := range out { // nested -> data backed up twice and quota counted twice
		for j, b := range out {
			if i != j && fsx.Inside(a.Path, b.Path) {
				return nil, fmt.Errorf("%s lies inside the already backed-up folder %s – please "+
					"choose only one of them", a.Path, b.Path)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if out == nil {
		out = []Source{}
	}
	return out, nil
}

func (p *Prefs) storages(items []any, heldByPath map[string]float64) ([]placement.Storage, error) {
	var out []placement.Storage
	seen := map[string]bool{}
	for _, raw := range items {
		it, _ := raw.(jsonx.Map)
		pth := filepath.Clean(jsonx.Str(it["path"]))
		if seen[pth] {
			continue
		}
		if !fsx.Inside(pth, p.StorageRoot) || fsx.Inside(pth, p.S.RepoDir) ||
			fsx.Inside(p.S.RepoDir, pth) {
			return nil, fmt.Errorf("%s: storage location must be under %s and must not "+
				"contain your own repository", pth, p.StorageRoot)
		}
		if fi, err := os.Stat(pth); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("%s: folder not found (volume mounted?)", pth)
		}
		gbv, err := jsonx.Float(it["offered_gb"])
		if err != nil {
			return nil, err
		}
		if gbv < 0 {
			return nil, errors.New("Storage must not be negative")
		}
		avail := fsx.Disk(pth).FreeGB + heldByPath[pth]
		if gbv > avail+1e-9 {
			return nil, fmt.Errorf("%s: only %.1f GB available", pth, avail)
		}
		seen[pth] = true
		out = append(out, placement.Storage{Path: pth, OfferedGB: jsonx.Round(gbv, 2)})
	}
	if len(out) == 0 {
		return nil, errors.New("At least one storage location is required (0 GB is allowed)")
	}
	return out, nil
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// Validate checks changes and returns the cleaned values (changed fields only).
func (p *Prefs) Validate(nw jsonx.Map, heldByPath map[string]float64) (jsonx.Map, error) {
	cur := p.Get()
	out := jsonx.Map{}
	if v, ok := nw["sources"]; ok {
		list, _ := v.([]any)
		srcs, err := p.sources(list)
		if err != nil {
			return nil, err
		}
		out["sources"] = srcs
	}
	if v, ok := nw["excludes"]; ok {
		out["excludes"] = append([]string{}, strList(v)...)
	}
	if v, ok := nw["schedule"]; ok {
		s := jsonx.Str(v)
		valid := false
		for _, x := range schedules {
			valid = valid || x == s
		}
		if !valid {
			return nil, errors.New("Unknown schedule")
		}
		out["schedule"] = s
	}
	if v, ok := nw["every_hours"]; ok {
		h, err := jsonx.Int(v)
		if err != nil || h < 1 || h > 24 {
			return nil, errors.New("Interval must be between 1 and 24 hours")
		}
		out["every_hours"] = h
	}
	if v, ok := nw["daily_time"]; ok {
		if !hhmm.MatchString(jsonx.Str(v)) {
			return nil, errors.New("Time in HH:MM format")
		}
		out["daily_time"] = jsonx.Str(v)
	}
	if v, ok := nw["keep_days"]; ok {
		d, err := jsonx.Int(v)
		if err != nil || d < 1 || d > 3650 {
			return nil, errors.New("Retention must be between 1 and 3650 days")
		}
		out["keep_days"] = d
	}
	storages := cur.Storages
	if v, ok := nw["storages"]; ok {
		list, _ := v.([]any)
		st, err := p.storages(list, heldByPath)
		if err != nil {
			return nil, err
		}
		out["storages"], storages = st, st
	}
	_, hasSt := nw["storages"]
	dv, hasDonate := nw["donate_gb"]
	if hasSt || hasDonate {
		total := 0.0
		for _, x := range storages {
			total += x.OfferedGB
		}
		donate := cur.DonateGB
		if hasDonate {
			d, err := jsonx.Float(dv)
			if err != nil {
				return nil, err
			}
			donate = d
		}
		if donate < 0 || donate > total+1e-9 {
			return nil, errors.New("Donation must be between 0 and the provided storage")
		}
		out["donate_gb"] = jsonx.Round(donate, 2)
	}
	if v, ok := nw["availability"]; ok {
		a := jsonx.Str(v)
		if a != config.Always && a != config.Irregular {
			return nil, errors.New("Availability: always or irregular")
		}
		out["availability"] = a
	}
	if v, ok := nw["bandwidth"]; ok {
		b, _ := v.(jsonx.Map)
		up, err1 := jsonx.Float(b["up_mbit"])
		down, err2 := jsonx.Float(b["down_mbit"])
		if err1 != nil || err2 != nil {
			return nil, errors.New("Bandwidth: number expected")
		}
		if up < 0 || down < 0 {
			return nil, errors.New("Bandwidth must not be negative")
		}
		out["bandwidth"] = Bandwidth{jsonx.Round(up, 2), jsonx.Round(down, 2),
			jsonx.Truthy(b["limit_lan"])}
	}
	return out, nil
}

// Update validates, applies and saves changes; returns all settings.
func (p *Prefs) Update(nw jsonx.Map, heldByPath map[string]float64) (Data, error) {
	clean, err := p.Validate(nw, heldByPath)
	if err != nil {
		return Data{}, err
	}
	p.mu.Lock()
	cur, err := jsonx.ToMap(p.data)
	if err == nil {
		for k, v := range clean {
			cur[k] = v
		}
		var d Data
		if err = jsonx.Convert(cur, &d); err == nil {
			p.data = d
			p.fixNil()
		}
	}
	p.mu.Unlock()
	if err != nil {
		return Data{}, err
	}
	if err := p.save(); err != nil {
		return Data{}, err
	}
	return p.Get(), nil
}

// --- selection helpers --------------------------------------------------------

// Dir: a subfolder in the selection.
type Dir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Browse: subfolders of a folder below the sources root.
func (p *Prefs) Browse(path string) (jsonx.Map, error) {
	if path == "" {
		path = p.SourcesRoot
	}
	path = filepath.Clean(path)
	if !fsx.Inside(path, p.SourcesRoot) {
		return nil, errors.New("Path outside the allowed folders")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, unwrapPathErr(err))
	}
	dirs := []Dir{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, Dir{e.Name(), filepath.Join(path, e.Name())})
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	var parent any
	if path != p.SourcesRoot {
		parent = filepath.Dir(path)
	}
	return jsonx.Map{"path": path, "parent": parent, "dirs": dirs}, nil
}

func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// --- shares -------------------------------------------------------------------

// AddShareDevice: add a device with Syncthing only.
func (p *Prefs) AddShareDevice(id, name string) error {
	p.mu.Lock()
	var devs []ShareDevice
	for _, x := range p.data.ShareDevices {
		if x.ID != id {
			devs = append(devs, x)
		}
	}
	devs = append(devs, ShareDevice{id, name})
	sort.SliceStable(devs, func(i, j int) bool {
		return strings.ToLower(devs[i].Name) < strings.ToLower(devs[j].Name)
	})
	p.data.ShareDevices = devs
	p.mu.Unlock()
	return p.save()
}

// RemoveShareDevice: remove a device and take it out of all shares.
func (p *Prefs) RemoveShareDevice(id string) error {
	p.mu.Lock()
	devs := []ShareDevice{}
	for _, x := range p.data.ShareDevices {
		if x.ID != id {
			devs = append(devs, x)
		}
	}
	p.data.ShareDevices = devs
	for i := range p.data.Sources {
		src := &p.data.Sources[i]
		var keep []string
		hit := false
		for _, d := range src.Share {
			if d == id {
				hit = true
			} else {
				keep = append(keep, d)
			}
		}
		if hit {
			src.Share = keep
			src.SharedBefore = uniqSorted(append(append([]string(nil), src.SharedBefore...), id))
		}
	}
	p.mu.Unlock()
	return p.save()
}

// ReceivedPath: target folder for an accepted share – below the sources root, writable,
// new or empty (otherwise foreign files would get mixed in).
func (p *Prefs) ReceivedPath(path string) (string, error) {
	pth := filepath.Clean(path)
	if path == "" || !fsx.Inside(pth, p.SourcesRoot) || pth == p.SourcesRoot {
		return "", fmt.Errorf("Please choose a folder under %s", p.SourcesRoot)
	}
	for _, x := range p.Get().Received {
		if fsx.Inside(pth, x.Path) || fsx.Inside(x.Path, pth) {
			return "", fmt.Errorf("%s overlaps with %s", pth, x.Path)
		}
	}
	if fi, err := os.Stat(pth); err == nil && fi.IsDir() && fsx.Nonempty(pth) {
		return "", fmt.Errorf("%s is not empty – please choose a new or empty folder", pth)
	}
	if err := os.MkdirAll(pth, 0o755); err != nil {
		return "", fmt.Errorf("%s: %v (mount the volume writable, without :ro)", pth,
			unwrapPathErr(err))
	}
	if !fsx.Writable(pth) {
		return "", fmt.Errorf("%s is mounted read-only – mount it without :ro for two-way "+
			"sharing", pth)
	}
	return pth, nil
}

func (p *Prefs) AddReceived(e Received) error {
	p.mu.Lock()
	p.data.Received = append(p.data.Received, e)
	sort.Slice(p.data.Received, func(i, j int) bool {
		return p.data.Received[i].Path < p.data.Received[j].Path
	})
	p.mu.Unlock()
	return p.save()
}

func (p *Prefs) RemoveReceived(id string) (Received, error) {
	p.mu.Lock()
	var hit *Received
	keep := []Received{}
	for _, x := range p.data.Received {
		if x.ID == id {
			x := x
			hit = &x
		} else {
			keep = append(keep, x)
		}
	}
	if hit == nil {
		p.mu.Unlock()
		return Received{}, errors.New("Unknown share")
	}
	p.data.Received = keep
	p.mu.Unlock()
	return *hit, p.save()
}

// Candidate: possible storage location.
type Candidate struct {
	Path string `json:"path"`
	fsx.DiskInfo
}

// StorageCandidates: mounted volumes directly below the storage root except the repository.
func (p *Prefs) StorageCandidates(mountsOnly bool) []Candidate {
	out := []Candidate{}
	entries, err := os.ReadDir(p.StorageRoot)
	if err != nil {
		return out
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		full := filepath.Join(p.StorageRoot, e.Name())
		fi, err := os.Stat(full)
		if err != nil || !fi.IsDir() || strings.HasPrefix(e.Name(), ".") ||
			fsx.Inside(full, p.S.RepoDir) || (mountsOnly && !fsx.IsMount(full)) {
			continue
		}
		out = append(out, Candidate{full, fsx.Disk(full)})
	}
	return out
}
