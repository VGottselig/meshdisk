package agent

// Actions from the web UI and the command line: invite, join, leave, exclude, remove,
// settings, setup.

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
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

// CreateInviteCode: invite code for a new member (my device ID and a secret).
func (a *Agent) CreateInviteCode(name string) (jsonx.Map, error) {
	me := a.myID()
	if err := a.Mesh.EnsureLayout(); err != nil {
		return nil, err
	}
	state := LoadState(a.S)
	if !a.Mesh.HasGroup() && len(state.Bootstrap) == 0 {
		state.Founder = true // whoever invites first founds the group
		if err := SaveState(a.S, state); err != nil {
			return nil, err
		}
		_ = a.Mesh.InitGroup(a.S.GroupOverrides)
		state = LoadState(a.S)
	}
	now := model.Now()
	codes := map[string]InviteCode{}
	for k, v := range state.InviteCodes {
		if t, err := model.ParseISO(v.Expires); err == nil && t.After(now) {
			codes[k] = v
		}
	}
	secret := randHex(8)
	expires := model.ISO(now.Add(inviteDays * 24 * time.Hour))
	codes[secret] = InviteCode{Name: strings.TrimSpace(name), Expires: expires}
	state.InviteCodes = codes
	if err := SaveState(a.S, state); err != nil {
		return nil, err
	}
	payload := map[string]string{"i": me, "s": secret}
	if a.S.Address != "" {
		payload["a"] = a.S.Address
	}
	raw, _ := json.Marshal(payload)
	msg := "Invite code created"
	if n := strings.TrimSpace(name); n != "" {
		msg += " for " + n
	}
	a.Log(msg)
	return jsonx.Map{"code": "meshdisk:" + strings.TrimRight(base64.URLEncoding.EncodeToString(raw), "="),
		"expires": expires}, nil
}

// ParseInviteCode: (device ID, secret, address) from an invite code.
func ParseInviteCode(code string) (string, string, string, error) {
	bad := uerr("Invite code is invalid or incomplete")
	parts := strings.SplitN(strings.TrimSpace(code), ":", 2)
	if len(parts) != 2 {
		return "", "", "", bad
	}
	raw := strings.TrimRight(strings.TrimSpace(parts[1]), "=")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", "", "", bad
	}
	var d struct {
		I string `json:"i"`
		S string `json:"s"`
		A string `json:"a"`
	}
	if json.Unmarshal(b, &d) != nil || d.I == "" || d.S == "" {
		return "", "", "", bad
	}
	return d.I, d.S, d.A, nil
}

// AdvertiseJoin: a new device shows its proof in the Syncthing device name until it is
// admitted.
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
		want = a.S.Name + " " + inviteTag + config.InviteProof(state.JoinCode, a.Me) + "]"
	default:
		want = a.S.Name + " " + accountTag + config.AccountProof(a.S.RecoveryKey, a.Me) + "]"
	}
	if cur, ok := safeMap(a.ST.Devices())[a.Me]; ok && st.S(cur, "name") != want {
		_ = a.ST.PatchDevice(a.Me, jsonx.Map{"name": want})
	}
	if joined {
		wasAccount := state.AccountJoin
		state.AccountJoin, state.JoinCode = false, ""
		_ = SaveState(a.S, state)
		if wasAccount {
			a.Log("Admitted to the group as another device of the account")
		} else {
			a.Log("Admitted to the group")
		}
	}
}

// AcceptPendingDevices: invite unknown devices with a valid proof (account or invite code).
func (a *Agent) AcceptPendingDevices(nodes model.Nodes, invites map[string]model.Invite) {
	if !a.Mesh.HasGroup() {
		return
	}
	pending, err := a.ST.PendingDevices()
	if err != nil {
		return
	}
	now := model.Now()
	for _, did := range sortedKeysV(pending) {
		_, member := nodes[did]
		_, invited := invites[did]
		if member || invited {
			continue
		}
		m := joinRE.FindStringSubmatch(st.S(pending[did], "name"))
		if m == nil {
			continue
		}
		name, kind, proof := strings.TrimSpace(m[1]), m[2], m[3]
		var why string
		if kind == "account" {
			if !hmac.Equal([]byte(proof), []byte(config.AccountProof(a.S.RecoveryKey, did))) {
				continue
			}
			why = "belongs to my account"
		} else {
			state := LoadState(a.S)
			used := ""
			for _, k := range sortedKeysV(state.InviteCodes) {
				v := state.InviteCodes[k]
				t, err := model.ParseISO(v.Expires)
				if err == nil && t.After(now) &&
					hmac.Equal([]byte(proof), []byte(config.InviteProof(k, did))) {
					used = k
					break
				}
			}
			if used == "" {
				continue
			}
			if n := state.InviteCodes[used].Name; n != "" {
				name = n
			}
			delete(state.InviteCodes, used)
			_ = SaveState(a.S, state)
			why = "has a valid invite code"
		}
		if n, err := config.CheckName(name); err == nil {
			name = n
		} else {
			name = "device-" + strings.ToLower(model.Short(did))
		}
		if err := a.Invite(did, name, ""); err == nil {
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

// RemoveSelf: remove the own entry for good after leaving.
func (a *Agent) RemoveSelf() error {
	state := LoadState(a.S)
	if !state.Leaving {
		return uerr("First choose “Leave group” and wait until your copies for others are " +
			"redistributed")
	}
	a.mu.Lock()
	n := len(a.lastHolding)
	a.mu.Unlock()
	if n > 0 {
		return uerr("You still hold %d copy(ies) for others - wait until they are redistributed", n)
	}
	if err := a.WriteRemoval(a.Me, a.Me, a.S.Name); err != nil {
		return err
	}
	state.Removed = true
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Removed from the group - this device no longer takes part")
	a.Wake()
	return nil
}

// AdoptedFn: adopted repositories (replaceable for tests).
var AdoptedFn = placement.Adopted

// RemoveDevice: remove another device of the own account for good (e.g. a lost one).
func (a *Agent) RemoveDevice(deviceID string) error {
	if deviceID == a.Me {
		return a.RemoveSelf()
	}
	nodes := a.ReadNodes()
	if !contains(a.MyAccountDevices(nodes), deviceID) {
		return uerr("You can only remove devices of your own account")
	}
	n := nodes[deviceID]
	taken := AdoptedFn(nodes)
	open := 0
	for fid := range n.Repos {
		if !taken[placement.Adoption{Folder: fid, OldOwner: deviceID}] {
			open++
		}
	}
	if open > 0 {
		return uerr("%s still has %d backup(s) that no device continues. Continue them under "+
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
		strings.TrimSpace(address)); err != nil {
		return err
	}
	a.Log(fmt.Sprintf("%s (%s) invited", name, model.Short(deviceID)))
	a.Wake()
	return nil
}

// Join: join – with an invite code (meshdisk:…) or a member's device ID.
func (a *Agent) Join(deviceID, address string) error {
	secret := ""
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(deviceID)), "meshdisk:") {
		id, s, addr, err := ParseInviteCode(deviceID)
		if err != nil {
			return err
		}
		deviceID, secret = id, s
		if address == "" {
			address = addr
		}
	}
	deviceID = strings.ToUpper(strings.TrimSpace(deviceID))
	if len(strings.ReplaceAll(deviceID, "-", "")) != 56 {
		return uerr("Invalid device ID")
	}
	state := LoadState(a.S)
	if secret != "" {
		state.JoinCode = secret
	}
	boot := []reconcile.Bootstrap{}
	for _, b := range state.Bootstrap {
		if b.ID != deviceID {
			boot = append(boot, b)
		}
	}
	state.Bootstrap = append(boot, reconcile.Bootstrap{ID: deviceID, Address: strings.TrimSpace(address)})
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	a.Log("Join requested via " + model.Short(deviceID))
	a.Wake()
	return nil
}

// SetLeaving: mark leaving or cancel it.
func (a *Agent) SetLeaving(leaving bool) error {
	state := LoadState(a.S)
	state.Leaving = leaving
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	if leaving {
		a.Log("Leaving marked: copies are being redistributed")
	} else {
		a.Log("Leaving cancelled")
	}
	a.Wake()
	return nil
}

var allowedPrefs = map[string]bool{"sources": true, "excludes": true, "schedule": true,
	"every_hours": true, "daily_time": true, "keep_days": true, "storages": true,
	"donate_gb": true, "bandwidth": true, "availability": true}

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
	if (st.SetupDone != nil && *st.SetupDone) || len(a.Prefs.Get().Sources) > 0 {
		return false
	}
	entries, err := os.ReadDir(a.S.RepoDir)
	if err != nil {
		return true
	}
	return len(entries) == 0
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
// or a reinstall after a loss.
func (a *Agent) SetRecoveryKey(key string) error {
	if !a.KeyChangeable() {
		return uerr("The key cannot be changed after setup")
	}
	key, err := config.NormalizeRecoveryKey(key)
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
	a.S.RepoPassword, a.S.StPassword = config.DerivePasswords(key)
	a.Log("Existing recovery key applied")
	a.Wake()
	return nil
}

// FinishSetup: finish the setup.
func (a *Agent) FinishSetup() error {
	if !a.S.ReadSecrets().Confirmed() {
		return uerr("Please confirm first that the recovery key is saved")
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
