package agent

// Finding the group in the local network – for another device of the same account.
//
// A device that took over an existing recovery key ("another device for my account") knows
// nobody in the group yet; Syncthing finds devices only by their ID. So every device in a group
// announces itself in the local network (UDP broadcast, port LANPort): its device ID, the
// account ID and the account's signature over the device ID. A device with the same key checks
// the signature (no stranger can make one; a copied announcement only points at the real device)
// and asks to join through that device, exactly like the clone of a config folder does: the
// device advertises its own account signature, the members check it and invite it
// (AcceptPendingDevices). Outside the local network the emergency card or an invite code is
// needed.

import (
	"encoding/json"
	"net"
	"strconv"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/reconcile"
)

// LANPort: UDP port of the announcements (next to Syncthing's 21027).
const LANPort = 22027

// lanVersion: format of the announcement (1: HMAC proof of older versions).
const lanVersion = 2

// lanEvery: how often a member announces itself.
const lanEvery = 30 * time.Second

// lanAnnouncement: what goes out in the broadcast.
type lanAnnouncement struct {
	MeshDisk int    `json:"meshdisk"`
	Account  string `json:"account"`
	Device   string `json:"device"`
	Name     string `json:"name"`
	Sig      string `json:"sig"` // the account's signature over Device
}

// lanSearching: this device belongs to an account (key taken over) but is in no group yet.
func (a *Agent) lanSearching() bool {
	state := LoadState(a.S)
	return state.KeyAdopted && state.Switching == nil && !a.InGroup()
}

// lanAnnouncing: members of a group announce themselves.
func (a *Agent) lanAnnouncing() bool {
	state := LoadState(a.S)
	return a.Me != "" && a.S.RecoveryKey != "" && a.Mesh.HasGroup() && !state.Removed &&
		state.Switching == nil && !a.cloneActive()
}

// lanPacket: my announcement.
func (a *Agent) lanPacket() []byte {
	b, _ := json.Marshal(lanAnnouncement{MeshDisk: lanVersion, Account: config.AccountID(a.S.RecoveryKey),
		Device: a.Me, Name: a.S.Name, Sig: config.AccountSign(a.S.RecoveryKey, a.Me)})
	return b
}

// HandleLANAnnouncement: an announcement arrived. A device of my account while I search: join
// through it. Reports whether it was taken.
func (a *Agent) HandleLANAnnouncement(packet []byte) bool {
	var m lanAnnouncement
	if json.Unmarshal(packet, &m) != nil || m.MeshDisk != lanVersion || a.S.RecoveryKey == "" {
		return false
	}
	if m.Account != config.AccountID(a.S.RecoveryKey) || m.Device == "" || m.Device == a.myID() ||
		!config.AccountVerify(m.Account, config.AccountPublicKey(a.S.RecoveryKey), m.Device, m.Sig) {
		return false
	}
	if !a.lanSearching() {
		return false
	}
	state := LoadState(a.S)
	state.AccountJoin = true
	state.JoinRequested = model.ISO(model.Now())
	state.Bootstrap = []reconcile.Bootstrap{{ID: m.Device}}
	if err := SaveState(a.S, state); err != nil {
		a.Log("Joining through " + m.Name + " failed: " + err.Error())
		return false
	}
	name := m.Name
	if name == "" {
		name = model.Short(m.Device)
	}
	a.Log("Found " + name + " (your account) in the local network – joining the group through it")
	a.Wake()
	return true
}

// RunLAN: announce while in a group, listen while searching. Runs for the life of the agent.
func (a *Agent) RunLAN() {
	var conn net.PacketConn
	bindLogged := false
	buf := make([]byte, 2048)
	for {
		if a.lanAnnouncing() {
			lanBroadcast(a.lanPacket())
		}
		if !a.lanSearching() {
			if conn != nil {
				conn.Close()
				conn = nil
			}
			time.Sleep(lanEvery)
			continue
		}
		if conn == nil {
			c, err := net.ListenPacket("udp4", net.JoinHostPort("", strconv.Itoa(LANPort)))
			if err != nil {
				if !bindLogged {
					a.Log("Searching the local network not possible (UDP " + strconv.Itoa(LANPort) + "): " +
						err.Error() + " – use an invite code")
					bindLogged = true
				}
				time.Sleep(lanEvery)
				continue
			}
			conn = c
			a.Log("Searching the local network for your other devices …")
		}
		_ = conn.SetReadDeadline(time.Now().Add(lanEvery))
		for {
			n, _, err := conn.ReadFrom(buf)
			if err != nil {
				break // deadline: announce again, check whether still searching
			}
			if a.HandleLANAnnouncement(buf[:n]) {
				break
			}
		}
	}
}

// lanBroadcast: send to the broadcast address of every IPv4 network of this computer (and to
// 255.255.255.255, which some systems route to one interface only).
func lanBroadcast(packet []byte) {
	targets := map[string]bool{"255.255.255.255": true}
	if ifs, err := net.Interfaces(); err == nil {
		for _, ifc := range ifs {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := ifc.Addrs()
			for _, ad := range addrs {
				ipn, ok := ad.(*net.IPNet)
				if !ok || ipn.IP.To4() == nil {
					continue
				}
				ip, mask := ipn.IP.To4(), net.IP(ipn.Mask).To4()
				if mask == nil {
					continue
				}
				b := make(net.IP, 4)
				for i := range b {
					b[i] = ip[i] | ^mask[i]
				}
				targets[b.String()] = true
			}
		}
	}
	for t := range targets {
		if c, err := net.Dial("udp4", net.JoinHostPort(t, strconv.Itoa(LANPort))); err == nil {
			_, _ = c.Write(packet)
			c.Close()
		}
	}
}
