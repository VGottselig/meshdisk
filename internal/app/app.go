// Package app: start MeshDisk (Syncthing, web UI, agent) – shared by the container program
// (cmd/meshdisk) and the desktop app (cmd/meshdisk-desktop).
package app

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/update"
	"github.com/vgottselig/meshdisk/internal/version"
	"github.com/vgottselig/meshdisk/internal/web"
)

// Start: Syncthing as a child process (if managed), the web UI, then wait until Syncthing
// answers. The caller runs a.Loop().
func Start(s *config.Settings) (*agent.Agent, error) {
	a := agent.New(s)
	a.Restart = func() {
		if err := agent.RestartSelf(); err != nil {
			agent.Log("Restart failed: " + err.Error())
			os.Exit(1)
		}
	}
	agent.Log(fmt.Sprintf("MeshDisk %s starting as '%s'", version.Version, s.Name))
	a.Updates = update.New(version.Version)
	a.Updates.Enabled = func() bool { return !a.Prefs.Get().NoUpdateCheck }
	a.Updates.Log = a.Log
	go a.Updates.Run(context.Background())
	if s.ManageSyncthing {
		a.StProcess = agent.NewProcess(s)
		if err := a.StProcess.Start(); err != nil {
			return nil, err
		}
	}
	if _, err := web.Serve(a, s.GUIPort, s.GUIPassword); err != nil {
		a.Stop()
		return nil, err
	}
	if err := a.WaitForSyncthing(2 * time.Minute); err != nil {
		a.Stop()
		return nil, err
	}
	a.ConfigureSyncthingGUI()
	go a.RunLAN() // find devices of the account in the local network (agent/lanfind.go)
	return a, nil
}
