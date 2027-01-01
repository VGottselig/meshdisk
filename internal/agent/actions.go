package agent

// Actions from the web UI and the command line: invite, join, leave, exclude, remove,
// settings, setup.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// --- invite code and further devices of the account ---------------------------
// A new device shows a proof in its Syncthing device name as long as it has not been
// admitted. Whoever can check the proof (a device of the same account or the member who
// created the invite code) sees it as an "unknown device" and invites it.

// CreateInviteCode: invite code for a new member – a secret and the devices of the group that
// are most likely reachable. The group only learns the code's public key (open_invites in my
// entry), so any member can admit the new device, also while I am offline. Whoever invites
// while in no group founds one – with the group name given.
func (a *Agent) CreateInviteCode(name, group string) (jsonx.Map, error) {
	if err := a.Mesh.EnsureLayout(); err != nil {
		return nil, err
	}
	state := LoadState(a.S)
	if !a.Mesh.HasGroup() && len(state.Bootstrap) == 0 {
		if strings.TrimSpace(group) == "" {
			return nil, uerr("Please enter a name for the group – your first invitation founds it")
		}
		if err := a.FoundGroup(group); err != nil {
			return nil, err
		}
		state = LoadState(a.S)
	}
	now := model.Now()
	codes := map[string]InviteCode{}
	for k, v := range state.InviteCodes {
		if t, err := model.ParseISO(v.Expires); err == nil && t.After(now) {
			codes[k] = v
		}
	}
	secret := config.NewInviteSecret()
	expires := model.ISO(now.Add(inviteDays * 24 * time.Hour))
	codes[config.InvitePublicKey(secret)] = InviteCode{Name: strings.TrimSpace(name), Expires: expires}
	state.InviteCodes = codes
	if err := SaveState(a.S, state); err != nil {
		return nil, err
	}
	nodes := a.ReadNodes()
	members := a.ReachableMembers(nodes, codeMembers, false)
	if len(members) == 0 {
		members = []string{a.myID()} // founded just now: my entry is not written yet
	}
	payload := inviteCode{S: secret, M: members, A: map[string]string{}}
	for _, id := range members {
		if addr := a.memberAddress(nodes, id); addr != "" {
			payload.A[id] = addr
		}
	}
	if len(payload.A) == 0 {
		payload.A = nil
	}
	raw, _ := json.Marshal(payload)
	msg := "Invite code created"
	if n := strings.TrimSpace(name); n != "" {
		msg += " for " + n
	}
	a.Log(msg)
	a.Wake() // publish the code's public key
	return jsonx.Map{"code": "meshdisk:" + strings.TrimRight(base64.URLEncoding.EncodeToString(raw), "="),
		"expires": expires, "members": a.memberNames(nodes, members),
		"none_always": !a.anyAlways(nodes, members)}, nil
}

// inviteCode: content of an invite code.
type inviteCode struct {
	S string            `json:"s"`           // secret
	M []string          `json:"m"`           // members to connect to
	A map[string]string `json:"a,omitempty"` // their fixed addresses, if any
}

// memberAddress: fixed address a member published (or mine).
func (a *Agent) memberAddress(nodes model.Nodes, id string) string {
	if id == a.Me && a.S.Address != "" {
		return a.S.Address
	}
	if n, ok := nodes[id]; ok && len(n.Addresses) > 0 {
		return n.Addresses[0]
	}
	return ""
}

// ParseInviteCode: (members to connect to, secret) from an invite code.
func ParseInviteCode(code string) ([]reconcile.Bootstrap, string, error) {
	bad := uerr("Invite code is invalid or incomplete")
	parts := strings.SplitN(strings.TrimSpace(code), ":", 2)
	if len(parts) != 2 {
		return nil, "", bad
	}
	raw := strings.TrimRight(strings.Join(strings.Fields(parts[1]), ""), "=")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, "", bad
	}
	var d inviteCode
	if json.Unmarshal(b, &d) != nil || d.S == "" || len(d.M) == 0 {
		return nil, "", bad
	}
	var boot []reconcile.Bootstrap
	for _, id := range d.M {
		id = strings.ToUpper(strings.TrimSpace(id))
		if len(strings.ReplaceAll(id, "-", "")) != 56 {
			return nil, "", bad
		}
		boot = append(boot, reconcile.Bootstrap{ID: id, Address: d.A[id]})
	}
	return boot, d.S, nil
}

// AdvertiseJoin: a new device shows its proof in the Syncthing device name until it is
// admitted – the only thing an unknown device can show before it is let in. The proof is a
// signature over its device ID: with the account key (another device of an account in the
// group) or with the invite code's key.
func (a *Agent) AdvertiseJoin(state State, nodes model.Nodes, invites map[string]model.Invite) {
	if (!state.AccountJoin && state.JoinCode == "") || a.Me == "" {
		return
	}
	_, invited := invites[a.Me]
	joined := invited
	for nid := range nodes {
		joined = joined || nid != a.Me
	}
	var want string
	switch {
	case joined:
		want = a.S.Name
	case state.JoinCode != "":
		want = a.S.Name + " " + inviteTag + config.CompactKey(config.InvitePublicKey(state.JoinCode)) +
			"." + config.InviteSign(state.JoinCode, a.Me) + "]"
	default:
		want = a.S.Name + " " + accountTag + config.CompactKey(config.AccountPublicKey(a.S.RecoveryKey)) +
			"." + config.AccountSign(a.S.RecoveryKey, a.Me) + "]"
	}
	if cur, ok := safeMap(a.ST.Devices())[a.Me]; ok && st.S(cur, "name") != want {
		_ = a.ST.PatchDevice(a.Me, jsonx.Map{"name": want})
	}
	if joined {
		wasAccount := state.AccountJoin
		state.AccountJoin, state.JoinCode, state.KeyAdopted = false, "", false
		_ = SaveState(a.S, state)
		if wasAccount {
			a.Log("Admitted to the group as another device of the account")
		} else {
			a.Log("Admitted to the group")
		}
	}
}

// openInvites: invite codes of the group that can still be used {public key: invitation} –
// published by members (and mine, before my entry is written), not expired, not used.
func (a *Agent) openInvites(nodes model.Nodes, invites map[string]model.Invite) map[string]model.OpenInvite {
	now := model.Now()
	used := map[string]bool{}
	for _, inv := range invites {
		if inv.Code != "" {
			used[inv.Code] = true
		}
	}
	out := map[string]model.OpenInvite{}
	add := func(o model.OpenInvite) {
		if t, err := model.ParseISO(o.Expires); err == nil && t.After(now) && !used[o.Key] {
			out[o.Key] = o
		}
	}
	for _, id := range sortedNodeIDs(nodes) {
		for _, o := range nodes[id].OpenInvites {
			add(o)
		}
	}
	for k, v := range LoadState(a.S).InviteCodes {
		add(model.OpenInvite{Key: k, Name: v.Name, Expires: v.Expires})
	}
	return out
}

// pruneInviteCodes: forget my codes that expired or were used (by any member).
func (a *Agent) pruneInviteCodes(invites map[string]model.Invite) {
	state := LoadState(a.S)
	if len(state.InviteCodes) == 0 {
		return
	}
	used := map[string]string{}
	for id, inv := range invites {
		if inv.Code != "" {
			used[inv.Code] = id
		}
	}
	now, changed := model.Now(), false
	for k, v := range state.InviteCodes {
		t, err := model.ParseISO(v.Expires)
		if _, u := used[k]; u || err != nil || !t.After(now) {
			delete(state.InviteCodes, k)
			changed = true
		}
	}
	if changed {
		_ = SaveState(a.S, state)
	}
}

// AcceptPendingDevices: admit unknown devices with a valid proof. Every member does this – the
// proofs are signatures anyone can check:
//   - account: signed with the key of an account that is in the group (another device of it,
//     a replacement after a loss),
//   - invite: signed with the key of an open invite code of the group.
func (a *Agent) AcceptPendingDevices(nodes model.Nodes, invites map[string]model.Invite) {
	if !a.Mesh.HasGroup() {
		return
	}
	a.pruneInviteCodes(invites)
	pending, err := a.ST.PendingDevices()
	if err != nil {
		return
	}
	open := a.openInvites(nodes, invites)
	mine := config.AccountID(a.S.RecoveryKey)
	for _, did := range sortedKeysV(pending) {
		_, member := nodes[did]
		_, invited := invites[did]
		if member || invited {
			continue
		}
		if _, gone := a.Mesh.Removed()[did]; gone {
			continue // removed for good: an invitation would be ignored, keep the code
		}
		m := joinRE.FindStringSubmatch(st.S(pending[did], "name"))
		if m == nil {
			continue
		}
		name, kind, key, sig := strings.TrimSpace(m[1]), m[2], m[3], m[4]
		var why, code string
		if kind == "account" {
			pub := config.AccountKeyPrefix + key
			acc := config.AccountIDFor(pub)
			if !config.AccountVerify(acc, pub, did, sig) {
				continue
			}
			holder := ""
			for _, id := range sortedNodeIDs(nodes) {
				if n := nodes[id]; id != did && n.Account == acc && placement.AccountValid(n, id) {
					holder = id
					break
				}
			}
			switch {
			case acc == mine:
				why = "belongs to my account"
			case holder != "":
				why = "belongs to the account of " + nodeName(nodes, holder)
			default:
				continue // an account that is not in the group
			}
		} else {
			pub := config.InviteKeyPrefix + key
			o, ok := open[pub]
			if !ok || !config.InviteVerify(pub, did, sig) {
				continue
			}
			if o.Name != "" {
				name = o.Name
			}
			code = pub
			delete(open, pub) // once
			if state := LoadState(a.S); state.InviteCodes != nil {
				if _, own := state.InviteCodes[pub]; own {
					delete(state.InviteCodes, pub)
					_ = SaveState(a.S, state)
				}
			}
			why = "has a valid invite code"
		}
		if n, err := config.CheckName(name); err == nil {
			name = n
		} else {
			name = "device-" + strings.ToLower(model.Short(did))
		}
		if err := a.invite(did, name, "", code); err == nil {
			a.Log(fmt.Sprintf("%s (%s) %s - invited automatically", name, model.Short(did), why))
		}
	}
}

// --- exclude / remove members ------------------------------------------------

// ApplyMembership: delete removed devices from Syncthing, pause excluded ones.
func (a *Agent) ApplyMembership(state State) {
	devs := safeMap(a.ST.Devices())
	removed := a.Mesh.Removed()
	for _, did := range sortedKeysV(removed) {
		if _, ok := devs[did]; did != a.Me && ok {
			_ = a.ST.DeleteDevice(did)
			name := jsonx.Str(removed[did]["name"])
			if name == "" {
				name = model.Short(did)
			}
			a.Log(name + " was removed from the group - connection deleted")
		}
	}
	for did, d := range devs {
		if _, gone := removed[did]; did == a.Me || gone {
			continue
		}
		_, want := state.Excluded[did]
		if st.B(d, "paused") != want {
			_ = a.ST.PatchDevice(did, jsonx.Map{"paused": want})
		}
	}
}

// SetExcluded: exclude a member for me only – no connection, I hold nothing for it, and my
// backups do not end up there. Visible to everyone, reversible.
func (a *Agent) SetExcluded(deviceID string, on bool) error {
	nodes := a.ReadNodes()
	if deviceID == a.Me {
		return uerr("You cannot exclude yourself")
	}
	if _, ok := nodes[deviceID]; on && !ok {
		return uerr("Unknown member")
	}
	if on && contains(a.MyAccountDevices(nodes), deviceID) {
		return uerr("You can remove devices of your own account, not exclude them")
	}
	state := LoadState(a.S)
	if state.Excluded == nil {
		state.Excluded = map[string]string{}
	}
	name := nodes[deviceID].Name
	if name == "" {
		name = state.Excluded[deviceID]
	}
	if name == "" {
		name = model.Short(deviceID)
	}
	if on {
		state.Excluded[deviceID] = name
	} else {
		delete(state.Excluded, deviceID)
	}
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	if on {
		a.Log(name + " excluded for this device")
	} else {
		a.Log(name + " allowed again")
	}
	a.Wake()
	return nil
}

// Leave: leave the group right away. The others are told if someone is reachable (at most
// 10 seconds, see switchReady); the copies held for them are not moved first – the group
// has to cope with a device dropping out at any time anyway and redistributes on its own.
func (a *Agent) Leave() error {
	if LoadState(a.S).Switching != nil {
		return nil // already on the way out
	}
	if !a.InGroup() {
		return uerr("This device is in no group")
	}
	return a.startSwitch(nil, "")
}

// RemoveDevice: remove another device of the own account for good (e.g. a lost one).
func (a *Agent) RemoveDevice(deviceID string) error {
	if deviceID == a.Me {
		return a.Leave()
	}
	nodes := a.ReadNodes()
	if !contains(a.MyAccountDevices(nodes), deviceID) {
		return uerr("You can only remove devices of your own account")
	}
	n := nodes[deviceID]
	open := 0
	for fid, repo := range n.Repos {
		// archive of an older version: cannot be fetched any more, does not block
		if repo.Mode == model.Realtime && !a.fetched(fid) {
			open++
		}
	}
	if open > 0 {
		return uerr("%s still has %d backup(s) that have not been fetched. Fetch them under "+
			"“Restore” first, otherwise they would be lost.", nodeName(nodes, deviceID), open)
	}
	if err := a.WriteRemoval(deviceID, a.Me, n.Name); err != nil {
		return err
	}
	a.Log(nodeName(nodes, deviceID) + " removed from the group for good")
	a.Wake()
	return nil
}

// --- actions -------------------------------------------------------------------

// Invite: invite someone.
func (a *Agent) Invite(deviceID, name, address string) error {
	return a.invite(deviceID, name, address, "")
}

func (a *Agent) invite(deviceID, name, address, code string) error {
	deviceID = strings.ToUpper(strings.TrimSpace(deviceID))
	if len(strings.ReplaceAll(deviceID, "-", "")) != 56 {
		return uerr("Invalid device ID")
	}
	if strings.TrimSpace(name) == "" {
		return uerr("Name missing")
	}
	if err := a.Mesh.EnsureLayout(); err != nil {
		return err
	}
	if !a.Mesh.HasGroup() && len(LoadState(a.S).Bootstrap) == 0 {
		// whoever invites someone first founds the group
		state := LoadState(a.S)
		state.Founder = true
		if err := SaveState(a.S, state); err != nil {
			return err
		}
		_ = a.Mesh.InitGroup(a.S.GroupOverrides)
	}
	if err := a.Mesh.WriteInvite(deviceID, strings.TrimSpace(name), a.myID(),
		strings.TrimSpace(address), code); err != nil {
		return err
	}
	a.Log(fmt.Sprintf("%s (%s) invited", name, model.Short(deviceID)))
	a.Wake()
	return nil
}

// Join: join – with an invite code (meshdisk:…) or a member's device ID.
func (a *Agent) Join(deviceID, address string) error {
	secret := ""
	var boot []reconcile.Bootstrap
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(deviceID)), "meshdisk:") {
		b, s, err := ParseInviteCode(deviceID)
		if err != nil {
			return err
		}
		boot, secret = b, s
	} else {
		boot = []reconcile.Bootstrap{{ID: strings.ToUpper(strings.TrimSpace(deviceID))}}
	}
	if address = strings.TrimSpace(address); address != "" {
		boot[0].Address = address
	}
	me := a.myID()
	var list []reconcile.Bootstrap
	for _, b := range boot {
		if len(strings.ReplaceAll(b.ID, "-", "")) != 56 {
			return uerr("Invalid device ID")
		}
		if b.ID != me {
			list = append(list, b)
		}
	}
	if len(list) == 0 {
		return uerr("That is the ID of this device")
	}
	state := LoadState(a.S)
	// only a group I was admitted to (or founded) has to be left – a join that never got
	// through (e.g. a code used already) is simply replaced
	if a.wasMember() || state.Removed || state.Founder {
		return a.startSwitch(list, secret)
	}
	state.JoinRequested = model.ISO(model.Now()) // rejections before this belong to an older code
	if secret != "" {
		state.JoinCode = secret
	}
	keep := []reconcile.Bootstrap{} // devices of an earlier code stay as further ways in
	for _, b := range state.Bootstrap {
		dup := false
		for _, n := range list {
			dup = dup || n.ID == b.ID
		}
		if !dup {
			keep = append(keep, b)
		}
	}
	state.Bootstrap = append(keep, list...)
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Join requested via " + bootNames(list))
	a.Wake()
	return nil
}

// bootNames: short IDs of the devices a join goes through.
func bootNames(list []reconcile.Bootstrap) string {
	var out []string
	for _, b := range list {
		out = append(out, model.Short(b.ID))
	}
	return strings.Join(out, ", ")
}

// InGroup: is this device part of a group (with others, founded, joining or removed)?
// Then joining another group means switching.
func (a *Agent) InGroup() bool {
	me := a.myID()
	for id := range a.ReadNodes() {
		if id != me {
			return true
		}
	}
	state := LoadState(a.S)
	return len(state.Bootstrap) > 0 || state.Removed || a.Mesh.HasGroup()
}

// startSwitch: leave the current group right away and join another one. The removal is
// written now; finishSwitch (in the next runs) disconnects once it reached the old group.
// The old group redistributes what this device held for it; the own folders are uploaded
// to the new group again.
func (a *Agent) startSwitch(boot []reconcile.Bootstrap, secret string) error {
	me := a.myID()
	others := false
	for id := range a.ReadNodes() {
		others = others || id != me
	}
	state := LoadState(a.S)
	if others && !state.Removed {
		if err := a.WriteRemoval(me, me, a.S.Name); err != nil {
			return err
		}
		_ = a.ST.Scan(config.MeshFolderID, "removed") // don't wait for the file system watcher
	}
	from := a.Mesh.ReadGroup().Name
	state.Switching = &Switching{Secret: secret, From: from, Since: model.ISO(model.Now()), Boot: boot}
	if len(boot) > 0 {
		state.Switching.ID, state.Switching.Address = boot[0].ID, boot[0].Address
	}
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	if len(boot) == 0 {
		a.Log("Leaving group “" + from + "”")
	} else {
		a.Log("Leaving group “" + from + "” to join another group")
	}
	a.Wake()
	return nil
}

// switchReady: may the device disconnect from the old group? As soon as one old member has my
// removal entry (Syncthing lists it in the file's availability), at the latest after 10 seconds,
// right away if no old member is connected.
func (a *Agent) switchReady(sw *Switching) bool {
	if t, err := model.ParseISO(sw.Since); err != nil || model.Now().Sub(t) > switchWait {
		return true
	}
	old := a.ReadNodes()
	f := safeObj(a.ST.File(config.MeshFolderID, "removed/"+a.Me+".json"))
	avail, _ := f["availability"].([]any)
	for _, x := range avail {
		if id := st.S(asMap(x), "id"); id != a.Me {
			if _, member := old[id]; member {
				return true
			}
		}
	}
	conns := safeMap(a.ST.Connections())
	for id := range old {
		if id != a.Me && st.B(conns[id], "connected") {
			return false // someone could still receive it: wait
		}
	}
	return true
}

func asMap(x any) jsonx.Map {
	m, _ := x.(jsonx.Map)
	return m
}

// finishSwitch: disconnect from the old group and remove everything of it – afterwards the
// device is in the same state as before it ever joined. Then join the new group, if any.
func (a *Agent) finishSwitch(state State) {
	sw := state.Switching
	// copies held for others: at once – the new device ID starts with an empty Syncthing
	// configuration, nothing would remember them afterwards
	for fid, f := range safeMap(a.ST.Folders()) {
		if st.S(f, "type") == reconcile.Encrypted {
			_ = a.ST.DeleteFolder(fid)
		}
	}
	for _, p := range a.copyDirs() {
		_ = os.RemoveAll(p)
	}
	a.forgetGroup(&state)
	if sw.ID != "" {
		state.Bootstrap = sw.Boot
		if len(sw.Boot) == 0 {
			state.Bootstrap = []reconcile.Bootstrap{{ID: sw.ID, Address: sw.Address}}
		}
		state.JoinCode = sw.Secret
		state.JoinRequested = model.ISO(model.Now())
	}
	state.Switching = nil
	if err := SaveState(a.S, state); err != nil {
		a.Log("Leaving the group failed: " + err.Error())
		return
	}
	a.mu.Lock()
	a.removedSelf = nil
	a.mu.Unlock()
	if sw.ID != "" {
		a.Log(fmt.Sprintf("Left group “%s” – joining the new group via %s", sw.From, model.Short(sw.ID)))
	} else {
		a.Log(fmt.Sprintf("Left group “%s” – this device is in no group now", sw.From))
	}
	if a.renewIdentity() {
		return
	}
	a.Wake()
}

// renewIdentity: after leaving, the device gets a new device ID (a new Syncthing key). The old
// group keeps the old ID as removed for good; with the new one the device can be invited
// again – there as well. The recovery key, the folders and the settings stay. Only where
// MeshDisk runs Syncthing itself; the program restarts.
func (a *Agent) renewIdentity() bool {
	if a.StProcess == nil || a.Restart == nil {
		return false
	}
	a.Log("New device ID for this device – restarting")
	a.StProcess.Stop(30 * time.Second)
	home := a.S.StHome()
	var err error
	for i := 0; i < 20; i++ { // Windows keeps files locked for a moment after the process ended
		if err = os.RemoveAll(home); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		a.Log("Old Syncthing key not removed: " + err.Error())
	}
	a.Restart()
	return true
}

// forgetGroup: disconnect from every member (and from a device a join goes through) and remove
// everything of the group from disk and state. The caller saves the state.
func (a *Agent) forgetGroup(state *State) {
	old := map[string]bool{}
	for id := range a.ReadNodes() {
		old[id] = true
	}
	for id := range a.ReadInvites() {
		old[id] = true
	}
	for _, b := range state.Bootstrap {
		old[b.ID] = true
	}
	delete(old, a.Me)
	for _, id := range sortedSet(old) {
		_ = a.ST.DeleteDevice(id)
	}
	// fresh group folder: nothing of the old group may reach the new one
	_ = a.ST.DeleteFolder(config.MeshFolderID)
	_ = os.RemoveAll(a.S.MeshDir())
	_ = a.Mesh.EnsureLayout()
	if a.Mesh.Trust != nil { // removals and keys of the old group, including my own removal
		_ = a.Mesh.Trust.Reset()
	}
	// requested versions: inbox (as owner) and outboxes (as holder) belonged to the old group
	_ = os.RemoveAll(filepath.Join(a.S.ConfigDir, "inbox"))
	for _, x := range a.Prefs.Get().Storages {
		_ = os.RemoveAll(filepath.Join(x.Path, ".outbox"))
	}
	_ = os.RemoveAll(filepath.Join(a.S.HoldDir, ".outbox"))
	if err := a.Prefs.ForgetGroup(); err != nil {
		a.Log("Shares not cleaned up: " + err.Error())
	}
	state.Founder, a.S.Founder = false, false
	state.Bootstrap = []reconcile.Bootstrap{}
	state.JoinCode, state.AccountJoin, state.JoinRequested = "", false, ""
	state.Leaving, state.Removed = false, false
	state.Excluded, state.InviteCodes, state.Retired, state.Recovering = nil, nil, nil, nil
	state.RTRequests = nil
	for _, k := range state.Kept {
		_ = os.RemoveAll(k.Path)
	}
	state.Kept = nil
}

// CancelJoin: stop a join that has not been admitted yet – the device is then in no group,
// as before. A join after leaving the old group only drops the new group.
func (a *Agent) CancelJoin() error {
	state := LoadState(a.S)
	if sw := state.Switching; sw != nil {
		if sw.ID == "" {
			return uerr("No join in progress")
		}
		sw.ID, sw.Address, sw.Secret, sw.Boot = "", "", "", nil
		if err := SaveState(a.S, state); err != nil {
			return err
		}
		a.Log("Join cancelled")
		return nil
	}
	if a.wasMember() {
		return uerr("This device has already been admitted – use “Leave group” instead")
	}
	if len(state.Bootstrap) == 0 {
		return uerr("No join in progress")
	}
	a.forgetGroup(&state)
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Join cancelled") // old rejections are ignored: a new join gets a new JoinRequested
	a.Wake()
	return nil
}

// joinStatus: progress of a join that has not been admitted yet, for the web UI (nil: none).
// Phases: leaving (the old group), connecting (to the member), admitting (connected, waiting
// to be admitted and for the group data).
func (a *Agent) joinStatus(nodes model.Nodes, state State, connected map[string]bool) jsonx.Map {
	if sw := state.Switching; sw != nil {
		if sw.ID == "" {
			return nil
		}
		return jsonx.Map{"phase": "leaving", "via": model.Short(sw.ID), "since": sw.Since}
	}
	for id := range nodes {
		if id != a.Me {
			return nil // admitted
		}
	}
	if len(state.Bootstrap) == 0 || state.Removed {
		return nil
	}
	phase, via := "connecting", model.Short(state.Bootstrap[0].ID)
	for _, b := range state.Bootstrap {
		if connected[b.ID] {
			phase, via = "admitting", model.Short(b.ID)
		}
	}
	return jsonx.Map{"phase": phase, "via": via, "since": state.JoinRequested,
		"code": state.JoinCode != "", "error": a.JoinRejectedWarning()}
}

// leftByOthers: another device of my account removed this one, or an older version left the
// device in the "removed" state – clean up right away (nothing to wait for).
func (a *Agent) leftByOthers(state State) bool {
	if state.Switching != nil {
		return false
	}
	r, removed := a.Mesh.Removed()[a.Me]
	by := jsonx.Str(r["removed_by"])
	if !state.Removed && !(removed && by != "" && by != a.Me) {
		return false
	}
	state.Switching = &Switching{From: a.Mesh.ReadGroup().Name, Since: model.ISO(model.Now())}
	if by != "" && by != a.Me {
		a.Log("Removed from the group by another device of your account")
	}
	a.finishSwitch(state)
	return true
}

var allowedPrefs = map[string]bool{"sources": true, "keep_days": true, "storages": true,
	"donate_gb": true, "bandwidth": true, "availability": true, "no_update_check": true}

// UpdatePrefs: settings from the web UI.
func (a *Agent) UpdatePrefs(data jsonx.Map) (prefs.Data, error) {
	if list, ok := data["sources"].([]any); ok {
		allowed := map[string]bool{}
		for _, d := range a.ShareAllowed(a.ReadNodes()) {
			allowed[d] = true
		}
		for _, x := range list {
			src, ok := x.(jsonx.Map)
			if !ok {
				continue
			}
			share, _ := src["share"].([]any)
			for _, d := range share {
				if !allowed[jsonx.Str(d)] {
					return prefs.Data{}, uerr("You can only share with your own devices " +
						"(MeshDisk devices of your account or added devices with Syncthing only)")
				}
			}
		}
	}
	clean := jsonx.Map{}
	for k, v := range data {
		if allowedPrefs[k] {
			clean[k] = v
		}
	}
	a.mu.Lock()
	held := a.heldByPath
	a.mu.Unlock()
	nw, err := a.Prefs.Update(clean, held)
	if err != nil {
		return prefs.Data{}, &UserError{err.Error()}
	}
	state := LoadState(a.S)
	if state.CopiedFrom != nil { // notice about the copy is done
		state.CopiedFrom = nil
		_ = SaveState(a.S, state)
	}
	a.Log("Settings saved")
	a.Wake()
	return nw, nil
}

// ConfirmRecovery: confirm the recovery key as saved.
func (a *Agent) ConfirmRecovery() error {
	sec := a.S.ReadSecrets()
	t := true
	sec.RecoveryConfirmed = &t
	if err := a.S.SaveSecrets(sec); err != nil {
		return err
	}
	a.Log("Recovery key confirmed as saved")
	a.Wake()
	return nil
}

// KeyChangeable: the key can be replaced as long as nothing has been encrypted with it.
func (a *Agent) KeyChangeable() bool {
	st := LoadState(a.S)
	return !(st.SetupDone != nil && *st.SetupDone) && len(a.Prefs.Get().Sources) == 0
}

// SetName: set the device name – only during setup (it is part of the folder IDs).
func (a *Agent) SetName(name string) error {
	name, err := config.CheckName(name)
	if err != nil {
		return &UserError{err.Error()}
	}
	if name == a.S.Name {
		return nil
	}
	if !a.KeyChangeable() {
		return uerr("The name cannot be changed after setup")
	}
	for nid, n := range a.ReadNodes() {
		if nid != a.Me && strings.EqualFold(n.Name, name) {
			return uerr("“%s” already exists in the group", name)
		}
	}
	state := LoadState(a.S)
	state.Name = name
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Device name: " + name)
	a.S.Name, a.S.NameSource = name, "state"
	a.Wake()
	return nil
}

// SetRecoveryKey: take over an existing recovery key – another device for the same account
// or a reinstall after a loss. An emergency code (MESHDISK1:…) also names devices of the group:
// the device asks them to be admitted with the account's signature, no invitation needed.
func (a *Agent) SetRecoveryKey(input string) error {
	if !a.KeyChangeable() {
		return uerr("The key cannot be changed after setup")
	}
	var members []string
	key, err := config.NormalizeRecoveryKey(input)
	if config.IsEmergencyCode(input) {
		key, members, err = config.ParseEmergencyCode(input)
	}
	if err != nil {
		return &UserError{err.Error()}
	}
	sec := a.S.ReadSecrets()
	t := true
	sec.RecoveryKey, sec.RecoveryConfirmed = key, &t
	if err := a.S.SaveSecrets(sec); err != nil {
		return err
	}
	a.S.RecoveryKey = key
	a.S.StPassword = config.FolderPassword(key)
	state := LoadState(a.S)
	state.KeyAdopted = true // look for the other devices of the account in the local network
	me := a.myID()
	var boot []reconcile.Bootstrap
	for _, id := range members {
		if id != me {
			boot = append(boot, reconcile.Bootstrap{ID: id})
		}
	}
	if len(boot) > 0 && !a.wasMember() && state.Switching == nil {
		state.AccountJoin, state.Bootstrap = true, boot
		state.JoinRequested = model.ISO(model.Now())
	}
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	if len(boot) > 0 {
		a.Log("Emergency code applied – asking " + bootNames(boot) + " to be admitted as a device of your account")
	} else {
		a.Log("Existing recovery key applied")
	}
	a.Wake()
	return nil
}

// FinishSetup: finish the setup. Every step can be skipped – also confirming the recovery key;
// the banner in the web UI keeps asking for it until it is confirmed.
func (a *Agent) FinishSetup() error {
	if !a.S.ReadSecrets().Confirmed() {
		a.Log("Recovery key not confirmed as saved yet")
	}
	state := LoadState(a.S)
	state.SetupDone = boolp(true)
	if state.Name == "" {
		state.Name = a.S.Name // the name is part of the folder IDs: fix it
	}
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Setup finished")
	a.Wake()
	return nil
}

func sortedStrings(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}
