package heal

import (
	"reflect"
	"strings"
	"testing"

	"github.com/vgottselig/meshdisk/internal/jsonx"
	"github.com/vgottselig/meshdisk/internal/model"
)

type fakeST struct {
	pullErrors map[string]int
	calls      [][2]any
}

func (f *fakeST) FolderStatus(id string) (jsonx.Map, error) {
	return jsonx.Map{"pullErrors": f.pullErrors[id]}, nil
}
func (f *fakeST) FolderErrors(id string) ([]jsonx.Map, error) {
	if f.pullErrors[id] > 0 {
		return []jsonx.Map{{"error": "pull: no such file"}}, nil
	}
	return nil, nil
}
func (f *fakeST) PatchFolder(id string, c jsonx.Map) error {
	f.calls = append(f.calls, [2]any{id, c["paused"]})
	return nil
}

var folders = map[string]jsonx.Map{
	"md-repo-x":     {"type": "receiveencrypted"},
	"md-repo-own":   {"type": "sendonly"},
	"meshdisk-mesh": {"type": "sendreceive"},
}

type rig struct {
	off string
	t   float64
	st  *fakeST
	h   *Healer
	log []string
}

func newRig() *rig {
	r := &rig{st: &fakeST{pullErrors: map[string]int{}}}
	r.h = New(90, 600)
	r.h.Clock = func() float64 { return r.t }
	r.h.Sleep = func(float64) {}
	return r
}

func (r *rig) at(t float64) []string {
	r.t = t
	return r.h.Check(r.st, folders, func(s string) { r.log = append(r.log, s) }, nil, nil, nil, nil)
}

func TestHealsOnlyAfterErrorsPersist(t *testing.T) {
	r := newRig()
	r.st.pullErrors["md-repo-x"] = 2
	if r.at(0) != nil || r.at(60) != nil {
		t.Fatal("too early")
	}
	if got := r.at(100); !reflect.DeepEqual(got, []string{"md-repo-x"}) {
		t.Fatal(got)
	}
	if !reflect.DeepEqual(r.st.calls, [][2]any{{"md-repo-x", true}, {"md-repo-x", false}}) {
		t.Fatal(r.st.calls)
	}
}

func TestHealsRecoveryDownload(t *testing.T) {
	r := newRig()
	f := map[string]jsonx.Map{"md-repo-old": {"type": "receiveonly"}}
	r.st.pullErrors["md-repo-old"] = 1
	r.h.Check(r.st, f, func(string) {}, nil, nil, nil, nil)
	r.t = 100
	if got := r.h.Check(r.st, f, func(string) {}, nil, nil, nil, nil); !reflect.DeepEqual(got, []string{"md-repo-old"}) {
		t.Fatal(got)
	}
}

func TestTransientErrorsIgnored(t *testing.T) {
	r := newRig()
	r.st.pullErrors["md-repo-x"] = 1
	r.at(0)
	r.st.pullErrors["md-repo-x"] = 0
	r.at(50)
	r.st.pullErrors["md-repo-x"] = 1
	if got := r.at(100); got != nil { // counter restarted
		t.Fatal(got)
	}
}

func TestCooldown(t *testing.T) {
	r := newRig()
	r.st.pullErrors["md-repo-x"] = 1
	r.at(0)
	r.at(100)
	r.at(200)
	if got := r.at(400); got != nil { // still in cooldown
		t.Fatal(got)
	}
	if got := r.at(800); !reflect.DeepEqual(got, []string{"md-repo-x"}) {
		t.Fatal(got)
	}
}

func TestOwnRepoErrorsNotRestarted(t *testing.T) {
	r := newRig()
	r.st.pullErrors["md-repo-own"] = 5
	r.at(0)
	if got := r.at(1000); got != nil || len(r.st.calls) != 0 {
		t.Fatal(got, r.st.calls)
	}
}

func TestMeshPullErrorsRestartMesh(t *testing.T) {
	r := newRig()
	r.st.pullErrors["meshdisk-mesh"] = 1
	r.at(0)
	if got := r.at(100); !reflect.DeepEqual(got, []string{"meshdisk-mesh"}) {
		t.Fatal(got)
	}
}

var ownerNodes = model.Nodes{
	"ID-B": {ID: "ID-B", Name: "bernd", Holding: map[string]model.Holding{"md-repo-own": {}}},
	"ID-C": {ID: "ID-C", Name: "carla", Holding: map[string]model.Holding{}},
}

func (r *rig) owner(t float64, reps map[string]model.Replica) []string {
	r.t = t
	return r.h.Check(r.st, folders, func(s string) { r.log = append(r.log, s) },
		map[string]map[string]model.Replica{"md-repo-own": reps}, ownerNodes, r.connected(), nil)
}

// connected: all but r.off.
func (r *rig) connected() map[string]bool {
	return map[string]bool{"ID-B": r.off != "ID-B", "ID-C": r.off != "ID-C"}
}

// A holder that is off must not use up the restart its replacement needs.
func TestOfflineHolderDoesNotBlockRestartForAnother(t *testing.T) {
	r := newRig()
	r.off = "ID-B"
	reps := map[string]model.Replica{"ID-B": {}}
	r.owner(0, reps)
	if got := r.owner(100, reps); got != nil {
		t.Fatal("restarted for a device that is off", got)
	}
	ownerNodes["ID-C"].Holding["md-repo-own"] = model.Holding{} // carla takes over
	defer delete(ownerNodes["ID-C"].Holding, "md-repo-own")
	reps["ID-C"] = model.Replica{}
	r.owner(200, reps)
	if got := r.owner(300, reps); !reflect.DeepEqual(got, []string{"md-repo-own"}) ||
		strings.Contains(r.log[len(r.log)-1], "bernd") {
		t.Fatal(got, r.log)
	}
}

func TestNotSharingButHoldingIsHealed(t *testing.T) {
	r := newRig()
	reps := map[string]model.Replica{"ID-B": {Pct: 0, Valid: false}}
	if r.owner(0, reps) != nil {
		t.Fatal("too early")
	}
	if got := r.owner(100, reps); !reflect.DeepEqual(got, []string{"md-repo-own"}) ||
		!strings.Contains(r.log[len(r.log)-1], "bernd") {
		t.Fatal(got, r.log)
	}
}

func TestNotSharingButNotYetHoldingIsWaiting(t *testing.T) {
	r := newRig()
	reps := map[string]model.Replica{"ID-C": {Pct: 0, Valid: false}} // carla does not have it yet
	r.owner(0, reps)
	if got := r.owner(1000, reps); got != nil {
		t.Fatal(got)
	}
}

func TestStaleConnectedPeerRestartsMesh(t *testing.T) {
	r := newRig()
	log := func(s string) { r.log = append(r.log, s) }
	if got := r.h.Check(r.st, folders, log, nil, nil, nil, []string{"dora"}); got != nil {
		t.Fatal(got)
	}
	r.t = 100
	got := r.h.Check(r.st, folders, log, nil, nil, nil, []string{"dora"})
	if !reflect.DeepEqual(got, []string{"meshdisk-mesh"}) || !strings.Contains(r.log[len(r.log)-1], "dora") {
		t.Fatal(got, r.log)
	}
}
