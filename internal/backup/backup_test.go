package backup

import (
	"reflect"
	"testing"
	"time"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
	"github.com/vgottselig/meshdisk/internal/prefs"
)

var P = prefs.Data{Sources: []prefs.Source{{Path: "/sources/x"}}, Schedule: "daily",
	DailyTime: "02:00", EveryHours: 6}

func at(h, m, day int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.UTC) }

func st(t time.Time) State { return State{LastAttempt: model.ISO(t)} }

func TestManualAndNoSources(t *testing.T) {
	p := P
	p.Schedule = "manual"
	if IsDue(p, State{}, at(3, 0, 2)) {
		t.Fatal("manual is due")
	}
	p = P
	p.Sources = nil
	if IsDue(p, State{}, at(3, 0, 2)) {
		t.Fatal("due without folders")
	}
}

func TestDaily(t *testing.T) {
	if !IsDue(P, State{}, at(3, 0, 2)) {
		t.Fatal(1)
	}
	done := st(at(2, 1, 2))
	if IsDue(P, done, at(23, 0, 2)) || !IsDue(P, done, at(2, 5, 3)) {
		t.Fatal(2)
	}
	yesterday := st(at(2, 1, 1))
	if IsDue(P, yesterday, at(1, 0, 2)) || !IsDue(P, yesterday, at(2, 0, 2)) {
		t.Fatal(3)
	}
}

func TestHourly(t *testing.T) {
	p := P
	p.Schedule = "hourly"
	last := at(10, 0, 2)
	if IsDue(p, st(last), last.Add(5*time.Hour)) || !IsDue(p, st(last), last.Add(6*time.Hour)) {
		t.Fatal("hourly")
	}
}

func TestRemovedPaths(t *testing.T) {
	lines := []jsonx.Map{
		{"message_type": "change", "path": "/s/a.txt", "modifier": "-"},
		{"message_type": "change", "path": "/s/dir/", "modifier": "-"},
		{"message_type": "change", "path": "/s/b.txt", "modifier": "M"},
		{"message_type": "statistics"}}
	if got := RemovedPaths(lines); !reflect.DeepEqual(got, []string{"/s/a.txt"}) {
		t.Fatal(got)
	}
}

func TestTS(t *testing.T) {
	if got := TS("2026-12-02T10:45:16.123456789+01:00"); got != "2026-12-02T09:45:16Z" {
		t.Fatal(got)
	}
	if got := TS("2026-12-02T09:45:16.5Z"); got != "2026-12-02T09:45:16Z" {
		t.Fatal(got)
	}
}

func TestArchiveOnly(t *testing.T) {
	p := prefs.Data{Sources: []prefs.Source{{Path: "/a", Mode: prefs.Realtime},
		{Path: "/b", Mode: prefs.Archive}}}
	if got := ArchiveOnly(p).Sources; len(got) != 1 || got[0].Path != "/b" {
		t.Fatal(got)
	}
}
