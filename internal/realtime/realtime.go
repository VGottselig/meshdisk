// Package realtime: folders encrypted continuously via Syncthing at the
// holders, versions kept there.
//
// The owner shares the folder directly with the holders as "untrusted":
// Syncthing encrypts every file individually, including its name. The holders keep the folder
// with staggered file versioning; deleted and overwritten versions end up encrypted in
// .stversions.
//
// Restoring individual files:
//  1. The holder publishes the list of its versions (encrypted names, time, size) in
//     _mesh/versions/<holder>/<folder>.json. That reveals nothing: unreadable without the key.
//  2. The owner decrypts the names (AES-SIV like Syncthing) and shows them.
//  3. When a version is chosen, the owner writes a request to _mesh/requests/<owner>/.
//  4. The holder puts the encrypted files into its outbox; a Syncthing folder brings them to
//     the owner, who decrypts them with `syncthing decrypt`.
package realtime

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/miscreant/miscreant.go"
	"golang.org/x/crypto/scrypt"
)

const (
	VersionsDir  = ".stversions"
	OutboxPrefix = "md-out-"
)

var (
	keyMu    sync.Mutex
	keyCache = map[[2]string][]byte{}
)

// FolderKey: folder key like Syncthing (scrypt over the password, salt "syncthing"+folder ID).
func FolderKey(folderID, password string) []byte {
	k := [2]string{folderID, password}
	keyMu.Lock()
	defer keyMu.Unlock()
	if v, ok := keyCache[k]; ok {
		return v
	}
	v, err := scrypt.Key([]byte(password), []byte("syncthing"+folderID), 32768, 8, 1, 32)
	if err != nil {
		panic(err)
	}
	keyCache[k] = v
	return v
}

var b32hex = base32.HexEncoding.WithPadding(base32.NoPadding)

// ErrWrongKey: the name was not created with this key.
var ErrWrongKey = errors.New("name does not match this key")

// DecryptName: encrypted path (e.g. "9.syncthing-enc/OI/74IF…") back to plain text. AES-SIV
// also checks that it was created with this key.
func DecryptName(enc string, key []byte) (string, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(enc, ".syncthing-enc", ""), "/", ""))
	raw, err := b32hex.DecodeString(s)
	if err != nil {
		return "", ErrWrongKey
	}
	c, err := miscreant.NewAESCMACSIV(key)
	if err != nil {
		return "", ErrWrongKey
	}
	plain, err := c.Open(nil, raw, nil)
	if err != nil || !utf8.Valid(plain) {
		return "", ErrWrongKey
	}
	return string(plain), nil
}

// EncryptName: like Syncthing (for tests): AES-SIV, base32hex, slashes inserted.
func EncryptName(name string, key []byte) string {
	c, err := miscreant.NewAESCMACSIV(key)
	if err != nil {
		panic(err)
	}
	ct, err := c.Seal(nil, []byte(name), nil)
	if err != nil {
		panic(err)
	}
	enc := b32hex.EncodeToString(ct)
	return enc[:1] + ".syncthing-enc/" + enc[1:3] + "/" + enc[3:]
}

// AccountNameKey: key with which the devices of an account send each other folder names via
// the group (derived from the recovery key; other members cannot read them).
func AccountNameKey(recoveryKey string) []byte {
	m := hmac.New(sha256.New, []byte(recoveryKey))
	m.Write([]byte("meshdisk/folder-names"))
	return m.Sum(nil)
}

// SealName: encrypt a folder name, bound to the folder ID (AES-SIV).
func SealName(name, folderID string, key []byte) string {
	c, err := miscreant.NewAESCMACSIV(key)
	if err != nil {
		panic(err)
	}
	ct, err := c.Seal(nil, []byte(name), []byte(folderID))
	if err != nil {
		panic(err)
	}
	return base64.URLEncoding.EncodeToString(ct)
}

// OpenName: "" if not readable (other account, other folder ID, damaged).
func OpenName(sealed, folderID string, key []byte) string {
	raw, err := base64.URLEncoding.DecodeString(sealed)
	if err != nil {
		return ""
	}
	c, err := miscreant.NewAESCMACSIV(key)
	if err != nil {
		return ""
	}
	plain, err := c.Open(nil, raw, []byte(folderID))
	if err != nil || !utf8.Valid(plain) {
		return ""
	}
	return string(plain)
}

// SplitVersion: "a/b/NAME~20261205-195346" -> ("a/b/NAME", "20261205-195346").
func SplitVersion(rel string) (string, string) {
	i := strings.LastIndex(rel, "~")
	if i < 0 {
		return rel, ""
	}
	tag := rel[i+1:]
	if len(tag) != 15 || tag[8] != '-' {
		return rel, ""
	}
	return rel[:i], tag
}

// Version: a version at the holder.
type Version struct {
	Enc  string
	Tag  string
	Size int64
}

// ScanVersions: all versions in .stversions (paths with "/").
func ScanVersions(folderPath string) []Version {
	root := filepath.Join(folderPath, VersionsDir)
	var out []Version
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		enc, tag := SplitVersion(filepath.ToSlash(rel))
		if tag == "" {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, Version{enc, tag, fi.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Enc != out[j].Enc {
			return out[i].Enc < out[j].Enc
		}
		if out[i].Tag != out[j].Tag {
			return out[i].Tag < out[j].Tag
		}
		return out[i].Size < out[j].Size
	})
	return out
}

// DirBytes: size of all files below a folder.
func DirBytes(p string) int64 {
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	return total
}

// OutboxFolderID: Syncthing folder through which a holder hands requested versions to the
// owner.
func OutboxFolderID(holder, owner string) string {
	h := sha256.Sum256([]byte(holder + "|" + owner))
	return OutboxPrefix + hex.EncodeToString(h[:])[:16]
}

// SafeRel checks a relative path: no absolute path, no "..".
func SafeRel(rel string) (string, error) {
	if rel == "" {
		return "", errors.New("invalid path")
	}
	norm := path.Clean(filepath.ToSlash(rel))
	if strings.HasPrefix(norm, "/") || strings.HasPrefix(norm, "..") || norm == "." ||
		strings.Contains("/"+norm+"/", "/../") ||
		filepath.IsAbs(rel) || strings.Contains(rel, "\\") {
		return "", errors.New("invalid path")
	}
	return norm, nil
}

// CopyVersion: copy a version (tag) or the current state (tag "") encrypted to
// destDir/<enc> – under the name without timestamp, as `syncthing decrypt` expects it.
func CopyVersion(holdPath, enc, tag, destDir string) (string, error) {
	enc, err := SafeRel(enc)
	if err != nil {
		return "", err
	}
	src := filepath.Join(holdPath, filepath.FromSlash(enc))
	if tag != "" {
		src = filepath.Join(holdPath, VersionsDir, filepath.FromSlash(enc)+"~"+tag)
	}
	fi, err := os.Stat(src)
	if err != nil || !fi.Mode().IsRegular() {
		return "", os.ErrNotExist
	}
	dst := filepath.Join(destDir, filepath.FromSlash(enc))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := copyFile(src, dst, fi); err != nil {
		return "", err
	}
	return dst, nil
}

func copyFile(src, dst string, fi os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, time.Now(), fi.ModTime())
}

// DecryptTree: decrypt encrypted files (with encrypted names).
func DecryptTree(syncthingBin, srcDir, destDir, folderID, password string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "meshdisk-decrypt-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	cmd := exec.Command(syncthingBin, "decrypt", "--home", home, "--folder-id", folderID,
		"--to", destDir, srcDir)
	// password via the environment, not as an argument (it would be visible in the process list)
	cmd.Env = append(os.Environ(), "FOLDER_PASSWORD="+password)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// PruneToVersions deletes everything in a copy except its old versions.
func PruneToVersions(folderPath string) {
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != VersionsDir {
			_ = os.RemoveAll(filepath.Join(folderPath, e.Name()))
		}
	}
}

// ExpireVersions deletes versions made before limit and returns how many are left. Syncthing
// does this itself for folders it runs; the tag is in local time.
func ExpireVersions(folderPath string, limit time.Time) int {
	left := 0
	for _, v := range ScanVersions(folderPath) {
		t, err := time.ParseInLocation("20060102-150405", v.Tag, time.Local)
		if err == nil && t.Before(limit) &&
			os.Remove(filepath.Join(folderPath, VersionsDir, filepath.FromSlash(v.Enc)+"~"+v.Tag)) == nil {
			continue
		}
		left++
	}
	return left
}
