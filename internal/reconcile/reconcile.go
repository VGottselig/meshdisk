// Package reconcile: compute the desired state (pure) and apply it to Syncthing.
//
// Make compares the current Syncthing configuration with what follows from _mesh and the
// placement, and returns a list of actions.
package reconcile

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/realtime"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

// Encrypted: folder type of the holders (receive encrypted only).
const Encrypted = "receiveencrypted"

// FolderSpec: desired Syncthing folder.
type FolderSpec struct {
	ID      string
	Path    string
	Type    string
	Devices map[string]string // device_id -> encryptionPassword ("" = unencrypted)
	Label   string
	Extra   jsonx.Map // further Syncthing folder fields
}

// DeviceSpec: desired Syncthing device.
type DeviceSpec struct {
	ID        string
	Name      string
	Addresses []string
}

// Removal: take a folder out of Syncthing; DeletePath != "" also deletes the data.
type Removal struct {
	ID         string
	DeletePath string
	Why        string
	// Wait: based on the state of the group – delete only once the reason has persisted
	Wait bool
	// KeepVersions: leave the data in place, the agent keeps the old versions in it for a while
	KeepVersions bool
}

// Plan: actions of one reconciliation.
type Plan struct {
	Devices []DeviceSpec
	Folders []FolderSpec
	Remove  []Removal
	Log     []string
}

func (p Plan) Empty() bool { return len(p.Devices) == 0 && len(p.Folders) == 0 && len(p.Remove) == 0 }

// OwnRepo: an own backed-up folder – encrypted to the holders, in plain text to own devices
// (Plain).
type OwnRepo struct {
	Path  string
	Label string
	Type  string // "" = sendonly
	Plain []string
	Extra jsonx.Map
}

// Recover: repository of a lost device of my account that I download.
type Recover struct {
	Path    string
	Holders []string
}

// Share: share of a backed-up or accepted folder (plain text, own devices only).
type Share struct {
	Path    string
	Label   string
	Type    string
	Devices []string
}

// Bootstrap: device through which I join a group.
type Bootstrap struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

// Input: everything the reconciliation needs.
type Input struct {
	Me         string
	StPassword string
	MeshDir    string
	OwnRepos   map[string]OwnRepo
	HoldPaths  map[string]string // path per copy I am supposed to hold
	HoldRoots  []string          // all storage locations for copies (deleting only there)
	StFolders  map[string]jsonx.Map
	StDevices  map[string]jsonx.Map
	Nodes      model.Nodes
	Invites    map[string]model.Invite
	Bootstrap  []Bootstrap
	Removed    map[string]bool // left the group or were removed: never connect again
	Placement  map[string][]string
	Owners     map[string]string
	Gone       map[string]bool
	Recover    map[string]Recover
	ShareWith  map[string][]string // replacement devices I share a held copy with
	Shares     map[string]Share
	OwnDevices map[string]bool      // provably own devices (plain text allowed)
	ExtDevices map[string]string    // devices with Syncthing only {id: name}
	HoldExtra  map[string]jsonx.Map // Syncthing fields for held copies (versioning)
	Extra      []FolderSpec         // further folders (outbox/inbox for versions)
	// Missing: held copies whose disk is not available. true: keep them in Syncthing, the disk may
	// come back; false: lost for good (storage location given up or the copy was deleted).
	Missing map[string]bool
}

type member struct {
	name  string
	addrs []string
}

// members: all known members except me.
func members(in Input) map[string]member {
	out := map[string]member{}
	addr := func(a string) []string {
		if a == "" {
			return []string{}
		}
		return []string{a}
	}
	for _, b := range in.Bootstrap {
		out[b.ID] = member{b.Name, addr(b.Address)}
	}
	for _, i := range in.Invites {
		out[i.ID] = member{i.Name, addr(i.Address)}
	}
	for id, n := range in.Nodes {
		if n.ID != "" {
			id = n.ID
		}
		out[id] = member{n.Name, append([]string{}, n.Addresses...)}
	}
	// a device I joined through (invite code, emergency card) may have left since: adding it here
	// while the membership check deletes it would go on forever
	for id := range in.Removed {
		delete(out, id)
	}
	delete(out, in.Me)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// subsetDiffers: does cur differ in the fields want specifies? (Syncthing adds its own.)
func subsetDiffers(cur, want any) bool {
	if wm, ok := want.(jsonx.Map); ok {
		cm, ok := cur.(jsonx.Map)
		if !ok {
			return true
		}
		for k, v := range wm {
			if subsetDiffers(cm[k], v) {
				return true
			}
		}
		return false
	}
	return !valueEqual(cur, want)
}

func valueEqual(a, b any) bool {
	fa, errA := jsonx.Float(a)
	fb, errB := jsonx.Float(b)
	_, aStr := a.(string)
	_, bStr := b.(string)
	if errA == nil && errB == nil && !aStr && !bStr && a != nil && b != nil {
		return fa == fb
	}
	return reflect.DeepEqual(a, b)
}

func normExtra(e jsonx.Map) jsonx.Map {
	if e == nil {
		return jsonx.Map{}
	}
	m, err := jsonx.ToMap(e)
	if err != nil {
		return e
	}
	return m
}

func folderDiffers(cur jsonx.Map, spec FolderSpec, me string) bool {
	if cur == nil {
		return true
	}
	// Paused is never wanted: healing only pauses briefly within one run. If a pause gets
	// stuck (restart, error), the reconciliation resumes the folder.
	return st.S(cur, "type") != spec.Type || st.S(cur, "path") != spec.Path ||
		!sameDevices(st.FolderDevices(cur, me), spec.Devices) || st.B(cur, "paused") ||
		subsetDiffers(cur, normExtra(spec.Extra))
}

func sameDevices(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func deviceDiffers(cur jsonx.Map, name string, addrs []string) bool {
	if cur == nil {
		return true
	}
	want := withDynamic(addrs)
	var have []string
	if list, ok := cur["addresses"].([]any); ok {
		for _, a := range list {
			have = append(have, jsonx.Str(a))
		}
	}
	sort.Strings(have)
	return st.S(cur, "name") != name || !reflect.DeepEqual(have, want)
}

func withDynamic(addrs []string) []string {
	set := map[string]bool{"dynamic": true}
	for _, a := range addrs {
		set[a] = true
	}
	return sortedKeys(set)
}

// Make computes the plan (pure).
func Make(in Input) Plan {
	var p Plan
	mem := members(in)
	ext := map[string]string{}
	for d, n := range in.ExtDevices {
		if d != in.Me && !in.Removed[d] {
			ext[d] = n
		}
	}

	// 1) devices
	for _, did := range sortedKeys(mem) {
		m := mem[did]
		if deviceDiffers(in.StDevices[did], m.name, m.addrs) {
			p.Devices = append(p.Devices, DeviceSpec{did, m.name, withDynamic(m.addrs)})
		}
	}
	for _, did := range sortedKeys(ext) {
		if _, isMember := mem[did]; !isMember && deviceDiffers(in.StDevices[did], ext[did], nil) {
			p.Devices = append(p.Devices, DeviceSpec{did, ext[did], []string{"dynamic"}})
		}
	}

	// 2) _mesh with all members (add, never remove)
	cur := in.StFolders[config.MeshFolderID]
	meshDevs := map[string]string{}
	if cur != nil {
		meshDevs = st.FolderDevices(cur, in.Me)
	}
	for did := range mem {
		if _, ok := meshDevs[did]; !ok {
			meshDevs[did] = ""
		}
	}
	spec := FolderSpec{config.MeshFolderID, in.MeshDir, "sendreceive", meshDevs, "MeshDisk", nil}
	if folderDiffers(cur, spec, in.Me) {
		p.Folders = append(p.Folders, spec)
	}

	// 3) own repositories (one per folder): targets + old hosts still holding, with password
	if in.StPassword == "" && len(in.OwnRepos) > 0 {
		p.Log = append(p.Log, "WARN: folder password missing - own repositories are not shared")
	}
	for _, own := range sortedKeys(in.OwnRepos) {
		info := in.OwnRepos[own]
		ftype := info.Type
		if ftype == "" {
			ftype = "sendonly"
		}
		plain := map[string]string{}
		for _, d := range info.Plain {
			if in.OwnDevices[d] && d != in.Me {
				plain[d] = ""
			}
		}
		targets := map[string]bool{}
		if in.StPassword != "" {
			for _, t := range in.Placement[own] {
				targets[t] = true
			}
			if curOwn := in.StFolders[own]; curOwn != nil {
				for did := range st.FolderDevices(curOwn, in.Me) {
					holder := in.Nodes[did]
					if _, holds := holder.Holding[own]; !in.Gone[did] && holds {
						targets[did] = true // only released once it lets go itself
					}
				}
			}
		}
		// the label goes to the holders via Syncthing -> deliberately without the folder name
		devs := map[string]string{}
		for t := range targets {
			devs[t] = in.StPassword
		}
		for d, pw := range plain {
			if _, ok := devs[d]; !ok {
				devs[d] = pw
			}
		}
		spec := FolderSpec{own, info.Path, ftype, devs, "MeshDisk backup", info.Extra}
		if folderDiffers(in.StFolders[own], spec, in.Me) {
			p.Folders = append(p.Folders, spec)
		}
	}

	// 4) repositories of others: hold encrypted what is assigned to me
	for _, fid := range sortedKeys(in.Placement) {
		_, own := in.OwnRepos[fid]
		hp, assigned := in.HoldPaths[fid]
		if !contains(in.Placement[fid], in.Me) || own || !assigned {
			continue
		}
		owner := in.Owners[fid]
		devs := map[string]string{owner: ""}
		for _, r := range in.ShareWith[fid] {
			if r != in.Me {
				devs[r] = ""
			}
		}
		spec := FolderSpec{fid, hp, Encrypted, devs,
			"MeshDisk: copy for " + nodeName(in.Nodes, owner), in.HoldExtra[fid]}
		if folderDiffers(in.StFolders[fid], spec, in.Me) {
			p.Folders = append(p.Folders, spec)
		}
	}

	// data is deleted only in storage locations for copies (used by 4c and 5)
	var roots []string
	for _, r := range in.HoldRoots {
		roots = append(roots, filepath.Clean(r)+string(filepath.Separator))
	}
	deletable := func(path string) string { // delete data only in storage locations for copies
		if path == "" {
			return ""
		}
		norm := filepath.Clean(path)
		for _, r := range roots {
			if strings.HasPrefix(norm, r) {
				return path
			}
		}
		return ""
	}

	// 4c) shares: plain text, exclusively to own devices
	for _, fid := range sortedKeys(in.Shares) {
		sh := in.Shares[fid]
		if cur, ok := in.StFolders[fid]; ok && st.S(cur, "type") == Encrypted {
			// this device holds the encrypted copy of the very folder it subscribed to (placed
			// here before both devices had confirmed each other as one account). One folder ID
			// cannot be both: while the copy is still assigned here the share waits; otherwise
			// the copy goes – a copy in the own house is no backup anyway – and the share is set
			// up in the next run.
			if tgts, placed := in.Placement[fid]; placed && contains(tgts, in.Me) {
				p.Log = append(p.Log, fid+": accepted share waits – this device still holds the encrypted copy")
			} else {
				p.Remove = append(p.Remove, Removal{fid, deletable(st.S(cur, "path")),
					"encrypted copy replaced by the accepted share", false, false})
			}
			continue
		}
		devs := map[string]string{}
		for _, d := range sh.Devices {
			if in.OwnDevices[d] && d != in.Me {
				devs[d] = ""
			}
		}
		// mounted read-only: Syncthing cannot create its .stfolder marker -> use the folder
		// itself as the marker
		marker := "."
		if sh.Type == "sendreceive" {
			marker = ".stfolder"
		}
		spec := FolderSpec{fid, sh.Path, sh.Type, devs, sh.Label, jsonx.Map{"markerName": marker}}
		if folderDiffers(in.StFolders[fid], spec, in.Me) {
			p.Folders = append(p.Folders, spec)
		}
	}
	for _, fid := range sortedKeys(in.StFolders) {
		if _, ok := in.Shares[fid]; strings.HasPrefix(fid, prefs.SharePrefix) && !ok {
			// files stay: they are the user's original data
			p.Remove = append(p.Remove, Removal{fid, "", "share stopped", false, false})
		}
	}

	// 4d) outbox/inbox for requested versions (content is already encrypted)
	wanted := map[string]bool{}
	for _, spec := range in.Extra {
		wanted[spec.ID] = true
		if folderDiffers(in.StFolders[spec.ID], spec, in.Me) {
			p.Folders = append(p.Folders, spec)
		}
	}
	for _, fid := range sortedKeys(in.StFolders) {
		if strings.HasPrefix(fid, realtime.OutboxPrefix) && !wanted[fid] {
			p.Remove = append(p.Remove, Removal{fid, "", "outbox for versions no longer needed", false, false})
		}
	}

	// 5) clean up + enforce encryption

	// 4b) recovery: receive copies of a lost device of my account. The holders are
	// "untrusted" for me -> with folder password, Syncthing decrypts on receipt. Receive
	// only: I do not change the holders' copies.
	for _, fid := range sortedKeys(in.Recover) {
		if _, own := in.OwnRepos[fid]; own || in.StPassword == "" {
			continue
		}
		rc := in.Recover[fid]
		cur := in.StFolders[fid]
		if cur != nil && st.S(cur, "type") == Encrypted { // was a holder of this copy so far
			p.Remove = append(p.Remove, Removal{fid, deletable(st.S(cur, "path")),
				"restored decrypted instead", false, false})
			continue
		}
		devs := map[string]string{}
		for _, h := range rc.Holders {
			if h != in.Me {
				devs[h] = in.StPassword
			}
		}
		spec := FolderSpec{fid, rc.Path, "receiveonly", devs, "MeshDisk: recovery", nil}
		if folderDiffers(cur, spec, in.Me) {
			p.Folders = append(p.Folders, spec)
		}
	}

	for _, fid := range sortedKeys(in.StFolders) {
		f := in.StFolders[fid]
		_, own := in.OwnRepos[fid]
		_, rec := in.Recover[fid]
		_, shared := in.Shares[fid] // accepted share of a real-time folder
		if !strings.HasPrefix(fid, config.RepoPrefix) || own || rec || shared {
			continue
		}
		tgts, placed := in.Placement[fid]
		if st.S(f, "type") == "sendonly" && !placed { // own folder that was deselected
			p.Remove = append(p.Remove, Removal{fid, "",
				"folder is no longer backed up - share stopped", false, false})
			continue
		}
		if st.S(f, "type") != Encrypted {
			p.Remove = append(p.Remove, Removal{fid, "",
				"repository not encrypted - share removed", false, false})
			continue
		}
		if keep, missing := in.Missing[fid]; missing && !keep {
			p.Remove = append(p.Remove, Removal{fid, "",
				"it is gone from the disk", false, false})
			continue
		}
		if placed && contains(tgts, in.Me) {
			continue
		}
		if in.Missing[fid] && placed {
			continue // nothing there to delete; letting go would only make room for a new copy
		}
		if !placed {
			p.Remove = append(p.Remove, Removal{fid, deletable(st.S(f, "path")),
				"repository no longer in the group", true, false})
			continue
		}
		ownerNode := in.Nodes[in.Owners[fid]]
		// released once the new targets are complete. When leaving, also once enough complete
		// copies exist at members that stay: they keep theirs (a holder that is no target only
		// lets go once the targets are complete; leavers are not counted), so the copies never
		// drop below the wanted number. A new target that is offline for good (e.g. an old
		// installation) must not block leaving forever.
		need := ownerNode.Repos[fid].Copies
		if need <= 0 {
			need = len(tgts)
		}
		allTargets := len(tgts) > 0
		for _, t := range tgts {
			allTargets = allTargets && placement.ReplicaComplete(ownerNode, fid, t)
		}
		elsewhere := 0
		for h := range ownerNode.Repos[fid].Replicas {
			if n, ok := in.Nodes[h]; ok && h != in.Me && !n.Leaving && placement.ReplicaComplete(ownerNode, fid, h) {
				elsewhere++
			}
		}
		if allTargets || (in.Nodes[in.Me].Leaving && need > 0 && elsewhere >= need) {
			p.Remove = append(p.Remove, Removal{fid, deletable(st.S(f, "path")),
				"replica moved, new targets complete", true, true})
		} else {
			p.Log = append(p.Log, fid+": no longer assigned, holding until the new targets are complete")
		}
	}
	return p
}

func contains(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

func nodeName(nodes model.Nodes, id string) string {
	if n, ok := nodes[id]; ok && n.Name != "" {
		return n.Name
	}
	return model.Short(id)
}

// Apply applies the plan to Syncthing.
func Apply(api st.API, p Plan, me string, log func(string)) {
	if len(p.Devices) > 0 {
		def, _ := api.DefaultDevice()
		existing, _ := api.Devices()
		for _, ds := range p.Devices {
			d := jsonx.Clone(existing[ds.ID])
			if d == nil {
				d = jsonx.Clone(def)
			}
			if d == nil {
				d = jsonx.Map{}
			}
			d["deviceID"], d["name"], d["addresses"], d["autoAcceptFolders"] =
				ds.ID, ds.Name, ds.Addresses, false
			short := model.Short(ds.ID)
			label := ds.Name
			if label == "" {
				label = short
			}
			if err := api.PutDevice(d); err != nil {
				// one broken entry must not stop everything
				log(fmt.Sprintf("Device %s (%s) not added: %v", label, short, err))
				continue
			}
			log(fmt.Sprintf("Device %s (%s) added", label, short))
		}
	}

	if len(p.Folders) > 0 {
		def, _ := api.DefaultFolder()
		existing, _ := api.Folders()
		for _, spec := range p.Folders {
			f := jsonx.Clone(existing[spec.ID])
			_, exists := existing[spec.ID]
			if f == nil {
				f = jsonx.Clone(def)
			}
			if f == nil {
				f = jsonx.Map{}
			}
			if exists && st.S(f, "type") != spec.Type && spec.Type == Encrypted {
				_ = api.DeleteFolder(spec.ID) // changing the type to receiveencrypted is not possible in place
				f = jsonx.Clone(def)
				if f == nil {
					f = jsonx.Map{}
				}
			}
			if st.B(f, "paused") {
				log("Folder " + spec.ID + " was paused - resuming")
			}
			label := spec.Label
			if label == "" {
				label = spec.ID
			}
			f["id"], f["label"], f["path"], f["type"], f["paused"] =
				spec.ID, label, spec.Path, spec.Type, false
			for k, v := range normExtra(spec.Extra) {
				f[k] = v
			}
			devs := []any{jsonx.Map{"deviceID": me, "introducedBy": "", "encryptionPassword": ""}}
			for _, did := range sortedKeys(spec.Devices) {
				devs = append(devs, jsonx.Map{"deviceID": did, "introducedBy": "",
					"encryptionPassword": spec.Devices[did]})
			}
			f["devices"] = devs
			if err := api.PutFolder(f); err != nil {
				// e.g. a device Syncthing does not know: try again without the devices not
				// added, so the folder does not stand still entirely
				known, _ := api.Devices()
				var keep []any
				for _, x := range devs {
					if _, ok := known[jsonx.Str(x.(jsonx.Map)["deviceID"])]; ok {
						keep = append(keep, x)
					}
				}
				if len(keep) == len(devs) {
					log(fmt.Sprintf("Folder %s not set up: %v", spec.ID, err))
					continue
				}
				f["devices"] = keep
				if err := api.PutFolder(f); err != nil {
					log(fmt.Sprintf("Folder %s not set up: %v", spec.ID, err))
					continue
				}
			}
			log(fmt.Sprintf("Folder %s (%s) -> %d device(s)", spec.ID, spec.Type, len(spec.Devices)))
		}
	}

	for _, r := range p.Remove {
		_ = api.DeleteFolder(r.ID)
		log(fmt.Sprintf("Folder %s removed: %s", r.ID, r.Why))
		if r.DeletePath != "" && !r.KeepVersions {
			if fi, err := os.Stat(r.DeletePath); err == nil && fi.IsDir() {
				_ = os.RemoveAll(r.DeletePath)
			}
		}
	}
}
