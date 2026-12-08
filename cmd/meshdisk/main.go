// MeshDisk: backup and sync among friends – one program with Syncthing (transfer) and its own
// web UI.
package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/vgottselig/meshdisk/internal/agent"
	"github.com/vgottselig/meshdisk/internal/app"
	"github.com/vgottselig/meshdisk/internal/config"
	"github.com/vgottselig/meshdisk/internal/mesh"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/placement"
	"github.com/vgottselig/meshdisk/internal/syncthing"
	"github.com/vgottselig/meshdisk/internal/version"
	"github.com/vgottselig/meshdisk/internal/web"
)

const usage = "Commands: run | id | join <id|code> [address] | invite <id> <name> [address] " +
	"| leave | status | key [confirm] | health | version | api GET|POST <path> [json]"

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "version" {
		fmt.Println(version.Version)
		return
	}
	if cmd == "health" {
		os.Exit(health())
	}
	s, err := config.FromEnv()
	if err != nil {
		fail(err)
	}
	switch cmd {
	case "run":
		run(s)
	case "id":
		id, err := syncthing.New(s.StURL, s.StAPIKey).MyID()
		if err != nil {
			fail(err)
		}
		fmt.Println(id)
	case "join":
		need(args, 1)
		fail(cliAgent(s).Join(args[0], opt(args, 1)))
	case "invite":
		need(args, 2)
		fail(cliAgent(s).Invite(args[0], args[1], opt(args, 2)))
	case "leave":
		fail(cliAgent(s).Leave())
	case "status":
		status(s)
	case "api": // live demo build: setup from inside the container (web.AdminAddr)
		need(args, 2)
		os.Exit(adminAPI(args[0], args[1], opt(args, 2)))
	case "key":
		if s.KeyMissing {
			fail(errors.New("The stored recovery key cannot be read - please enter it in the web UI"))
		}
		fmt.Println(s.RecoveryKey)
		if opt(args, 0) == "confirm" {
			sec := s.ReadSecrets()
			t := true
			sec.RecoveryConfirmed = &t
			if err := s.SaveSecrets(sec); err != nil {
				fail(err)
			}
			fmt.Println("Confirmed as saved.")
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func need(args []string, n int) {
	if len(args) < n {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func opt(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

func cliAgent(s *config.Settings) *agent.Agent {
	a := agent.New(s)
	id, err := a.ST.MyID()
	if err != nil {
		fail(err)
	}
	a.Me = id
	return a
}

// health: check for Docker (web UI responds and the agent is ready).
func health() int {
	port := os.Getenv("MESHDISK_GUI_PORT")
	if port == "" {
		port = "22080"
	}
	c := http.Client{Timeout: 4 * time.Second}
	r, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		return 1
	}
	return 0
}

func run(s *config.Settings) {
	a, err := app.Start(s)
	if err != nil {
		fail(err)
	}
	a.Loop()
}

func status(s *config.Settings) {
	m := mesh.New(s.MeshDir(), nil, nil)
	group, nodes := m.ReadGroup(), m.ReadNodes()
	now := model.Now()
	pl := placement.Compute(nodes, group, now)
	name := func(id string) string {
		if n, ok := nodes[id]; ok && n.Name != "" {
			return n.Name
		}
		return model.Short(id)
	}
	fmt.Printf("Group '%s', %d nodes, default copies: %d\n", group.Name, len(nodes), group.Replicas)
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return nodes[ids[i]].Name < nodes[ids[j]].Name })
	for _, id := range ids {
		n := nodes[id]
		fmt.Printf("  %-10s %-8s hb=%s offered=%gGB folders=%d holds=%d\n", name(id),
			placement.NodeState(n, now, group), n.Heartbeat, n.OfferedGB, len(n.Repos), len(n.Holding))
	}
	fmt.Println("Placement:")
	fids := make([]string, 0, len(pl.Targets))
	for f := range pl.Targets {
		fids = append(fids, f)
	}
	sort.Strings(fids)
	for _, f := range fids {
		repo := nodes[pl.Owners[f]].Repos[f]
		parts := ""
		for i, t := range pl.Targets[f] {
			if i > 0 {
				parts += ", "
			}
			parts += fmt.Sprintf("%s(%.0f%%)", name(t), repo.Replicas[t].Pct)
		}
		if parts == "" {
			parts = "-"
		}
		fmt.Printf("  %-28s %dx -> %s\n", f, repo.Copies, parts)
	}
	for _, w := range pl.Warnings {
		fmt.Println("WARN", w)
	}
}

// adminAPI: one request to the unrestricted setup API of the running agent (live demo build),
// e.g. "meshdisk api POST name '{"name":"anna_MD"}'". Prints the answer; exit code 1 on errors.
func adminAPI(method, path, body string) int {
	req, err := http.NewRequest(strings.ToUpper(method), "http://"+web.AdminAddr+"/api/"+strings.TrimPrefix(path, "/"),
		strings.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	fmt.Println(strings.TrimSpace(string(out)))
	if resp.StatusCode >= 300 {
		return 1
	}
	return 0
}
