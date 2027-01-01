package agent

// Markers of own folders. Syncthing stops a folder whose marker is missing instead of passing on
// "everything deleted". Folders mounted read-only cannot get a .stfolder, so one of their own
// entries serves as the marker: it is gone as soon as the disk is.

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/vgottselig/meshdisk/internal/config"
)

const defaultMarker = ".stfolder"

// readOnlyMarker: marker for a folder that is mounted read-only. cur is the one in use; it stays
// as long as possible, because every change restarts the folder.
func readOnlyMarker(path, cur string) string {
	usable := func(name string) bool {
		_, err := os.Stat(filepath.Join(path, name))
		return err == nil && name != "" && name != "."
	}
	if usable(cur) {
		return cur
	}
	entries, _ := os.ReadDir(path)
	if len(entries) == 0 { // empty or missing: probably a disk that is not mounted
		if cur != "" && cur != "." {
			return cur
		}
		return defaultMarker
	}
	for _, e := range entries {
		if utf8.ValidString(e.Name()) && usable(e.Name()) {
			return e.Name()
		}
	}
	return "."
}

var (
	stFolderRE   = regexp.MustCompile(`(?s)<folder .*?</folder>`)
	selfMarkerRE = regexp.MustCompile(`<markerName>\.</markerName>`)
)

// guardSources runs before every start of Syncthing, which scans right away. Versions up to 0.6.3
// used the folder itself as the marker of read-only folders, and that is present on an empty mount
// point, too: such a folder gets the default marker and stays stopped until it is back.
func guardSources(s *config.Settings) {
	file := filepath.Join(s.StHome(), "config.xml")
	old, err := os.ReadFile(file)
	if err != nil {
		return
	}
	cfg := stFolderRE.ReplaceAllFunc(old, func(f []byte) []byte {
		var x struct {
			ID   string `xml:"id,attr"`
			Path string `xml:"path,attr"`
			Type string `xml:"type,attr"`
		}
		if xml.Unmarshal(f, &x) != nil || x.Type != "sendonly" || !emptyDir(x.Path) {
			return f
		}
		return selfMarkerRE.ReplaceAll(f, []byte("<markerName>"+defaultMarker+"</markerName>"))
	})
	if bytes.Equal(cfg, old) {
		return
	}
	tmp := file + ".meshdisk"
	if err = os.WriteFile(tmp, cfg, 0o600); err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		Log("Syncthing configuration not changed: " + err.Error())
	}
}
