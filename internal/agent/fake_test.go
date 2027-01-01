package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/prefs"
)

// fakeST: emulated Syncthing that records calls.
type fakeST struct {
	devices        map[string]jsonx.Map
	pendingDevices map[string]jsonx.Map
	pendingFolders map[string]jsonx.Map
	logs           []jsonx.Map
	pauseAll       int
	resumeAll      int
	patchedDevices []jsonx.Map
	deletedDevices []string
	file           jsonx.Map
	connections    map[string]jsonx.Map
	folders        map[string]jsonx.Map
	status         map[string]jsonx.Map
	completion     jsonx.Map
	patchedFolders []jsonx.Map
	putDevices     []string
	putFolders     map[string]jsonx.Map
	reverted       []string
	errors         []jsonx.Map
	deletedFolders []string
}

func newFake() *fakeST {
	return &fakeST{devices: map[string]jsonx.Map{}, pendingDevices: map[string]jsonx.Map{},
		pendingFolders: map[string]jsonx.Map{}, folders: map[string]jsonx.Map{}}
}

func (f *fakeST) MyID() (string, error)             { return "ME", nil }
func (f *fakeST) Version() (string, error)          { return "v2", nil }
func (f *fakeST) LogMessages() ([]jsonx.Map, error) { return f.logs, nil }
func (f *fakeST) PendingDevices() (map[string]jsonx.Map, error) {
	return f.pendingDevices, nil
}
func (f *fakeST) PendingFolders() (map[string]jsonx.Map, error) {
	return f.pendingFolders, nil
}
func (f *fakeST) DeleteDevice(id string) error {
	f.deletedDevices = append(f.deletedDevices, id)
	return nil
}
func (f *fakeST) PatchDevice(id string, c jsonx.Map) error {
	f.patchedDevices = append(f.patchedDevices, c)
	return nil
}
func (f *fakeST) PauseAll() error  { f.pauseAll++; return nil }
func (f *fakeST) ResumeAll() error { f.resumeAll++; return nil }
func (f *fakeST) Connections() (map[string]jsonx.Map, error) {
	if f.connections == nil {
		return map[string]jsonx.Map{}, nil
	}
	return f.connections, nil
}
func (f *fakeST) Folders() (map[string]jsonx.Map, error) { return f.folders, nil }
func (f *fakeST) Devices() (map[string]jsonx.Map, error) { return f.devices, nil }
func (f *fakeST) DefaultFolder() (jsonx.Map, error)      { return jsonx.Map{}, nil }
func (f *fakeST) DefaultDevice() (jsonx.Map, error)      { return jsonx.Map{}, nil }
func (f *fakeST) PutFolder(x jsonx.Map) error {
	if f.putFolders == nil {
		f.putFolders = map[string]jsonx.Map{}
	}
	f.putFolders[jsonx.Str(x["id"])] = x
	return nil
}
func (f *fakeST) DeleteFolder(id string) error {
	f.deletedFolders = append(f.deletedFolders, id)
	return nil
}
func (f *fakeST) PatchFolder(_ string, c jsonx.Map) error {
	f.patchedFolders = append(f.patchedFolders, c)
	return nil
}
func (f *fakeST) PatchGUI(jsonx.Map) error     { return nil }
func (f *fakeST) Options() (jsonx.Map, error)  { return jsonx.Map{}, nil }
func (f *fakeST) PatchOptions(jsonx.Map) error { return nil }
func (f *fakeST) PutDevice(d jsonx.Map) error {
	f.putDevices = append(f.putDevices, jsonx.Str(d["deviceID"]))
	return nil
}
func (f *fakeST) FolderStatus(id string) (jsonx.Map, error)     { return f.status[id], nil }
func (f *fakeST) FolderErrors(string) ([]jsonx.Map, error)      { return f.errors, nil }
func (f *fakeST) Ping() bool                                    { return true }
func (f *fakeST) Completion(string, string) (jsonx.Map, error)  { return f.completion, nil }
func (f *fakeST) File(string, string) (jsonx.Map, error)        { return f.file, nil }
func (f *fakeST) Scan(string, ...string) error                  { return nil }
func (f *fakeST) LocalChanged(string, int) ([]jsonx.Map, error) { return nil, nil }
func (f *fakeST) Revert(id string) error {
	f.reverted = append(f.reverted, id)
	return nil
}

// newAgent: agent with its own configuration folder and emulated Syncthing.
func newAgent(t *testing.T, cfg, name, me string) (*Agent, *fakeST) {
	t.Helper()
	s := config.Defaults(name)
	s.ConfigDir = cfg
	s.HoldDir = filepath.Join(cfg, "hold")
	s.SourcesRoot, s.StorageRoot = filepath.Join(cfg, "sources"), cfg
	if err := s.LoadSecrets(); err != nil {
		t.Fatal(err)
	}
	f := newFake()
	a := NewWithAPI(s, f)
	a.Me = me
	return a, f
}

// withSources: agent whose sources are below src.
func withSources(a *Agent, src string) {
	_ = os.MkdirAll(src, 0o755)
	a.S.SourcesRoot = src
	a.Prefs = prefs.NewWithRoots(a.S, src, a.S.StorageRoot)
}
