// Package heal: self-healing – restart stuck folders.
//
// Cases observed in the testbed (Syncthing 2.1):
//
//  1. Holder side: a freshly created receiveencrypted folder gets stuck with "pull: no such
//     file" (persistent pullErrors). The same happens with the receiveonly folder a
//     replacement device uses to fetch a backup.
//  2. Owner side: the owner considers a target "notSharing" although the target has created
//     the folder according to _mesh (exchange of folder lists missed).
//  3. _mesh: a node got no updates for hours although everyone was running. Recognisable by
//     a connected member having an outdated heartbeat.
//
// Pausing and resuming restarts the folder and triggers the exchange again, without
// restarting Syncthing itself.
package heal

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	st "github.com/vgottselig/meshdisk/internal/syncthing"
)

const encrypted = "receiveencrypted"

// API: what healing needs from Syncthing.
type API interface {
	FolderStatus(id string) (jsonx.Map, error)
	FolderErrors(id string) ([]jsonx.Map, error)
	PatchFolder(id string, changes jsonx.Map) error
}

// Healer remembers since when a folder is stuck and when it was last restarted.
type Healer struct {
	StuckAfter float64 // seconds
	Cooldown   float64
	Clock      func() float64
	Sleep      func(float64)

	firstBad map[string]float64
	lastHeal map[string]float64
	Heals    map[string]int // for the status

	damaged    map[string]float64 // since when a held copy has local damage (repair.go)
	lastRepair map[string]float64
}

// New with a real clock.
func New(stuckAfterS, cooldownS float64) *Healer {
	start := time.Now()
	return &Healer{StuckAfter: stuckAfterS, Cooldown: cooldownS,
		Clock:    func() float64 { return time.Since(start).Seconds() },
		Sleep:    func(s float64) { time.Sleep(time.Duration(s * float64(time.Second))) },
		firstBad: map[string]float64{}, lastHeal: map[string]float64{}, Heals: map[string]int{},
		damaged: map[string]float64{}, lastRepair: map[string]float64{}}
}

func (h *Healer) due(fid string, bad bool, now float64) bool {
	if !bad {
		delete(h.firstBad, fid)
		return false
	}
	since, ok := h.firstBad[fid]
	if !ok {
		since = now
		h.firstBad[fid] = now
	}
	last, healed := h.lastHeal[fid]
	return now-since >= h.StuckAfter && (!healed || now-last >= h.Cooldown)
}

func (h *Healer) restart(api API, fid, why string, log func(string)) bool {
	log(fid + ": " + why + " - restarting folder")
	if err := api.PatchFolder(fid, jsonx.Map{"paused": true}); err != nil {
		log(fmt.Sprintf("%s: restart failed: %v", fid, err))
		return false
	}
	h.Sleep(2)
	if err := api.PatchFolder(fid, jsonx.Map{"paused": false}); err != nil {
		log(fmt.Sprintf("%s: restart failed: %v", fid, err))
		return false
	}
	h.lastHeal[fid] = h.Clock()
	delete(h.firstBad, fid)
	h.Heals[fid]++
	return true
}

// Check checks replicas (holder side), own repositories (owner side) and _mesh.
// ownRepos: {folder_id: state of the replicas} of my repositories; connected: devices reachable
// right now.
func (h *Healer) Check(api API, folders map[string]jsonx.Map, log func(string),
	ownRepos map[string]map[string]model.Replica, nodes model.Nodes,
	connected map[string]bool, staleConnected []string) []string {
	now := h.Clock()
	var healed []string
	ids := make([]string, 0, len(folders))
	for id := range folders {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	// 1) holder side: persistent pull errors
	for _, fid := range ids {
		f := folders[fid]
		t := st.S(f, "type")
		if !strings.HasPrefix(fid, config.RepoPrefix) || (t != encrypted && t != "receiveonly") ||
			st.B(f, "paused") {
			continue
		}
		status, err := api.FolderStatus(fid)
		if err != nil {
			continue
		}
		nErr := st.I(status, "pullErrors")
		if h.due(fid, nErr > 0, now) {
			why := fmt.Sprintf("stuck for %.0fs (%d pull errors, e.g. %s)",
				now-h.firstBad[fid], nErr, firstError(api, fid))
			if h.restart(api, fid, why, log) {
				healed = append(healed, fid)
			}
		}
	}

	// 2) owner side: the target has the folder but is seen as "notSharing"
	own := make([]string, 0, len(ownRepos))
	for id := range ownRepos {
		own = append(own, id)
	}
	sort.Strings(own)
	for _, fid := range own {
		f, ok := folders[fid]
		if !ok || st.B(f, "paused") {
			continue
		}
		var stuck []string
		for did, rep := range ownRepos[fid] {
			// a device that is off looks the same, but a restart does not help there – and its
			// cooldown would delay the restart another device needs
			if _, holds := nodes[did].Holding[fid]; !rep.Valid && holds && connected[did] {
				stuck = append(stuck, did)
			}
		}
		sort.Strings(stuck)
		if h.due(fid, len(stuck) > 0, now) {
			names := make([]string, len(stuck))
			for i, d := range stuck {
				names[i] = nodes[d].DisplayName()
				if nodes[d].Name == "" {
					names[i] = model.Short(d)
				}
			}
			if h.restart(api, fid, strings.Join(names, ", ")+" has the folder, exchange missing", log) {
				healed = append(healed, fid)
			}
		}
	}

	// 3) _mesh: persistent pull errors or connected members with an outdated heartbeat
	if f, ok := folders[config.MeshFolderID]; ok && !st.B(f, "paused") {
		var nErr int64
		if status, err := api.FolderStatus(config.MeshFolderID); err == nil {
			nErr = st.I(status, "pullErrors")
		}
		stale := append([]string(nil), staleConnected...)
		sort.Strings(stale)
		if h.due(config.MeshFolderID, nErr > 0 || len(stale) > 0, now) {
			why := fmt.Sprintf("%d pull errors", nErr)
			if nErr == 0 {
				why = "connected, but status outdated: " + strings.Join(stale, ", ")
			}
			if h.restart(api, config.MeshFolderID, why, log) {
				healed = append(healed, config.MeshFolderID)
			}
		}
	}

	for fid := range h.firstBad {
		if _, ok := folders[fid]; !ok {
			delete(h.firstBad, fid)
		}
	}
	return healed
}

func firstError(api API, fid string) string {
	errs, err := api.FolderErrors(fid)
	if err != nil {
		return "?"
	}
	if len(errs) == 0 {
		return "-"
	}
	if e := st.S(errs[0], "error"); e != "" {
		return e
	}
	return "?"
}
