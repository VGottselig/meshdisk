// Package config: settings from environment variables, keys and derived identifiers.
package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/vgottselig/meshdisk/internal/jsonx"
)

const (
	MeshFolderID = "meshdisk-mesh"
	RepoPrefix   = "md-repo-"

	Always    = "always"
	Irregular = "irregular"
)

// Group: group settings (group.json, written only by the founder).
type Group struct {
	Name                string `json:"name"`
	Replicas            int    `json:"replicas"`
	HeartbeatIntervalS  int    `json:"heartbeat_interval_s"`
	OfflineWarnS        int    `json:"offline_warn_s"`
	OfflineRebalanceS   int    `json:"offline_rebalance_s"`
	IrregularWarnS      int    `json:"irregular_warn_s"`
	IrregularRebalanceS int    `json:"irregular_rebalance_s"`
}

// GroupDefaults: deadlines for always-on devices and devices that are sometimes off.
func GroupDefaults() Group {
	return Group{
		Name:                "meshdisk",
		Replicas:            2,
		HeartbeatIntervalS:  900,
		OfflineWarnS:        24 * 3600,
		OfflineRebalanceS:   7 * 24 * 3600,
		IrregularWarnS:      7 * 24 * 3600,
		IrregularRebalanceS: 30 * 24 * 3600,
	}
}

var b32 = base32.StdEncoding

// FolderID: Syncthing folder ID of a backed-up folder.
//
// Opaque: derived from the recovery key so that holders and the group cannot tell from
// the name what is being backed up. The same key yields the same IDs after a reinstall.
// The device name is part of it: otherwise identical suffixes on several devices of one
// account would reveal that they back up folders with the same name. The suffix
// "#realtime" stems from the former archive mode and stays so that existing IDs keep
// their value.
func FolderID(nodeName, slug, key string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("meshdisk/folder/" + nodeName + "/" + slug + "#realtime"))
	return RepoPrefix + nodeName + "-" + strings.ToLower(b32.EncodeToString(m.Sum(nil))[:16])
}

const b32Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

func groups4(raw string) string {
	parts := make([]string, 0, 8)
	for i := 0; i < len(raw); i += 4 {
		parts = append(parts, raw[i:i+4])
	}
	return strings.Join(parts, "-")
}

// NewRecoveryKey: 160 random bits as 8 groups of four (Base32), e.g. K3QF-7XMA-…
func NewRecoveryKey() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return groups4(b32.EncodeToString(b))
}

// NormalizeRecoveryKey tolerates lower case, spaces and missing dashes.
func NormalizeRecoveryKey(key string) (string, error) {
	var sb strings.Builder
	for _, c := range strings.ToUpper(key) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) { // umlauts etc. cause an error below
			sb.WriteRune(c)
		}
	}
	raw := strings.NewReplacer("0", "O", "1", "I", "8", "B").Replace(sb.String()) // look-alikes
	if len(raw) != 32 || strings.IndexFunc(raw, func(r rune) bool {
		return !strings.ContainsRune(b32Alphabet, r)
	}) >= 0 {
		return "", errors.New("Invalid recovery key (32 characters, A-Z and 2-7)")
	}
	return groups4(raw), nil
}

func mustNorm(key string) []byte {
	k, err := NormalizeRecoveryKey(key)
	if err != nil {
		return []byte(key)
	}
	return []byte(k)
}

func mac(key, label string) []byte {
	m := hmac.New(sha256.New, mustNorm(key))
	m.Write([]byte(label))
	return m.Sum(nil)
}

// FolderPassword: Syncthing folder password for the holders, derived deterministically from
// the key.
func FolderPassword(key string) string {
	return base64.URLEncoding.EncodeToString(mac(key, "meshdisk/syncthing-folder"))[:40]
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,23}$`)

// CheckName checks the device name (part of folder IDs, hence restricted).
func CheckName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !nameRE.MatchString(name) {
		return "", errors.New("Name: 1–24 characters, letters, digits, - and _ " +
			"(no umlauts or spaces)")
	}
	return name, nil
}

var nonName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// DefaultName: host name as a suggestion.
func DefaultName() string {
	h, _ := os.Hostname()
	n := strings.Trim(nonName.ReplaceAllString(h, "-"), "-_")
	if len(n) > 24 {
		n = n[:24]
	}
	if n == "" {
		return "device"
	}
	return n
}

// Truthy: yes values in environment variables.
func Truthy(v string) bool {
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on", "ja":
		return true
	}
	return false
}

// Settings: operating settings of the agent.
type Settings struct {
	Name        string
	NameSource  string // state (saved) | host (host name, suggestion only)
	ConfigDir   string
	HoldDir     string
	SourcesRoot string // folders may only be backed up below this
	StorageRoot string // storage locations for copies of others are only below this
	StURL       string
	StAPIKey    string
	StPassword  string
	RecoveryKey string
	// KeyMissing: set up before, but the recovery key can no longer be read. MeshDisk asks for it
	// instead of creating another one; Syncthing keeps running with its configuration.
	KeyMissing      bool
	StGUIPassword   string // set -> Syncthing GUI with login on all interfaces
	GUIPort         int
	GUIPassword     string // set -> own GUI with basic auth (user: admin)
	Desktop         bool   // desktop app: folders anywhere, web UI only on this computer
	GUIBind         string // address of the web UI ("" = all interfaces, as in the container)
	Address         string
	IntervalS       int
	Founder         bool
	ManageSyncthing bool // start Syncthing as a child process
	SyncthingBin    string
	GroupOverrides  jsonx.Map
}

// Defaults: paths as in the container.
func Defaults(name string) *Settings {
	return &Settings{
		Name: name, NameSource: "state",
		ConfigDir: "/config", HoldDir: "/data/hold",
		SourcesRoot: "/sources", StorageRoot: "/data",
		StURL: "http://127.0.0.1:8384", GUIPort: 22080, IntervalS: 30,
		ManageSyncthing: true, SyncthingBin: "syncthing",
		GroupOverrides: jsonx.Map{},
	}
}

func (s *Settings) MeshDir() string     { return filepath.Join(s.ConfigDir, "mesh") }
func (s *Settings) StHome() string      { return filepath.Join(s.ConfigDir, "syncthing") }
func (s *Settings) StateFile() string   { return filepath.Join(s.ConfigDir, "agent-state.json") }
func (s *Settings) SecretsFile() string { return filepath.Join(s.ConfigDir, "secrets.json") }

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

// desktopMode: MESHDISK_DESKTOP, by default on Windows and macOS – there is no container with
// /sources and /data.
func desktopMode() bool {
	if v := os.Getenv("MESHDISK_DESKTOP"); v != "" {
		return Truthy(v)
	}
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}

// DesktopBase: folder for configuration and storage on a desktop – %LOCALAPPDATA%\MeshDisk on
// Windows, ~/Library/Application Support/MeshDisk on macOS, ~/.config/MeshDisk elsewhere.
func DesktopBase() string {
	if d := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && d != "" {
		return filepath.Join(d, "MeshDisk")
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "MeshDisk")
	}
	return "MeshDisk"
}

// FromEnv: environment variables only for operation (password, address, ports, paths).
// What is backed up and how is stored in the configuration and set in the web UI.
func FromEnv() (*Settings, error) {
	desktop := desktopMode()
	cfg := env("MESHDISK_CONFIG", "/config")
	if desktop && os.Getenv("MESHDISK_CONFIG") == "" {
		cfg = filepath.Join(DesktopBase(), "config")
	}
	// name: chosen in the wizard (agent-state.json), otherwise the host name as a suggestion
	var st struct {
		Name string `json:"name"`
	}
	_ = jsonx.ReadFile(filepath.Join(cfg, "agent-state.json"), &st)
	s := Defaults(st.Name)
	if st.Name == "" {
		s.Name, s.NameSource = DefaultName(), "host"
	}
	s.ConfigDir = cfg
	if desktop {
		s.HoldDir = filepath.Join(DesktopBase(), "hold")
	}
	s.HoldDir = env("MESHDISK_HOLD_DIR", s.HoldDir)
	s.SourcesRoot = env("MESHDISK_SOURCES_ROOT", s.SourcesRoot)
	s.StorageRoot = env("MESHDISK_STORAGE_ROOT", s.StorageRoot)
	s.StURL = env("MESHDISK_ST_URL", s.StURL)
	s.StAPIKey = os.Getenv("MESHDISK_ST_APIKEY")
	s.StGUIPassword = os.Getenv("MESHDISK_ST_GUI_PASSWORD")
	s.GUIPassword = os.Getenv("MESHDISK_GUI_PASSWORD")
	s.GUIBind = os.Getenv("MESHDISK_GUI_BIND")
	if s.Desktop = desktop; s.Desktop {
		// no Docker volumes: back up and store anywhere; nobody else on the network gets in
		s.SourcesRoot, s.StorageRoot = "", ""
		if s.GUIBind == "" {
			s.GUIBind = "127.0.0.1"
		}
	}
	s.Address = os.Getenv("MESHDISK_ADDRESS")
	s.SyncthingBin = env("MESHDISK_SYNCTHING", findBin("syncthing"))
	var err error
	if s.GUIPort, err = strconv.Atoi(env("MESHDISK_GUI_PORT", "22080")); err != nil {
		return nil, errors.New("MESHDISK_GUI_PORT: not a number")
	}
	if s.IntervalS, err = strconv.Atoi(env("MESHDISK_INTERVAL", "30")); err != nil {
		return nil, errors.New("MESHDISK_INTERVAL: not a number")
	}
	// testbed/development: preset founder and group settings (otherwise in the wizard)
	s.Founder = Truthy(os.Getenv("MESHDISK_FOUNDER"))
	s.ManageSyncthing = Truthy(env("MESHDISK_MANAGE_SYNCTHING", "1"))
	if g := os.Getenv("MESHDISK_GROUP_JSON"); g != "" {
		if err := jsonx.Decode([]byte(g), &s.GroupOverrides); err != nil {
			return nil, errors.New("MESHDISK_GROUP_JSON: invalid JSON")
		}
	}
	if err := s.LoadSecrets(); err != nil {
		return nil, err
	}
	return s, nil
}

// findBin: prefer a program next to our own executable (Windows/macOS package), else PATH.
func findBin(name string) string {
	if exe, err := os.Executable(); err == nil {
		for _, n := range []string{name, name + ".exe"} {
			p := filepath.Join(filepath.Dir(exe), n)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p
			}
		}
	}
	return name
}

// Secrets: secrets.json.
type Secrets struct {
	StAPIKey          string `json:"st_apikey,omitempty"`
	RecoveryKey       string `json:"recovery_key,omitempty"`
	RecoveryConfirmed *bool  `json:"recovery_confirmed,omitempty"`
}

// Confirmed: a missing value counts as confirmed (older installations).
func (x Secrets) Confirmed() bool { return x.RecoveryConfirmed == nil || *x.RecoveryConfirmed }

func (x Secrets) usable() bool {
	_, err := NormalizeRecoveryKey(x.RecoveryKey)
	return err == nil
}

// secretsBackup: second copy of secrets.json, in case a power cut or disk error damages the first.
func (s *Settings) secretsBackup() string { return filepath.Join(s.ConfigDir, "secrets.backup.json") }

// ReadSecrets reads secrets.json, or its second copy if it is damaged (empty on error).
func (s *Settings) ReadSecrets() Secrets {
	var sec, second Secrets
	err := jsonx.ReadFile(s.SecretsFile(), &sec)
	if err == nil && sec.usable() {
		return sec
	}
	if jsonx.ReadFile(s.secretsBackup(), &second) == nil && second.usable() {
		return second
	}
	if err != nil {
		return Secrets{}
	}
	return sec
}

// usedBefore: has this configuration folder been set up already? Then a missing recovery key is
// a loss, not a first start.
func (s *Settings) usedBefore() bool {
	var st struct {
		SetupDone *bool `json:"setup_done"`
	}
	if _, err := os.Stat(s.StateFile()); err != nil {
		_, err = os.Stat(filepath.Join(s.ConfigDir, "settings.json"))
		return err == nil
	}
	if err := jsonx.ReadFile(s.StateFile(), &st); err != nil {
		return true // damaged as well
	}
	return st.SetupDone == nil || *st.SetupDone
}

// SaveSecrets writes secrets.json and its second copy, readable by the owner only.
func (s *Settings) SaveSecrets(sec Secrets) error {
	if err := jsonx.WriteDurable(s.SecretsFile(), sec, 0o600); err != nil {
		return err
	}
	return jsonx.WriteDurable(s.secretsBackup(), sec, 0o600)
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// LoadSecrets: load the API key and recovery key or create them once. The folder password
// is derived from the recovery key: the user only has to remember this one key.
func (s *Settings) LoadSecrets() error {
	sec := s.ReadSecrets()
	changed := false
	if s.StAPIKey == "" {
		if sec.StAPIKey == "" {
			sec.StAPIKey = randomToken(32)
			changed = true
		}
		s.StAPIKey = sec.StAPIKey
	}
	if !sec.usable() && s.usedBefore() {
		// never replace the key silently: the backups and the emergency card belong to the old one
		s.KeyMissing = true
		return nil
	}
	if sec.RecoveryKey == "" {
		sec.RecoveryKey = NewRecoveryKey()
		f := false
		sec.RecoveryConfirmed = &f
		changed = true
	}
	s.RecoveryKey = sec.RecoveryKey
	s.StPassword = FolderPassword(s.RecoveryKey)
	var first, second Secrets // both copies there and equal?
	_ = jsonx.ReadFile(s.SecretsFile(), &first)
	_ = jsonx.ReadFile(s.secretsBackup(), &second)
	if changed || first.RecoveryKey != sec.RecoveryKey || second.RecoveryKey != sec.RecoveryKey ||
		first.Confirmed() != second.Confirmed() {
		return s.SaveSecrets(sec)
	}
	return nil
}

// ApplyGroup: take over group values from a JSON object (known fields only).
func ApplyGroup(g *Group, m jsonx.Map) {
	if len(m) == 0 {
		return
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = jsonx.Decode(b, g)
}
