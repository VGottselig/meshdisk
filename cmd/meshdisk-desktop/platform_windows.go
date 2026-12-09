//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	runKey         = `Software\Microsoft\Windows\CurrentVersion\Run` // autostart at sign-in
	runVal         = "MeshDisk"
	autostartLabel = "Start with Windows"
)

// dataDir: %LOCALAPPDATA%\MeshDisk – or, for the portable version (portable.txt next to the
// program), the folder data next to it. MESHDISK_PORTABLE tells the web UI which download
// fits for an update.
func dataDir() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if fi, err := os.Stat(filepath.Join(dir, "portable.txt")); err == nil && !fi.IsDir() {
			_ = os.Setenv("MESHDISK_PORTABLE", "1")
			return filepath.Join(dir, "data")
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "MeshDisk")
}

// trayIcons: the Windows notification area takes .ico.
func trayIcons(ico []byte) map[level][]byte { return stateIcons(ico) }

// firstRun: the installer sets the autostart (or the MSIX package's startup task does).
// MESHDISK_MSIX tells the web UI that an update comes as MeshDisk.msix, not as the installer.
func firstRun() {
	if packaged() {
		_ = os.Setenv("MESHDISK_MSIX", "1")
	}
}

// autostartSettings: MSIX package – the registry value has no effect there; the package's
// startup task does it, switched in the Windows settings (Apps → Startup).
func autostartSettings() string {
	if packaged() {
		return "ms-settings:startupapps"
	}
	return ""
}

// waitForExit: wait until a process has ended (at most max).
func waitForExit(pid int, max time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(max/time.Millisecond))
}

// packaged: installed as an MSIX package (then Windows runs it with a package identity)?
func packaged() bool {
	var n uint32
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName").
		Call(uintptr(unsafe.Pointer(&n)), 0)
	return r == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) // without a package: APPMODEL_ERROR_NO_PACKAGE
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

func showError(text string) {
	t, _ := windows.UTF16PtrFromString("MeshDisk")
	m, _ := windows.UTF16PtrFromString(text)
	_, _ = windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR)
}
