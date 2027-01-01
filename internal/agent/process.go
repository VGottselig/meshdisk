package agent

import (
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/vgottselig/meshdisk/internal/config"
)

// WaitPIDEnv: set by RestartSelf – the new process first waits until the old one has ended.
const WaitPIDEnv = "MESHDISK_WAIT_PID"

// Process starts Syncthing as a child process and restarts it after a crash (with backoff).
type Process struct {
	S        *config.Settings
	mu       sync.Mutex
	cmd      *exec.Cmd
	done     chan struct{}
	stopping bool
	Restarts int
}

func NewProcess(s *config.Settings) *Process { return &Process{S: s} }

func (p *Process) env() []string {
	addr := "127.0.0.1:8384"
	if p.S.StGUIPassword != "" {
		addr = "0.0.0.0:8384"
	}
	return append(os.Environ(),
		"STHOMEDIR="+p.S.StHome(),
		"STGUIAPIKEY="+p.S.StAPIKey,
		"STGUIADDRESS="+addr,
		"STNODEFAULTFOLDER=1",
		"STNOUPGRADE=1",
	)
}

// Start: run Syncthing in the background.
func (p *Process) Start() error {
	if err := os.MkdirAll(p.S.StHome(), 0o700); err != nil {
		return err
	}
	go p.loop()
	return nil
}

func (p *Process) loop() {
	backoff := time.Second
	for {
		p.mu.Lock()
		if p.stopping {
			p.mu.Unlock()
			return
		}
		guardSources(p.S)
		cmd := exec.Command(p.S.SyncthingBin, "serve", "--no-browser")
		cmd.Env = p.env()
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		hideWindow(cmd)
		dieWithParent(cmd)
		started := time.Now()
		Log("Starting Syncthing")
		err := cmd.Start()
		if err == nil {
			bindToMeshDisk(cmd.Process) // Windows: Syncthing ends with MeshDisk, even on a crash
		}
		done := make(chan struct{})
		p.cmd, p.done = cmd, done
		p.mu.Unlock()
		code := -1
		if err == nil {
			_ = cmd.Wait()
			code = cmd.ProcessState.ExitCode()
		} else {
			Log("Syncthing does not start: " + err.Error())
		}
		close(done)
		p.mu.Lock()
		stopping := p.stopping
		p.Restarts++
		p.mu.Unlock()
		if stopping {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		} else if backoff *= 2; backoff > time.Minute {
			backoff = time.Minute
		}
		Log("Syncthing exited (code " + itoa(code) + "), restarting in " + backoff.String())
		time.Sleep(backoff)
	}
}

func itoa(i int) string {
	if i < 0 {
		return "-" + itoa(-i)
	}
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

// Stop stops Syncthing (hard after the timeout).
func (p *Process) Stop(timeout time.Duration) {
	p.mu.Lock()
	p.stopping = true
	cmd, done := p.cmd, p.done
	p.mu.Unlock()
	if cmd == nil || cmd.Process == nil || done == nil {
		return
	}
	terminate(cmd.Process)
	select {
	case <-done:
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
	}
}

// Stop: end the Syncthing child process (desktop app: quit).
func (a *Agent) Stop() {
	if a.StProcess != nil {
		a.StProcess.Stop(15 * time.Second)
	}
}
