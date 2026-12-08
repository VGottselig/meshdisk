package agent

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/model"
)

func captureLog(t *testing.T, f func()) string {
	t.Helper()
	r, w, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = w
	f()
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestLogMembers(t *testing.T) {
	a := &Agent{Me: "ME"}
	nodes := model.Nodes{"ME": {Name: "me"}, "B": {Name: "bernd"}}
	if out := captureLog(t, func() { a.logMembers(nodes) }); out != "" {
		t.Fatal("first cycle must only record:", out)
	}
	nodes["V"] = model.Node{Name: "visitor"}
	if out := captureLog(t, func() { a.logMembers(nodes) }); !strings.Contains(out, "visitor (") ||
		!strings.Contains(out, "joined the group – now 3 devices") {
		t.Fatal(out)
	}
	delete(nodes, "V")
	if out := captureLog(t, func() { a.logMembers(nodes) }); !strings.Contains(out, "visitor (") ||
		!strings.Contains(out, "left the group – now 2 devices") {
		t.Fatal(out)
	}
	if out := captureLog(t, func() { a.logMembers(nodes) }); out != "" {
		t.Fatal("no change, no line:", out)
	}
}
