//go:build !unix

package agent

import (
	"os"
	"os/exec"
)

func terminate(p *os.Process) { _ = p.Kill() }

// RestartSelf starts the program again and ends the running process.
func RestartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
