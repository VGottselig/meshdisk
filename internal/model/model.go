// Package model: entries in the group folder (_mesh) as every device publishes them.
package model

import (
	"encoding/json"
	"time"
)

// Replica: state of a copy at a holder (as seen by the owner).
type Replica struct {
	Pct   float64 `json:"pct"`
	Valid bool    `json:"valid"`
}

// Realtime: value of Repo.Mode. Holders keep versions only for such folders; repositories
// without it come from the former archive mode of older versions.
const Realtime = "realtime"

// Repo: a backed-up folder of a device (without names and paths).
type Repo struct {
	Copies   int                `json:"copies"`
	SizeGB   float64            `json:"size_gb"`
	Replicas map[string]Replica `json:"replicas"`
	Mode     string             `json:"mode,omitempty"`
	KeepDays int                `json:"keep_days,omitempty"`
	// Unavailable: the folder cannot be read at the moment (e.g. disk not connected)
	Unavailable bool   `json:"unavailable,omitempty"`
	Label       string `json:"label,omitempty"` // tests/older versions only
	Slug        string `json:"slug,omitempty"`
}

// Holding: a copy a device holds for others.
type Holding struct {
	Bytes      int64  `json:"bytes"`
	State      string `json:"state"`
	PullErrors int    `json:"pull_errors"`
	Path       string `json:"path"`
	// Damaged: files of the copy that are missing or changed on the holder's disk
	Damaged int `json:"damaged,omitempty"`
	// MissingSince: the disk with the copy cannot be read since then (e.g. not connected)
	MissingSince string `json:"missing_since,omitempty"`
}

// ShareEntry: share with other devices of the account (folder name encrypted).
// Older entries were just a device list – UnmarshalJSON accepts both.
type ShareEntry struct {
	Devices []string `json:"devices"`
	Name    string   `json:"name,omitempty"`
}

func (s *ShareEntry) UnmarshalJSON(b []byte) error {
	var list []string
	if err := json.Unmarshal(b, &list); err == nil {
		s.Devices = list
		return nil
	}
	type plain ShareEntry
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = ShareEntry(p)
	return nil
}

// Node: status entry of a device (nodes/<id>.json).
type Node struct {
	ID           string  `json:"id"`
	Name         string  `json:"name,omitempty"`
	AgentVersion string  `json:"agent_version,omitempty"`
	Heartbeat    string  `json:"heartbeat,omitempty"`
	Instance     string  `json:"instance,omitempty"`
	Started      string  `json:"started,omitempty"`
	OfferedGB    float64 `json:"offered_gb"`
	DonateGB     float64 `json:"donate_gb"`
	Availability string  `json:"availability,omitempty"`
	// Account: account ID; AccountKey its public key; AccountSig the account's signature over
	// this device's ID (config.AccountVerify) – anyone can check that the device belongs to it.
	Account    string   `json:"account,omitempty"`
	AccountKey string   `json:"account_key,omitempty"`
	AccountSig string   `json:"account_sig,omitempty"`
	Recovering []string `json:"recovering,omitempty"`
	Retired    []string `json:"retired,omitempty"`
	// OpenInvites: invitations of this device not used yet (public keys only).
	OpenInvites []OpenInvite `json:"open_invites,omitempty"`
	// Card: the device IDs on the account's emergency card (to warn when it gets stale).
	Card *Card `json:"card,omitempty"`

	Addresses []string           `json:"addresses,omitempty"`
	Repos     map[string]Repo    `json:"repos"`
	Holding   map[string]Holding `json:"holding"`
	// Kept: bytes of old versions of copies that have moved away from this device
	Kept     map[string]int64      `json:"kept,omitempty"`
	Leaving  bool                  `json:"leaving"`
	Excluded []string              `json:"excluded,omitempty"`
	Shares   map[string]ShareEntry `json:"shares,omitempty"`
	Warnings []string              `json:"warnings,omitempty"`
}

// DisplayName: name or short ID.
func (n Node) DisplayName() string {
	if n.Name != "" {
		return n.Name
	}
	return Short(n.ID)
}

// Short: the first 7 characters of a device ID.
func Short(id string) string {
	if len(id) > 7 {
		return id[:7]
	}
	return id
}

// Invite: invitation (invites/<id>.json), written by the member that admitted the device.
type Invite struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	InvitedBy string `json:"invited_by"`
	Address   string `json:"address"`
	At        string `json:"at"`
	Code      string `json:"code,omitempty"` // public key of the invite code used (used up)
}

// OpenInvite: an invite code not used yet – only its public key (config.InvitePublicKey).
type OpenInvite struct {
	Key     string `json:"key"`
	Name    string `json:"name,omitempty"`
	Expires string `json:"expires"`
}

// Card: what is on the account's emergency card.
type Card struct {
	IDs  []string `json:"ids"`
	Made string   `json:"made"`
}

// Nodes: all devices of the group.
type Nodes = map[string]Node

// ISO time in the format used by the entries.
const isoLayout = "2006-01-02T15:04:05Z"

func ISO(t time.Time) string { return t.UTC().Format(isoLayout) }

func ParseISO(s string) (time.Time, error) { return time.Parse(isoLayout, s) }

// Now is replaceable (tests).
var Now = func() time.Time { return time.Now().UTC() }
