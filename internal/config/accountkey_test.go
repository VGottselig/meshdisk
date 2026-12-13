package config

import (
	"strings"
	"testing"
)

const dev1 = "MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZDMM-FZWI3DP-BONSGYY-LTMRWAD"
const dev2 = "P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2"

// The account key comes from the recovery key alone: same key, same pair – also written differently.
func TestAccountKeyDeterministic(t *testing.T) {
	other := "ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"
	pub := AccountPublicKey(testKey)
	if !strings.HasPrefix(pub, AccountKeyPrefix) || pub != AccountPublicKey(strings.ToLower(testKey)) ||
		pub == AccountPublicKey(other) {
		t.Fatal(pub)
	}
	if AccountID(testKey) != AccountIDFor(pub) || AccountID(testKey) == AccountID(other) ||
		!strings.HasPrefix(AccountID(testKey), "acc-") {
		t.Fatal(AccountID(testKey))
	}
	// fixed test vector: the derivation must never change, or every account changes its ID
	if pub != "mdkey1:gaq53szicnjdmaaesasctmxeepvpt4rjlnnqb5on7hbtuj5aj7uq" ||
		AccountID(testKey) != "acc-lbmo32vntuy6rnuumz3sgo6cxw" {
		t.Fatal(pub, AccountID(testKey))
	}
}

func TestAccountSignature(t *testing.T) {
	other := "ZZZZ-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH"
	acc, pub := AccountID(testKey), AccountPublicKey(testKey)
	sig := AccountSign(testKey, dev1)
	if !AccountVerify(acc, pub, dev1, sig) {
		t.Fatal("own signature rejected")
	}
	for name, ok := range map[string]bool{
		"other device":          AccountVerify(acc, pub, dev2, sig),
		"other key":             AccountVerify(acc, pub, dev1, AccountSign(other, dev1)),
		"foreign key for my ID": AccountVerify(acc, AccountPublicKey(other), dev1, AccountSign(other, dev1)),
		"broken signature":      AccountVerify(acc, pub, dev1, sig[:20]),
		"no account":            AccountVerify("", pub, dev1, sig),
		"key without prefix":    AccountVerify(AccountIDFor(CompactKey(pub)), CompactKey(pub), dev1, sig),
	} {
		if ok {
			t.Error(name + " accepted")
		}
	}
}

func TestInviteSignature(t *testing.T) {
	s := NewInviteSecret()
	if len(s) != 26 || s == NewInviteSecret() {
		t.Fatal(s)
	}
	pub := InvitePublicKey(s)
	sig := InviteSign(s, dev1)
	if !strings.HasPrefix(pub, InviteKeyPrefix) || !InviteVerify(pub, dev1, sig) ||
		!InviteVerify(pub, dev1, InviteSign(strings.ToUpper(s), dev1)) {
		t.Fatal("invite signature rejected")
	}
	if InviteVerify(pub, dev2, sig) || InviteVerify(InvitePublicKey(NewInviteSecret()), dev1, sig) ||
		InviteVerify(AccountPublicKey(testKey), dev1, sig) {
		t.Fatal("wrong invite signature accepted")
	}
}

func TestEmergencyCode(t *testing.T) {
	code, err := EmergencyCode(testKey, []string{dev1, dev2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(code, "-abcdefghijklmnopqrstuvwxyz") || !IsEmergencyCode(code) ||
		len(code) != len("MESHDISK1:")+32+2*53+5 {
		t.Fatal(code)
	}
	// written by hand: lower case, spaces, line breaks
	messy := strings.ToLower(code[:30]) + " \n " + code[30:]
	key, ids, err := ParseEmergencyCode(messy)
	if err != nil || key != testKey || len(ids) != 2 || ids[0] != dev1 || ids[1] != dev2 {
		t.Fatal(key, ids, err)
	}
	// one wrong character is noticed
	i := strings.LastIndex(code[:60], "A")
	if i < 0 {
		i = 40
	}
	typo := code[:i] + "B" + code[i+1:]
	if typo != code {
		if _, _, err := ParseEmergencyCode(typo); err == nil {
			t.Fatal("typo not noticed")
		}
	}
	if IsEmergencyCode(testKey) {
		t.Fatal("a plain key is no emergency code")
	}
	if _, err := EmergencyCode(testKey, []string{"NOPE"}); err == nil {
		t.Fatal("invalid ID accepted")
	}
}
