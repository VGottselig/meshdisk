package agent

// The stored recovery key was lost (damaged disk, both copies unreadable). Syncthing keeps running
// with its configuration; MeshDisk changes nothing until the key has been entered again.

import (
	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/version"
)

const keyMissingText = "The stored recovery key cannot be read - please enter it again"

// waitForKey: the whole run while the key is missing.
func (a *Agent) waitForKey() {
	a.mu.Lock()
	first := !jsonx.Truthy(a.snapshot["key_missing"])
	a.snapshot = jsonx.Map{"ready": true, "key_missing": true, "version": version.Version,
		"name": a.S.Name, "updated": model.ISO(model.Now()), "warnings": []any{keyMissingText}}
	a.mu.Unlock()
	if first {
		a.Log("WARN " + keyMissingText)
	}
}

// RestoreKey: enter the recovery key (or the emergency code) again – or go on with a new one. With
// a new one all folders are transferred again, and the previous copies can only be read with the
// old key.
func (a *Agent) RestoreKey(input string, fresh bool) error {
	if !a.S.KeyMissing {
		return uerr("The recovery key is not missing")
	}
	key, err := config.NewRecoveryKey(), error(nil)
	if !fresh {
		key, err = config.NormalizeRecoveryKey(input)
		if config.IsEmergencyCode(input) {
			key, _, err = config.ParseEmergencyCode(input)
		}
		if err != nil {
			return &UserError{err.Error()}
		}
		if n, err := a.Mesh.ReadNode(a.myID()); err == nil && n.Account != "" &&
			n.Account != config.AccountID(key) {
			return uerr("This is not the recovery key this device was set up with")
		}
	}
	confirmed := !fresh
	if err := a.S.SaveSecrets(config.Secrets{StAPIKey: a.S.StAPIKey, RecoveryKey: key,
		RecoveryConfirmed: &confirmed}); err != nil {
		return err
	}
	a.S.RecoveryKey, a.S.StPassword = key, config.FolderPassword(key)
	a.S.KeyMissing = false
	if fresh {
		a.Log("New recovery key created - all folders are transferred again")
	} else {
		a.Log("Recovery key entered again")
	}
	a.Wake()
	return nil
}
