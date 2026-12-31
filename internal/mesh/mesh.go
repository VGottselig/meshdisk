// Package mesh: reading and writing the shared group folder (_mesh).
//
// Rule: every node only writes nodes/<own-id>.json and invites/<other-id>.json (only the
// inviting member). group.json is written only by the founder.
//
// Entries are signed (see sign). When reading, only what is signed by the right device and
// not older than the last seen state counts; otherwise the last good state applies and the
// reason ends up in Rejected.
package mesh

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/sign"
)

// StIgnore: never transfer half-written files.
const StIgnore = "(?d).*.tmp\n"

// Rejection: an entry that was not accepted.
type Rejection struct{ ID, Why string }

// Mesh: access to the group folder.
type Mesh struct {
	Dir    string
	Signer *sign.Signer // sign own entries (nil = unsigned)
	Trust  *sign.Trust  // check entries of others (nil = accept everything)

	mu       sync.Mutex
	rejected []Rejection
}

func New(dir string, signer *sign.Signer, trust *sign.Trust) *Mesh {
	return &Mesh{Dir: dir, Signer: signer, Trust: trust}
}

// Rejected: entries rejected during the last read.
func (m *Mesh) Rejected() []Rejection {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Rejection(nil), m.rejected...)
}

func (m *Mesh) reject(id, why string) {
	m.mu.Lock()
	m.rejected = append(m.rejected, Rejection{id, why})
	m.mu.Unlock()
}

// Removed: devices removed for good {id: removal entry}.
func (m *Mesh) Removed() map[string]jsonx.Map {
	if m.Trust == nil {
		return map[string]jsonx.Map{}
	}
	return m.Trust.Data.Removed
}

func (m *Mesh) sign(doc jsonx.Map) jsonx.Map {
	if m.Signer == nil {
		return doc
	}
	return m.Signer.Sign(doc)
}

// readDir: all *.json of a folder as generic objects (without conflict copies).
func readDir(path string) map[string]jsonx.Map {
	out := map[string]jsonx.Map{}
	entries, err := os.ReadDir(path)
	if err != nil {
		return out
	}
	for _, e := range entries {
		fn := e.Name()
		if !strings.HasSuffix(fn, ".json") || strings.HasPrefix(fn, ".") ||
			strings.Contains(fn, ".sync-conflict") {
			continue
		}
		var d jsonx.Map
		if err := jsonx.ReadFile(filepath.Join(path, fn), &d); err != nil || d == nil {
			continue // half written / broken -> next round
		}
		key := jsonx.Str(d["id"])
		if key == "" {
			key = strings.TrimSuffix(fn, ".json")
		}
		out[key] = d
	}
	return out
}

// check: "" if acceptable – validly signed, or unsigned from a device that has never signed
// (transition from older versions).
func (m *Mesh) check(doc jsonx.Map, signerID string) string {
	_, hasSig := doc["sig"]
	_, hasCert := doc["cert"]
	if hasSig || hasCert {
		return sign.Verify(doc, signerID)
	}
	if m.Trust.HasSigned(signerID) {
		return "not signed"
	}
	return ""
}

func toNodes(raw map[string]jsonx.Map) model.Nodes {
	out := model.Nodes{}
	for id, d := range raw {
		var n model.Node
		if err := jsonx.Convert(d, &n); err != nil {
			continue
		}
		if n.ID == "" {
			n.ID = id
		}
		out[id] = n
	}
	return out
}

// acceptRemovals: removed/<id>.json – devices removed for good (separate folder so that a
// device still running does not overwrite the entry with its node file).
func (m *Mesh) acceptRemovals() bool {
	t, changed := m.Trust.Data, false
	raw := readDir(filepath.Join(m.Dir, "removed"))
	ids := make([]string, 0, len(raw))
	for id := range raw {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, nid := range ids {
		doc := raw[nid]
		if _, done := t.Removed[nid]; done || !jsonx.Truthy(doc["removed"]) {
			continue
		}
		signer := jsonx.Str(doc["removed_by"])
		if signer == "" {
			signer = nid
		}
		why := sign.Verify(doc, signer)
		if why == "" && signer != nid {
			// only a device of the same account may remove – account as in the placement
			groups := placement.AccountGroups(toNodes(t.Nodes))
			g, ok := groups[nid]
			if !ok || groups[signer] != g {
				why = "only a device of the same account may remove"
			}
		}
		if why != "" {
			m.reject(nid, "Removal: "+why)
			continue
		}
		t.Removed[nid] = doc
		changed = true
	}
	return changed
}

func (m *Mesh) acceptNodes(raw map[string]jsonx.Map) map[string]jsonx.Map {
	m.mu.Lock()
	m.rejected = nil
	m.mu.Unlock()
	changed := m.acceptRemovals()
	t := &m.Trust.Data
	out := map[string]jsonx.Map{}
	ids := make([]string, 0, len(raw))
	for id := range raw {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, nid := range ids {
		doc := raw[nid]
		if _, gone := t.Removed[nid]; gone {
			continue
		}
		why := m.check(doc, nid)
		prev, hasPrev := t.Nodes[nid]
		if why == "" && hasPrev && jsonx.Str(doc["heartbeat"]) < jsonx.Str(prev["heartbeat"]) {
			why = "older than the last seen entry"
		}
		if why != "" {
			m.reject(nid, why)
			if hasPrev {
				out[nid] = prev // last good state
			}
			continue
		}
		if _, signed := doc["sig"]; signed && !m.Trust.HasSigned(nid) {
			t.Signed = append(t.Signed, nid)
			changed = true
		}
		if !hasPrev || !reflect.DeepEqual(prev, doc) {
			t.Nodes[nid] = doc
			changed = true
		}
		out[nid] = doc
	}
	// A member leaves only with a signed removal. A missing or unreadable file (e.g. just being
	// replaced) means nothing: the last good state stays valid.
	for nid, prev := range t.Nodes {
		_, gone := t.Removed[nid]
		if _, ok := out[nid]; !ok && !gone {
			out[nid] = prev
		}
	}
	if changed {
		_ = m.Trust.Save()
	}
	return out
}

// EnsureLayout creates the subfolders and .stignore.
func (m *Mesh) EnsureLayout() error {
	// .stfolder: Syncthing's marker. The group folder always lives in our own config folder, so
	// a missing marker never means "disk not mounted" – recreate it, or the folder stays in the
	// error state "folder marker missing" and the member list never arrives.
	for _, d := range []string{"nodes", "invites", "removed", "versions", "requests", ".stfolder"} {
		if err := os.MkdirAll(filepath.Join(m.Dir, d), 0o755); err != nil {
			return err
		}
	}
	ign := filepath.Join(m.Dir, ".stignore")
	if _, err := os.Stat(ign); os.IsNotExist(err) {
		return os.WriteFile(ign, []byte(StIgnore), 0o644)
	}
	return nil
}

// --- group -----------------------------------------------------------------

func (m *Mesh) groupPath() string { return filepath.Join(m.Dir, "group.json") }

// ReadGroup: group settings (defaults, overridden by group.json).
func (m *Mesh) ReadGroup() config.Group {
	g := config.GroupDefaults()
	var raw jsonx.Map
	if err := jsonx.ReadFile(m.groupPath(), &raw); err == nil {
		config.ApplyGroup(&g, raw)
	}
	return g
}

func (m *Mesh) HasGroup() bool {
	_, err := os.Stat(m.groupPath())
	return err == nil
}

func groupDefaultsMap() jsonx.Map {
	d, _ := jsonx.ToMap(config.GroupDefaults())
	return d
}

// SetGroup: create or change group settings (founder only).
func (m *Mesh) SetGroup(updates jsonx.Map) error {
	var g jsonx.Map
	if err := jsonx.ReadFile(m.groupPath(), &g); err != nil || g == nil {
		g = groupDefaultsMap()
	}
	for k, v := range updates {
		g[k] = v
	}
	return jsonx.WriteAtomic(m.groupPath(), g, 0o644)
}

// InitGroup creates group.json once.
func (m *Mesh) InitGroup(overrides jsonx.Map) error {
	if m.HasGroup() {
		return nil
	}
	g := groupDefaultsMap()
	for k, v := range overrides {
		g[k] = v
	}
	return jsonx.WriteAtomic(m.groupPath(), g, 0o644)
}

// --- nodes -----------------------------------------------------------------

// ReadNodesRaw: accepted entries as generic objects.
func (m *Mesh) ReadNodesRaw() map[string]jsonx.Map {
	raw := readDir(filepath.Join(m.Dir, "nodes"))
	if m.Trust == nil {
		return raw
	}
	return m.acceptNodes(raw)
}

// ReadNodes: accepted entries of all devices.
func (m *Mesh) ReadNodes() model.Nodes { return toNodes(m.ReadNodesRaw()) }

// ReadNodeVersions: all versions of a node's file, including conflict copies.
func (m *Mesh) ReadNodeVersions(deviceID string) []model.Node {
	d := filepath.Join(m.Dir, "nodes")
	entries, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []model.Node
	for _, e := range entries {
		fn := e.Name()
		if !strings.HasPrefix(fn, deviceID) || !strings.HasSuffix(fn, ".json") {
			continue
		}
		var n model.Node
		if err := jsonx.ReadFile(filepath.Join(d, fn), &n); err != nil {
			continue
		}
		out = append(out, n)
	}
	return out
}

// ReadNode: the entry of a device as it is on disk (unchecked, without conflict copies).
func (m *Mesh) ReadNode(deviceID string) (model.Node, error) {
	var n model.Node
	err := jsonx.ReadFile(filepath.Join(m.Dir, "nodes", deviceID+".json"), &n)
	return n, err
}

// WriteNode writes the own entry (signed).
func (m *Mesh) WriteNode(n model.Node) error {
	doc, err := jsonx.ToMap(n)
	if err != nil {
		return err
	}
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "nodes", n.ID+".json"), m.sign(doc), 0o644)
}

// WriteNodeMap writes an entry in any form (tests, older versions).
func (m *Mesh) WriteNodeMap(doc jsonx.Map) error {
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "nodes", jsonx.Str(doc["id"])+".json"),
		m.sign(doc), 0o644)
}

// WriteRemoval: remove a device for good (oneself or another device of the account).
func (m *Mesh) WriteRemoval(deviceID, removedBy, name string) error {
	doc := jsonx.Map{"id": deviceID, "removed": true, "name": name,
		"heartbeat": model.ISO(model.Now())}
	if removedBy != deviceID {
		doc["removed_by"] = removedBy
	}
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "removed", deviceID+".json"), m.sign(doc), 0o644)
}

// --- invitations -----------------------------------------------------------

// ReadInvites: valid invitations {device-id: invitation}.
func (m *Mesh) ReadInvites() map[string]model.Invite {
	raw := readDir(filepath.Join(m.Dir, "invites"))
	out := map[string]model.Invite{}
	for did, d := range raw {
		if m.Trust != nil {
			if _, gone := m.Trust.Data.Removed[did]; gone {
				continue
			}
			by := jsonx.Str(d["invited_by"])
			why := m.check(d, by)
			if _, member := m.Trust.Data.Nodes[did]; why == "not signed" && member {
				why = "" // invitation from before signatures, the device has long been a member
			}
			if why != "" {
				if len(by) > 63 {
					by = by[:63]
				}
				m.reject(by, "Invitation: "+why)
				continue
			}
		}
		var inv model.Invite
		if jsonx.Convert(d, &inv) == nil {
			if inv.ID == "" {
				inv.ID = did
			}
			out[did] = inv
		}
	}
	return out
}

// WriteInvite: invite someone (signed). code: public key of the invite code used ("" = none).
func (m *Mesh) WriteInvite(deviceID, name, invitedBy, address, code string) error {
	doc := jsonx.Map{"id": deviceID, "name": name, "invited_by": invitedBy,
		"address": address, "at": model.ISO(model.Now())}
	if code != "" {
		doc["code"] = code
	}
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "invites", deviceID+".json"), m.sign(doc), 0o644)
}

// --- real-time: version lists of the holders, requests of the owners ----------
// Only encrypted names; the owner checks every entry while decrypting (AES-SIV), forged
// entries drop out. Everyone only writes into their own subfolder.

// VersionsDoc: a holder's version list for a folder.
type VersionsDoc struct {
	Folder  string  `json:"folder"`
	Holder  string  `json:"holder"`
	Updated string  `json:"updated"`
	Items   [][]any `json:"items"` // [encrypted_path, timestamp, bytes]
}

func (m *Mesh) WriteVersions(holder, folderID string, doc VersionsDoc) error {
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "versions", holder, folderID+".json"), doc, 0o644)
}

func (m *Mesh) RemoveVersions(holder, folderID string) {
	_ = os.Remove(filepath.Join(m.Dir, "versions", holder, folderID+".json"))
}

// ReadVersions: {holder: list} for a folder.
func (m *Mesh) ReadVersions(folderID string) map[string]VersionsDoc {
	out := map[string]VersionsDoc{}
	root := filepath.Join(m.Dir, "versions")
	entries, err := os.ReadDir(root)
	if err != nil {
		return out
	}
	for _, e := range entries {
		var d VersionsDoc
		if jsonx.ReadFile(filepath.Join(root, e.Name(), folderID+".json"), &d) == nil {
			out[e.Name()] = d
		}
	}
	return out
}

// ListedVersions: folders for which the holder has published a list.
func (m *Mesh) ListedVersions(holder string) []string {
	entries, err := os.ReadDir(filepath.Join(m.Dir, "versions", holder))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			out = append(out, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	return out
}

// Request: an owner's request to a holder to prepare versions.
type Request struct {
	ID     string     `json:"id"`
	Folder string     `json:"folder"`
	Holder string     `json:"holder"`
	Items  [][]string `json:"items"` // [encrypted_path, timestamp]
	At     string     `json:"at"`
}

func (m *Mesh) WriteRequest(owner, reqID string, doc Request) error {
	return jsonx.WriteAtomic(filepath.Join(m.Dir, "requests", owner, reqID+".json"), doc, 0o644)
}

func (m *Mesh) RemoveRequest(owner, reqID string) {
	_ = os.Remove(filepath.Join(m.Dir, "requests", owner, reqID+".json"))
}

func (m *Mesh) ReadRequests(owner string) map[string]Request {
	out := map[string]Request{}
	for id, d := range readDir(filepath.Join(m.Dir, "requests", owner)) {
		var r Request
		if jsonx.Convert(d, &r) == nil {
			out[id] = r
		}
	}
	return out
}
