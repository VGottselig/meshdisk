// Package web: own web UI – status, setup, settings, restore.
package web

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/jsonx"
)

//go:embed static
var static embed.FS

// Server: HTTP UI for an agent.
type Server struct {
	A        *agent.Agent
	Password string // set -> basic auth (user admin)
}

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
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.get(w, r)
	case http.MethodPost:
		s.post(w, r)
	default:
		errJSON(w, 405, "method not allowed")
	}
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	q := r.URL.Query()
	a := s.A
	if strings.HasPrefix(p, "/i18n/") && strings.HasSuffix(p, ".json") {
		b, err := static.ReadFile("static/i18n/" + path.Base(p)) // no ../
		if err != nil {
			errJSON(w, 404, "not found")
			return
		}
		send(w, 200, b, "application/json; charset=utf-8")
		return
	}
	switch p {
	case "/", "/index.html":
		b, _ := static.ReadFile("static/index.html")
		send(w, 200, b, "text/html; charset=utf-8")
	case "/api/status":
		sendJSON(w, 200, a.Snapshot())
	case "/api/secret":
		sendJSON(w, 200, map[string]string{"recovery_key": a.S.RecoveryKey,
			"repo_password": a.S.RepoPassword, "folder_password": a.S.StPassword})
	case "/api/browse":
		res, err := a.Prefs.Browse(q.Get("path"))
		reply(w, res, err)
	case "/api/rt/versions":
		res, err := a.RTVersions(q.Get("folder"))
		reply(w, res, err)
	case "/api/storage-candidates":
		sendJSON(w, 200, map[string]any{"candidates": a.Prefs.StorageCandidates(true)})
	case "/api/restore/snapshots":
		if !need(w, q.Get("slug")) {
			return
		}
		res, err := a.Backup.Snapshots(q.Get("slug"), 100)
		reply(w, map[string]any{"snapshots": res}, err)
	case "/api/restore/ls":
		if !need(w, q.Get("slug"), q.Get("snap")) {
			return
		}
		pth := q.Get("path")
		if pth == "" {
			pth = "/"
		}
		res, err := a.Backup.Ls(q.Get("slug"), q.Get("snap"), pth)
		reply(w, res, err)
	case "/api/restore/versions":
		if !need(w, q.Get("slug"), q.Get("path")) {
			return
		}
		res, err := a.Backup.Versions(q.Get("slug"), q.Get("path"))
		reply(w, map[string]any{"versions": res}, err)
	case "/api/restore/trash":
		if !need(w, q.Get("slug")) {
			return
		}
		res, err := a.Backup.Trash(q.Get("slug"))
		reply(w, map[string]any{"files": res}, err)
	default:
		errJSON(w, 404, "not found")
	}
}

func need(w http.ResponseWriter, vals ...string) bool {
	for _, v := range vals {
		if v == "" {
			errJSON(w, 400, "parameter missing")
			return false
		}
	}
	return true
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
	if r.URL.Path == "/api/restore" {
		if str(d, "slug") == "" || str(d, "snap") == "" || str(d, "path") == "" {
			errJSON(w, 400, "parameter missing")
			return
		}
		target, err := a.Backup.Restore(str(d, "slug"), str(d, "snap"), str(d, "path"))
		if err != nil {
			errJSON(w, 400, err.Error())
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "target": target})
		return
	}
	var result any
	switch r.URL.Path {
	case "/api/invite":
		err = a.Invite(str(d, "device_id"), str(d, "name"), str(d, "address"))
	case "/api/join":
		err = a.Join(str(d, "device_id"), str(d, "address"))
	case "/api/leave":
		leaving := true
		if v, ok := d["leaving"]; ok {
			leaving = jsonx.Truthy(v)
		}
		err = a.SetLeaving(leaving)
	case "/api/confirm-recovery":
		err = a.ConfirmRecovery()
	case "/api/recovery-key":
		err = a.SetRecoveryKey(str(d, "key"))
	case "/api/name":
		err = a.SetName(str(d, "name"))
	case "/api/recovery/start":
		err = a.RecoverStart(str(d, "folder"))
	case "/api/recovery/stop":
		err = a.RecoverStop(str(d, "folder"))
	case "/api/recovery/adopt":
		err = a.RecoverAdopt(str(d, "folder"), str(d, "path"), d["copies"])
	case "/api/recovery/retire":
		err = a.Retire(str(d, "device_id"))
	case "/api/setup/finish":
		err = a.FinishSetup()
	case "/api/settings":
		result, err = a.UpdatePrefs(d)
	case "/api/group/found":
		err = a.FoundGroup(str(d, "name"))
	case "/api/backup-now":
		err = a.Backup.RunNow()
	case "/api/invite-code":
		result, err = a.CreateInviteCode(str(d, "name"))
	case "/api/exclude":
		on := true
		if v, ok := d["on"]; ok {
			on = jsonx.Truthy(v)
		}
		err = a.SetExcluded(str(d, "device_id"), on)
	case "/api/remove-self":
		err = a.RemoveSelf()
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
		_, err = a.RTRestore(str(d, "folder"), str(d, "path"), str(d, "tag"))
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
	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: &Server{A: a, Password: password},
		ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, err
	}
	go func() { _ = srv.Serve(ln) }()
	msg := fmt.Sprintf("Web UI on port %d", port)
	if password != "" {
		msg += " (with password)"
	}
	a.Log(msg)
	return srv, nil
}
