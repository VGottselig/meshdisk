// Package backup: archive with restic – one repository per backed-up folder (<repo>/<slug>).
//
// Syncthing then distributes every repository encrypted to its targets. Retention:
// snapshots of the last keep_days days (= trash period), at least the latest. Plus functions
// for restoring: browse snapshots, versions, trash, restore.
package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
)

const pruneEvery = 24 * time.Hour

// ArchiveOnly: settings with archive folders only. Syncthing transfers real-time folders
// continuously; there is no schedule and no restic for them.
func ArchiveOnly(p prefs.Data) prefs.Data {
	srcs := []prefs.Source{}
	for _, s := range p.Sources {
		if s.Mode == "" || s.Mode == prefs.Archive {
			srcs = append(srcs, s)
		}
	}
	p.Sources = srcs
	return p
}

// Summary: result of a folder's last run.
type Summary struct {
	Snapshot string  `json:"snapshot"`
	Files    int64   `json:"files"`
	Bytes    int64   `json:"bytes"`
	Added    int64   `json:"added"`
	New      int64   `json:"new"`
	Changed  int64   `json:"changed"`
	Seconds  float64 `json:"seconds"`
}

// RepoState: state of a repository.
type RepoState struct {
	LastOK      *string  `json:"last_ok,omitempty"`
	LastError   *string  `json:"last_error"`
	LastWarning *string  `json:"last_warning"`
	LastSummary *Summary `json:"last_summary,omitempty"`
	LastPrune   string   `json:"last_prune,omitempty"`
}

// State: backup-state.json.
type State struct {
	LastAttempt string                `json:"last_attempt,omitempty"`
	Repos       map[string]*RepoState `json:"repos"`
}

// IsDue: is a backup due according to the schedule? now in local time.
func IsDue(p prefs.Data, st State, now time.Time) bool {
	if len(p.Sources) == 0 {
		return false
	}
	var last time.Time
	hasLast := false
	if st.LastAttempt != "" {
		if t, err := model.ParseISO(st.LastAttempt); err == nil {
			last, hasLast = t, true
		}
	}
	switch p.Schedule {
	case "hourly":
		return !hasLast || now.Sub(last) >= time.Duration(p.EveryHours)*time.Hour
	case "daily":
		hh, mm := parseHHMM(p.DailyTime)
		slot := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
		if now.Before(slot) {
			slot = slot.AddDate(0, 0, -1)
		}
		return !hasLast || last.Before(slot)
	}
	return false
}

func parseHHMM(s string) (int, int) {
	parts := strings.SplitN(s, ":", 2)
	if len(parts) != 2 {
		return 2, 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h, m
}

// NextRun: next scheduled run (nil for manual or without folders).
func NextRun(p prefs.Data, st State, now time.Time) *string {
	if p.Schedule == "manual" || len(p.Sources) == 0 {
		return nil
	}
	var s string
	if p.Schedule == "hourly" {
		last, err := model.ParseISO(st.LastAttempt)
		if st.LastAttempt == "" || err != nil {
			s = model.ISO(model.Now())
		} else {
			s = model.ISO(last.Add(time.Duration(p.EveryHours) * time.Hour))
		}
		return &s
	}
	hh, mm := parseHHMM(p.DailyTime)
	slot := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if !slot.After(now) {
		slot = slot.AddDate(0, 0, 1)
	}
	s = model.ISO(slot)
	return &s
}

// RemovedPaths: the removed files (no folders) from `restic diff --json`.
func RemovedPaths(lines []jsonx.Map) []string {
	var out []string
	for _, l := range lines {
		p := jsonx.Str(l["path"])
		if jsonx.Str(l["message_type"]) == "change" && jsonx.Str(l["modifier"]) == "-" &&
			!strings.HasSuffix(p, "/") {
			out = append(out, p)
		}
	}
	return out
}

// TS: restic time (with nanoseconds/offset) -> ISO in UTC.
func TS(t string) string {
	if t == "" {
		return ""
	}
	if tt, err := time.Parse(time.RFC3339Nano, t); err == nil {
		return model.ISO(tt)
	}
	if len(t) >= 19 {
		return t[:19] + "Z"
	}
	return t
}

// Backup: scheduler and restic calls.
type Backup struct {
	S       *config.Settings
	Prefs   *prefs.Prefs
	Log     func(string)
	Restic  string
	Blocked func() string // reason why backing up is not allowed right now

	stateFile  string
	trigger    chan struct{}
	mu         sync.Mutex
	running    bool
	repoLocks  map[string]*sync.Mutex
	state      State
	trashCache map[string][]jsonx.Map
}

func New(s *config.Settings, p *prefs.Prefs, log func(string)) *Backup {
	b := &Backup{S: s, Prefs: p, Log: log, Restic: s.ResticBin,
		Blocked:   func() string { return "" },
		stateFile: filepath.Join(s.ConfigDir, "backup-state.json"),
		trigger:   make(chan struct{}, 1), repoLocks: map[string]*sync.Mutex{},
		trashCache: map[string][]jsonx.Map{}}
	_ = jsonx.ReadFile(b.stateFile, &b.state)
	if b.state.Repos == nil {
		b.state.Repos = map[string]*RepoState{}
	}
	if b.Restic == "" {
		b.Restic = "restic"
	}
	return b
}

func (b *Backup) save() {
	b.mu.Lock()
	st := jsonx.Clone(b.state)
	b.mu.Unlock()
	_ = jsonx.WriteAtomic(b.stateFile, st, 0o644)
}

// Running: is a backup running right now?
func (b *Backup) Running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.running
}

// RepoStatus: state of a repository (copy, nil if unknown).
func (b *Backup) RepoStatus(slug string) *RepoState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rs, ok := b.state.Repos[slug]; ok {
		c := jsonx.Clone(*rs)
		return &c
	}
	return nil
}

// Status for the web UI.
func (b *Backup) Status() jsonx.Map {
	b.mu.Lock()
	st := jsonx.Clone(b.state)
	running := b.running
	b.mu.Unlock()
	m, _ := jsonx.ToMap(st)
	m["running"] = running
	m["next_run"] = NextRun(b.prefs(), st, time.Now())
	if m["repos"] == nil {
		m["repos"] = jsonx.Map{}
	}
	return m
}

// LastOK: oldest "last success" of the folders currently backed up in the archive
// (deselected ones or those switched to real-time would otherwise count as "overdue").
func (b *Backup) LastOK() *string {
	current := map[string]bool{}
	for _, x := range b.prefs().Sources {
		current[x.Slug] = true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var min *string
	for slug, r := range b.state.Repos {
		if current[slug] && r.LastOK != nil && (min == nil || *r.LastOK < *min) {
			v := *r.LastOK
			min = &v
		}
	}
	return min
}

func (b *Backup) lock(slug string) *sync.Mutex {
	b.mu.Lock()
	defer b.mu.Unlock()
	l, ok := b.repoLocks[slug]
	if !ok {
		l = &sync.Mutex{}
		b.repoLocks[slug] = l
	}
	return l
}

type result struct {
	code   int
	stdout string
	stderr string
}

func (b *Backup) run(slug string, timeout time.Duration, args ...string) (result, error) {
	if len(args) > 0 {
		switch args[0] {
		case "snapshots", "ls", "restore", "diff":
			// read without a lock file: the repository may be a receive-only copy
			args = append([]string{args[0], "--no-lock"}, args[1:]...)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.Restic, args...)
	cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+b.S.RepoPath(slug),
		"RESTIC_PASSWORD="+b.S.RepoPassword,
		"RESTIC_CACHE_DIR="+filepath.Join(b.S.ConfigDir, "restic-cache"))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := result{stdout: out.String(), stderr: errb.String()}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			r.code = ee.ExitCode()
			return r, nil
		}
		return r, err
	}
	return r, nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (b *Backup) jsonLines(slug string, args ...string) ([]jsonx.Map, error) {
	r, err := b.run(slug, 5*time.Minute, append(args, "--json")...)
	if err != nil {
		return nil, err
	}
	if r.code != 0 {
		msg := tail(r.stderr, 300)
		if msg == "" {
			msg = "restic " + args[0] + " failed"
		}
		return nil, errors.New(msg)
	}
	var out []jsonx.Map
	sc := bufio.NewScanner(strings.NewReader(r.stdout))
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		var m jsonx.Map
		if jsonx.Decode(sc.Bytes(), &m) == nil && m != nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// HasRepo: has the repository been created?
func (b *Backup) HasRepo(slug string) bool {
	_, err := os.Stat(filepath.Join(b.S.RepoPath(slug), "config"))
	return err == nil
}

func (b *Backup) prefs() prefs.Data { return ArchiveOnly(b.Prefs.Get()) }

func (b *Backup) ensureRepo(slug string) error {
	if b.HasRepo(slug) {
		return nil
	}
	if err := os.MkdirAll(b.S.RepoPath(slug), 0o755); err != nil {
		return err
	}
	r, err := b.run(slug, time.Hour, "init")
	if err != nil {
		return err
	}
	if r.code != 0 {
		return errors.New("restic init: " + tail(r.stderr, 300))
	}
	b.Log("Backup repository " + slug + " created")
	return nil
}

// source: folder for a short name; deselected folders stay restorable.
func (b *Backup) source(slug string) error {
	for _, s := range b.prefs().Sources {
		if s.Slug == slug {
			return nil
		}
	}
	if b.HasRepo(slug) {
		return nil
	}
	return errors.New("Unknown folder")
}

func (b *Backup) repoState(slug string) *RepoState {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs, ok := b.state.Repos[slug]
	if !ok {
		rs = &RepoState{}
		b.state.Repos[slug] = rs
	}
	return rs
}

func strp(s string) *string { return &s }

func (b *Backup) backupOne(src prefs.Source, p prefs.Data) {
	slug := src.Slug
	rs := b.repoState(slug)
	started := time.Now()
	err := func() error {
		l := b.lock(slug)
		l.Lock()
		if err := b.ensureRepo(slug); err != nil {
			l.Unlock()
			return err
		}
		args := []string{"backup", "--json", "--tag", "meshdisk"}
		// do not back up Syncthing's management files of shared folders
		for _, ex := range append(append([]string{}, p.Excludes...), ".stfolder", ".stversions") {
			args = append(args, "--exclude", ex)
		}
		args = append(args, src.Path)
		r, err := b.run(slug, 6*time.Hour, args...)
		l.Unlock()
		if err != nil {
			return err
		}
		var summary jsonx.Map
		sc := bufio.NewScanner(strings.NewReader(r.stdout))
		sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
		for sc.Scan() {
			var m jsonx.Map
			if jsonx.Decode(sc.Bytes(), &m) == nil && jsonx.Str(m["message_type"]) == "summary" {
				summary = m
			}
		}
		// restic: 0 = ok, 3 = some files not readable (snapshot created anyway)
		if r.code != 0 && r.code != 3 {
			msg := tail(r.stderr, 400)
			if msg == "" {
				msg = fmt.Sprintf("Exit %d", r.code)
			}
			return errors.New(msg)
		}
		n := func(k string) int64 { f, _ := jsonx.Float(summary[k]); return int64(f) }
		snap := jsonx.Str(summary["snapshot_id"])
		if len(snap) > 8 {
			snap = snap[:8]
		}
		b.mu.Lock()
		rs.LastOK, rs.LastError, rs.LastWarning = strp(model.ISO(model.Now())), nil, nil
		if r.code == 3 {
			rs.LastWarning = strp("Some files were not readable")
		}
		rs.LastSummary = &Summary{Snapshot: snap, Files: n("total_files_processed"),
			Bytes: n("total_bytes_processed"), Added: n("data_added"), New: n("files_new"),
			Changed: n("files_changed"),
			Seconds: jsonx.Round(time.Since(started).Seconds(), 1)}
		b.mu.Unlock()
		b.Log(fmt.Sprintf("Backup %s: %d new, %d changed", slug, n("files_new"), n("files_changed")))
		b.forget(slug, p.KeepDays, rs)
		return nil
	}()
	if err != nil {
		b.mu.Lock()
		rs.LastError = strp(err.Error())
		b.mu.Unlock()
		b.Log(fmt.Sprintf("Backup %s failed: %v", slug, err))
	}
}

func (b *Backup) runBackup() {
	p := b.prefs()
	b.mu.Lock()
	b.state.LastAttempt = model.ISO(model.Now())
	b.running = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.running = false
		b.mu.Unlock()
		b.save()
	}()
	b.Log(fmt.Sprintf("Backup starting (%d folders)", len(p.Sources)))
	for _, src := range p.Sources {
		b.backupOne(src, p)
	}
	b.mu.Lock()
	b.trashCache = map[string][]jsonx.Map{}
	b.mu.Unlock()
}

func (b *Backup) forget(slug string, keepDays int, rs *RepoState) {
	b.mu.Lock()
	lastPrune := rs.LastPrune
	b.mu.Unlock()
	prune := true
	if t, err := model.ParseISO(lastPrune); err == nil && model.Now().Sub(t) <= pruneEvery {
		prune = false
	}
	args := []string{"forget", "--tag", "meshdisk", "--keep-within", fmt.Sprintf("%dd", keepDays),
		"--keep-last", "1"}
	if prune {
		args = append(args, "--prune")
	}
	l := b.lock(slug)
	l.Lock()
	r, err := b.run(slug, 6*time.Hour, args...)
	l.Unlock()
	if err != nil || r.code != 0 {
		msg := tail(r.stderr, 200)
		if err != nil {
			msg = err.Error()
		}
		b.Log("Cleanup " + slug + " failed: " + msg)
		return
	}
	if prune {
		b.mu.Lock()
		rs.LastPrune = model.ISO(model.Now())
		b.mu.Unlock()
	}
}

// --- restore --------------------------------------------------------------------

// Snapshot: one snapshot.
type Snapshot struct {
	ID    string   `json:"id"`
	Time  string   `json:"time"`
	Paths []string `json:"paths"`
}

// Snapshots: snapshots, newest first.
func (b *Backup) Snapshots(slug string, limit int) ([]Snapshot, error) {
	if err := b.source(slug); err != nil {
		return nil, err
	}
	if !b.HasRepo(slug) {
		return []Snapshot{}, nil
	}
	r, err := b.run(slug, 2*time.Minute, "snapshots", "--json")
	if err != nil {
		return nil, err
	}
	if r.code != 0 {
		return nil, errors.New(tail(r.stderr, 300))
	}
	var raw []struct {
		ID      string   `json:"id"`
		ShortID string   `json:"short_id"`
		Time    string   `json:"time"`
		Paths   []string `json:"paths"`
	}
	out := strings.TrimSpace(r.stdout)
	if out == "" {
		out = "[]"
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, err
	}
	sort.SliceStable(raw, func(i, j int) bool { return raw[i].Time > raw[j].Time })
	res := []Snapshot{}
	for i, x := range raw {
		if i >= limit {
			break
		}
		id := x.ShortID
		if id == "" && len(x.ID) >= 8 {
			id = x.ID[:8]
		}
		paths := x.Paths
		if paths == nil {
			paths = []string{}
		}
		res = append(res, Snapshot{id, TS(x.Time), paths})
	}
	return res, nil
}

// Entry: file or folder in a snapshot.
type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	MTime string `json:"mtime"`
}

func cleanPosix(p string) string {
	if p == "" {
		return "/"
	}
	return path.Clean(p)
}

// Ls: direct contents of a folder in a snapshot.
func (b *Backup) Ls(slug, snap, p string) (jsonx.Map, error) {
	if err := b.source(slug); err != nil {
		return nil, err
	}
	p = cleanPosix(p)
	items, err := b.jsonLines(slug, "ls", snap, p)
	if err != nil {
		return nil, err
	}
	entries := []Entry{}
	for _, it := range items {
		if jsonx.Str(it["struct_type"]) != "node" {
			if _, has := it["type"]; !has {
				continue
			}
		}
		ip := jsonx.Str(it["path"])
		if path.Dir(ip) != p || ip == p {
			continue
		}
		size, _ := jsonx.Float(it["size"])
		entries = append(entries, Entry{jsonx.Str(it["name"]), ip, jsonx.Str(it["type"]),
			int64(size), TS(jsonx.Str(it["mtime"]))})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		di, dj := entries[i].Type != "dir", entries[j].Type != "dir"
		if di != dj {
			return !di
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	var parent any
	if p != "/" {
		parent = path.Dir(p)
	}
	return jsonx.Map{"path": p, "parent": parent, "entries": entries}, nil
}

// Versions: all snapshots containing the file, with size and modification time.
func (b *Backup) Versions(slug, p string) ([]jsonx.Map, error) {
	p = cleanPosix(p)
	parent := path.Dir(p)
	snaps, err := b.Snapshots(slug, 60)
	if err != nil {
		return nil, err
	}
	out := []jsonx.Map{}
	var lastSig string
	for i := len(snaps) - 1; i >= 0; i-- { // old -> new
		snap := snaps[i]
		listing, err := b.Ls(slug, snap.ID, parent)
		if err != nil {
			continue
		}
		for _, e := range listing["entries"].([]Entry) {
			if e.Path != p {
				continue
			}
			sig := fmt.Sprintf("%d|%s", e.Size, e.MTime)
			out = append(out, jsonx.Map{"snapshot": snap.ID, "time": snap.Time, "size": e.Size,
				"mtime": e.MTime, "changed": sig != lastSig})
			lastSig = sig
			break
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// Trash: files present in older snapshots but missing from the latest one.
func (b *Backup) Trash(slug string) ([]jsonx.Map, error) {
	snaps, err := b.Snapshots(slug, 60)
	if err != nil {
		return nil, err
	}
	if len(snaps) < 2 {
		return []jsonx.Map{}, nil
	}
	ids := make([]string, len(snaps))
	for i, s := range snaps {
		ids[i] = s.ID
	}
	key := slug + "|" + strings.Join(ids, ",")
	b.mu.Lock()
	if hit, ok := b.trashCache[key]; ok {
		b.mu.Unlock()
		return hit, nil
	}
	b.mu.Unlock()
	latest := snaps[0]
	found := map[string]Snapshot{}
	prev := latest
	for _, older := range snaps[1:] { // new -> old: first hit = last state of the file
		diff, err := b.jsonLines(slug, "diff", older.ID, prev.ID)
		if err == nil {
			for _, p := range RemovedPaths(diff) {
				if _, ok := found[p]; !ok {
					found[p] = older
				}
			}
		}
		prev = older
	}
	paths := make([]string, 0, len(found))
	for p := range found {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	result := []jsonx.Map{}
	for _, p := range paths { // only what is really missing in the latest snapshot
		if listing, err := b.Ls(slug, latest.ID, path.Dir(p)); err == nil {
			present := false
			for _, e := range listing["entries"].([]Entry) {
				present = present || e.Path == p
			}
			if present {
				continue
			}
		}
		result = append(result, jsonx.Map{"path": p, "snapshot": found[p].ID, "time": found[p].Time})
	}
	b.mu.Lock()
	b.trashCache[key] = result
	b.mu.Unlock()
	return result, nil
}

// Restore: fetch a file/folder into a new subfolder of the restore folder.
func (b *Backup) Restore(slug, snap, p string) (string, error) {
	if err := b.source(slug); err != nil {
		return "", err
	}
	p = cleanPosix(p)
	target := filepath.Join(b.S.RestoreDir, slug, time.Now().Format("2006-01-02_150405"))
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	l := b.lock(slug)
	l.Lock()
	r, err := b.run(slug, 6*time.Hour, "restore", snap, "--target", target, "--include", p)
	l.Unlock()
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		msg := tail(r.stderr, 300)
		if msg == "" {
			msg = "Restore failed"
		}
		return "", errors.New(msg)
	}
	b.Log(fmt.Sprintf("Restored: %s (snapshot %s) to %s", p, snap, target))
	return filepath.Join(target, filepath.FromSlash(strings.TrimLeft(p, "/"))), nil
}

// --- flow -----------------------------------------------------------------------

// Loop: check every 30 s whether a backup is due (or immediately when triggered).
func (b *Backup) Loop() {
	for {
		fired := false
		select {
		case <-b.trigger:
			fired = true
		case <-time.After(30 * time.Second):
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					b.Log(fmt.Sprintf("Backup scheduler: %v", r))
				}
			}()
			if b.Blocked() != "" {
				return
			}
			p := b.prefs()
			b.mu.Lock()
			st := jsonx.Clone(b.state)
			b.mu.Unlock()
			if fired || IsDue(p, st, time.Now()) {
				if len(p.Sources) > 0 {
					b.runBackup()
				} else {
					b.Log("Backup skipped: no folders selected")
				}
			}
		}()
	}
}

// Start: scheduler in the background.
func (b *Backup) Start() { go b.Loop() }

// RunNow: trigger a backup right away.
func (b *Backup) RunNow() error {
	if b.Running() {
		return errors.New("Backup is already running")
	}
	if why := b.Blocked(); why != "" {
		return errors.New(why)
	}
	if len(b.prefs().Sources) == 0 {
		return errors.New("No archive folders selected - real-time folders are transferred " +
			"continuously")
	}
	select {
	case b.trigger <- struct{}{}:
	default:
	}
	return nil
}
