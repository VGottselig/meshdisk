// Package sign: signed entries in the group folder.
//
// Every device signs its status entry (and its invitations) with the key of its Syncthing
// installation. The certificate is part of the entry; its fingerprint is the device ID. A
// verifier therefore needs no key in advance: if the fingerprint matches the device ID and
// the signature matches the certificate, the entry comes from that device. This way no
// member can write anything in another member's name (e.g. that member leaving).
//
// Against replaying old, genuinely signed entries every device remembers the newest
// accepted entry per device (Trust) and accepts nothing older. Once a device has signed,
// it is only accepted signed from then on.
package sign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vgottselig/meshdisk/internal/jsonx"
)

const b32Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// Luhn32: check character like Syncthing (Luhn mod 32 over the Base32 alphabet).
func Luhn32(s string) byte {
	factor, total := 1, 0
	for i := 0; i < len(s); i++ {
		addend := factor * strings.IndexByte(b32Alphabet, s[i])
		if factor == 2 {
			factor = 1
		} else {
			factor = 2
		}
		total += addend/32 + addend%32
	}
	return b32Alphabet[(32-total%32)%32]
}

// DeviceIDOK: Syncthing device ID with valid check characters (4 blocks of 13 + 1).
func DeviceIDOK(did string) bool {
	raw := strings.ReplaceAll(did, "-", "")
	if len(raw) != 56 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if strings.IndexByte(b32Alphabet, raw[i]) < 0 {
			return false
		}
	}
	for i := 0; i < 56; i += 14 {
		if Luhn32(raw[i:i+13]) != raw[i+13] {
			return false
		}
	}
	return true
}

// DeviceIDFromCert: SHA-256 of the certificate, Base32, check characters, dashes.
func DeviceIDFromCert(der []byte) string {
	sum := sha256.Sum256(der)
	raw := strings.TrimRight(base32.StdEncoding.EncodeToString(sum[:]), "=")
	var full strings.Builder
	for i := 0; i < 52; i += 13 {
		c := raw[i : i+13]
		full.WriteString(c)
		full.WriteByte(Luhn32(c))
	}
	f := full.String()
	parts := make([]string, 0, 8)
	for i := 0; i < 56; i += 7 {
		parts = append(parts, f[i:i+7])
	}
	return strings.Join(parts, "-")
}

// Signer signs with the key from the Syncthing directory (only once Syncthing has started).
type Signer struct {
	home string
	mu   sync.Mutex
	key  crypto.Signer
	cert string // DER, base64
}

func NewSigner(stHome string) *Signer { return &Signer{home: stHome} }

func (s *Signer) load() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return true
	}
	kb, err := os.ReadFile(filepath.Join(s.home, "key.pem"))
	if err != nil {
		return false
	}
	cb, err := os.ReadFile(filepath.Join(s.home, "cert.pem"))
	if err != nil {
		return false
	}
	kp, _ := pem.Decode(kb)
	cp, _ := pem.Decode(cb)
	if kp == nil || cp == nil {
		return false
	}
	var key any
	if key, err = x509.ParsePKCS8PrivateKey(kp.Bytes); err != nil {
		if key, err = x509.ParseECPrivateKey(kp.Bytes); err != nil {
			return false
		}
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return false
	}
	if _, err := x509.ParseCertificate(cp.Bytes); err != nil {
		return false
	}
	s.key, s.cert = signer, base64.StdEncoding.EncodeToString(cp.Bytes)
	return true
}

// DeviceID: own device ID from the certificate ("" as long as Syncthing has not created one).
func (s *Signer) DeviceID() string {
	if !s.load() {
		return ""
	}
	der, _ := base64.StdEncoding.DecodeString(s.cert)
	return DeviceIDFromCert(der)
}

func signBytes(k crypto.Signer, data []byte) ([]byte, error) {
	if _, ok := k.Public().(ed25519.PublicKey); ok {
		return k.Sign(rand.Reader, data, crypto.Hash(0))
	}
	h := sha256.Sum256(data)
	return k.Sign(rand.Reader, h[:], crypto.SHA256)
}

// Sign: add certificate and signature to an entry. Unchanged without a key.
func (s *Signer) Sign(doc jsonx.Map) jsonx.Map {
	if s == nil || !s.load() {
		return doc
	}
	out := make(jsonx.Map, len(doc)+2)
	for k, v := range doc {
		if k != "sig" {
			out[k] = v
		}
	}
	out["cert"] = s.cert
	// sign the form the verifier reads from the file
	norm, err := jsonx.ToMap(out)
	if err != nil {
		return doc
	}
	data, err := jsonx.Canonical(norm)
	if err != nil {
		return doc
	}
	sig, err := signBytes(s.key, data)
	if err != nil {
		return doc
	}
	norm["sig"] = base64.StdEncoding.EncodeToString(sig)
	return norm
}

// Verify: "" if validly signed by signerID, otherwise the reason.
func Verify(doc jsonx.Map, signerID string) string {
	certS, ok1 := doc["cert"].(string)
	sigS, ok2 := doc["sig"].(string)
	if !ok1 || !ok2 {
		if _, has := doc["cert"]; !has {
			return "not signed"
		}
		if _, has := doc["sig"]; !has {
			return "not signed"
		}
		return "signature cannot be checked (wrong type)"
	}
	der, err := base64.StdEncoding.DecodeString(certS)
	if err != nil {
		return fmt.Sprintf("signature cannot be checked (%v)", err)
	}
	if DeviceIDFromCert(der) != signerID {
		return "certificate does not belong to this device"
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return fmt.Sprintf("signature cannot be checked (%v)", err)
	}
	sig, err := base64.StdEncoding.DecodeString(sigS)
	if err != nil {
		return fmt.Sprintf("signature cannot be checked (%v)", err)
	}
	data, err := jsonx.Canonical(doc)
	if err != nil {
		return fmt.Sprintf("signature cannot be checked (%v)", err)
	}
	switch pub := cert.PublicKey.(type) {
	case ed25519.PublicKey:
		if !ed25519.Verify(pub, data, sig) {
			return "signature invalid"
		}
	case *ecdsa.PublicKey:
		h := sha256.Sum256(data)
		if !ecdsa.VerifyASN1(pub, h[:], sig) {
			return "signature invalid"
		}
	default:
		return "signature cannot be checked (unknown key type)"
	}
	return ""
}

// TrustData: last accepted entries per device (config/trust.json).
type TrustData struct {
	Nodes   map[string]jsonx.Map `json:"nodes"`   // id -> last accepted entry
	Signed  []string             `json:"signed"`  // devices that have signed before
	Removed map[string]jsonx.Map `json:"removed"` // id -> removal entry (final)
}

// Trust: trust state, stored in a file.
type Trust struct {
	path string
	mu   sync.Mutex
	Data TrustData
}

func NewTrust(path string) *Trust {
	t := &Trust{path: path}
	_ = jsonx.ReadFile(path, &t.Data)
	if t.Data.Nodes == nil {
		t.Data.Nodes = map[string]jsonx.Map{}
	}
	if t.Data.Removed == nil {
		t.Data.Removed = map[string]jsonx.Map{}
	}
	if t.Data.Signed == nil {
		t.Data.Signed = []string{}
	}
	return t
}

func (t *Trust) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return jsonx.WriteDurable(t.path, t.Data, 0o644)
}

// Reset: forget everything (the device switched to another group).
func (t *Trust) Reset() error {
	t.mu.Lock()
	t.Data = TrustData{Nodes: map[string]jsonx.Map{}, Removed: map[string]jsonx.Map{}}
	t.mu.Unlock()
	return t.Save()
}

// HasSigned: has this device ever signed?
func (t *Trust) HasSigned(id string) bool {
	for _, x := range t.Data.Signed {
		if x == id {
			return true
		}
	}
	return false
}
