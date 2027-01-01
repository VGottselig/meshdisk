// Package syncthing: minimal REST client for Syncthing.
package syncthing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
)

// Error: Syncthing not reachable or request rejected.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// API: what the agent needs from Syncthing (replaceable in tests).
type API interface {
	MyID() (string, error)
	Version() (string, error)
	LogMessages() ([]jsonx.Map, error)
	PendingDevices() (map[string]jsonx.Map, error)
	PendingFolders() (map[string]jsonx.Map, error)
	DeleteDevice(id string) error
	PatchDevice(id string, changes jsonx.Map) error
	PauseAll() error
	ResumeAll() error
	Connections() (map[string]jsonx.Map, error)
	Folders() (map[string]jsonx.Map, error)
	Devices() (map[string]jsonx.Map, error)
	DefaultFolder() (jsonx.Map, error)
	DefaultDevice() (jsonx.Map, error)
	PutFolder(f jsonx.Map) error
	DeleteFolder(id string) error
	PatchFolder(id string, changes jsonx.Map) error
	PatchGUI(changes jsonx.Map) error
	Options() (jsonx.Map, error)
	PatchOptions(changes jsonx.Map) error
	PutDevice(d jsonx.Map) error
	FolderStatus(id string) (jsonx.Map, error)
	FolderErrors(id string) ([]jsonx.Map, error)
	Ping() bool
	Completion(folder, device string) (jsonx.Map, error)
	File(folder, file string) (jsonx.Map, error)
	Scan(folder string, subs ...string) error
	LocalChanged(folder string, limit int) ([]jsonx.Map, error)
	Revert(folder string) error
}

// Client talks to the REST interface.
type Client struct {
	URL    string
	APIKey string
	HTTP   *http.Client
}

func New(baseURL, apiKey string) *Client {
	return &Client{URL: strings.TrimRight(baseURL, "/"), APIKey: apiKey,
		HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func (c *Client) req(method, path string, body any, query url.Values, out any) error {
	u := c.URL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, u, rd)
	if err != nil {
		return &Error{err.Error()}
	}
	r.Header.Set("X-API-Key", c.APIKey)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return &Error{fmt.Sprintf("%s %s: %v", method, path, err)}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		if len(raw) > 200 {
			raw = raw[:200]
		}
		return &Error{fmt.Sprintf("%s %s: HTTP %d %q", method, path, resp.StatusCode, raw)}
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := jsonx.Decode(raw, out); err != nil {
		return &Error{fmt.Sprintf("%s %s: %v", method, path, err)}
	}
	return nil
}

func (c *Client) MyID() (string, error) {
	var m jsonx.Map
	if err := c.req("GET", "/rest/system/status", nil, nil, &m); err != nil {
		return "", err
	}
	return jsonx.Str(m["myID"]), nil
}

func (c *Client) Version() (string, error) {
	var m jsonx.Map
	if err := c.req("GET", "/rest/system/version", nil, nil, &m); err != nil {
		return "", err
	}
	return jsonx.Str(m["version"]), nil
}

// LogMessages: recent Syncthing messages [{when, level, message}].
func (c *Client) LogMessages() ([]jsonx.Map, error) {
	var m struct {
		Messages []jsonx.Map `json:"messages"`
	}
	err := c.req("GET", "/rest/system/log", nil, nil, &m)
	return m.Messages, err
}

// PendingDevices: unknown devices that tried to connect.
func (c *Client) PendingDevices() (map[string]jsonx.Map, error) {
	out := map[string]jsonx.Map{}
	err := c.req("GET", "/rest/cluster/pending/devices", nil, nil, &out)
	return out, err
}

// PendingFolders: offered folders not accepted yet.
func (c *Client) PendingFolders() (map[string]jsonx.Map, error) {
	out := map[string]jsonx.Map{}
	err := c.req("GET", "/rest/cluster/pending/folders", nil, nil, &out)
	return out, err
}

func (c *Client) DeleteDevice(id string) error {
	return c.req("DELETE", "/rest/config/devices/"+id, nil, nil, nil)
}

func (c *Client) PatchDevice(id string, changes jsonx.Map) error {
	return c.req("PATCH", "/rest/config/devices/"+id, changes, nil, nil)
}

// PauseAll: pause all connections (stays saved in the Syncthing configuration).
func (c *Client) PauseAll() error  { return c.req("POST", "/rest/system/pause", nil, nil, nil) }
func (c *Client) ResumeAll() error { return c.req("POST", "/rest/system/resume", nil, nil, nil) }

func (c *Client) Connections() (map[string]jsonx.Map, error) {
	var m struct {
		Connections map[string]jsonx.Map `json:"connections"`
	}
	err := c.req("GET", "/rest/system/connections", nil, nil, &m)
	if m.Connections == nil {
		m.Connections = map[string]jsonx.Map{}
	}
	return m.Connections, err
}

func (c *Client) Folders() (map[string]jsonx.Map, error) {
	var list []jsonx.Map
	if err := c.req("GET", "/rest/config/folders", nil, nil, &list); err != nil {
		return nil, err
	}
	out := make(map[string]jsonx.Map, len(list))
	for _, f := range list {
		out[jsonx.Str(f["id"])] = f
	}
	return out, nil
}

func (c *Client) Devices() (map[string]jsonx.Map, error) {
	var list []jsonx.Map
	if err := c.req("GET", "/rest/config/devices", nil, nil, &list); err != nil {
		return nil, err
	}
	out := make(map[string]jsonx.Map, len(list))
	for _, d := range list {
		out[jsonx.Str(d["deviceID"])] = d
	}
	return out, nil
}

func (c *Client) DefaultFolder() (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/config/defaults/folder", nil, nil, &m)
}

func (c *Client) DefaultDevice() (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/config/defaults/device", nil, nil, &m)
}

func (c *Client) PutFolder(f jsonx.Map) error {
	return c.req("PUT", "/rest/config/folders/"+url.PathEscape(jsonx.Str(f["id"])), f, nil, nil)
}

func (c *Client) DeleteFolder(id string) error {
	return c.req("DELETE", "/rest/config/folders/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) PatchFolder(id string, changes jsonx.Map) error {
	return c.req("PATCH", "/rest/config/folders/"+url.PathEscape(id), changes, nil, nil)
}

func (c *Client) PatchGUI(changes jsonx.Map) error {
	return c.req("PATCH", "/rest/config/gui", changes, nil, nil)
}

func (c *Client) Options() (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/config/options", nil, nil, &m)
}

func (c *Client) PatchOptions(changes jsonx.Map) error {
	return c.req("PATCH", "/rest/config/options", changes, nil, nil)
}

func (c *Client) PutDevice(d jsonx.Map) error {
	return c.req("PUT", "/rest/config/devices/"+jsonx.Str(d["deviceID"]), d, nil, nil)
}

func (c *Client) FolderStatus(id string) (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/db/status", nil, url.Values{"folder": {id}}, &m)
}

func (c *Client) FolderErrors(id string) ([]jsonx.Map, error) {
	var m struct {
		Errors []jsonx.Map `json:"errors"`
	}
	err := c.req("GET", "/rest/folder/errors", nil, url.Values{"folder": {id}}, &m)
	return m.Errors, err
}

func (c *Client) Ping() bool { return c.req("GET", "/rest/system/ping", nil, nil, nil) == nil }

func (c *Client) Completion(folder, device string) (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/db/completion", nil,
		url.Values{"folder": {folder}, "device": {device}}, &m)
}

// File: a file of a folder as Syncthing knows it; "availability" lists the devices that have
// the current version.
func (c *Client) File(folder, file string) (jsonx.Map, error) {
	var m jsonx.Map
	return m, c.req("GET", "/rest/db/file", nil, url.Values{"folder": {folder}, "file": {file}}, &m)
}

// Scan: scan subfolders or files (none: the whole folder) right away instead of waiting for the
// file system watcher.
func (c *Client) Scan(folder string, subs ...string) error {
	q := url.Values{"folder": {folder}}
	if len(subs) > 0 {
		q["sub"] = subs
	}
	return c.req("POST", "/rest/db/scan", nil, q, nil)
}

// LocalChanged: entries of a receive-only or encrypted folder that were changed on this disk.
func (c *Client) LocalChanged(folder string, limit int) ([]jsonx.Map, error) {
	var out struct {
		Files []jsonx.Map `json:"files"`
	}
	err := c.req("GET", "/rest/db/localchanged", nil,
		url.Values{"folder": {folder}, "page": {"1"}, "perpage": {fmt.Sprint(limit)}}, &out)
	return out.Files, err
}

// Revert drops local changes of such a folder; changed files are fetched again.
func (c *Client) Revert(folder string) error {
	return c.req("POST", "/rest/db/revert", nil, url.Values{"folder": {folder}}, nil)
}

// --- helpers for generic Syncthing objects -------------------------------------

// F: number from a Syncthing object (0 if missing).
func F(m jsonx.Map, k string) float64 {
	f, _ := jsonx.Float(m[k])
	return f
}

// I: integer from a Syncthing object.
func I(m jsonx.Map, k string) int64 { return int64(F(m, k)) }

// S: text from a Syncthing object.
func S(m jsonx.Map, k string) string { return jsonx.Str(m[k]) }

// B: truth value from a Syncthing object.
func B(m jsonx.Map, k string) bool { return jsonx.Truthy(m[k]) }

// FolderDevices: {device-id: encryptionPassword} of a folder, without me.
func FolderDevices(folder jsonx.Map, me string) map[string]string {
	out := map[string]string{}
	list, _ := folder["devices"].([]any)
	for _, x := range list {
		d, ok := x.(jsonx.Map)
		if !ok {
			continue
		}
		id := S(d, "deviceID")
		if id != me {
			out[id] = S(d, "encryptionPassword")
		}
	}
	return out
}
