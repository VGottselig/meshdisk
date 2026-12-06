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
	repo, folder := DerivePasswords(k)
	r2, f2 := DerivePasswords(strings.ToLower(k))
	if repo != r2 || folder != f2 || repo == folder || len(repo) < 40 {
		t.Fatal(repo, folder)
	}
	if other, _ := DerivePasswords(NewRecoveryKey()); other == repo {
		t.Fatal("gleich")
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
	repo, folder := DerivePasswords(a.RecoveryKey)
	if a.RepoPassword != repo || a.StPassword != folder {
		t.Fatal("Ableitung")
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

func TestAccountIDAndProof(t *testing.T) {
	other := "ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"
	if AccountID(testKey) != AccountID(strings.ToLower(testKey)) || AccountID(testKey) == AccountID(other) {
		t.Fatal("Konto-ID")
	}
	if AccountProof(testKey, "DEV1") == AccountProof(testKey, "DEV2") ||
		AccountProof(testKey, "DEV1") == AccountProof(other, "DEV1") {
		t.Fatal("Nachweis")
	}
}

func TestFolderIDRevealsNoName(t *testing.T) {
	f := RepoFolderID("bernd", "secret-collection", testKey)
	if !strings.HasPrefix(f, "md-repo-bernd-") || strings.Contains(f, "secret") ||
		f != RepoFolderID("bernd", "secret-collection", testKey) ||
		f == RepoFolderID("bernd", "secret-collection", "ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH") ||
		f == RepoFolderID("bernd", "photos", testKey) {
		t.Fatal(f)
	}
	// two devices of one account, same folder name: the suffixes differ
	tail := func(s string) string { return s[strings.LastIndex(s, "-")+1:] }
	if tail(RepoFolderID("dora", "photos", testKey)) == tail(RepoFolderID("dora-pc", "photos", testKey)) {
		t.Fatal("gleiche Endung")
	}
	if RealtimeFolderID("a", "x", testKey) == RepoFolderID("a", "x", testKey) {
		t.Fatal("Echtzeit = Archiv")
	}
}
