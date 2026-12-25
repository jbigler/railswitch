package lifecycle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// D321, D322: a marked request that is done or stuck goes to a free
// orchestrator as one request of railswitch's own words; each hold keeps it
// back, and nothing is told twice.
func TestFollowUp(t *testing.T) {
	old := settle
	t.Cleanup(func() { settle = old })
	settle.Every, settle.Max = time.Millisecond, time.Second
	e, _ := overviewEnv(t, func(string, string) string { return "active/running" })
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	ws := e.l.WS.Root
	now := time.Now()
	status := func(slug, agent, state string, ts int64) {
		t.Helper()
		dir := filepath.Join(ws, ".railswitch", "status", slug)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, agent+".json"), fmt.Appendf(nil, `{"v":1,"state":%q,"message":"","ts":%d}`, state, ts), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	change := func(slug string, fn func(*requests.List)) {
		t.Helper()
		if err := requests.Update(ws, slug, func(l *requests.List) error { fn(l); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	get := func(slug, id string) requests.Request {
		t.Helper()
		l, err := requests.Read(ws, slug)
		if err != nil || l.Find(id) == nil {
			t.Fatal(slug, id, err)
		}
		return *l.Find(id)
	}
	typed := func(ago time.Duration) {
		e.f.On([]string{"podman", "exec", orchCtr, "tmux", "-L", "agent", "list-clients"}, sys.Result{Stdout: fmt.Appendf(nil, "%d\n%d\n", now.Add(-time.Hour).Unix(), now.Add(-ago).Unix())}, nil)
	}
	running := func(names ...string) {
		e.f.On([]string{"podman", "ps"}, sys.Result{Stdout: []byte(psJSON(names...))}, nil)
		e.f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}", orchCtr}, sys.Result{Stdout: []byte("false\n")}, nil)
		for _, n := range names {
			e.agentRunning(n)
		}
	}
	// hold is what the overview says of the follow-up, "none" without one;
	// whether agent request next would go must say the same.
	hold := func() string {
		t.Helper()
		ov, err := e.l.Overview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		f := ov.Orchestrator.Requests.FollowUp
		if f == nil {
			return "none"
		}
		if ov.Orchestrator.Requests.Next != (f.Hold == "") {
			t.Errorf("next %v while it holds for %q", ov.Orchestrator.Requests.Next, f.Hold)
		}
		return f.Hold
	}
	sent := func() (texts []string) {
		for _, c := range e.f.Calls {
			if j := joined(c); strings.HasPrefix(j, "podman exec "+orchCtr+" tmux -L agent set-buffer") {
				texts = append(texts, c[len(c)-1])
			}
		}
		return texts
	}
	want := func(name, hint string) {
		t.Helper()
		if got := hold(); !strings.Contains(got, hint) {
			t.Fatalf("%s: holds for %q; want %q", name, got, hint)
		}
		if r, why, err := e.l.RequestNext(ctx, "orchestrator", nil); err != nil || r != nil || hint != "none" && !strings.Contains(why, hint) {
			t.Fatalf("%s: %+v %q %v; want %q", name, r, why, err, hint)
		}
	}

	const done, asks, plain, gone = "20261224-101502-0001", "20261224-101502-0002", "20261224-101502-0003", "20261224-101502-0004"
	long := now.Add(-time.Hour)
	running(orchCtr, probeCtr)
	e.f.On([]string{"podman", "exec", orchCtr, "tmux", "-L", "agent", "capture-pane"}, sys.Result{Stdout: []byte("> ready\n")}, nil)
	status("orchestrator", "claude", "idle", long.Unix())
	status("feat", "probe", "done", long.Unix())
	typed(time.Hour)

	change("feat", func(l *requests.List) {
		l.Requests = []requests.Request{
			{ID: plain, Status: requests.Done, Ended: long.UnixMilli()},
			{ID: gone, Status: requests.InProgress, FollowUp: true},
		}
		if err := l.Close(gone, requests.Cancelled, 0); err != nil {
			t.Fatal(err)
		}
	})
	want("not marked, and cancelled", "none")
	change("feat", func(l *requests.List) {
		l.Requests = append(l.Requests,
			requests.Request{ID: done, Status: requests.Done, FollowUp: true, Ended: now.UnixMilli(), Summary: "HOSTILE"},
			requests.Request{ID: asks, Status: requests.NeedsYou, FollowUp: true, Judged: long.Unix(), Summary: "HOSTILE"})
	})
	change("feat", func(l *requests.List) { l.Find(asks).Judged = now.Unix() })
	status("feat", "probe", "done", now.Unix())
	want("a minute for others", "until ")
	change("feat", func(l *requests.List) { l.Find(done).Ended = long.UnixMilli() })

	change("orchestrator", func(l *requests.List) { l.Paused = true })
	want("paused", "paused")
	change("orchestrator", func(l *requests.List) { l.Paused = false })
	p, err := proposals.Create(ws, proposals.Proposal{Kind: proposals.Issue, Title: "x"}, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	want("a proposal waits", "a proposal waits")
	if err := proposals.Withdraw(ws, p.ID, now); err != nil {
		t.Fatal(err)
	}
	typed(time.Minute)
	want("someone types", "typed")
	typed(3 * time.Minute)
	status("orchestrator", "claude", "working", long.Unix())
	want("at work", "working")
	status("orchestrator", "claude", "idle", long.Unix())
	running(probeCtr)
	want("off", "not running")
	running(orchCtr, probeCtr)
	if len(sent()) != 0 {
		t.Fatalf("typed %q while it held", sent())
	}

	if h := hold(); h != "" {
		t.Fatalf("it still holds: %q", h)
	}
	e.reset()
	r, why, err := e.l.RequestNext(ctx, "orchestrator", nil)
	if err != nil || r == nil {
		t.Fatalf("%q %v", why, err)
	}
	text := "[Follow-up from railswitch: request " + done + " of feat is done; request " + asks + " of feat needs the user. Read these with the request tool, then propose what comes next, or say in one line that nothing is needed.]"
	if got := sent(); len(got) != 1 || got[0] != text {
		t.Fatalf("typed %q\nwant %q", got, text)
	}
	wantInOrder(t, e.calls(), "podman exec "+orchCtr+" tmux -L agent send-keys -t =agent: C-s", "podman exec "+orchCtr+" tmux -L agent set-buffer")
	if f := get("orchestrator", r.ID); f.Kind != requests.KindFollowUp || f.Status != requests.InProgress || f.Sent == 0 {
		t.Errorf("its record %+v", f)
	}
	if d, a := get("feat", done), get("feat", asks); d.FollowUp || d.Told == 0 || !a.FollowUp || a.Told != 0 || a.ToldTurn != now.Unix() {
		t.Errorf("the marks: done %+v\nasks %+v", d, a)
	}
	if h := hold(); h != "none" {
		t.Errorf("told twice: %q", h)
	}

	// It asks again after an answer: once more, 10 minutes after the last. An
	// answer that comes first leaves nothing to tell.
	status("orchestrator", "claude", "idle", now.Add(time.Minute).Unix())
	change("orchestrator", func(l *requests.List) { l.Find(r.ID).Status = requests.Done; l.Free = now.Add(time.Minute).Unix() })
	change("feat", func(l *requests.List) { l.Find(asks).Judged = long.Unix() + 1 })
	status("feat", "probe", "done", long.Unix()+1)
	want("10 minutes apart", "until ")
	status("feat", "probe", "working", now.Unix())
	want("answered in its terminal", "none")

	// D326: a marked worktree's pull request whose checks failed is told once
	// per commit, not while its agent works, and the mark stays. 6 is under 7 in
	// its stack.
	note := func(failed bool, head string) {
		t.Helper()
		c := requests.Checks{PR: 7, Head: head}
		if failed {
			c.Failed = now.UnixMilli()
		}
		if err := requests.NoteChecks(ws, "feat", []requests.Checks{{PR: 6, Head: "low"}, c}); err != nil {
			t.Fatal(err)
		}
	}
	note(true, "aaa")
	status("feat", "probe", "done", long.Unix()+1)
	change("feat", func(l *requests.List) { l.Find(asks).FollowUp = false })
	want("failed, not marked", "none")
	if err := e.l.MarkChecks(ctx, "orchestrator", true); err == nil {
		t.Error("the orchestrator has a pull request to mark")
	}
	if err := e.l.MarkChecks(ctx, "feat", true); err != nil {
		t.Fatal(err)
	}
	want("marked, none failed", "none")
	note(true, "aaa")
	want("a minute for others", "until ")
	change("feat", func(l *requests.List) { l.Checks[1].Failed = long.UnixMilli() })
	note(true, "aaa") // read again: since when it failed stays
	change("orchestrator", func(l *requests.List) { l.Find(r.ID).Sent = long.UnixMilli() })
	status("feat", "probe", "working", now.Unix())
	want("its agent works", "none")
	status("feat", "probe", "done", long.Unix()+1)
	if h := hold(); h != "" {
		t.Fatalf("failed checks hold: %q", h)
	}
	e.reset()
	if r, why, err := e.l.RequestNext(ctx, "orchestrator", nil); err != nil || r == nil {
		t.Fatalf("failed checks: %q %v", why, err)
	}
	text = "[Follow-up from railswitch: checks failed on pull request #7 of feat. Read these with the pull_request tool, then propose what comes next, or say in one line that nothing is needed.]"
	if got := sent(); len(got) != 1 || got[0] != text {
		t.Errorf("typed %q\nwant %q", got, text)
	}
	want("told", "none")
	note(false, "aaa")
	note(true, "aaa")
	want("a re-run of the same commit failed", "none")
	note(true, "bbb")
	if hold() == "none" {
		t.Error("the next commit's failure isn't told")
	}
	note(false, "bbb")
	want("they pass now", "none")
	note(true, "ccc")
	if err := e.l.MarkChecks(ctx, "feat", false); err != nil {
		t.Fatal(err)
	}
	want("unmarked", "none")
}

// D322: what goes in one follow-up is bounded.
func TestFollowUpText(t *testing.T) {
	var told []change
	for i := range followUpMax {
		told = append(told, change{Slug: strings.Repeat("s", 40), ID: fmt.Sprintf("20261224-101502-%04x", i), Status: requests.NoReport})
	}
	if text := followUpText(told); CheckSendText(text) != nil || len(text) > requests.MaxText {
		t.Errorf("%d bytes", len(text))
	}
	told = []change{{Slug: "a", ID: "x", Status: requests.Done}, {Slug: "b", PR: 7}}
	if text := followUpText(told); !strings.Contains(text, "request x of a is done; checks failed on pull request #7 of b. Read these with the request and pull_request tools,") {
		t.Errorf("both: %s", text)
	}
}
