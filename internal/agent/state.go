package agent

import (
	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/reconcile"
)

// Recovering: backup of another device of my account that I am downloading (into Path,
// a new folder in the target chosen by the user).
type Recovering struct {
	Owner string `json:"owner"`
	Path  string `json:"path"`
}

// InviteCode: open invite code (keyed by its public key – the secret itself is only in the code).
type InviteCode struct {
	Name    string `json:"name"`
	Expires string `json:"expires"`
}

// CopiedFrom: this device was created from a copy.
type CopiedFrom struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Archive string `json:"archive"`
}

// Clone: duplicate operation detected.
type Clone struct {
	Since string   `json:"since"`
	Other []string `json:"other"`
	Auto  bool     `json:"auto,omitempty"`
}

// RTItem: a requested version.
type RTItem struct {
	Path string `json:"path"`
	Tag  string `json:"tag"`
	Enc  string `json:"enc"`
}

// RTRequest: request for versions at a holder.
type RTRequest struct {
	Folder     string   `json:"folder"`
	Label      string   `json:"label"`
	Holder     string   `json:"holder"`
	HolderName string   `json:"holder_name"`
	Items      []RTItem `json:"items"`
	Dest       string   `json:"dest,omitempty"` // folder chosen by the user
	Status     string   `json:"status"`
	At         string   `json:"at"`
	Target     string   `json:"target,omitempty"`
	Error      string   `json:"error,omitempty"`
	Missing    []string `json:"missing,omitempty"`
}

// Switching: leaving the group (ID "") or switching to another one (ID set). The removal is
// written first; once the old group has it, everything of the group is cleaned up.
type Switching struct {
	ID      string `json:"id"`      // device ID from the invite code (or entered), "" = leave only
	Address string `json:"address"` // optional address of that device
	Secret  string `json:"secret"`  // invite code secret ("" = device ID only)
	// Boot: all members from the invite code (ID is the first of them)
	Boot  []reconcile.Bootstrap `json:"boot,omitempty"`
	From  string                `json:"from"` // name of the group being left
	Since string                `json:"since"`
}

// State: state of the agent (agent-state.json): setup, joining, leaving etc.
type State struct {
	Name        string                `json:"name,omitempty"`
	SetupDone   *bool                 `json:"setup_done,omitempty"`
	Founder     bool                  `json:"founder,omitempty"`
	Bootstrap   []reconcile.Bootstrap `json:"bootstrap"`
	AccountJoin bool                  `json:"account_join,omitempty"`
	// KeyAdopted: an existing recovery key was taken over and the device was not admitted to a
	// group since – it searches the local network for a device of its account (lanfind.go).
	KeyAdopted  bool                  `json:"key_adopted,omitempty"`
	JoinCode    string                `json:"join_code,omitempty"`
	CopiedFrom  *CopiedFrom           `json:"copied_from,omitempty"`
	Recovering  map[string]Recovering `json:"recovering,omitempty"`
	Retired     []string              `json:"retired,omitempty"`
	Leaving     bool                  `json:"leaving,omitempty"` // older versions only: see Run
	Removed     bool                  `json:"removed,omitempty"`
	Excluded    map[string]string     `json:"excluded,omitempty"`
	InviteCodes map[string]InviteCode `json:"invite_codes,omitempty"`
	Clone       *Clone                `json:"clone,omitempty"`
	RTRequests  map[string]RTRequest  `json:"rt_requests,omitempty"`
	Switching   *Switching            `json:"switching,omitempty"`
	Kept        map[string]Kept       `json:"kept,omitempty"` // folder -> old versions still here
	// Card: what is on the emergency card made last on this device
	Card *model.Card `json:"card,omitempty"`

	// JoinRequested: when the current join was asked for (to judge rejections of this code only)
	JoinRequested string `json:"join_requested,omitempty"`
}

// Setup: set up? A missing value counts as set up (as before).
func (s State) Setup() bool { return s.SetupDone == nil || *s.SetupDone }

func boolp(b bool) *bool { return &b }

// LoadState reads agent-state.json.
func LoadState(s *config.Settings) State {
	var st State
	if err := jsonx.ReadFile(s.StateFile(), &st); err != nil {
		return State{Bootstrap: []reconcile.Bootstrap{}}
	}
	if st.Bootstrap == nil {
		st.Bootstrap = []reconcile.Bootstrap{}
	}
	return st
}

// SaveState writes agent-state.json.
func SaveState(s *config.Settings, st State) error {
	if st.Bootstrap == nil {
		st.Bootstrap = []reconcile.Bootstrap{}
	}
	return jsonx.WriteDurable(s.StateFile(), st, 0o644)
}

// rawStateHasSetup: is there already a saved state with setup_done?
func rawStateHasSetup(s *config.Settings) bool {
	var raw jsonx.Map
	if jsonx.ReadFile(s.StateFile(), &raw) != nil {
		return false
	}
	_, ok := raw["setup_done"]
	return ok
}
