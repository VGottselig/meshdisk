package web

import (
	"strings"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
	"github.com/vgottselig/meshdisk/internal/config"
)

// An emergency card with three devices fits a small QR code (version 8, 49×49 modules).
func TestEmergencyQRSize(t *testing.T) {
	ids := []string{"MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZDMM-FZWI3DP-BONSGYY-LTMRWAD",
		"P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2",
		"MFZWI3D-BONSGYC-YLTMRWG-C43ENR5-QXGZDMM-FZWI3DP-BONSGYY-LTMRWAD"}
	code, err := config.EmergencyCode("AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG-HHHH", ids)
	if err != nil {
		t.Fatal(err)
	}
	q, err := qrcode.New(code, qrcode.Medium)
	if err != nil || q.VersionNumber > 8 {
		t.Fatalf("version %d (%d characters): %v", q.VersionNumber, len(code), err)
	}
	svg, err := qrSVG(code)
	if err != nil || !strings.HasPrefix(svg, "<svg") {
		t.Fatal(err)
	}
}
