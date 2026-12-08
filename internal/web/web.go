// Package web: own web UI – status, setup, settings, restore.
package web

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk"
	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/fsx"
	"github.com/vgottselig/meshdisk/internal/jsonx"
)

//go:embed static
var static embed.FS

const keyMissing = "Please enter the recovery key first"

// Server: HTTP UI for an agent.
type Server struct {
	A        *agent.Agent
	Password string // set -> basic auth (user admin)
	// Live demo build: every web UI is the public demo – visitors may only create invite codes,
	// the recovery key is never shown. Fixed in the code, no setting can switch it off. Only
	// the setup listener (AdminAddr, loopback inside the container) has Admin set.
	Admin bool
}

// AdminAddr: unrestricted web API for setting up the demo devices, reachable only from inside
// the container ("meshdisk api …" via docker compose exec), never published.
const AdminAddr = "127.0.0.1:22081"

func (s *Server) authorized(r *http.Request) bool {
	if s.Password == "" {
		return true
	}
	user, pw, ok := r.BasicAuth()
	return ok && user == "admin" && subtle.ConstantTimeCompare([]byte(pw), []byte(s.Password)) == 1
}

func send(w http.ResponseWriter, code int, body []byte, ctype string) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Robots-Tag", "noindex, nofollow") // a MeshDisk web UI never belongs in search results
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func sendJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		code, b = 500, []byte(`{"error":"internal error"}`)
	}
	send(w, code, b, "application/json; charset=utf-8")
}

func errJSON(w http.ResponseWriter, code int, msg string) {
	sendJSON(w, code, map[string]string{"error": msg})
}

// ServeHTTP dispatches the requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/robots.txt" { // before the login: crawlers have no password
		send(w, 200, []byte("User-agent: *\nDisallow: /\n"), "text/plain; charset=utf-8")
		return
	}
	if p == "/healthz" {
		ok := jsonx.Truthy(s.A.Snapshot()["ready"])
		code := 200
		if !ok {
			code = 503
		}
		sendJSON(w, code, map[string]bool{"ready": ok})
		return
	}
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="MeshDisk"`)
		w.WriteHeader(401)
		return
	}
	switch {
	case !s.Admin && r.Method != http.MethodGet && r.Method != http.MethodHead && p != "/api/invite-code":
		errJSON(w, 403, "Live demo: only invite codes can be created here")
	case !s.Admin && p == "/api/secret":
		errJSON(w, 403, "Live demo: the recovery key is not shown")
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		s.get(w, r)
	case r.Method == http.MethodPost:
		s.post(w, r)
	default:
		errJSON(w, 405, "method not allowed")
	}
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	q := r.URL.Query()
	a := s.A
	if strings.HasPrefix(p, "/fonts/") && strings.HasSuffix(p, ".woff2") {
		b, err := static.ReadFile("static/fonts/" + path.Base(p)) // no ../
		if err != nil {
			errJSON(w, 404, "not found")
			return
		}
		send(w, 200, b, "font/woff2")
		return
	}
	if strings.HasPrefix(p, "/i18n/") && strings.HasSuffix(p, ".json") {
		b, err := static.ReadFile("static/i18n/" + path.Base(p)) // no ../
		if err != nil {
			errJSON(w, 404, "not found")
			return
		}
		send(w, 200, b, "application/json; charset=utf-8")
		return
	}
	if a.S.KeyMissing && strings.HasPrefix(p, "/api/") && p != "/api/status" && p != "/api/changelog" {
		errJSON(w, 409, keyMissing)
		return
	}
	switch p {
	case "/", "/index.html":
		b, _ := static.ReadFile("static/index.html")
		send(w, 200, b, "text/html; charset=utf-8")
	case "/favicon.svg":
		b, _ := static.ReadFile("static/favicon.svg")
		send(w, 200, b, "image/svg+xml")
	case "/api/status":
		sendJSON(w, 200, a.Snapshot())
	case "/api/changelog": // what's new, in the language of the web UI
		text := meshdisk.Changelog
		if q.Get("lang") == "de" {
			text = meshdisk.ChangelogDE
		}
		sendJSON(w, 200, map[string]string{"text": text})
	case "/api/secret":
		sendJSON(w, 200, map[string]string{"recovery_key": a.S.RecoveryKey,
			"folder_password": a.S.StPassword})
	case "/api/browse":
		res, err := a.Prefs.Browse(q.Get("path"))
		reply(w, res, err)
	case "/api/rt/versions":
		res, err := a.RTVersions(q.Get("folder"))
		reply(w, res, err)
	case "/api/disk": // desktop: size and free space of a chosen storage folder
		pth := q.Get("path")
		if fi, err := os.Stat(pth); pth == "" || err != nil || !fi.IsDir() {
			errJSON(w, 400, "folder not found")
			return
		}
		sendJSON(w, 200, fsx.Disk(pth))
	case "/api/storage-candidates":
		sendJSON(w, 200, map[string]any{"candidates": a.Prefs.StorageCandidates(true)})
	default:
		errJSON(w, 404, "not found")
	}
}

// reply: result or error (400 with a message for the web UI).
func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		errJSON(w, 400, err.Error())
		return
	}
	sendJSON(w, 200, v)
}

func str(d jsonx.Map, k string) string { return jsonx.Str(d[k]) }

func (s *Server) post(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		errJSON(w, 415, "JSON expected")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		errJSON(w, 400, "invalid JSON")
		return
	}
	d := jsonx.Map{}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := jsonx.Decode(body, &d); err != nil || d == nil {
			errJSON(w, 400, "invalid JSON")
			return
		}
	}
	a := s.A
	if a.S.KeyMissing && r.URL.Path != "/api/key/restore" {
		errJSON(w, 409, keyMissing)
		return
	}
	var result any
	switch r.URL.Path {
	case "/api/key/restore": // the stored key was lost: enter it again or start over with a new one
		err = a.RestoreKey(str(d, "key"), jsonx.Truthy(d["new"]))
	case "/api/join": // only with an invite code: no device IDs to exchange in both directions
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(str(d, "device_id"))), "meshdisk:") {
			err = errors.New("Please paste an invite code (meshdisk:…). A member creates it under " +
				"Group → Members → Invite someone.")
		} else {
			err = a.Join(str(d, "device_id"), str(d, "address"))
		}
	case "/api/join/cancel":
		err = a.CancelJoin()
	case "/api/update/check": // "Check now" – also when automatic checks are off
		if a.Updates == nil {
			err = errors.New("Update check not available")
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			result, _ = a.Updates.Check(ctx) // an error is part of the result
			cancel()
		}
	case "/api/leave", "/api/remove-self":
		err = a.Leave()
	case "/api/confirm-recovery":
		err = a.ConfirmRecovery()
	case "/api/recovery-key":
		err = a.SetRecoveryKey(str(d, "key"))
	case "/api/name":
		err = a.SetName(str(d, "name"))
	case "/api/recovery/start":
		err = a.RecoverStart(str(d, "folder"), str(d, "dest"))
	case "/api/recovery/stop":
		err = a.RecoverStop(str(d, "folder"))

	case "/api/recovery/retire":
		err = a.Retire(str(d, "device_id"))
	case "/api/setup/finish":
		err = a.FinishSetup()
	case "/api/settings":
		result, err = a.UpdatePrefs(d)
	case "/api/group/found":
		err = a.FoundGroup(str(d, "name"))

	case "/api/invite-code":
		result, err = a.CreateInviteCode(str(d, "name"), str(d, "group"))
	case "/api/card": // emergency card: recovery key + devices of the group (contains the key)
		var card jsonx.Map
		if card, err = a.EmergencyCard(); err == nil {
			card["qr_svg"], err = qrSVG(jsonx.Str(card["code"]))
			result = card
		}
	case "/api/exclude":
		on := true
		if v, ok := d["on"]; ok {
			on = jsonx.Truthy(v)
		}
		err = a.SetExcluded(str(d, "device_id"), on)
	case "/api/remove-device":
		err = a.RemoveDevice(str(d, "device_id"))
	case "/api/clone/keep":
		err = a.CloneKeep()
	case "/api/clone/reset":
		err = a.CloneReset()
	case "/api/share/device/add":
		err = a.ShareDeviceAdd(str(d, "device_id"), str(d, "name"))
	case "/api/share/device/remove":
		err = a.ShareDeviceRemove(str(d, "device_id"))
	case "/api/share/accept":
		err = a.ShareAccept(str(d, "id"), str(d, "path"))
	case "/api/share/leave":
		err = a.ShareLeave(str(d, "id"))
	case "/api/rt/restore":
		_, err = a.RTRestore(str(d, "folder"), str(d, "path"), str(d, "tag"), str(d, "dest"))
	default:
		errJSON(w, 404, "not found")
		return
	}
	if err != nil {
		errJSON(w, 400, err.Error())
		return
	}
	out := jsonx.Map{}
	if result != nil {
		if m, err := jsonx.ToMap(result); err == nil {
			out = m
		}
	}
	out["ok"] = true
	sendJSON(w, 200, out)
}

// Serve starts the web UI in the background.
func Serve(a *agent.Agent, port int, password string) (*http.Server, error) {
	srv := &http.Server{Addr: net.JoinHostPort(a.S.GUIBind, strconv.Itoa(port)),
		Handler:           &Server{A: a, Password: password},
		ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, err
	}
	go func() { _ = srv.Serve(ln) }()
	admin := &http.Server{Addr: AdminAddr, Handler: &Server{A: a, Admin: true},
		ReadHeaderTimeout: 10 * time.Second}
	aln, err := net.Listen("tcp", AdminAddr)
	if err != nil {
		return nil, err
	}
	go func() { _ = admin.Serve(aln) }()
	msg := fmt.Sprintf("Web UI on port %d (live demo: only invite codes), setup API on %s", port, AdminAddr)
	if password != "" {
		msg += " (with password)"
	}
	a.Log(msg)
	return srv, nil
}
