package agent

// Shares: backed-up folders also on own devices.
//
// A backed-up folder can additionally be shared with own devices: as normal files, in both
// directions (Syncthing sendreceive; if the folder is mounted read-only, send only). Own
// devices are other MeshDisk devices of my account (proven via the recovery key) and devices
// with Syncthing only that the user added by ID. Nobody else gets plain text.
//
// MeshDisk devices of the account need no setting on the device that backs the folder up:
// every backed-up folder is offered to all of them, and whichever device accepts an offer
// subscribes to it (it lists the folder among its shares) – the backing-up device then shares
// the folder with it. Devices with Syncthing only are chosen per folder (Source.Share).

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/realtime"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	"github.com/vgottselig/meshdisk/internal/sign"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

func writableDir(p string) bool { return fsx.Writable(p) }

// ShareFID: Syncthing folder of a share – the same folder that also goes to the holders (two
// folders on one path do not work).
func (a *Agent) ShareFID(src prefs.Source) string {
	for fid, x := range a.OwnRepos() {
		if x.Path == src.Path {
			return fid
		}
	}
	return ""
}

// PublishedShares: shares for the group – only an opaque ID, devices of my account and the
// folder name encrypted with the account key (the holders cannot see it).
func (a *Agent) PublishedShares() map[string]model.ShareEntry {
	nodes := a.ReadNodes()
	sib := map[string]bool{}
	for _, d := range a.AccountSiblings(nodes) {
		sib[d] = true
	}
	key := realtime.AccountNameKey(a.S.RecoveryKey)
	out := map[string]model.ShareEntry{}
	p := a.Prefs.Get()
	siblings := a.AccountSiblings(nodes)
	for _, src := range p.Sources {
		if len(siblings) == 0 {
			break
		}
		// offered to every device of the account; each one decides itself
		fid := a.ShareFID(src)
		out[fid] = model.ShareEntry{Devices: append([]string{}, siblings...),
			Name: realtime.SealName(filepath.Base(src.Path), fid, key)}
	}
	for _, x := range p.Received {
		if _, ok := out[x.ID]; !ok {
			out[x.ID] = model.ShareEntry{Devices: []string{}}
		}
	}
	return out
}

// ShareSubscribers: devices of my account that accepted my folder fid (they list it among
// their shares).
func (a *Agent) ShareSubscribers(nodes model.Nodes, fid string) []string {
	out := []string{}
	for _, d := range a.AccountSiblings(nodes) {
		if _, ok := nodes[d].Shares[fid]; ok {
			out = append(out, d)
		}
	}
	return out
}

// SourceShareDevices: who gets a backed-up folder as plain text – devices of my account that
// subscribed to it and the devices chosen for it in the settings (Syncthing only; devices of
// the account ticked by older versions stay as they are).
func (a *Agent) SourceShareDevices(nodes model.Nodes, src prefs.Source) []string {
	return uniqSorted(append(append([]string{}, src.Share...),
		a.ShareSubscribers(nodes, a.ShareFID(src))...))
}

// ShareExtOK: devices with Syncthing only that have not since become a member of another
// account – otherwise strangers would get plain text.
func (a *Agent) ShareExtOK(nodes model.Nodes) map[string]string {
	sib := map[string]bool{}
	for _, d := range a.AccountSiblings(nodes) {
		sib[d] = true
	}
	out := map[string]string{}
	for _, x := range a.Prefs.Get().ShareDevices {
		if _, member := nodes[x.ID]; x.ID != a.Me && (!member || sib[x.ID]) {
			out[x.ID] = x.Name
		}
	}
	return out
}

// ShareAllowed: all devices allowed to receive plain text.
func (a *Agent) ShareAllowed(nodes model.Nodes) []string {
	set := map[string]bool{}
	for _, d := range a.AccountSiblings(nodes) {
		set[d] = true
	}
	for d := range a.ShareExtOK(nodes) {
		set[d] = true
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// ShareOfferers: devices of my account offering me the share fid.
func (a *Agent) ShareOfferers(nodes model.Nodes, fid string) []string {
	out := []string{}
	for _, d := range a.AccountSiblings(nodes) {
		if e, ok := nodes[d].Shares[fid]; ok && contains(e.Devices, a.Me) {
			out = append(out, d)
		}
	}
	return out
}

// ShareSpecs: shares as the reconciliation needs them.
func (a *Agent) ShareSpecs(nodes model.Nodes) map[string]reconcile.Share {
	// shares of own folders run in the folder itself (PlanOwnRepos), here only accepted ones
	out := map[string]reconcile.Share{}
	for _, x := range a.Prefs.Get().Received {
		out[x.ID] = reconcile.Share{Path: x.Path, Label: x.Label, Type: "sendreceive",
			Devices: a.ShareOfferers(nodes, x.ID)}
	}
	return out
}

// ShareOffer: share offered to me by another MeshDisk device of my account.
type ShareOffer struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	From  []string `json:"from"`
}

// ShareOffers: offered shares not yet accepted.
func (a *Agent) ShareOffers(nodes model.Nodes) []ShareOffer {
	p := a.Prefs.Get()
	have := map[string]bool{}
	for _, x := range p.Received {
		have[x.ID] = true
	}
	for fid := range a.OwnRepos() {
		have[fid] = true
	}
	pending, err := a.ST.PendingFolders()
	if err != nil || pending == nil {
		pending = map[string]jsonx.Map{}
	}
	key := realtime.AccountNameKey(a.S.RecoveryKey)
	out := map[string]*ShareOffer{}
	for _, d := range a.AccountSiblings(nodes) {
		fids := make([]string, 0, len(nodes[d].Shares))
		for fid := range nodes[d].Shares {
			fids = append(fids, fid)
		}
		sort.Strings(fids)
		for _, fid := range fids {
			entry := nodes[d].Shares[fid]
			if have[fid] || !contains(entry.Devices, a.Me) {
				continue
			}
			// real name, encrypted with the account key; otherwise the Syncthing name
			label := ""
			if entry.Name != "" {
				label = realtime.OpenName(entry.Name, fid, key)
			}
			if label == "" {
				offered, _ := pending[fid]["offeredBy"].(jsonx.Map)
				ids := make([]string, 0, len(offered))
				for id := range offered {
					ids = append(ids, id)
				}
				sort.Strings(ids)
				for _, id := range ids {
					if o, ok := offered[id].(jsonx.Map); ok && st.S(o, "label") != "" {
						label = st.S(o, "label")
						break
					}
				}
			}
			o, ok := out[fid]
			if !ok {
				o = &ShareOffer{ID: fid, Label: label, From: []string{}}
				out[fid] = o
			}
			o.From = append(o.From, nodeName(nodes, d))
			if o.Label == "" {
				o.Label = label
			}
		}
	}
	list := make([]ShareOffer, 0, len(out))
	for _, o := range out {
		list = append(list, *o)
	}
	sort.Slice(list, func(i, j int) bool {
		ki, kj := list[i].Label, list[j].Label
		if ki == "" {
			ki = list[i].ID
		}
		if kj == "" {
			kj = list[j].ID
		}
		return ki < kj
	})
	return list
}

// ShareConflicts: conflict files (Syncthing names the losing version *.sync-conflict-*).
// Scanned again when something changed in the folder, otherwise every 10 min.
func (a *Agent) ShareConflicts(fid, path, seq string) []string {
	now := time.Now()
	a.mu.Lock()
	hit, ok := a.conflicts[fid]
	a.mu.Unlock()
	if ok && now.Sub(hit.at) < conflictScan && (seq == "" || hit.seq == seq) {
		return hit.found
	}
	found := []string{}
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); n == ".stfolder" || n == ".stversions" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(d.Name(), conflictMark) {
			if rel, err := filepath.Rel(path, p); err == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(found)
	a.mu.Lock()
	a.conflicts[fid] = conflictHit{now, found, seq}
	a.mu.Unlock()
	return found
}

// ShareDeviceRows: devices that can be shared with.
func (a *Agent) ShareDeviceRows(nodes model.Nodes) []jsonx.Map {
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	out := []jsonx.Map{}
	for _, d := range a.AccountSiblings(nodes) {
		out = append(out, jsonx.Map{"id": d, "name": nodeName(nodes, d), "kind": "meshdisk",
			"connected": connected[d]})
	}
	ok := a.ShareExtOK(nodes)
	for _, x := range a.Prefs.Get().ShareDevices {
		_, allowed := ok[x.ID]
		out = append(out, jsonx.Map{"id": x.ID, "name": x.Name, "kind": "syncthing",
			"connected": connected[x.ID], "blocked": !allowed})
	}
	return out
}

// ShareRows: shares for the web UI.
func (a *Agent) ShareRows(nodes model.Nodes) []jsonx.Map {
	devrows := a.ShareDeviceRows(nodes)
	names, kinds := map[string]string{}, map[string]string{}
	for _, d := range devrows {
		names[jsonx.Str(d["id"])] = jsonx.Str(d["name"])
		kinds[jsonx.Str(d["id"])] = jsonx.Str(d["kind"])
	}
	stFolders := safeMap(a.ST.Folders())
	a.mu.Lock()
	connected := a.connected
	a.mu.Unlock()
	type item struct {
		fid, path, label string
		devs             []string
		kind             string
		before           []string
	}
	p := a.Prefs.Get()
	var items []item
	for _, src := range p.Sources {
		if devs := a.SourceShareDevices(nodes, src); len(devs) > 0 {
			items = append(items, item{a.ShareFID(src), src.Path, filepath.Base(src.Path),
				devs, "source", src.SharedBefore})
		}
	}
	for _, x := range p.Received {
		items = append(items, item{x.ID, x.Path, x.Label, a.ShareOfferers(nodes, x.ID),
			"received", nil})
	}
	rows := []jsonx.Map{}
	for _, it := range items {
		stat := jsonx.Map{}
		_, inST := stFolders[it.fid]
		if inST {
			stat = safeObj(a.ST.FolderStatus(it.fid))
		}
		devRows := []jsonx.Map{}
		for _, d := range it.devs {
			c := jsonx.Map{}
			if inST {
				c = safeObj(a.ST.Completion(it.fid, d))
			}
			name := names[d]
			if name == "" {
				name = model.Short(d)
			}
			kind := kinds[d]
			if kind == "" {
				kind = "meshdisk"
			}
			rs := st.S(c, "remoteState")
			devRows = append(devRows, jsonx.Map{"id": d, "name": name, "connected": connected[d],
				"pct": jsonx.Round(st.F(c, "completion"), 1),
				// "notSharing": not accepted there yet
				"accepted": rs == "" || rs == "valid", "kind": kind})
		}
		conflicts := []string{}
		if fi, err := os.Stat(it.path); err == nil && fi.IsDir() {
			conflicts = a.ShareConflicts(it.fid, it.path, jsonx.Str(stat["sequence"]))
		}
		backedUp := false
		for _, s2 := range p.Sources {
			backedUp = backedUp || fsx.Inside(it.path, s2.Path) || fsx.Inside(s2.Path, it.path)
		}
		before := it.before
		if before == nil {
			before = []string{}
		}
		shown := conflicts
		if len(shown) > 20 {
			shown = shown[:20]
		}
		rows = append(rows, jsonx.Map{"id": it.fid, "kind": it.kind, "path": it.path,
			"label": it.label, "st_label": st.S(stFolders[it.fid], "label"),
			"devices": devRows, "two_way": writableDir(it.path), "state": st.S(stat, "state"),
			"need_gb": jsonx.Round(st.F(stat, "needBytes")/gb, 3),
			"errors":  st.I(stat, "pullErrors"), "shared_before": before,
			"backed_up": backedUp, "conflicts": shown, "conflict_count": len(conflicts)})
	}
	return rows
}

// ShareWarnings: notices about shares.
func (a *Agent) ShareWarnings(rows []jsonx.Map, nodes model.Nodes) []string {
	var out []string
	for _, r := range rows {
		label := jsonx.Str(r["label"])
		if jsonx.Str(r["kind"]) == "source" && !jsonx.Truthy(r["two_way"]) {
			out = append(out, "Share "+label+": folder is mounted read-only (:ro) - "+
				"changes from the other devices do not come back")
		}
		if n, _ := jsonx.Int(r["conflict_count"]); n > 0 {
			out = append(out, fmt.Sprintf("Share %s: %d conflict file(s) - changed on two "+
				"devices at the same time", label, n))
		}
	}
	for _, d := range a.ShareDeviceRows(nodes) {
		if jsonx.Truthy(d["blocked"]) {
			out = append(out, jsonx.Str(d["name"])+" is now a member of another account and "+
				"no longer gets shares")
		}
	}
	return out
}

// ShareDeviceAdd: add an own device running Syncthing only for shares.
func (a *Agent) ShareDeviceAdd(deviceID, name string) error {
	did := strings.ToUpper(strings.Join(strings.Fields(deviceID), ""))
	if len(did) == 56 && !strings.Contains(did, "-") {
		parts := make([]string, 0, 8)
		for i := 0; i < 56; i += 7 {
			parts = append(parts, did[i:i+7])
		}
		did = strings.Join(parts, "-")
	}
	if !deviceIDRE.MatchString(did) || !sign.DeviceIDOK(did) {
		return uerr("Invalid Syncthing device ID (8 blocks of 7 characters, in Syncthing under " +
			"“Show ID”)")
	}
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if name == "" {
		return uerr("Please enter a name for the device")
	}
	if did == a.myID() {
		return uerr("That is this device's own device ID")
	}
	nodes := a.ReadNodes()
	if contains(a.AccountSiblings(nodes), did) {
		return uerr("That is already a MeshDisk device of your account - it is already available")
	}
	_, member := nodes[did]
	_, invited := a.ReadInvites()[did]
	if member || invited {
		return uerr("This device belongs to another member of the group - you can only share " +
			"with your own devices")
	}
	if err := a.Prefs.AddShareDevice(did, name); err != nil {
		return err
	}
	a.Log(fmt.Sprintf("Device %s (%s) added for sharing", name, model.Short(did)))
	a.Wake()
	return nil
}

// ShareDeviceRemove: remove a device – it no longer gets shares.
func (a *Agent) ShareDeviceRemove(deviceID string) error {
	var hit *prefs.ShareDevice
	for _, x := range a.Prefs.Get().ShareDevices {
		if x.ID == deviceID {
			x := x
			hit = &x
		}
	}
	if hit == nil {
		return uerr("Unknown device")
	}
	if err := a.Prefs.RemoveShareDevice(deviceID); err != nil {
		return err
	}
	_, member := a.ReadNodes()[deviceID]
	_, invited := a.ReadInvites()[deviceID]
	if !member && !invited {
		_ = a.ST.DeleteDevice(deviceID)
	}
	a.Log("Device " + hit.Name + " removed - it no longer gets shares")
	a.Wake()
	return nil
}

// ShareAccept: accept a share from another MeshDisk device of my account.
func (a *Agent) ShareAccept(fid, path string) error {
	var offer *ShareOffer
	for _, o := range a.ShareOffers(a.ReadNodes()) {
		if o.ID == fid {
			o := o
			offer = &o
		}
	}
	if offer == nil {
		return uerr("This share is not (or no longer) offered to you")
	}
	p, err := a.Prefs.ReceivedPath(path)
	if err != nil {
		return &UserError{err.Error()}
	}
	label := offer.Label
	if label == "" {
		label = filepath.Base(p)
	}
	if err := a.Prefs.AddReceived(prefs.Received{ID: fid, Path: p, Label: label}); err != nil {
		return err
	}
	a.Log(fmt.Sprintf("Share %s from %s accepted into %s", label,
		strings.Join(offer.From, ", "), p))
	a.Wake()
	return nil
}

// ShareLeave: stop an accepted share. The files stay.
func (a *Agent) ShareLeave(fid string) error {
	x, err := a.Prefs.RemoveReceived(fid)
	if err != nil {
		return &UserError{err.Error()}
	}
	a.mu.Lock()
	delete(a.conflicts, fid)
	a.mu.Unlock()
	a.Log("Share " + x.Label + " stopped - the files in " + x.Path + " are kept")
	a.Wake()
	return nil
}

// uniqSorted: sorted, without duplicates and empty entries.
func uniqSorted(list []string) []string {
	set := map[string]bool{}
	out := []string{}
	for _, x := range list {
		if x != "" && !set[x] {
			set[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}
