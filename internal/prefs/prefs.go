// Package prefs: user settings (config/settings.json), set in the web UI.
//
// Deliberately no environment variables: what is backed up and how changes in everyday use
// – there is exactly one place for that, the web UI. The values survive restarts.
package prefs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/placement"
)

const (
	// SharePrefix: separate share folders of the former archive mode – only still removed.
	SharePrefix = "md-share-"
	MaxCopies   = 9
)

// Source: a backed-up folder. Settings of older versions may still contain mode, folder_id,
// adopted_from and share_id (archive mode): they are ignored, such folders are backed up like
// all others from now on.
type Source struct {
	Path         string   `json:"path"`
	Slug         string   `json:"slug"`
	Copies       int      `json:"copies"`
	Share        []string `json:"share,omitempty"`
	SharedBefore []string `json:"shared_before,omitempty"`
}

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
	KeepDays     int                 `json:"keep_days"` // trash period
	Storages     []placement.Storage `json:"storages"`  // storage locations for copies of others
	DonateGB     float64             `json:"donate_gb"`
	Availability string              `json:"availability"` // always | irregular
	Bandwidth    Bandwidth           `json:"bandwidth"`
	ShareDevices []ShareDevice       `json:"share_devices"`
	Received     []Received          `json:"received"`
	// NoUpdateCheck: do not ask GitHub for newer versions (Settings → Updates).
	NoUpdateCheck bool `json:"no_update_check"`
}

func defaults(s *config.Settings) Data {
	avail := config.Always
	if s.Desktop { // a Windows/Mac computer is usually off now and then
		avail = config.Irregular
	}
	return Data{
		Sources:      []Source{},
		KeepDays:     30,
		Storages:     []placement.Storage{{Path: s.HoldDir, OfferedGB: 0}},
		Availability: avail,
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
		base = "folder"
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
	p := &Prefs{S: s, SourcesRoot: cleanRoot(sourcesRoot), StorageRoot: cleanRoot(storageRoot),
		path: filepath.Join(s.ConfigDir, "settings.json"), data: defaults(s)}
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
	return jsonx.WriteDurable(p.path, d, 0o644)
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
		if !p.inSources(pth) {
			return nil, fmt.Errorf("%s: only folders under %s are possible", pth, p.sourcesName())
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
		prev, had := old[pth]
		e := Source{Path: pth, Copies: copies}
		if had { // the slug is part of the folder ID: keep it
			e.Slug, e.SharedBefore = prev.Slug, prev.SharedBefore
		} else {
			e.Slug = MakeSlug(pth, taken)
		}
		// share with own devices (plain text, both directions). Which devices are allowed is
		// checked by the agent; here only form and bookkeeping.
		share := uniqSorted(strList(it["share"]))
		if len(share) > 0 {
			e.Share = share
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
		if p.StorageRoot != "" && !fsx.Inside(pth, p.StorageRoot) {
			return nil, fmt.Errorf("%s: storage location must be under %s", pth, p.StorageRoot)
		}
		if p.StorageRoot == "" && !filepath.IsAbs(pth) {
			return nil, fmt.Errorf("%s: please choose a folder", pth)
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
	if v, ok := nw["keep_days"]; ok {
		d, err := jsonx.Int(v)
		if err != nil || d < 1 || d > 3650 {
			return nil, errors.New("Trash period must be between 1 and 3650 days")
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
	if v, ok := nw["no_update_check"]; ok {
		out["no_update_check"] = jsonx.Truthy(v)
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

// Browse: subfolders of a folder below the sources root. Without a root (desktop) the top
// level lists the drives (Windows) or / and the home folder.
func (p *Prefs) Browse(path string) (jsonx.Map, error) {
	if path == "" && p.SourcesRoot == "" {
		return jsonx.Map{"path": "", "parent": nil, "dirs": fsx.Roots()}, nil
	}
	if path == "" {
		path = p.SourcesRoot
	}
	path = filepath.Clean(path)
	if !p.inSources(path) {
		return nil, errors.New("Path outside the allowed folders")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		if os.IsNotExist(err) && path == p.SourcesRoot {
			return nil, fmt.Errorf("Folder %s does not exist – mount your folders there (Docker) "+
				"or start MeshDisk in desktop mode (MESHDISK_DESKTOP=1)", path)
		}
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
	switch {
	case p.SourcesRoot == "" && filepath.Dir(path) == path:
		parent = "" // drive or / -> back to the list of drives
	case path != p.SourcesRoot:
		parent = filepath.Dir(path)
	}
	return jsonx.Map{"path": path, "parent": parent, "dirs": dirs}, nil
}

func cleanRoot(root string) string {
	if root == "" {
		return "" // desktop: no root, any folder
	}
	return filepath.Clean(root)
}

// inSources: may this folder be backed up / restored into? Desktop: any absolute path.
func (p *Prefs) inSources(path string) bool {
	if p.SourcesRoot == "" {
		return filepath.IsAbs(path)
	}
	return fsx.Inside(path, p.SourcesRoot)
}

func (p *Prefs) sourcesName() string {
	if p.SourcesRoot == "" {
		return "a drive of this computer"
	}
	return p.SourcesRoot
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
	if path == "" || !p.inSources(pth) || pth == p.SourcesRoot || filepath.Dir(pth) == pth {
		return "", fmt.Errorf("Please choose a folder under %s", p.sourcesName())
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

// ForgetGroup: the device left its group – drop everything that pointed into it: accepted
// shares from other devices of the account and shares with them. Shares with devices running
// Syncthing only stay (they do not belong to the group). The files themselves stay.
func (p *Prefs) ForgetGroup() error {
	p.mu.Lock()
	ext := map[string]bool{}
	for _, d := range p.data.ShareDevices {
		ext[d.ID] = true
	}
	p.data.Received = []Received{}
	for i := range p.data.Sources {
		src := &p.data.Sources[i]
		var keep []string
		for _, d := range src.Share {
			if ext[d] {
				keep = append(keep, d)
			}
		}
		src.Share, src.SharedBefore = keep, nil
	}
	p.mu.Unlock()
	return p.save()
}

// RestoreTarget: folder chosen for a restore – an existing, writable folder under the sources
// root.
func (p *Prefs) RestoreTarget(dir string) (string, error) {
	pth := filepath.Clean(dir)
	if dir == "" || !p.inSources(pth) {
		return "", fmt.Errorf("Please choose a folder under %s", p.sourcesName())
	}
	if fi, err := os.Stat(pth); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s: folder not found", pth)
	}
	if !fsx.Writable(pth) {
		if p.SourcesRoot == "" {
			return "", fmt.Errorf("%s is not writable – please choose another folder", pth)
		}
		return "", fmt.Errorf("%s is not writable – mount the volume without :ro, and the "+
			"folder must belong to user 1000 (or set user: in docker-compose.yml)", pth)
	}
	return pth, nil
}

// NewRestoreDir: new, empty folder restored-<date>-<time> in the chosen target – nothing
// existing is ever overwritten.
func (p *Prefs) NewRestoreDir(dir string, now time.Time) (string, error) {
	target, err := p.RestoreTarget(dir)
	if err != nil {
		return "", err
	}
	base := filepath.Join(target, "restored-"+now.Format("2006-01-02-1504"))
	for i := 1; ; i++ {
		pth := base
		if i > 1 {
			pth = fmt.Sprintf("%s-%d", base, i)
		}
		err := os.Mkdir(pth, 0o755)
		if err == nil {
			return pth, nil
		}
		if !os.IsExist(err) {
			return "", fmt.Errorf("%s: %v", pth, unwrapPathErr(err))
		}
	}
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

// StorageCandidates: mounted volumes directly below the storage root.
func (p *Prefs) StorageCandidates(mountsOnly bool) []Candidate {
	out := []Candidate{}
	if p.StorageRoot == "" { // desktop: storage locations are chosen freely
		return out
	}
	entries, err := os.ReadDir(p.StorageRoot)
	if err != nil {
		return out
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		full := filepath.Join(p.StorageRoot, e.Name())
		fi, err := os.Stat(full)
		if err != nil || !fi.IsDir() || strings.HasPrefix(e.Name(), ".") ||
			(mountsOnly && !fsx.IsMount(full)) {
			continue
		}
		out = append(out, Candidate{full, fsx.Disk(full)})
	}
	return out
}
