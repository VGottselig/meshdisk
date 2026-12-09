//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// autostart at login: ~/.config/autostart/meshdisk.desktop (freedesktop autostart). Switched
// off, the file stays with Hidden=true – so the first-run default does not switch it on again.
const autostartLabel = "Start at login"

func dataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "meshdisk")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "meshdisk")
}

// trayIcons: the Linux tray (StatusNotifierItem) takes PNG.
func trayIcons(ico []byte) map[level][]byte { return pngIcons(ico) }

// firstRun: switch the autostart on once, as the Windows installer does by default.
func firstRun() {
	if _, err := os.Stat(autostartFile()); errors.Is(err, os.ErrNotExist) {
		_ = setAutostart(true)
	}
}

func autostartSettings() string { return "" }

func autostartFile() string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home, _ := os.UserHomeDir()
		cfg = filepath.Join(home, ".config")
	}
	return filepath.Join(cfg, "autostart", "meshdisk.desktop")
}

func autostart() bool {
	b, err := os.ReadFile(autostartFile())
	return err == nil && !strings.Contains(string(b), "\nHidden=true")
}

func setAutostart(on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=MeshDisk\n" +
		"Comment=Encrypted backup among family and friends\n" +
		"Exec=\"" + exe + "\"\nIcon=meshdisk\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
	if !on {
		entry += "Hidden=true\n"
	}
	if err := os.MkdirAll(filepath.Dir(autostartFile()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(autostartFile(), []byte(entry), 0o644)
}

// waitForExit: wait until a process has ended (at most max).
func waitForExit(pid int, max time.Duration) {
	for end := time.Now().Add(max); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
	}
}

func openBrowser(url string) {
	cmd := exec.Command("xdg-open", url)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// showError: a dialog if a tool for it is installed, else only the log.
func showError(text string) {
	if p, err := exec.LookPath("zenity"); err == nil {
		_ = exec.Command(p, "--error", "--title=MeshDisk", "--text="+text).Run()
	} else if p, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command(p, "MeshDisk", text).Run()
	}
}
