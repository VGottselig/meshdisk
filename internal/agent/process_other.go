//go:build !unix

package agent

import (
	"os"
	"os/exec"
	"strconv"
)

// terminate: end Syncthing with its child processes (Windows: the monitor process starts the
// real Syncthing as a child, which would otherwise keep running and keep its files open).
func terminate(p *os.Process) {
	killTree(p.Pid)
	_ = p.Kill()
}

// RestartSelf starts the program again and ends the running process.
func RestartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	// the new process waits until this one has ended – otherwise it finds it still running
	cmd.Env = append(os.Environ(), WaitPIDEnv+"="+strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
