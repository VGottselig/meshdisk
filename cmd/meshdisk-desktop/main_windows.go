//go:build windows

// MeshDisk for Windows: runs in the background with an icon in the notification area; the
// web UI opens in the browser (only reachable from this computer). Data lives in
// %LOCALAPPDATA%\MeshDisk, Syncthing (syncthing.exe) is next to MeshDisk.exe.
package main

import (
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/app"
	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/version"
)

//go:embed meshdisk.ico
var icon []byte

const (
	port   = "22080"
	webURL = "http://127.0.0.1:" + port + "/"
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run` // autostart at sign-in
	runVal = "MeshDisk"
)

var (
	ag      *agent.Agent
	started = make(chan struct{})
)

func main() {
	base := filepath.Join(os.Getenv("LOCALAPPDATA"), "MeshDisk")
	for _, d := range []string{base, filepath.Join(base, "hold")} {
		_ = os.MkdirAll(d, 0o700)
	}
	logToFile(filepath.Join(base, "meshdisk.log"))
	// Started a second time (e.g. from the start menu): just open the web UI.
	if running() {
		openBrowser(webURL)
		return
	}
	env := map[string]string{
		"MESHDISK_DESKTOP":  "1",
		"MESHDISK_CONFIG":   filepath.Join(base, "config"),
		"MESHDISK_HOLD_DIR": filepath.Join(base, "hold"),
		"MESHDISK_GUI_PORT": port,
	}
	for k, v := range env {
		_ = os.Setenv(k, v)
	}
	s, err := config.FromEnv()
	if err != nil {
		fatal(err)
	}
	go func() {
		a, err := app.Start(s)
		if err != nil {
			fatal(err)
		}
		ag = a
		close(started)
		if jsonx.Truthy(a.Snapshot()["needs_setup"]) || !a.S.ReadSecrets().Confirmed() {
			openBrowser(webURL) // first start: the setup wizard
		}
		a.Loop()
	}()
	systray.Run(onReady, onExit)
}

func onReady() {
	systray.SetIcon(icon)
	systray.SetTooltip("MeshDisk")
	systray.SetOnTapped(func() { openBrowser(webURL) }) // left click opens, right click: menu
	open := systray.AddMenuItem("Open MeshDisk", "Open the web interface in the browser")
	state := systray.AddMenuItem("Starting …", "")
	state.Disable()
	systray.AddSeparator()
	auto := systray.AddMenuItemCheckbox("Start with Windows", "Start MeshDisk when you sign in", autostart())
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit MeshDisk", "Stop backing up and syncing until the next start")
	go func() {
		for {
			select {
			case <-open.ClickedCh:
				openBrowser(webURL)
			case <-auto.ClickedCh:
				if err := setAutostart(!auto.Checked()); err != nil {
					agent.Log("Autostart: " + err.Error())
				}
				if autostart() {
					auto.Check()
				} else {
					auto.Uncheck()
				}
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
	go func() {
		icons := stateIcons(icon)
		systray.SetIcon(icons[lvlBusy])
		<-started
		shown := level(-1)
		for {
			text, l := status()
			state.SetTitle(text)
			systray.SetTooltip("MeshDisk – " + text)
			if l != shown { // the dot shows the state at a glance
				systray.SetIcon(icons[l])
				shown = l
			}
			time.Sleep(10 * time.Second)
		}
	}()
}

func onExit() {
	if ag != nil {
		agent.Log("Quit from the notification area")
		ag.Stop()
	}
	os.Exit(0)
}

// status: one line for the menu and the tooltip, and the level for the icon's dot.
func status() (string, level) {
	s := ag.Snapshot()
	if !jsonx.Truthy(s["ready"]) {
		return "Starting …", lvlBusy
	}
	if w, _ := s["warnings"].([]any); len(w) > 0 {
		return fmt.Sprintf("%d notice(s) – open for details", len(w)), lvlProblem
	}
	folders, _ := s["folders"].([]any)
	if len(folders) == 0 {
		return "No folders backed up yet", lvlNone
	}
	have, need := 0, 0
	for _, x := range folders {
		f, _ := x.(jsonx.Map)
		c, _ := jsonx.Int(f["copies"])
		need += c
		done := 0
		reps, _ := f["replicas"].([]any)
		for _, y := range reps {
			r, _ := y.(jsonx.Map)
			pct, _ := jsonx.Float(r["pct"])
			if jsonx.Truthy(r["target"]) && pct >= 100 {
				done++
			}
		}
		if done > c {
			done = c
		}
		have += done
	}
	if have >= need {
		return "Everything is protected", lvlOK
	}
	return fmt.Sprintf("%d of %d copies at others", have, need), lvlBusy
}

// running: does a MeshDisk already answer on this computer?
func running() bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(webURL + "healthz")
	if err != nil {
		return false
	}
	r.Body.Close()
	return true
}

func openBrowser(url string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

func autostart() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runVal)
	return err == nil && v != ""
}

func setAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		return k.DeleteValue(runVal)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runVal, `"`+exe+`"`)
}

// logToFile: a Windows app has no console – everything goes to meshdisk.log (the previous run
// is kept as meshdisk.log.1).
func logToFile(path string) {
	_ = os.Remove(path + ".1")
	_ = os.Rename(path, path+".1")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	os.Stdout, os.Stderr = f, f
	fmt.Fprintf(f, "MeshDisk %s\n", version.Version)
}

func fatal(err error) {
	agent.Log("ERROR " + err.Error())
	msg := err.Error()
	if strings.Contains(msg, "bind") || strings.Contains(msg, "address already in use") ||
		strings.Contains(msg, "Only one usage") {
		msg = "Port " + port + " is used by another program.\n\n" + msg
	}
	title, _ := windows.UTF16PtrFromString("MeshDisk")
	text, _ := windows.UTF16PtrFromString("MeshDisk could not start:\n\n" + msg)
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	os.Exit(1)
}
