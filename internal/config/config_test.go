package config

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const testKey = "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"

func TestRecoveryKeyFormatAndNormalize(t *testing.T) {
	k := NewRecoveryKey()
	if !regexp.MustCompile(`^([A-Z2-7]{4}-){7}[A-Z2-7]{4}$`).MatchString(k) {
		t.Fatal(k)
	}
	if n, err := NormalizeRecoveryKey(strings.ReplaceAll(strings.ToLower(k), "-", " ")); err != nil || n != k {
		t.Fatal(n, err)
	}
	if NewRecoveryKey() == k {
		t.Fatal("not random")
	}
	for _, bad := range []string{"", "ABCD", k + "A", "9" + k[1:], "Ä" + k[1:]} {
		if _, err := NormalizeRecoveryKey(bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestLookalikes(t *testing.T) {
	a, _ := NormalizeRecoveryKey(strings.Repeat("O", 32))
	b, _ := NormalizeRecoveryKey(strings.Repeat("0", 32))
	if a != b {
		t.Fatal(a, b)
	}
}

func TestDerivationDeterministicAndDistinct(t *testing.T) {
	k := NewRecoveryKey()
	folder := FolderPassword(k)
	if folder != FolderPassword(strings.ToLower(k)) || len(folder) < 40 {
		t.Fatal(folder)
	}
	if FolderPassword(NewRecoveryKey()) == folder {
		t.Fatal("same")
	}
}

// Folder ID and password must not change: holders identify and decrypt the copies with them
// (values of version 0.3).
func TestFolderIDAndPasswordStable(t *testing.T) {
	if got := FolderID("anna", "photos", testKey); got != "md-repo-anna-hib5ahdj3kylbfqx" {
		t.Fatal(got)
	}
	if got := FolderPassword(testKey); got != "mhaVlTwaJdClSvKDEUbjqKEHZ61Jc6nf5oxziTxY" {
		t.Fatal(got)
	}
}

func TestLoadSecretsGeneratedOnceAndStable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MESHDISK_RECOVERY_KEY", NewRecoveryKey()) // deliberately not read
	a := Defaults("a")
	a.ConfigDir = dir
	if err := a.LoadSecrets(); err != nil {
		t.Fatal(err)
	}
	b := Defaults("a")
	b.ConfigDir = dir
	_ = b.LoadSecrets()
	if a.RecoveryKey != b.RecoveryKey || a.RecoveryKey == os.Getenv("MESHDISK_RECOVERY_KEY") {
		t.Fatal("key not stable")
	}
	if a.StPassword != FolderPassword(a.RecoveryKey) {
		t.Fatal("derivation")
	}
	sec := a.ReadSecrets()
	if sec.Confirmed() {
		t.Fatal("newly created key counts as confirmed")
	}
	raw, _ := os.ReadFile(a.SecretsFile())
	if strings.Contains(string(raw), "repo_password") {
		t.Fatal("Passwort gespeichert")
	}
}

func TestCheckName(t *testing.T) {
	if n, err := CheckName(" Anna_2 "); err != nil || n != "Anna_2" {
		t.Fatal(n, err)
	}
	for _, bad := range []string{"", "an na", "jürgen", "-x", strings.Repeat("x", 25)} {
		if _, err := CheckName(bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestFolderIDRevealsNoName(t *testing.T) {
	f := FolderID("bernd", "secret-collection", testKey)
	if !strings.HasPrefix(f, "md-repo-bernd-") || strings.Contains(f, "secret") ||
		f != FolderID("bernd", "secret-collection", testKey) ||
		f == FolderID("bernd", "secret-collection", "ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH") ||
		f == FolderID("bernd", "photos", testKey) {
		t.Fatal(f)
	}
	// two devices of one account, same folder name: the suffixes differ
	tail := func(s string) string { return s[strings.LastIndex(s, "-")+1:] }
	if tail(FolderID("dora", "photos", testKey)) == tail(FolderID("dora-pc", "photos", testKey)) {
		t.Fatal("same suffix")
	}
}

func TestDesktopModeFromEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("MESHDISK_CONFIG", "")
	t.Setenv("MESHDISK_DESKTOP", "1")
	s, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Desktop || s.SourcesRoot != "" || s.StorageRoot != "" || s.GUIBind != "127.0.0.1" ||
		!strings.HasPrefix(s.ConfigDir, DesktopBase()) || !strings.HasPrefix(s.HoldDir, DesktopBase()) {
		t.Fatal(s.Desktop, s.SourcesRoot, s.GUIBind, s.ConfigDir, s.HoldDir)
	}
	t.Setenv("MESHDISK_DESKTOP", "0") // container defaults
	t.Setenv("MESHDISK_CONFIG", t.TempDir())
	if s, _ := FromEnv(); s.Desktop || s.SourcesRoot != "/sources" || s.GUIBind != "" {
		t.Fatal(s.Desktop, s.SourcesRoot, s.GUIBind)
	}
}

func TestDamagedSecretsComeFromSecondCopy(t *testing.T) {
	dir := t.TempDir()
	load := func() *Settings {
		s := Defaults("a")
		s.ConfigDir = dir
		if err := s.LoadSecrets(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a := load()
	_ = os.WriteFile(a.StateFile(), []byte(`{"setup_done":true}`), 0o644)
	for _, broken := range []string{"", `{"recovery_key": "K3Q`, `{}`} {
		_ = os.WriteFile(a.SecretsFile(), []byte(broken), 0o600)
		if b := load(); b.KeyMissing || b.RecoveryKey != a.RecoveryKey || b.StAPIKey != a.StAPIKey {
			t.Fatalf("%q: key lost", broken)
		}
	}
	// an older version only wrote the first file
	_ = os.Remove(a.secretsBackup())
	load()
	if _, err := os.Stat(a.secretsBackup()); err != nil {
		t.Fatal("no second copy")
	}
	// both lost: ask, do not create another key
	_ = os.WriteFile(a.SecretsFile(), nil, 0o600)
	_ = os.WriteFile(a.secretsBackup(), nil, 0o600)
	if b := load(); !b.KeyMissing || b.RecoveryKey != "" {
		t.Fatal("key replaced")
	}
	// never set up: a first start that was interrupted
	_ = os.WriteFile(a.StateFile(), []byte(`{"setup_done":false}`), 0o644)
	if b := load(); b.KeyMissing || b.RecoveryKey == "" {
		t.Fatal("first start")
	}
}
