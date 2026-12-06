package realtime

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
)

type names struct {
	FolderID string   `json:"folder_id"`
	Password string   `json:"password"`
	Versions []string `json:"versions"`
}

func load(t *testing.T) names {
	b, err := os.ReadFile("testdata/syncthing_names.json")
	if err != nil {
		t.Fatal(err)
	}
	var d names
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// Against real names encrypted by Syncthing 2 (demo: password demo-passwort).
func TestDecryptsRealSyncthingNames(t *testing.T) {
	d := load(t)
	key := FolderKey(d.FolderID, d.Password)
	var got []string
	for _, v := range d.Versions {
		enc, tag := SplitVersion(v)
		name, err := DecryptName(enc, key)
		if err != nil || len(tag) != 15 {
			t.Fatal(v, err)
		}
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"Briefe/kuendigung.txt", "Steuer/erklaerung-2025.txt",
		"Steuer/erklaerung-2025.txt", "einkauf.txt", "scan-ausweis.pdf"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestWrongKeyIsRejected(t *testing.T) {
	d := load(t)
	enc, _ := SplitVersion(d.Versions[0])
	if _, err := DecryptName(enc, FolderKey(d.FolderID, "falsch")); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestEncryptMatchesDecrypt(t *testing.T) {
	key := FolderKey("ordner", "pw")
	if n, err := DecryptName(EncryptName("2026/holiday.jpg", key), key); err != nil || n != "2026/holiday.jpg" {
		t.Fatal(n, err)
	}
}

func TestSplitVersionAndSafePaths(t *testing.T) {
	if a, b := SplitVersion("A.syncthing-enc/BC/DEF~20261205-195346"); a != "A.syncthing-enc/BC/DEF" ||
		b != "20261205-195346" {
		t.Fatal(a, b)
	}
	if a, b := SplitVersion("no-time"); a != "no-time" || b != "" {
		t.Fatal(a, b)
	}
	for _, bad := range []string{"/etc/passwd", "../x", "a/../../x", ""} {
		if _, err := SafeRel(bad); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestSealedNamesOnlyForAccount(t *testing.T) {
	key := AccountNameKey("SCHLUESSEL")
	s := SealName("Photos", "fid", key)
	if OpenName(s, "fid", key) != "Photos" || OpenName(s, "andere-id", key) != "" ||
		OpenName(s, "fid", AccountNameKey("x")) != "" {
		t.Fatal("Ordnername")
	}
}
