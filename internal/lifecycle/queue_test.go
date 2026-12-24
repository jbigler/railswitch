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
	held("again", "has request", 1)
	// D276: a / command comes first in its message, so it gets no lead
	change(func(l *requests.List) { l.Delivered = 0 })
	if _, why, err := e.l.RequestNext(ctx, "feat", lead); err != nil || !strings.Contains(fmt.Sprint(e.calls()), "-- /review 7]") {
		t.Fatalf("a command: %q %v; want it typed alone", why, err)
	}
	if l := list(); l.Requests[0].Status != requests.Done || l.Requests[0].Ended == 0 || l.Open().Text != "/review 7" {
		t.Fatalf("the first is not done: %+v", l)
	}
	status("permission", time.Now().Add(time.Minute).Unix())
	held("permission", "has request", 2)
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

// D302: what becomes of the open request when its agent's turn is over.
func TestJudge(t *testing.T) {
	now := time.Unix(1000, 0)
	done := &requests.Report{ID: "r1", State: "done", Summary: "Did it", TS: 890}
	needs := &requests.Report{ID: "r1", State: "needs-you", Summary: "Which?", Suggestions: []string{"A", "B"}, TS: 890}
	open := requests.Request{ID: "r1", Status: requests.InProgress, Reports: true}
	asked := requests.Request{ID: "r1", Status: requests.NeedsYou, Reports: true, Judged: 880, Summary: "Which?", Suggestions: []string{"A"}}
	quiet := requests.Request{ID: "r1", Status: requests.NoReport, Reports: true, Judged: 900}
	plain := requests.Request{ID: "r1", Status: requests.InProgress}
	a := func(state string, ts int64, rep *requests.Report) *AgentRow {
		return &AgentRow{Name: "a", Running: true, State: state, TS: ts, Message: "last  words\x1b[2J", report: rep}
	}
	asks := a("done", 900, done)
	asks.Reply = true
	stopped := a("working", 900, done)
	stopped.Running = false
	other, old := *done, *done
	other.ID, old.TS = "r2", 880
	for _, c := range []struct {
		name    string
		r       requests.Request
		a       *AgentRow
		want    string // "" for nothing yet
		summary string
	}{
		{"working", open, a("working", 900, done), "", ""},
		{"permission", open, a("permission", 900, nil), "", ""},
		{"settling", open, a("done", 998, done), "", ""},
		{"no agent", open, nil, "", ""},
		{"done", open, a("done", 900, done), requests.Done, "Did it"},
		{"done, with a question at the end", open, asks, requests.Done, "Did it"},
		{"needs you", open, a("done", 900, needs), requests.NeedsYou, "Which?"},
		{"nothing", open, a("done", 900, nil), requests.NoReport, "last words [2J"},
		{"on another", open, a("done", 900, &other), requests.NoReport, "last words [2J"},
		{"stopped", open, stopped, requests.NoReport, "The agent stopped."},
		{"left its session", open, a("off", 900, nil), requests.NoReport, "The agent stopped."},
		{"no status file", open, a("off", 0, nil), "", ""},
		{"the same turn", quiet, a("done", 900, done), "", ""},
		{"stopped later", quiet, stopped, "", ""},
		{"a new turn, the old report", asked, a("done", 900, &old), requests.NoReport, "last words [2J"},
		{"a new turn, a new report", asked, a("done", 900, done), requests.Done, "Did it"},
		{"stopped after asking", asked, stopped, requests.NoReport, "The agent stopped after it asked: Which?"},
		{"no report wanted", plain, a("idle", 900, nil), requests.Done, ""},
		{"no report wanted, asks", plain, asks, "", ""},
	} {
		r, ok := judge(&requests.List{Delivered: 800, Requests: []requests.Request{c.r}}, c.a, now)
		if ok != (c.want != "") || ok && (r.Status != c.want || r.Summary != c.summary || r.Finished() != (r.Ended != 0) || (r.Suggestions != nil) != (c.name == "needs you")) {
			t.Errorf("%s: %v %+v; want %q %q", c.name, ok, r, c.want, c.summary)
		}
	}
	// what the user typed in the terminal puts it to work again
	if r := RequestShown(asked, a("working", 900, nil)); r.Status != requests.InProgress || r.Suggestions != nil {
		t.Errorf("shown at work: %+v", r)
	}
	if r := RequestShown(asked, a("done", 880, nil)); r.Status != requests.NeedsYou {
		t.Errorf("shown waiting: %+v", r)
	}
}

// D301, D303: a request that asks for a report, its answer, and what ends it.
func TestAnswerAndClose(t *testing.T) {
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
	e.f.On([]string{"podman", "container", "inspect", "--format", "{{range .Mounts}}{{.Destination}}\n{{end}}", probeCtr}, sys.Result{Stdout: []byte("/usr/local/bin/railswitch-report\n")}, nil)
	ws := e.l.WS.Root
	dir := filepath.Join(ws, ".railswitch", "status", "feat")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, format string, args ...any) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), fmt.Appendf(nil, format, args...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().Add(-time.Hour).Unix()
	status := func(state string, ts int64) {
		write("probe.json", `{"v":1,"state":%q,"message":"m","ts":%d}`, state, base+ts)
	}
	list := func() *requests.List {
		t.Helper()
		l, err := requests.Read(ws, "feat")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	openID := func() string {
		data, _ := os.ReadFile(filepath.Join(ws, ".railswitch", "attachments", "feat", "open.json"))
		return string(data)
	}
	typed := func(text string) bool { return strings.Contains(fmt.Sprint(e.calls()), "-- "+text) }
	next := func() {
		t.Helper()
		if _, _, err := e.l.RequestNext(ctx, "feat", nil); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	send := func(text string) string {
		t.Helper()
		r := NewRequest(requests.KindText, text)
		must(e.l.SendRequest(ctx, "feat", r))
		return r.ID
	}
	one, two := send("first"), send("second")
	status("idle", 1)
	next()
	if !typed("first\n\n[Request "+one+". When it is finished") || openID() != `{"id":"`+one+`"}` {
		t.Fatalf("not asked to report: %s %v", openID(), e.calls())
	}
	must(requests.Update(ws, "feat", func(l *requests.List) error { l.Delivered = base + 1; return nil }))
	if err := e.l.AnswerRequest(ctx, "feat", one, "yes"); err == nil {
		t.Error("answered one in progress")
	}
	write("probe.report.json", `{"v":1,"id":%q,"state":"needs-you","summary":"Which?","suggestions":["French"],"ts":%d}`, one, base+5)
	status("done", 6)
	next()
	if r := list().Open(); r == nil || r.Status != requests.NeedsYou || r.Suggestions[0] != "French" {
		t.Fatalf("needs you: %+v", list())
	}
	must(e.l.AnswerRequest(ctx, "feat", one, "French"))
	if r := list().Open(); !typed("French") || r.Status != requests.InProgress || r.Suggestions != nil {
		t.Fatalf("answered: %+v", r)
	}
	next() // the same status: still at it
	if r := list().Open(); r.Status != requests.InProgress {
		t.Fatalf("judged twice: %+v", r)
	}
	status("done", 9) // no new report
	next()
	if r := list().Open(); r.Status != requests.NoReport || r.Summary != "m" {
		t.Fatalf("no report: %+v", r)
	}
	status("done", 12) // it went on by itself
	if err := e.l.AnswerRequest(ctx, "feat", one, "yes"); err == nil {
		t.Error("answered an agent that went on")
	}
	again, err := e.l.SendAgain(ctx, "feat", one)
	must(err)
	if l := list(); l.Find(one).Status != requests.Cancelled || l.Waiting()[0].ID != again.ID || l.Waiting()[1].ID != two {
		t.Fatalf("again: %+v", l)
	}
	next()
	if list().Open().ID != again.ID {
		t.Fatalf("the copy did not go: %+v", list())
	}
	// working, and its package names no key: only its terminal stops it
	status("working", 20)
	if err := e.l.CancelRequest(ctx, "feat", again.ID); err == nil || !strings.Contains(err.Error(), "can't stop") {
		t.Fatalf("cancel without a key: %v", err)
	}
	must(e.l.FinishRequest(ctx, "feat", again.ID))
	if l := list(); l.Open() != nil || l.Free == base+20 || openID() != `{"id":""}` {
		t.Fatalf("done: %+v %s", l, openID())
	}
	next()
	if list().Open() != nil {
		t.Fatal("the next went to a working agent")
	}
	// with a key: pressed until the screen is still, then the box is emptied
	manifest := filepath.Join(ws, "agents", "probe", "agent.toml")
	data, err := os.ReadFile(manifest)
	must(err)
	must(os.WriteFile(manifest, append(data, "\n[session]\ninterrupt = \"Escape\"\nclear = \"C-c\"\n"...), 0o600))
	e.editProject(t, func(s string) string { return s }) // accept and load it
	status("done", 30)
	must(requests.Update(ws, "feat", func(l *requests.List) error { l.Delivered = base + 21; return nil }))
	next()
	status("permission", 40)
	must(e.l.CancelRequest(ctx, "feat", two))
	keys := []string{}
	for _, c := range e.calls() {
		if s := fmt.Sprint(c); strings.Contains(s, "send-keys") && !strings.Contains(s, "Enter") {
			keys = append(keys, s[strings.LastIndex(s, " ")+1:len(s)-1])
		}
	}
	if l := list(); l.Find(two).Status != requests.Cancelled || l.Free != base+40 || fmt.Sprint(keys) != "[Escape C-c]" {
		t.Fatalf("cancelled: %+v, keys %q", l, keys)
	}
	send("third") // the stale status holds nothing
	next()
	if r := list().Open(); r == nil || r.Text != "third" {
		t.Fatalf("the next did not go: %+v", list())
	}
}

// The overview says when agent request next would move the requests on.
func TestRequestsDue(t *testing.T) {
	now := time.Unix(1000, 0)
	row := func(running bool, state string, ts int64, reply bool) *AgentRow {
		return &AgentRow{Name: "a", Running: running, State: state, TS: ts, Reply: reply}
	}
	wait := []requests.Request{{ID: "r1", Status: requests.Waiting}}
	at := []requests.Request{{ID: "r0", Status: requests.InProgress, Reports: true}}
	for _, c := range []struct {
		name string
		l    requests.List
		a    *AgentRow
		want bool
	}{
		{"none waits", requests.List{}, row(true, "idle", 900, false), false},
		{"free", requests.List{Requests: wait}, row(true, "idle", 900, false), true},
		{"paused", requests.List{Requests: wait, Paused: true}, row(true, "idle", 900, false), false},
		{"works", requests.List{Requests: wait}, row(true, "working", 900, false), false},
		{"asks", requests.List{Requests: wait}, row(true, "done", 900, true), false},
		{"asks, but reported done", requests.List{Requests: wait, Free: 900}, row(true, "done", 900, true), true},
		{"interrupted", requests.List{Requests: wait, Free: 900}, row(true, "working", 900, false), true},
		{"works again since", requests.List{Requests: wait, Free: 900}, row(true, "working", 950, false), false},
		{"off", requests.List{Requests: wait}, row(false, "off", 900, false), false},
		{"off, one sent since", requests.List{Requests: wait, Start: true}, row(false, "off", 900, false), true},
		{"open, its turn over", requests.List{Requests: at}, row(true, "done", 900, false), true},
		{"open, at work", requests.List{Requests: at}, row(true, "working", 900, false), false},
		{"no agent", requests.List{Requests: wait, Start: true}, nil, false},
	} {
		if got := RequestsDue(&c.l, c.a, now); got != c.want {
			t.Errorf("%s: %t", c.name, got)
		}
	}
}
