// Package config: settings from environment variables, keys and derived identifiers.
package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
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

// GroupDefaults: deadlines for devices running around the clock or only occasionally.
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

// RepoFolderID: Syncthing folder ID of the repository for a backed-up folder.
//
// Opaque: derived from the recovery key so that holders and the group cannot tell from
// the name what is being backed up. The same key yields the same IDs after a reinstall.
// The device name is part of it: otherwise identical suffixes on several devices of one
// account would reveal that they back up folders with the same name.
func RepoFolderID(nodeName, slug, key string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("meshdisk/folder/" + nodeName + "/" + slug))
	return RepoPrefix + nodeName + "-" + strings.ToLower(b32.EncodeToString(m.Sum(nil))[:16])
}

// RealtimeFolderID: a different ID than in the archive, so that switching the mode yields a
// new folder (otherwise the holders would get archive files as versions).
func RealtimeFolderID(nodeName, slug, key string) string {
	return RepoFolderID(nodeName, slug+"#realtime", key)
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

// DerivePasswords: (backup password, folder password) derived deterministically from the key.
func DerivePasswords(key string) (string, string) {
	d := func(label string) string {
		return base64.URLEncoding.EncodeToString(mac(key, label))[:40]
	}
	return d("meshdisk/restic"), d("meshdisk/syncthing-folder")
}

// AccountID: public account ID, identical on all devices with the same key.
func AccountID(key string) string {
	return "acc-" + strings.ToLower(b32.EncodeToString(mac(key, "meshdisk/account"))[:16])
}

// AccountProof: proof that a device knows the account's key. Only devices with the same
// key can check it; it is only valid for this device ID.
func AccountProof(key, deviceID string) string {
	return hex.EncodeToString(mac(key, "meshdisk/account-proof/"+deviceID))[:32]
}

// InviteProof: proof that a device knows the invite code (bound to its ID).
func InviteProof(secret, deviceID string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("meshdisk/invite/" + deviceID))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// RecoveryToken: secret per device; only disclosed when another device replaces this one.
func RecoveryToken(key, deviceID string) string {
	return hex.EncodeToString(mac(key, "meshdisk/recovery/"+deviceID))[:40]
}

// RecoveryCommit: public checksum of the token.
func RecoveryCommit(token string) string {
	s := sha256.Sum256([]byte(token))
	return hex.EncodeToString(s[:])[:40]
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
	Name            string
	NameSource      string // state (saved) | host (host name, suggestion only)
	ConfigDir       string
	RepoDir         string
	HoldDir         string
	RestoreDir      string
	SourcesRoot     string // folders may only be backed up below this
	StorageRoot     string // storage locations for copies of others are only below this
	StURL           string
	StAPIKey        string
	StPassword      string
	RepoPassword    string
	RecoveryKey     string
	StGUIPassword   string // set -> Syncthing GUI with login on all interfaces
	GUIPort         int
	GUIPassword     string // set -> own GUI with basic auth (user: admin)
	Address         string
	IntervalS       int
	Founder         bool
	ManageSyncthing bool // start Syncthing as a child process
	SyncthingBin    string
	ResticBin       string
	GroupOverrides  jsonx.Map
}

// Defaults: paths as in the container.
func Defaults(name string) *Settings {
	return &Settings{
		Name: name, NameSource: "state",
		ConfigDir: "/config", RepoDir: "/data/repo", HoldDir: "/data/hold",
		RestoreDir: "/restore", SourcesRoot: "/sources", StorageRoot: "/data",
		StURL: "http://127.0.0.1:8384", GUIPort: 22080, IntervalS: 30,
		ManageSyncthing: true, SyncthingBin: "syncthing", ResticBin: "restic",
		GroupOverrides: jsonx.Map{},
	}
}

func (s *Settings) MeshDir() string     { return filepath.Join(s.ConfigDir, "mesh") }
func (s *Settings) StHome() string      { return filepath.Join(s.ConfigDir, "syncthing") }
func (s *Settings) StateFile() string   { return filepath.Join(s.ConfigDir, "agent-state.json") }
func (s *Settings) SecretsFile() string { return filepath.Join(s.ConfigDir, "secrets.json") }
func (s *Settings) RepoPath(slug string) string {
	return filepath.Join(s.RepoDir, slug)
}

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

// FromEnv: environment variables only for operation (password, address, ports, paths).
// What is backed up and how is stored in the configuration and set in the web UI.
func FromEnv() (*Settings, error) {
	cfg := env("MESHDISK_CONFIG", "/config")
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
	s.RepoDir = env("MESHDISK_REPO_DIR", s.RepoDir)
	s.HoldDir = env("MESHDISK_HOLD_DIR", s.HoldDir)
	s.RestoreDir = env("MESHDISK_RESTORE_DIR", s.RestoreDir)
	s.SourcesRoot = env("MESHDISK_SOURCES_ROOT", s.SourcesRoot)
	s.StorageRoot = env("MESHDISK_STORAGE_ROOT", s.StorageRoot)
	s.StURL = env("MESHDISK_ST_URL", s.StURL)
	s.StAPIKey = os.Getenv("MESHDISK_ST_APIKEY")
	s.StGUIPassword = os.Getenv("MESHDISK_ST_GUI_PASSWORD")
	s.GUIPassword = os.Getenv("MESHDISK_GUI_PASSWORD")
	s.Address = os.Getenv("MESHDISK_ADDRESS")
	s.SyncthingBin = env("MESHDISK_SYNCTHING", findBin("syncthing"))
	s.ResticBin = env("MESHDISK_RESTIC", findBin("restic"))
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

// ReadSecrets reads secrets.json (empty on error).
func (s *Settings) ReadSecrets() Secrets {
	var sec Secrets
	_ = jsonx.ReadFile(s.SecretsFile(), &sec)
	return sec
}

// SaveSecrets writes secrets.json readable by the owner only.
func (s *Settings) SaveSecrets(sec Secrets) error {
	return jsonx.WriteAtomic(s.SecretsFile(), sec, 0o600)
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// LoadSecrets: load the API key and recovery key or create them once. The backup and
// folder passwords are derived from the recovery key: the user only has to remember this
// one key.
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
	if sec.RecoveryKey == "" {
		sec.RecoveryKey = NewRecoveryKey()
		f := false
		sec.RecoveryConfirmed = &f
		changed = true
	}
	s.RecoveryKey = sec.RecoveryKey
	s.RepoPassword, s.StPassword = DerivePasswords(s.RecoveryKey)
	if changed {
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
