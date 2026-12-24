package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// D159: only a running agent that is idle, or whose turn ended without
// asking anything, takes the next item, once its status is QueueSettle old
// and newer than the last delivery.
func TestQueueHold(t *testing.T) {
	now := time.Unix(1000, 0)
	row := func(state string, ts int64) *AgentRow {
		return &AgentRow{Name: "a", State: state, TS: ts, Running: true}
	}
	asks := row("done", 900)
	asks.Reply = true
	stopped := row("idle", 900)
	stopped.Running = false
	for _, c := range []struct {
		name      string
		a         *AgentRow
		delivered int64
		want      string // "" delivers; else a word of the hold
	}{
		{"idle", row("idle", 900), 0, ""},
		{"turn over", row("done", 900), 0, ""},
		{"asks", asks, 0, "asks you"},
		{"permission", row("permission", 900), 0, "permission"},
		{"question", row("question", 900), 0, "question"},
		{"working", row("working", 900), 0, "working"},
		{"off", row("off", 900), 0, "off"},
		{"stopped", stopped, 0, "not running"},
		{"none", nil, 0, "no agent"},
		{"settling", row("idle", 998), 0, "less than"},
		{"since delivery", row("idle", 900), 901, "not reported"},
		{"reported in the delivery's second", row("done", 901), 901, "not reported"},
		{"reported after delivery", row("done", 902), 901, ""},
	} {
		got := QueueHold(c.a, c.delivered, now)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: hold %q; want %q", c.name, got, c.want)
		}
	}
}

// D300: next types the first waiting request through AgentPrompt; it is open
// until the agent is free again, then done, and the next goes. A failed
// delivery keeps it waiting; a permission prompt and a pause hold.
func TestRequestNext(t *testing.T) {
	old := settle
	t.Cleanup(func() { settle = old })
	settle.Every, settle.Max = time.Millisecond, time.Second
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", "filial-feat-agent-probe.service")
	e.agentRunning(probeCtr)
	e.f.On([]string{"podman", "exec", probeCtr, "tmux", "-L", "agent", "capture-pane"}, sys.Result{Stdout: []byte("> ready\n")}, nil)
	dir := filepath.Join(e.ws, ".railswitch", "status", "feat")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	status := func(state string, ts int64) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "probe.json"), fmt.Appendf(nil, `{"v":1,"state":%q,"message":"","ts":%d}`, state, ts), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sent := func() int { return count(e.calls(), "podman exec "+probeCtr+" tmux -L agent set-buffer") }
	ws := e.l.WS.Root
	list := func() *requests.List {
		t.Helper()
		l, err := requests.Read(ws, "feat")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	change := func(fn func(*requests.List)) {
		t.Helper()
		if err := requests.Update(ws, "feat", func(l *requests.List) error { fn(l); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	held := func(name, want string, n int) {
		t.Helper()
		if r, why, err := e.l.RequestNext(ctx, "feat", nil); err != nil || r != nil || !strings.Contains(why, want) || sent() != n {
			t.Fatalf("%s: %v %q %v, sent %d; want %q and %d", name, r, why, err, sent(), want, n)
		}
	}
	held("empty", "no request waits", 0)
	for _, text := range []string{"first", "/review 7", "third"} {
		if err := e.l.SendRequest(ctx, "feat", NewRequest(requests.KindText, text)); err != nil {
			t.Fatal(err)
		}
	}
	if list().Start {
		t.Error("a running agent is to be started")
	}
	old10 := time.Now().Add(-10 * time.Second).Unix()
	status("idle", old10)
	change(func(l *requests.List) { l.Paused = true })
	held("paused", "paused", 0)
	change(func(l *requests.List) { l.Paused = false })
	lead := func(context.Context) string { return "PR-LEAD" }
	r, why, err := e.l.RequestNext(ctx, "feat", lead)
	if err != nil || r == nil || r.Text != "first" || sent() != 1 {
		t.Fatalf("idle: %+v %q %v, sent %d", r, why, err, sent())
	}
	if !strings.Contains(fmt.Sprint(e.calls()), "-- PR-LEAD\n\nfirst]") {
		t.Error("the lead was not typed before the request")
	}
	if l := list(); l.Open() == nil || l.Open().Text != "first" || l.Open().Sent == 0 || len(l.Waiting()) != 2 || l.Delivered < old10 {
		t.Fatalf("after delivery: %+v", l)
	}
	// the status still is the one delivered on: never typed twice
	held("again", "not reported", 1)
	// D276: a / command comes first in its message, so it gets no lead
	change(func(l *requests.List) { l.Delivered = 0 })
	if _, why, err := e.l.RequestNext(ctx, "feat", lead); err != nil || !strings.Contains(fmt.Sprint(e.calls()), "-- /review 7]") {
		t.Fatalf("a command: %q %v; want it typed alone", why, err)
	}
	if l := list(); l.Requests[0].Status != requests.Done || l.Requests[0].Ended == 0 || l.Open().Text != "/review 7" {
		t.Fatalf("the first is not done: %+v", l)
	}
	status("permission", time.Now().Add(time.Minute).Unix())
	held("permission", "permission", 2)
	// a delivery that fails keeps its request
	e.f.On([]string{"podman", "exec", probeCtr, "tmux", "-L", "agent", "set-buffer"}, sys.Result{ExitCode: 1}, fmt.Errorf("podman: %w (exit 1)", sys.ErrExit))
	change(func(l *requests.List) { l.Delivered = 0 })
	status("done", old10)
	if _, _, err := e.l.RequestNext(ctx, "feat", nil); err == nil {
		t.Fatal("failed delivery: no error")
	}
	if l := list(); l.Open() != nil || len(l.Waiting()) != 1 {
		t.Fatalf("failed delivery: %+v", l)
	}
	// another delivery running: a hold, nothing typed
	unlock, ok, err := requests.TryDeliver(ws, "feat")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	defer unlock()
	held("racing", "another delivery", 3)
}

// D306: a request sent while the agent is off starts it, once; a list that
// only waits doesn't.
func TestRequestStarts(t *testing.T) {
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	ws := e.l.WS.Root
	if err := e.l.SendRequest(ctx, "feat", NewRequest(requests.KindText, "go")); err != nil {
		t.Fatal(err)
	}
	l, err := requests.Read(ws, "feat")
	if err != nil || !l.Start {
		t.Fatalf("%+v %v; want Start", l, err)
	}
	// the start fails here (no unit runs): it was tried, and isn't again
	if r, _, err := e.l.RequestNext(ctx, "feat", nil); err == nil || r != nil {
		t.Fatalf("start: %+v %v; want its error", r, err)
	}
	n := len(e.calls())
	r, why, err := e.l.RequestNext(ctx, "feat", nil)
	if err != nil || r != nil || !strings.Contains(why, "not running") {
		t.Fatalf("second try: %+v %q %v", r, why, err)
	}
	for _, c := range e.calls()[n:] {
		if strings.Contains(fmt.Sprint(c), "systemctl --user start") {
			t.Errorf("started again: %v", c)
		}
	}
	if l, _ = requests.Read(ws, "feat"); len(l.Waiting()) != 1 {
		t.Errorf("the request is gone: %+v", l)
	}
}
