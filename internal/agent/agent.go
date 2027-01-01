// Package agent: run Syncthing, organise the group, provide the status for the web UI.
package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/heal"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/mesh"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/prefs"
	"github.com/vgottselig/meshdisk/internal/reconcile"
	"github.com/vgottselig/meshdisk/internal/sign"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
	"github.com/vgottselig/meshdisk/internal/update"
	"github.com/vgottselig/meshdisk/internal/version"
)

const (
	gb             = 1024 * 1024 * 1024
	conflictScan   = 10 * time.Minute // scan shares for conflicts at most every 10 min
	conflictMark   = ".sync-conflict-"
	versionsScan   = 10 * time.Minute // holder: rebuild the version list at least every 10 min
	accountTag     = "[meshdisk-account:"
	inviteTag      = "[meshdisk-invite:"
	inviteDays     = 7
	codeMembers    = 3                // devices of the group in an invite code and on the emergency card
	switchWait     = 10 * time.Second // leaving/switching: wait at most this long for the removal to arrive
	cloneText      = "This device is running twice: a second container uses the same device ID (copied config folder). Syncing and backups are paused."
	copiedTextTmpl = "Created from a copy of %s: separate device of your account, no folders yet and 0 GB storage - please configure under Settings. Data copied along in /data/hold is not deleted by MeshDisk."
)

var (
	deviceIDRE = regexp.MustCompile(`^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$`)
	// joinRE: proof in the device name of a device asking to join – public key and signature
	joinRE    = regexp.MustCompile(`^(.*?)\s*\[meshdisk-(account|invite):([a-z2-7]{52})\.([A-Za-z0-9_-]{86})\]\s*$`)
	helloRE   = regexp.MustCompile(`Failed to exchange Hello messages \(device=([A-Z2-7]{7})`)
	stateText = map[string]string{placement.Active: "is online", placement.Offline: "is offline",
		placement.Gone: "has been unreachable for a long time - copies are being redistributed"}
)

// remoteCloseRE: the other side closes the connection – while joining: the inviter does not let
// me in (code used already or expired).
var remoteCloseRE = regexp.MustCompile(`(?:Failed to exchange Hello messages|Lost device connection) \(.*device=([A-Z2-7]{7}).*\(remote\): closing`)

// UserError: error shown in the web UI (HTTP 400).
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func uerr(format string, a ...any) error { return &UserError{fmt.Sprintf(format, a...)} }

// Log writes a line with a timestamp to the console.
func Log(msg string) { fmt.Printf("%s %s\n", model.ISO(model.Now()), msg) }

// Event: message for the web UI.
type Event struct {
	T   string `json:"t"`
	Msg string `json:"msg"`
}

type versionScanHit struct {
	at    time.Time
	seq   string
	items []realtimeItem
	bytes int64
}

type conflictHit struct {
	at    time.Time
	found []string
	seq   string
}

// Agent: one device of the group.
type Agent struct {
	S      *config.Settings
	ST     st.API
	Mesh   *mesh.Mesh
	Prefs  *prefs.Prefs
	Healer *heal.Healer
	Me     string

	// replaceable (tests)
	ReadNodes           func() model.Nodes
	ReadInvites         func() map[string]model.Invite
	ReadVersions        func(fid string) map[string]mesh.VersionsDoc
	WriteRemoval        func(id, by, name string) error
	SiblingsFn          func(model.Nodes) []string
	BecomeAccountDevice func()
	Restart             func()          // restart the process (after turning into the copy)
	Updates             *update.Checker // newer version on GitHub? (nil: no check)

	mu        sync.Mutex
	wake      chan struct{}
	snapshot  jsonx.Map
	stVersion string
	warnings  []string
	// groupWarnings: those published in the own entry – without the ones naming folders
	groupWarnings []string
	problems      map[string]string     // own folder -> why it is not being backed up (source.go)
	unreadable    map[string]unreadable // own folder -> files that cannot be read (source.go)
	clocks        map[string]clockSeen  // devices whose clock is ahead (clock.go)
	rescanned     map[string]time.Time  // folder -> last scan asked for because of a problem
	full          []string              // storage locations without space for the copies (storage.go)
	events        []Event
	connected     map[string]bool
	lastHolding   map[string]model.Holding
	removeSince   map[string]time.Time // since when a copy is to be deleted (kept.go)
	written       model.Node           // own entry as last written (writeOwnNode)
	members       map[string]string    // device ID -> name at the last cycle (log joins/leaves)

	// detect duplicate operation: every process writes its own instance ID into its node file
	instance            string
	started             time.Time // whoever ran earlier is the original
	cloneAfter          time.Time // only heartbeats after this count
	cloneOriginalLogged bool
	everConnected       bool                      // connected to anyone since the start?
	rejected            map[string]map[int64]bool // short ID -> times of rejected hellos
	joinRejected        map[string]map[int64]bool // short ID -> times the other side closed (joining)
	cloneSeen           map[[2]string]bool        // (other instance, heartbeat) under my ID
	Clone               *Clone
	peerInstances       map[string][]string
	peerDoubled         map[string]time.Time

	heldGB      float64
	heldByPath  map[string]float64
	conflicts   map[string]conflictHit
	versionScan map[string]versionScanHit
	recovery    []jsonx.Map
	shares      []jsonx.Map
	removedSelf jsonx.Map
	StProcess   *Process
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// New: agent for the settings (Syncthing via REST).
func New(s *config.Settings) *Agent {
	return NewWithAPI(s, st.New(s.StURL, s.StAPIKey))
}

// NewWithAPI: agent with any Syncthing interface (tests).
func NewWithAPI(s *config.Settings, api st.API) *Agent {
	interval := float64(s.IntervalS)
	stuck := 3 * interval
	if stuck < 90 {
		stuck = 90
	}
	a := &Agent{
		S: s, ST: api,
		Mesh:          mesh.New(s.MeshDir(), sign.NewSigner(s.StHome()), sign.NewTrust(filepath.Join(s.ConfigDir, "trust.json"))),
		Healer:        heal.New(stuck, 600),
		wake:          make(chan struct{}, 1),
		snapshot:      jsonx.Map{"ready": false, "name": s.Name, "version": version.Version},
		connected:     map[string]bool{},
		lastHolding:   map[string]model.Holding{},
		removeSince:   map[string]time.Time{},
		problems:      map[string]string{},
		rescanned:     map[string]time.Time{},
		unreadable:    map[string]unreadable{},
		clocks:        map[string]clockSeen{},
		instance:      randHex(6),
		started:       model.Now(),
		rejected:      map[string]map[int64]bool{},
		joinRejected:  map[string]map[int64]bool{},
		cloneSeen:     map[[2]string]bool{},
		peerInstances: map[string][]string{},
		peerDoubled:   map[string]time.Time{},
		heldByPath:    map[string]float64{},
		conflicts:     map[string]conflictHit{},
		versionScan:   map[string]versionScanHit{},
	}
	a.cloneAfter = a.started
	a.ReadNodes = a.Mesh.ReadNodes
	a.ReadInvites = a.Mesh.ReadInvites
	a.ReadVersions = a.Mesh.ReadVersions
	a.WriteRemoval = a.Mesh.WriteRemoval
	a.BecomeAccountDevice = func() { go a.becomeAccountDevice() }

	state := LoadState(s)
	a.Clone = state.Clone // survives restarts
	// setup wizard only as long as no recovery key is stored: whoever confirmed or entered the
	// key lands directly in the overview after a restart. Older installations without the
	// flag count as set up if settings already exist.
	changed := false
	if !rawStateHasSetup(s) {
		_, err := os.Stat(filepath.Join(s.ConfigDir, "settings.json"))
		state.SetupDone = boolp(err == nil)
		changed = true
	}
	if !state.Setup() && s.ReadSecrets().RecoveryConfirmed != nil && *s.ReadSecrets().RecoveryConfirmed {
		state.SetupDone = boolp(true)
		changed = true
	}
	// set up, but the name was never saved: fix it (it is part of the folder IDs)
	if state.Setup() && state.Name == "" {
		state.Name = s.Name
		changed = true
	}
	if changed {
		_ = SaveState(s, state)
	}
	a.Prefs = prefs.New(s)
	return a
}

func (a *Agent) cloneActive() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Clone != nil
}

// Wake: start the next run right away.
func (a *Agent) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Log: message to the log and (shortened) to the web UI.
func (a *Agent) Log(msg string) {
	Log(msg)
	a.mu.Lock()
	a.events = append(a.events, Event{model.ISO(model.Now()), msg})
	if len(a.events) > 50 {
		a.events = a.events[len(a.events)-50:]
	}
	a.mu.Unlock()
}

func (a *Agent) myID() string {
	if a.Me != "" {
		return a.Me
	}
	id, _ := a.ST.MyID()
	return id
}

// Founder: by parameter, chosen in the wizard or through the first invitation.
func (a *Agent) Founder() bool { return a.S.Founder || LoadState(a.S).Founder }

// FoundGroup: found a new group (wizard). Only possible while this device is alone.
func (a *Agent) FoundGroup(name string) error {
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if name == "" {
		return uerr("Please enter a name for the group")
	}
	me := a.myID()
	for n := range a.ReadNodes() {
		if n != me {
			return uerr("This device is already connected to a group")
		}
	}
	state := LoadState(a.S)
	if len(state.Bootstrap) > 0 {
		return uerr("This device is already connected to a group")
	}
	state.Founder = true
	if err := SaveState(a.S, state); err != nil {
		return err
	}
	if err := a.Mesh.EnsureLayout(); err != nil {
		return err
	}
	upd := jsonx.Map{}
	for k, v := range a.S.GroupOverrides {
		upd[k] = v
	}
	upd["name"] = name
	if err := a.Mesh.SetGroup(upd); err != nil {
		return err
	}
	a.Log("Group “" + name + "” founded")
	a.Wake()
	return nil
}

// OwnRepos: {folder_id: source} of the backed-up folders. The Syncthing folder is the
// folder itself.
func (a *Agent) OwnRepos() map[string]prefs.Source {
	out := map[string]prefs.Source{}
	for _, src := range a.Prefs.Get().Sources {
		out[config.FolderID(a.S.Name, src.Slug, a.S.RecoveryKey)] = src
	}
	return out
}

// PlanOwnRepos: own folders as the reconciliation needs them.
func (a *Agent) PlanOwnRepos(stFolders map[string]jsonx.Map) map[string]reconcile.OwnRepo {
	out := map[string]reconcile.OwnRepo{}
	nodes := a.ReadNodes()
	for fid, src := range a.OwnRepos() {
		rw := writableDir(src.Path)
		plain := a.SourceShareDevices(nodes, src)
		ftype := "sendonly" // share with own devices in both directions, otherwise send only
		if len(plain) > 0 && rw {
			ftype = "sendreceive"
		}
		marker := defaultMarker
		if !rw {
			marker = readOnlyMarker(src.Path, st.S(stFolders[fid], "markerName"))
		}
		out[fid] = reconcile.OwnRepo{Path: src.Path, Label: filepath.Base(src.Path), Type: ftype,
			Plain: plain, Extra: jsonx.Map{"markerName": marker}}
	}
	return out
}

// AccountSiblings: other devices that provably belong to my account (signed with its key).
func (a *Agent) AccountSiblings(nodes model.Nodes) []string {
	if a.SiblingsFn != nil {
		return a.SiblingsFn(nodes)
	}
	mine := config.AccountID(a.S.RecoveryKey)
	var out []string
	for id, n := range nodes {
		if id != a.Me && n.Account == mine && placement.AccountValid(n, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// MyAccountDevices: all other devices with my key – including lost ones that can no longer
// confirm (their proof is still in their node file).
func (a *Agent) MyAccountDevices(nodes model.Nodes) []string { return a.AccountSiblings(nodes) }

func safeMap(m map[string]jsonx.Map, err error) map[string]jsonx.Map {
	if err != nil || m == nil {
		return map[string]jsonx.Map{}
	}
	return m
}

func safeObj(m jsonx.Map, err error) jsonx.Map {
	if err != nil || m == nil {
		return jsonx.Map{}
	}
	return m
}

func contains(list []string, x string) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}

// logMembers: one log line on every device when a device enters or leaves the group – also when
// another member invited it. The first cycle only records the current members.
func (a *Agent) logMembers(nodes model.Nodes) {
	now := make(map[string]string, len(nodes))
	for id, n := range nodes {
		now[id] = n.DisplayName()
	}
	if a.members != nil {
		for _, id := range sortedKeysV(now) {
			if _, ok := a.members[id]; !ok && id != a.Me {
				a.Log(fmt.Sprintf("%s (%s) joined the group – now %d devices", now[id], model.Short(id), len(now)))
			}
		}
		for _, id := range sortedKeysV(a.members) {
			if _, ok := now[id]; !ok && id != a.Me {
				a.Log(fmt.Sprintf("%s (%s) left the group – now %d devices", a.members[id], model.Short(id), len(now)))
			}
		}
	}
	a.members = now
}

func nodeName(nodes model.Nodes, id string) string {
	if n, ok := nodes[id]; ok && n.Name != "" {
		return n.Name
	}
	return model.Short(id)
}

// Report: own entry for the group.
func (a *Agent) Report(stFolders map[string]jsonx.Map) model.Node {
	s, me := a.S, a.Me
	own, nodes := a.OwnRepos(), a.ReadNodes()
	a.forgetProblems(own)
	repos := map[string]model.Repo{}
	for fid, src := range own {
		// no names/paths into the group: only size, copies, replica state. Holders keep
		// versions as long as my trash period.
		repo := model.Repo{Copies: src.Copies, Replicas: map[string]model.Replica{},
			Mode: model.Realtime, KeepDays: a.Prefs.Get().KeepDays}
		if f, ok := stFolders[fid]; ok {
			stat := safeObj(a.ST.FolderStatus(fid))
			repo.SizeGB = jsonx.Round(st.F(stat, "localBytes")/gb, 6)
			repo.Unavailable = a.checkSource(fid, src.Path, stat)
			a.checkReadable(fid, stat)
			list, _ := f["devices"].([]any)
			for _, x := range list {
				d, _ := x.(jsonx.Map)
				did := st.S(d, "deviceID")
				// holders always have a folder password; without = own device (share)
				if did == me || st.S(d, "encryptionPassword") == "" {
					continue
				}
				c := safeObj(a.ST.Completion(fid, did))
				rs := st.S(c, "remoteState")
				held := nodes[did].Holding[fid]
				pct := lessDamaged(jsonx.Round(st.F(c, "completion"), 2), held.Damaged,
					st.I(stat, "localTotalItems"))
				if held.MissingSince != "" {
					pct = 0 // Syncthing still counts it as complete
				}
				repo.Replicas[did] = model.Replica{Pct: pct, Valid: rs == "" || rs == "valid"}
			}
		}
		repos[fid] = repo
	}
	holding := map[string]model.Holding{}
	lacking := map[string]int64{}
	for fid, f := range stFolders {
		if _, mine := own[fid]; strings.HasPrefix(fid, config.RepoPrefix) && !mine &&
			st.S(f, "type") == reconcile.Encrypted {
			stat := safeObj(a.ST.FolderStatus(fid))
			a.mu.Lock()
			vbytes := a.versionScan[fid].bytes
			a.mu.Unlock()
			holding[fid] = model.Holding{Bytes: st.I(stat, "localBytes") + vbytes,
				State: st.S(stat, "state"), PullErrors: int(st.I(stat, "pullErrors")),
				Path: st.S(f, "path"), Damaged: int(st.I(stat, "receiveOnlyTotalItems")),
				MissingSince: a.missingSince(f, stat, nodes[me].Holding[fid].MissingSince)}
			if n := st.I(stat, "needBytes"); n > 0 {
				lacking[fid] = n
			}
		}
	}
	a.noteFull(holding, lacking)
	state := LoadState(s)
	var recovering []string
	for fid := range state.Recovering {
		recovering = append(recovering, fid)
	}
	sort.Strings(recovering)
	retired := append([]string(nil), state.Retired...)
	sort.Strings(retired)
	var excluded []string
	for id := range state.Excluded {
		excluded = append(excluded, id)
	}
	sort.Strings(excluded)
	var openInv []model.OpenInvite
	for _, k := range sortedKeysV(state.InviteCodes) {
		v := state.InviteCodes[k]
		openInv = append(openInv, model.OpenInvite{Key: k, Name: v.Name, Expires: v.Expires})
	}
	var addrs []string
	if s.Address != "" {
		addrs = []string{s.Address}
	}
	p := a.Prefs.Get()
	a.mu.Lock()
	warnings := append([]string(nil), a.groupWarnings...)
	a.mu.Unlock()
	return model.Node{
		ID: me, Name: s.Name, AgentVersion: version.Version,
		Heartbeat: model.ISO(model.Now()), Instance: a.instance, Started: model.ISO(a.started),
		OfferedGB: a.Prefs.OfferedGB(), DonateGB: p.DonateGB, Availability: p.Availability,
		Account:    config.AccountID(s.RecoveryKey),
		AccountKey: config.AccountPublicKey(s.RecoveryKey),
		AccountSig: config.AccountSign(s.RecoveryKey, me),
		Recovering: recovering, Retired: retired,
		OpenInvites: openInv,
		Card:        state.Card,
		Addresses:   addrs, Repos: repos, Holding: holding, Kept: a.keptBytes(stFolders),
		Leaving:  state.Leaving,
		Excluded: excluded,
		// shares with other devices of my account: only opaque ID + device IDs
		Shares:   a.PublishedShares(),
		Warnings: warnings,
	}
}

// StorageUsage: {storage location: GB used} from the copies actually held and the versions kept
// of former ones.
func (a *Agent) StorageUsage(holding map[string]model.Holding) map[string]float64 {
	used := map[string]float64{}
	for _, x := range a.Prefs.Get().Storages {
		used[x.Path] = 0
	}
	sep := string(filepath.Separator)
	add := func(path string, bytes int64) {
		for root := range used {
			if strings.HasPrefix(path, strings.TrimRight(root, sep)+sep) {
				used[root] += float64(bytes) / gb
			}
		}
	}
	for _, h := range holding {
		add(h.Path, h.Bytes)
	}
	kept := LoadState(a.S).Kept
	a.mu.Lock()
	defer a.mu.Unlock()
	for fid, k := range kept {
		if _, ok := holding[fid]; !ok {
			add(k.Path, a.versionScan[fid].bytes)
		}
	}
	return used
}

// HoldPaths: path per copy I am to hold – existing ones stay, new ones go to the freest location.
func (a *Agent) HoldPaths(pl placement.Placement, nodes model.Nodes,
	stFolders map[string]jsonx.Map, holding map[string]model.Holding) map[string]string {
	var storages []placement.Storage
	lost := a.missingStorages(holding)
	for _, x := range a.Prefs.Get().Storages {
		if !lost[x.Path] {
			storages = append(storages, x)
		}
	}
	given := a.missingCopiesHere(holding)
	used := a.StorageUsage(holding)
	kept := LoadState(a.S).Kept
	out := map[string]string{}
	fids := make([]string, 0, len(pl.Targets))
	for fid := range pl.Targets {
		fids = append(fids, fid)
	}
	sort.Strings(fids)
	for _, fid := range fids {
		if !contains(pl.Targets[fid], a.Me) {
			continue
		}
		if f, ok := stFolders[fid]; ok && st.S(f, "path") != "" {
			if keep, missing := given[fid]; keep || !missing {
				out[fid] = st.S(f, "path")
			}
			continue
		}
		size := nodes[pl.Owners[fid]].Repos[fid].SizeGB
		if p := a.keptPath(kept, fid); p != "" && !lost[a.storageOf(p)] { // its old versions are still there
			out[fid] = p
			continue
		}
		root := placement.ChooseStorage(storages, used, size)
		if root == "" {
			continue
		}
		used[root] += size
		out[fid] = filepath.Join(root, fid)
	}
	return out
}

// ApplyBandwidth: pass the limit from the settings to Syncthing.
func (a *Agent) ApplyBandwidth() {
	b := a.Prefs.Get().Bandwidth
	want := jsonx.Map{"maxSendKbps": prefs.MbitToKiB(b.UpMbit),
		"maxRecvKbps": prefs.MbitToKiB(b.DownMbit), "limitBandwidthInLan": b.LimitLAN}
	cur, err := a.ST.Options()
	if err != nil || len(cur) == 0 {
		return
	}
	differs := st.I(cur, "maxSendKbps") != int64(prefs.MbitToKiB(b.UpMbit)) ||
		st.I(cur, "maxRecvKbps") != int64(prefs.MbitToKiB(b.DownMbit)) ||
		st.B(cur, "limitBandwidthInLan") != b.LimitLAN
	if !differs {
		return
	}
	if err := a.ST.PatchOptions(want); err != nil {
		return
	}
	mb := func(v float64) string {
		if v == 0 {
			return "unlimited"
		}
		return trimFloat(v)
	}
	lan := ""
	if b.LimitLAN {
		lan = ", also in the LAN"
	}
	a.Log(fmt.Sprintf("Bandwidth: up %s / down %s Mbit/s%s", mb(b.UpMbit), mb(b.DownMbit), lan))
}

func trimFloat(v float64) string {
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// writeOwnNode writes the own entry only when needed – every write is transferred to and
// stored by every member of the group: when something changed, when the last heartbeat is
// older than the group's heartbeat interval, or when the entry on disk is not the one written
// last (missing, or written by a second container with this device ID: answering at once lets
// both sides notice each other quickly, see CheckClone).
func (a *Agent) writeOwnNode(mine model.Node) error {
	if !a.ownNodeDue(mine) {
		return nil
	}
	if err := a.Mesh.WriteNode(mine); err != nil {
		return err
	}
	a.written = mine
	return nil
}

func (a *Agent) ownNodeDue(mine model.Node) bool {
	disk, err := a.Mesh.ReadNode(mine.ID)
	if err != nil || disk.Instance != a.written.Instance || disk.Heartbeat != a.written.Heartbeat {
		return true
	}
	last, err := model.ParseISO(a.written.Heartbeat)
	if err != nil {
		return true
	}
	age := model.Now().Sub(last).Seconds()
	if age < 0 || age >= float64(a.Mesh.ReadGroup().HeartbeatIntervalS) { // < 0: clock set back
		return true
	}
	old, now := a.written, mine
	old.Heartbeat, now.Heartbeat = "", ""
	x, errX := jsonx.Marshal(old)
	y, errY := jsonx.Marshal(now)
	return errX != nil || errY != nil || !bytes.Equal(x, y)
}

// RunOnce: one run – write status, read the group, compute the desired state, apply it.
func (a *Agent) RunOnce() error {
	s, mesh := a.S, a.Mesh
	me, err := a.ST.MyID()
	if err != nil {
		return err
	}
	a.Me = me
	if s.KeyMissing {
		a.waitForKey()
		return nil
	}
	conns := safeMap(a.ST.Connections())
	for _, c := range conns {
		if st.B(c, "connected") {
			a.everConnected = true
		}
	}
	a.CheckClone()
	a.CheckRejected()
	if state := LoadState(s); state.Leaving && state.Switching == nil {
		// marked "leaving" by an older version (waited for the copies to be moved): leave now
		if err := a.startSwitch(nil, ""); err != nil {
			a.Log("Leaving the group failed: " + err.Error())
		}
	}
	if state := LoadState(s); state.Switching != nil && a.switchReady(state.Switching) {
		a.finishSwitch(state)
	} else if a.leftByOthers(state) {
		return nil // fresh state: the next run starts like on a device that never joined
	}
	if err := mesh.EnsureLayout(); err != nil {
		return err
	}
	if a.Founder() {
		_ = mesh.InitGroup(s.GroupOverrides)
	}
	a.ApplyBandwidth()

	stFolders, err := a.ST.Folders()
	if err != nil {
		return err
	}
	mine := a.Report(stFolders)
	lost := a.missingStorages(mine.Holding)
	for _, x := range a.Prefs.Get().Storages {
		if !lost[x.Path] { // otherwise the copies would end up on the wrong disk
			_ = os.MkdirAll(x.Path, 0o755)
		}
	}
	a.mu.Lock()
	a.lastHolding = mine.Holding
	a.mu.Unlock()
	_, removedSelf := mesh.Removed()[a.Me]
	removedSelf = removedSelf || LoadState(s).Removed
	if a.cloneActive() {
		a.HoldClone()
	} else if !removedSelf {
		if err := a.writeOwnNode(mine); err != nil {
			a.Log("Own entry not written: " + err.Error())
		}
	}

	group, nodes, invites := mesh.ReadGroup(), a.ReadNodes(), a.ReadInvites()
	wrongClocks := a.checkClocks(nodes, model.Now())
	a.logMembers(nodes)
	if r, ok := mesh.Removed()[a.Me]; ok {
		removedSelf = true
		a.removedSelf = r
	} else if removedSelf {
		a.removedSelf = jsonx.Map{"removed": true}
	}
	if !a.cloneActive() && !removedSelf {
		a.AdvertiseJoin(LoadState(s), nodes, invites)
		a.AcceptPendingDevices(nodes, invites)
	}
	now := model.Now()
	pl := placement.Compute(nodes, group, now)
	warnings := append([]string{}, pl.Warnings...)
	states := placement.NodeStates(nodes, now, group)
	for _, nid := range sortedNodeIDs(nodes) {
		if states[nid] != placement.Active && nid != a.Me {
			warnings = append(warnings, nodeName(nodes, nid)+" "+stateText[states[nid]])
		}
	}

	connected := map[string]bool{}
	for nid, c := range conns {
		if st.B(c, "connected") {
			connected[nid] = true
		}
	}
	// connected, but outdated heartbeat -> my _mesh is stuck
	staleAfter := maxF(3*float64(group.HeartbeatIntervalS), 3*float64(s.IntervalS), 60)
	var staleConnected []string
	for nid, n := range nodes {
		if nid != a.Me && st.B(conns[nid], "connected") {
			hb, err := model.ParseISO(n.Heartbeat)
			if err != nil {
				continue
			}
			if now.Sub(hb).Seconds() > staleAfter {
				staleConnected = append(staleConnected, nodeName(nodes, nid))
			}
		}
	}

	// isolated: I see no other member as active -> delete nothing
	var others []string
	for nid := range nodes {
		if nid != a.Me {
			others = append(others, nid)
		}
	}
	isolated := len(others) > 0
	for _, o := range others {
		if states[o] == placement.Active {
			isolated = false
		}
	}
	if isolated {
		warnings = append([]string{"No connection to the group - no copies are removed " +
			"for now"}, warnings...)
	}
	if q := placement.QuotaCheck(nodes, a.Me, group); q != "" {
		warnings = append(warnings, q)
	}
	warnings = append(warnings, a.DoubledPeers(nodes)...)
	warnings = append(warnings, wrongClocks...)
	seenRej := map[string]bool{}
	for _, r := range mesh.Rejected() {
		if seenRej[r.ID] {
			continue
		}
		seenRej[r.ID] = true
		name := nodes[r.ID].Name
		if name == "" && mesh.Trust != nil {
			name = jsonx.Str(mesh.Trust.Data.Nodes[r.ID]["name"])
		}
		if name == "" {
			name = model.Short(r.ID)
		}
		warnings = append(warnings, "Entry from "+name+" not accepted: "+r.Why)
	}
	if a.cloneActive() {
		warnings = append([]string{cloneText}, warnings...)
	}
	if c := LoadState(s).CopiedFrom; c != nil {
		warnings = append(warnings, fmt.Sprintf(copiedTextTmpl, c.Name))
	}
	if !s.ReadSecrets().Confirmed() {
		warnings = append(warnings, "Recovery key not yet confirmed as saved in a password manager")
	}
	if w := a.JoinRejectedWarning(); w != "" {
		warnings = append([]string{w}, warnings...)
	}
	warnings = append(warnings, a.BackupWarnings()...)
	groupWarnings := append([]string(nil), warnings...)
	warnings = append(a.storageWarnings(lost), warnings...)
	warnings = append(missingCopies(a.OwnRepos(), pl.Targets, nodes), warnings...)
	warnings = append(a.sourceWarnings(), warnings...)
	if spaceError(safeObj(a.ST.FolderStatus(config.MeshFolderID))) {
		warnings = append([]string{dataFullText}, warnings...)
	}
	shares := a.ShareRows(nodes)
	warnings = append(warnings, a.ShareWarnings(shares, nodes)...)
	heldByPath := a.StorageUsage(mine.Holding)
	held := 0.0
	for _, v := range heldByPath {
		held += v
	}
	a.mu.Lock()
	a.shares = shares
	a.heldByPath, a.heldGB = heldByPath, held
	a.mu.Unlock()

	state := LoadState(s)
	gone := map[string]bool{}
	for n, x := range states {
		if x == placement.Gone {
			gone[n] = true
		}
	}
	shareWith := map[string][]string{}
	for fid, tgts := range pl.Targets {
		if contains(tgts, a.Me) {
			shareWith[fid] = placement.Recoverers(nodes, fid, pl.Owners[fid])
		}
	}
	ownDevices := map[string]bool{}
	for _, d := range a.ShareAllowed(nodes) {
		ownDevices[d] = true
	}
	stDevices := safeMap(a.ST.Devices())
	holdRoots := []string{}
	for _, x := range a.Prefs.Get().Storages {
		holdRoots = append(holdRoots, x.Path)
	}
	holdRoots = append(holdRoots, s.HoldDir)
	reasons, grace := map[string]bool{}, graceFor(group)
	if !a.cloneActive() && !removedSelf && (len(others) == 0 || a.everConnected) {
		a.tendKept(nodes, pl, stFolders, isolated, now, grace, reasons)
		state.Kept = LoadState(s).Kept
		if len(others) > 0 && !isolated {
			a.removeOrphans(nodes, pl, stFolders, state.Kept, now, grace, reasons)
		}
	}
	removed := map[string]bool{}
	for id := range mesh.Removed() {
		removed[id] = true
	}
	plan := reconcile.Make(reconcile.Input{
		Me: a.Me, StPassword: s.StPassword, MeshDir: s.MeshDir(),
		OwnRepos:  a.PlanOwnRepos(stFolders),
		HoldPaths: a.HoldPaths(pl, nodes, stFolders, mine.Holding),
		HoldRoots: holdRoots, StFolders: stFolders, StDevices: stDevices, Nodes: nodes,
		Invites: invites, Bootstrap: state.Bootstrap, Removed: removed, Placement: pl.Targets, Owners: pl.Owners,
		Gone: gone, Recover: a.RecoverSpecs(nodes, pl.Targets), ShareWith: shareWith,
		Shares: a.ShareSpecs(nodes), OwnDevices: ownDevices, ExtDevices: a.ShareExtOK(nodes),
		HoldExtra: a.HoldExtra(nodes, pl), Extra: a.RTFolders(nodes, pl, stFolders),
		Missing: a.missingCopiesHere(mine.Holding),
	})
	if isolated {
		var keep []reconcile.Removal
		for _, r := range plan.Remove {
			if r.DeletePath == "" { // the plain text protection always applies
				keep = append(keep, r)
			} else {
				plan.Log = append(plan.Log, r.ID+": not removed while there is no connection")
			}
		}
		plan.Remove = keep
	}
	if len(others) > 0 && !a.everConnected {
		// no contact since the start yet: the group state may be outdated (or I am a copy
		// nobody lets in) - only add devices, do not change folders.
		plan.Folders, plan.Remove, plan.Log = nil, nil, nil
	}
	if len(others) > 0 { // alone after leaving: everything of the group goes at once
		a.delayRemovals(&plan, now, grace, reasons)
	}
	a.forgetReasons(reasons)
	if !a.cloneActive() && !removedSelf { // otherwise change nothing in Syncthing
		for _, line := range plan.Log {
			a.Log(line)
		}
		state.Kept = a.noteKept(&plan, nodes, pl.Owners, now)
		reconcile.Apply(a.ST, plan, a.Me, a.Log)
		a.ApplyMembership(state)
		folders := stFolders
		if !plan.Empty() {
			if f, err := a.ST.Folders(); err == nil {
				folders = f
			}
		}
		ownReps := map[string]map[string]model.Replica{}
		for fid, r := range mine.Repos {
			ownReps[fid] = r.Replicas
		}
		a.Healer.Check(a.ST, folders, a.Log, ownReps, nodes, connected, staleConnected)
		a.Healer.Repair(a.ST, folders, a.Log, repairable(nodes, pl.Owners, connected))
	}
	a.mu.Lock()
	a.connected = connected
	a.mu.Unlock()
	if !a.cloneActive() && !removedSelf {
		a.RTHolderDuties(nodes, pl, stFolders)
		a.RTOwnerDuties()
	}

	a.mu.Lock()
	old := map[string]bool{}
	for _, w := range a.warnings {
		old[w] = true
	}
	a.mu.Unlock()
	for _, w := range warnings {
		if !old[w] {
			a.Log("WARN " + w)
		}
	}
	recovery := a.RecoveryRows(nodes, states, pl.Targets)
	a.mu.Lock()
	a.warnings, a.groupWarnings = warnings, groupWarnings
	a.recovery = recovery
	a.mu.Unlock()
	a.updateSnapshot(group, nodes, invites, states, pl, mine, state)
	return nil
}

func sortedNodeIDs(nodes model.Nodes) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func maxF(v ...float64) float64 {
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

// BackupWarnings: notices about the backed-up folders.
func (a *Agent) BackupWarnings() []string {
	if len(a.Prefs.Get().Sources) == 0 {
		return []string{"No folders selected for backup yet"}
	}
	return nil
}

// Loop: runs at the interval (or right after Wake).
func (a *Agent) Loop() {
	for {
		func() {
			defer func() {
				if r := recover(); r != nil {
					a.Log(fmt.Sprintf("ERROR %v", r))
				}
			}()
			if err := a.RunOnce(); err != nil {
				if _, ok := err.(*st.Error); ok {
					a.Log("Syncthing not reachable: " + err.Error())
				} else {
					a.Log("ERROR " + err.Error())
				}
			}
		}()
		wait := time.Duration(a.S.IntervalS) * time.Second
		if LoadState(a.S).Switching != nil {
			wait = 2 * time.Second // leaving: done within switchWait, not at the next interval
		}
		select {
		case <-a.wake:
		case <-time.After(wait):
		}
	}
}

// WaitForSyncthing: wait until the REST interface responds.
func (a *Agent) WaitForSyncthing(timeout time.Duration) error {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if a.ST.Ping() {
			return nil
		}
		time.Sleep(time.Second)
	}
	return &st.Error{Msg: "Syncthing does not start"}
}

// ConfigureSyncthingGUI: remember the version, open the Syncthing UI with a password if set.
func (a *Agent) ConfigureSyncthingGUI() {
	if v, err := a.ST.Version(); err == nil {
		a.mu.Lock()
		a.stVersion = v
		a.mu.Unlock()
		Log("Syncthing " + v)
	}
	if a.S.StGUIPassword != "" {
		_ = a.ST.PatchGUI(jsonx.Map{"user": "admin", "password": a.S.StGUIPassword})
	}
}
