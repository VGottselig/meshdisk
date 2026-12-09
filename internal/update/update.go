// Package update: is there a newer MeshDisk? Asks GitHub for the latest release of the
// repository – a plain GET without any data about the device or the group.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Repo: where releases are published.
const Repo = "VGottselig/meshdisk"

// Interval between two checks while MeshDisk runs.
const Interval = 12 * time.Hour

// Info: result of the last check.
type Info struct {
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"` // without "v"
	URL     string `json:"url,omitempty"`    // release page
	Notes   string `json:"notes,omitempty"`  // release notes (Markdown)
	Newer   bool   `json:"newer"`
	Checked string `json:"checked,omitempty"` // ISO time of the last attempt
	Error   string `json:"error,omitempty"`
}

// Checker: checks now and then; Enabled is asked before every automatic check.
type Checker struct {
	Current string
	API     string // releases/latest URL (replaceable in tests)
	Client  *http.Client
	Enabled func() bool
	Log     func(string)

	mu       sync.Mutex
	info     Info
	logged   string
	checking bool
}

func New(current string) *Checker {
	return &Checker{
		Current: current,
		API:     "https://api.github.com/repos/" + Repo + "/releases/latest",
		Client:  &http.Client{Timeout: 20 * time.Second},
		info:    Info{Current: current},
	}
}

// Info: copy of the last result.
func (c *Checker) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info
}

// Check asks GitHub now.
func (c *Checker) Check(ctx context.Context) (Info, error) {
	c.mu.Lock()
	if c.checking { // a check is already running: its result comes with the next status
		info := c.info
		c.mu.Unlock()
		return info, nil
	}
	c.checking = true
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.checking = false; c.mu.Unlock() }()

	rel, err := c.fetch(ctx)
	c.mu.Lock()
	c.info.Current = c.Current
	c.info.Checked = time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		c.info.Error = err.Error()
	} else {
		c.info.Error = ""
		c.info.Latest = strings.TrimPrefix(rel.Tag, "v")
		c.info.URL = rel.URL
		c.info.Notes = rel.Body
		c.info.Newer = Newer(c.info.Latest, c.Current)
	}
	info := c.info
	announce := info.Newer && c.logged != info.Latest
	if announce {
		c.logged = info.Latest
	}
	c.mu.Unlock()
	if announce && c.Log != nil {
		c.Log(fmt.Sprintf("MeshDisk %s is available (running %s): %s", info.Latest, info.Current, info.URL))
	}
	return info, err
}

type release struct {
	Tag        string `json:"tag_name"`
	URL        string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

func (c *Checker) fetch(ctx context.Context) (release, error) {
	var rel release
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.API, nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MeshDisk/"+c.Current)
	resp, err := c.Client.Do(req)
	if err != nil {
		return rel, errors.New("GitHub not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return rel, errors.New("no release published yet")
	}
	if resp.StatusCode != http.StatusOK {
		return rel, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return rel, errors.New("unexpected answer from GitHub")
	}
	if rel.Tag == "" {
		return rel, errors.New("unexpected answer from GitHub")
	}
	return rel, nil
}

// Run: first check shortly after the start, then every Interval – as long as Enabled says
// yes. Ends when ctx ends.
func (c *Checker) Run(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if c.Enabled == nil || c.Enabled() {
			_, _ = c.Check(ctx)
		}
		t.Reset(Interval)
	}
}

// Newer: is latest a later version than current? "0.5.0" > "0.4.1", "0.5.0" > "0.5.0-dev",
// "0.5" = "0.5.0". Unreadable numbers count as no update.
func Newer(latest, current string) bool {
	ln, lpre, ok1 := parse(latest)
	cn, cpre, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range ln {
		if ln[i] != cn[i] {
			return ln[i] > cn[i]
		}
	}
	// same numbers: a release beats a pre-release or local build (-dev) of it
	return lpre == "" && cpre != ""
}

func parse(v string) ([3]int, string, bool) {
	var n [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	num, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(num, ".")
	if num == "" || len(parts) > 3 {
		return n, "", false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, "", false
		}
		n[i] = x
	}
	return n, pre, true
}
