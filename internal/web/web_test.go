package web

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/config"
)

func server(t *testing.T, pw string) *Server {
	s := config.Defaults("a")
	s.ConfigDir = t.TempDir()
	s.HoldDir = filepath.Join(s.ConfigDir, "hold")
	s.StURL = "http://127.0.0.1:1" // no Syncthing
	if err := s.LoadSecrets(); err != nil {
		t.Fatal(err)
	}
	return &Server{A: agent.New(s), Password: pw, Admin: true} // setup API: unrestricted
}

func do(s *Server, method, path, ctype, body string, auth bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	if auth {
		r.SetBasicAuth("admin", "pw")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestHealthAndPages(t *testing.T) {
	s := server(t, "")
	if w := do(s, "GET", "/healthz", "", "", false); w.Code != 503 { // no run yet
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/", "", "", false); w.Code != 200 || !strings.Contains(w.Body.String(), "MeshDisk") {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/i18n/de.json", "", "", false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/i18n/../web.go", "", "", false); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/api/status", "", "", false); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"ready":false`) {
		t.Fatal(w.Body.String())
	}
}

func TestPasswordRequired(t *testing.T) {
	s := server(t, "pw")
	if w := do(s, "GET", "/api/status", "", "", false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/api/status", "", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/healthz", "", "", false); w.Code == 401 { // reachable without login
		t.Fatal(w.Code)
	}
}

func TestPostNeedsJSONAndReportsErrors(t *testing.T) {
	s := server(t, "")
	if w := do(s, "POST", "/api/name", "text/plain", `{}`, false); w.Code != 415 {
		t.Fatal(w.Code)
	}
	if w := do(s, "POST", "/api/name", "application/json", `{kaputt`, false); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := do(s, "POST", "/api/name", "application/json", `{"name":"jürgen"}`, false)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "umlauts") {
		t.Fatal(w.Body.String())
	}
	if w := do(s, "POST", "/api/name", "application/json", `{"name":"anna"}`, false); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatal(w.Body.String())
	}
	if w := do(s, "POST", "/api/gibtsnicht", "application/json", `{}`, false); w.Code != 404 {
		t.Fatal(w.Code)
	}
	_ = http.StatusOK
}

func TestFontsServed(t *testing.T) {
	s := server(t, "")
	if w := do(s, "GET", "/fonts/inter-latin.woff2", "", "", false); w.Code != 200 ||
		w.Header().Get("Content-Type") != "font/woff2" {
		t.Fatal(w.Code, w.Header())
	}
	if w := do(s, "GET", "/fonts/../web.go", "", "", false); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func public(t *testing.T) *Server {
	s := server(t, "")
	s.Admin = false
	return s
}

func TestPublicOnlyInviteCodes(t *testing.T) {
	s := public(t)
	for _, path := range []string{"/api/name", "/api/join", "/api/leave", "/api/settings", "/api/exclude",
		"/api/setup/finish", "/api/confirm-recovery", "/api/card", "/api/recovery-key"} {
		for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
			if w := do(s, m, path, "application/json", `{}`, false); w.Code != 403 {
				t.Fatal(m, path, w.Code)
			}
		}
	}
	if w := do(s, "GET", "/api/secret", "", "", false); w.Code != 403 ||
		strings.Contains(w.Body.String(), s.A.S.RecoveryKey) {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/api/status", "", "", false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// invite codes pass the filter (here they fail later: no Syncthing in the test)
	if w := do(s, "POST", "/api/invite-code", "application/json", `{}`, false); w.Code == 403 {
		t.Fatal(w.Body.String())
	}
}

func TestZeroServerIsProtected(t *testing.T) {
	s := &Server{A: server(t, "").A} // nothing set: must be the public demo
	if w := do(s, "POST", "/api/name", "application/json", `{"name":"x"}`, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestSetupAPIOnlyOnLoopback(t *testing.T) {
	host, _, err := net.SplitHostPort(AdminAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal(AdminAddr)
	}
	s := server(t, "") // Admin: everything allowed
	if w := do(s, "POST", "/api/name", "application/json", `{"name":"anna_MD"}`, false); w.Code == 403 {
		t.Fatal(w.Body.String())
	}
}

func TestNeverIndexed(t *testing.T) {
	s := server(t, "pw")
	w := do(s, "GET", "/robots.txt", "", "", false) // without login
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Disallow: /") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := do(s, "GET", "/", "", "", true); w.Header().Get("X-Robots-Tag") == "" ||
		!strings.Contains(w.Body.String(), `name="robots" content="noindex`) {
		t.Fatal("index not marked noindex")
	}
}

func TestOnlyKeyRestoreWhileKeyIsMissing(t *testing.T) {
	s := server(t, "")
	s.A.S.KeyMissing = true
	if w := do(s, "POST", "/api/settings", "application/json", "{}", false); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/api/card", "", "", false); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := do(s, "GET", "/api/status", "", "", false); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := do(s, "POST", "/api/key/restore", "application/json", `{"key":"wrong"}`, false); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
}
