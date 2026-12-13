package config

// Account key, signed invitations and the emergency card.
//
// Account key: an Ed25519 key pair derived from the recovery key (HKDF), the same on every device
// of the account and after a reinstall – nothing to keep besides the recovery key. The public key
// is in every node file of the account; the account ID is a hash of it, so nobody can publish a
// different key for an account ID. Each device carries the account's signature over its device ID:
// any member can check that a device belongs to an account without knowing the recovery key.
//
// Invitations: the invite code holds a random secret; an Ed25519 key pair is derived from it. The
// inviting device publishes only the public key (open_invites in its node file). The new device
// signs its device ID with the invite key – any member can check that, the inviter need not be
// online.
//
// Emergency card: recovery key plus a few member device IDs, so a replacement device finds the
// group after a total loss without an invitation (MESHDISK1:…, fits a QR code).

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

const (
	AccountKeyPrefix = "mdkey1:"
	InviteKeyPrefix  = "mdinv1:"
	EmergencyPrefix  = "MESHDISK1"
)

var b32raw = b32.WithPadding(-1) // no padding

func derive(secret []byte, label string) ed25519.PrivateKey {
	seed, err := hkdf.Key(sha256.New, secret, nil, label, ed25519.SeedSize)
	if err != nil {
		panic(err)
	}
	return ed25519.NewKeyFromSeed(seed)
}

func encodePub(prefix string, pub ed25519.PublicKey) string {
	return prefix + strings.ToLower(b32raw.EncodeToString(pub))
}

func decodePub(prefix, s string) (ed25519.PublicKey, bool) {
	if !strings.HasPrefix(s, prefix) {
		return nil, false
	}
	b, err := b32raw.DecodeString(strings.ToUpper(strings.TrimPrefix(s, prefix)))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, false
	}
	return ed25519.PublicKey(b), true
}

func sigString(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func verify(pub ed25519.PublicKey, msg, sig string) bool {
	b, err := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && len(b) == ed25519.SignatureSize && ed25519.Verify(pub, []byte(msg), b)
}

// --- account ---------------------------------------------------------------------------

func accountKey(key string) ed25519.PrivateKey {
	return derive(mustNorm(key), "meshdisk/account-signing")
}

// AccountPublicKey: the account's public key (mdkey1:…), the same on all devices with this key.
func AccountPublicKey(key string) string {
	return encodePub(AccountKeyPrefix, accountKey(key).Public().(ed25519.PublicKey))
}

// AccountIDFor: account ID belonging to a public key (a hash of it: an ID cannot be taken over
// with another key).
func AccountIDFor(publicKey string) string {
	s := sha256.Sum256([]byte("meshdisk/account-id/" + publicKey))
	return "acc-" + strings.ToLower(b32raw.EncodeToString(s[:]))[:26]
}

// AccountID: public account ID, identical on all devices with the same key.
func AccountID(key string) string { return AccountIDFor(AccountPublicKey(key)) }

func accountMsg(deviceID string) string { return "meshdisk/account-device/v1\n" + deviceID }

// AccountSign: the account's signature that deviceID belongs to it.
func AccountSign(key, deviceID string) string {
	return sigString(ed25519.Sign(accountKey(key), []byte(accountMsg(deviceID))))
}

// AccountVerify: does deviceID belong to accountID? Checks that the public key belongs to the
// account ID and the signature to the device. Anyone can check this.
func AccountVerify(accountID, publicKey, deviceID, sig string) bool {
	if accountID == "" || AccountIDFor(publicKey) != accountID {
		return false
	}
	pub, ok := decodePub(AccountKeyPrefix, publicKey)
	return ok && verify(pub, accountMsg(deviceID), sig)
}

// --- invitations -----------------------------------------------------------------------

// NewInviteSecret: 128 random bits (Base32, lower case).
func NewInviteSecret() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.ToLower(b32raw.EncodeToString(b))
}

func inviteKey(secret string) ed25519.PrivateKey {
	return derive([]byte(strings.ToLower(strings.TrimSpace(secret))), "meshdisk/invite")
}

// InvitePublicKey: public key of an invitation (mdinv1:…), published by the inviting device.
func InvitePublicKey(secret string) string {
	return encodePub(InviteKeyPrefix, inviteKey(secret).Public().(ed25519.PublicKey))
}

func inviteMsg(deviceID string) string { return "meshdisk/invite-device/v1\n" + deviceID }

// InviteSign: the new device proves that it holds the invite code (bound to its ID).
func InviteSign(secret, deviceID string) string {
	return sigString(ed25519.Sign(inviteKey(secret), []byte(inviteMsg(deviceID))))
}

// InviteVerify: was deviceID's signature made with the invitation publicKey?
func InviteVerify(publicKey, deviceID, sig string) bool {
	pub, ok := decodePub(InviteKeyPrefix, publicKey)
	return ok && verify(pub, inviteMsg(deviceID), sig)
}

// --- compact form for the Syncthing device name ------------------------------------------

// CompactKey: public key without prefix (the device name has room, but stays readable).
func CompactKey(publicKey string) string {
	if i := strings.IndexByte(publicKey, ':'); i >= 0 {
		return publicKey[i+1:]
	}
	return publicKey
}

// --- emergency card ----------------------------------------------------------------------

// rawDeviceID: device ID without dashes and check characters (52 characters).
func rawDeviceID(id string) (string, bool) {
	r := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(id), "-", ""))
	if len(r) != 56 {
		return "", false
	}
	var out strings.Builder
	for i := 0; i < 56; i += 14 {
		out.WriteString(r[i : i+13])
	}
	return out.String(), true
}

// fullDeviceID: device ID with check characters and dashes from the 52 characters.
func fullDeviceID(raw string) string {
	var full strings.Builder
	for i := 0; i < 52; i += 13 {
		c := raw[i : i+13]
		full.WriteString(c)
		full.WriteByte(luhn32(c))
	}
	f := full.String()
	parts := make([]string, 0, 8)
	for i := 0; i < 56; i += 7 {
		parts = append(parts, f[i:i+7])
	}
	return strings.Join(parts, "-")
}

// luhn32: check character like Syncthing (Luhn mod 32 over the Base32 alphabet).
func luhn32(s string) byte {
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

func emergencyCheck(body string) string {
	s := sha256.Sum256([]byte(body))
	return b32raw.EncodeToString(s[:])[:4]
}

// EmergencyCode: recovery key and member device IDs as one code, MESHDISK1:<key>:<id>…:<check>.
// Upper case and digits only (QR alphanumeric mode), no dashes, no check characters in the IDs –
// the code has a checksum of its own.
func EmergencyCode(key string, ids []string) (string, error) {
	k, err := NormalizeRecoveryKey(key)
	if err != nil {
		return "", err
	}
	parts := []string{EmergencyPrefix, strings.ReplaceAll(k, "-", "")}
	for _, id := range ids {
		r, ok := rawDeviceID(id)
		if !ok {
			return "", errors.New("invalid device ID " + id)
		}
		parts = append(parts, r)
	}
	body := strings.Join(parts, ":")
	return body + ":" + emergencyCheck(body), nil
}

// IsEmergencyCode: does the text look like an emergency code (not just a recovery key)?
func IsEmergencyCode(s string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(s)), EmergencyPrefix+":")
}

// ParseEmergencyCode: recovery key (with dashes) and device IDs (full form). Tolerates
// lower case, spaces and line breaks.
func ParseEmergencyCode(code string) (string, []string, error) {
	bad := errors.New("Invalid emergency code – check it or enter just the recovery key")
	s := strings.ToUpper(strings.Join(strings.Fields(code), ""))
	parts := strings.Split(s, ":")
	if len(parts) < 3 || parts[0] != EmergencyPrefix {
		return "", nil, bad
	}
	body := strings.Join(parts[:len(parts)-1], ":")
	if emergencyCheck(body) != parts[len(parts)-1] {
		return "", nil, bad
	}
	key, err := NormalizeRecoveryKey(parts[1])
	if err != nil {
		return "", nil, bad
	}
	var ids []string
	for _, r := range parts[2 : len(parts)-1] {
		if len(r) != 52 || strings.IndexFunc(r, func(c rune) bool {
			return !strings.ContainsRune(b32Alphabet, c)
		}) >= 0 {
			return "", nil, bad
		}
		ids = append(ids, fullDeviceID(r))
	}
	return key, ids, nil
}
