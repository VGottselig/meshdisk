package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"0.5.0", "0.4.1", true},
		{"v0.5.0", "0.4.0", true},
		{"0.5.0", "0.5.0", false},
		{"0.5.0", "0.5.0-dev", true},
		{"0.5.0", "0.5-dev", true},
		{"0.5.1", "0.5", true},
		{"0.4.9", "0.5.0", false},
		{"0.10.0", "0.9.3", true},
		{"0.5.0-rc1", "0.5.0", false},
		{"1.0.0", "dev", false},
		{"", "0.4.0", false},
	} {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		w.Write([]byte(`{"tag_name":"v0.6.0","html_url":"https://example.test/r","body":"## 0.6.0\n- new"}`))
	}))
	defer srv.Close()
	var logs []string
	c := New("0.5.0")
	c.API = srv.URL
	c.Log = func(s string) { logs = append(logs, s) }
	info, err := c.Check(context.Background())
	if err != nil || !info.Newer || info.Latest != "0.6.0" || info.URL != "https://example.test/r" ||
		!strings.Contains(info.Notes, "- new") || info.Checked == "" {
		t.Fatalf("info %+v err %v", info, err)
	}
	if ua != "MeshDisk/0.5.0" {
		t.Errorf("user agent %q", ua)
	}
	c.Check(context.Background())
	if len(logs) != 1 { // announced once per version
		t.Errorf("logs %v", logs)
	}

	c.Current = "0.6.0"
	if info, _ := c.Check(context.Background()); info.Newer {
		t.Errorf("same version reported as newer")
	}
}

func TestCheckErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := New("0.5.0")
	c.API = srv.URL
	info, err := c.Check(context.Background())
	if err == nil || info.Error != "no release published yet" || info.Newer {
		t.Fatalf("info %+v err %v", info, err)
	}
}
