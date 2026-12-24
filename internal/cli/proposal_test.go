package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/sys/systest"
)

// proposalEnv is a workspace whose default agent, probe, can be typed into.
type proposalEnv struct {
	t  *testing.T
	ws string
	f  *systest.Fake
}

func newProposalEnv(t *testing.T) *proposalEnv {
	ws, _ := gitWS(t)
	editProject(t, ws, "use = \"local:probe@1\"", "use = \"local:probe@1\"\ndefault = true")
	v := &proposalEnv{t: t, ws: ws, f: fakeHost()}
	v.f.Passthrough = []string{"git"}
	v.f.On([]string{"podman", "image", "inspect", "--format", "{{.Digest}}"}, sys.Result{Stdout: []byte("sha256:aa\n")}, nil)
	return v
}

// agent gives worktree slug's agent a running session with this status.
func (v *proposalEnv) agent(slug, status string) {
	v.t.Helper()
	dir := filepath.Join(v.ws, ".railswitch", "status", slug)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		v.t.Fatal(err)
	}
	writeFile(v.t, filepath.Join(dir, "probe.json"), status)
	ctr := "filial-" + slug + "-agent-probe"
	v.f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}", ctr}, sys.Result{Stdout: []byte("true\n")}, nil)
	v.f.On([]string{"podman", "exec", ctr, "tmux", "-L", "agent", "capture-pane"}, sys.Result{Stdout: []byte("> ready\n")}, nil)
}

func (v *proposalEnv) create(p proposals.Proposal) proposals.Proposal {
	v.t.Helper()
	p, err := proposals.Create(v.ws, p, 0, time.Now())
	if err != nil {
		v.t.Fatal(err)
	}
	return p
}

func (v *proposalEnv) get(id int) proposalRow {
	v.t.Helper()
	code, out, errs := runWith(v.t, v.f, "-C", v.ws, "--json", "proposal", "show", strconv.Itoa(id))
	var p proposalRow
	if code != 0 || json.Unmarshal([]byte(out), &p) != nil {
		v.t.Fatalf("show %d: exit %d %s%s", id, code, out, errs)
	}
	return p
}

func (v *proposalEnv) run(stdin string, args ...string) (int, string, string) {
	v.t.Helper()
	return runStdin(v.t, v.f, stdin, append([]string{"-C", v.ws, "proposal"}, args...)...)
}

// approve approves proposal id by its hash now.
func (v *proposalEnv) approve(id int) (int, string, string) {
	v.t.Helper()
	return v.run("", "approve", strconv.Itoa(id), "--hash", v.get(id).Hash)
}

// typed are the texts pasted into worktree slug's agent.
func (v *proposalEnv) typed(slug string) (out []string) {
	for _, c := range v.f.Calls {
		if strings.HasPrefix(strings.Join(c, " "), "podman exec filial-"+slug+"-agent-probe tmux -L agent set-buffer") {
			out = append(out, c[len(c)-1])
		}
	}
	return out
}

// D275: a new worktree is approved by what was shown, then added and
// started in two runs; the prompt is the text as approved, edited or not.
func TestProposalWorktree(t *testing.T) {
	v := newProposalEnv(t)
	p := v.create(proposals.Proposal{Kind: proposals.Worktree, Branch: "fix-footer", Base: "master", Text: "Fix the footer"})
	if code, _, errs := v.run("", "approve", "1", "--hash", "sha256:other"); code != 1 || !strings.Contains(errs, "changed since it was read") {
		t.Fatalf("another hash: %d %s", code, errs)
	}
	if code, _, errs := v.run("", "run", "1"); code != 1 || !strings.Contains(errs, "waiting, not approved") {
		t.Fatalf("run before approval: %d %s", code, errs)
	}
	edit := `{"branch":"footer-mobile","text":"/fix footer\r\non mobile\r\n"}`
	code, out, errs := v.run(edit, "approve", "1", "--hash", p.Hash(), "--edit")
	if code != 0 || !strings.Contains(out, "next: add its worktree") {
		t.Fatalf("approve: %d %s%s", code, out, errs)
	}
	if code, _, errs := v.approve(1); code != 1 || !strings.Contains(errs, "approved already") {
		t.Errorf("approve twice: %d %s", code, errs)
	}
	if code, out, errs := v.run("", "run", "1"); code != 0 || !strings.Contains(out, "added worktree footer-mobile") {
		t.Fatalf("add: %d %s%s", code, out, errs)
	}
	if got := v.get(1); got.State != "approved" || got.Step != "start" || got.Worktree != "footer-mobile" || got.Started != 0 {
		t.Fatalf("after add: %+v", got)
	}
	v.agent("footer-mobile", `{"v":1,"state":"idle","message":"","ts":1}`)
	if code, out, errs := v.run("", "run", "1"); code != 0 {
		t.Fatalf("start: %d %s%s", code, out, errs)
	}
	if got := v.typed("footer-mobile"); !slices.Equal(got, []string{"/fix footer\non mobile"}) {
		t.Errorf("typed %q", got)
	}
	if got := v.get(1); got.State != "done" || got.Ended == 0 || got.Error != "" {
		t.Errorf("after start: %+v", got)
	}
	if code, _, errs := v.run("", "run", "1"); code != 1 || !strings.Contains(errs, "is done") {
		t.Errorf("run when done: %d %s", code, errs)
	}
}

// D275: what no longer holds at approval keeps the card, with the reason;
// approving again after it is put right goes on.
func TestProposalChecksAgain(t *testing.T) {
	v := newProposalEnv(t)
	pr := func(state string) {
		v.f.On([]string{"gh", "pr", "view", "7"}, sys.Result{Stdout: []byte(`{"title":"T","state":"` + state + `","headRefName":"next","headRefOid":"aa","isCrossRepository":false}`)}, nil)
	}
	for _, c := range []struct {
		name string
		p    proposals.Proposal
		want string
	}{
		{"has a worktree", proposals.Proposal{Kind: proposals.Worktree, Branch: "feat", Text: "x"}, "branch feat has worktree feat already"},
		{"new branch exists", proposals.Proposal{Kind: proposals.Worktree, Branch: "feat2", Base: "master", Text: "x"}, "branch feat2 exists by now"},
		{"branch gone", proposals.Proposal{Kind: proposals.Worktree, Branch: "nowhere", Text: "x"}, "branch nowhere is gone"},
		{"PR merged", proposals.Proposal{Kind: proposals.Worktree, FromPR: 7, Branch: "next2", Text: "x"}, "PR #7 is merged"},
		{"worktree gone", proposals.Proposal{Kind: proposals.Work, Worktree: "gone", Text: "x"}, "worktree gone is gone"},
		{"moved on", proposals.Proposal{Kind: proposals.Work, Worktree: "feat", Text: "B", Answers: "A or B?", Asked: 50}, "has moved on"},
	} {
		pr("MERGED")
		gitIn(t, filepath.Join(v.ws, "worktrees", "master"), "branch", "-f", "feat2")
		v.agent("feat", `{"v":1,"state":"done","message":"Something else?","ts":60}`)
		p := v.create(c.p)
		code, _, errs := v.approve(p.ID)
		got := v.get(p.ID)
		if code != 1 || !strings.Contains(errs, c.want) || got.State != "waiting" || !strings.Contains(got.Error, c.want) {
			t.Errorf("%s: exit %d %s; %+v", c.name, code, errs, got)
		}
		if c.name == "PR merged" {
			pr("OPEN")
			if code, _, errs := v.approve(p.ID); code != 0 {
				t.Errorf("approve again: %d %s", code, errs)
			}
			if got := v.get(p.ID); got.State != "approved" || got.Error != "" {
				t.Errorf("approved again: %+v", got)
			}
		}
	}
	// A text the commands would refuse is refused before anything is looked at.
	p := v.create(proposals.Proposal{Kind: proposals.Worktree, Branch: "new", Base: "master", Text: "ok"})
	for _, edit := range []string{`{"text":""}`, `{"text":"\u001b[2J"}`, `{"text":"` + strings.Repeat("x", 4097) + `"}`, `{"branch":"322"}`, `{"title":"t"}`, `{"slug":"x"}`, `nope`} {
		if code, _, _ := v.run(edit, "approve", strconv.Itoa(p.ID), "--hash", p.Hash(), "--edit"); code != 1 {
			t.Errorf("edit %.20s: exit %d", edit, code)
		}
	}
	if got := v.get(p.ID); got.Text != "ok" || got.State != "waiting" || got.Hash != p.Hash() {
		t.Errorf("a refused edit changed it: %+v", got)
	}
}

// open makes r the request slug's agent has.
func (v *proposalEnv) open(slug string, r requests.Request) {
	v.t.Helper()
	if err := requests.Update(v.ws, slug, func(l *requests.List) error {
		l.Requests = append([]requests.Request{r}, l.Requests...)
		return nil
	}); err != nil {
		v.t.Fatal(err)
	}
}

// D277: work joins the queue of an agent that has a session, an answer is
// typed at once, and an agent that is off is started on the text.
func TestProposalWork(t *testing.T) {
	v := newProposalEnv(t)
	work := func(p proposals.Proposal) proposalRow {
		t.Helper()
		p.Kind, p.Worktree = proposals.Work, "feat"
		p = v.create(p)
		if code, out, errs := v.approve(p.ID); code != 0 {
			t.Fatalf("approve: %d %s%s", code, out, errs)
		}
		if code, out, errs := v.run("", "run", strconv.Itoa(p.ID)); code != 0 {
			t.Fatalf("run: %d %s%s", code, out, errs)
		}
		return v.get(p.ID)
	}
	v.agent("feat", `{"v":1,"state":"working","message":"","ts":60}`)
	if got := work(proposals.Proposal{Text: "then the changelog"}); got.State != "done" {
		t.Errorf("queued: %+v", got)
	}
	q, err := requests.Read(v.ws, "feat")
	if err != nil || len(q.Waiting()) != 1 || q.Requests[0].Text != "then the changelog" || q.Requests[0].Kind != requests.KindWork || len(v.typed("feat")) != 0 {
		t.Errorf("requests %+v %v, typed %q", q, err, v.typed("feat"))
	}
	v.agent("feat", `{"v":1,"state":"done","message":"A or B?","ts":70}`)
	work(proposals.Proposal{Text: "Option B", Answers: "A or B?", Asked: 70})
	if got := v.typed("feat"); !slices.Equal(got, []string{"Option B"}) {
		t.Errorf("answer typed %q", got)
	}
	v.open("feat", requests.Request{ID: "20261224-101502-a3f9", Status: requests.NeedsYou, Reports: true, Judged: 75, Summary: "Which language?"})
	v.agent("feat", `{"v":1,"state":"done","message":"Tell me.","ts":75}`)
	work(proposals.Proposal{Text: "French", Answers: "Which language?", Asked: 75})
	q, err = requests.Read(v.ws, "feat")
	if o := q.Open(); err != nil || o == nil || o.Status != requests.InProgress || o.Summary != "" || !slices.Equal(v.typed("feat"), []string{"Option B", "French"}) {
		t.Errorf("answered a request: %+v %v, typed %q", o, err, v.typed("feat"))
	}
}

// D321: the mark of a proposal is part of what is approved, can be changed
// on the card, and ends on the worktree's request, which the request tool shows.
func TestProposalFollowUp(t *testing.T) {
	v := newProposalEnv(t)
	v.agent("feat", `{"v":1,"state":"working","message":"","ts":60}`)
	v.tool("propose_work", `{"worktree":"feat","text":"one","follow_up":true}`)
	v.tool("propose_work", `{"worktree":"feat","text":"two","follow_up":true}`)
	off := v.last()
	off.FollowUp = false
	if off.Hash() == v.last().Hash() {
		t.Error("the hash doesn't cover the mark")
	}
	for id, edit := range map[int]string{1: `{"text":"one"}`, 2: `{"follow_up":false}`} {
		if code, _, errs := v.run(edit, "approve", strconv.Itoa(id), "--hash", v.get(id).Hash, "--edit"); code != 0 {
			t.Fatalf("approve %d: %s", id, errs)
		}
		if code, _, errs := v.run("", "run", strconv.Itoa(id)); code != 0 {
			t.Fatalf("run %d: %s", id, errs)
		}
	}
	q, err := requests.Read(v.ws, "feat")
	if err != nil || len(q.Requests) != 2 {
		t.Fatal(q, err)
	}
	for _, r := range q.Requests {
		if r.FollowUp != (r.Text == "one") {
			t.Errorf("%q: follow up %v", r.Text, r.FollowUp)
		}
		if text, isErr := v.tool("request", `{"worktree":"feat","id":"`+r.ID+`"}`); isErr || !strings.Contains(text, `"text":"`+r.Text+`"`) {
			t.Errorf("the request tool: %s", text)
		}
	}
	p := v.create(proposals.Proposal{Kind: proposals.Issue, Title: "T"})
	if code, _, errs := v.run(`{"follow_up":true}`, "approve", strconv.Itoa(p.ID), "--hash", p.Hash(), "--edit"); code != 1 || !strings.Contains(errs, "have a follow-up") {
		t.Errorf("an issue: %d %s", code, errs)
	}
}

// D281, D275: an issue is opened once; a run cut short says so and opens
// nothing more until the user approves it again.
func TestProposalIssue(t *testing.T) {
	v := newProposalEnv(t)
	v.f.On([]string{"gh", "api"}, sys.Result{Stdout: []byte(`{"number":43,"html_url":"https://github.com/o/n/issues/43"}`)}, nil)
	opened := func() (n int) {
		for _, c := range v.f.Calls {
			if c[0] == "gh" && c[1] == "api" {
				n++
			}
		}
		return n
	}
	p := v.create(proposals.Proposal{Kind: proposals.Issue, Title: "Footer", Text: "Broken"})
	if code, _, errs := v.approve(p.ID); code != 0 {
		t.Fatal(errs)
	}
	if err := proposals.Update(v.ws, func(f *proposals.File) error { f.Proposals[0].Started = 5; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := v.run("", "cancel", "1"); code != 1 || !strings.Contains(errs, "is running") {
		t.Errorf("cancel while it runs: %d %s", code, errs)
	}
	if code, _, errs := v.run("", "run", "1"); code != 1 || !strings.Contains(errs, "cut short") || opened() != 0 {
		t.Errorf("a run cut short: %d %s, opened %d", code, errs, opened())
	}
	if code, _, errs := v.run("", "run", "1"); code != 1 || !strings.Contains(errs, "approve it again") || opened() != 0 {
		t.Errorf("run after a failure: %d %s", code, errs)
	}
	if code, _, errs := v.approve(1); code != 0 {
		t.Fatal(errs)
	}
	if code, out, errs := v.run("", "run", "1"); code != 0 || !strings.Contains(out, "opened #43") || opened() != 1 {
		t.Errorf("run: %d %s%s", code, out, errs)
	}
	if got := v.get(1); got.State != "done" || got.Number != 43 || got.URL != "https://github.com/o/n/issues/43" {
		t.Errorf("done: %+v", got)
	}
}

func TestProposalLsCancelUsage(t *testing.T) {
	v := newProposalEnv(t)
	if code, out, _ := v.run("", "ls"); code != 0 || strings.Count(out, "\n") != 1 {
		t.Errorf("empty ls: %d %q", code, out)
	}
	v.create(proposals.Proposal{Kind: proposals.Issue, Title: "Bad\x1b[2Jtitle", Text: "x\x1b[2J", Warnings: []string{"w"}})
	code, out, _ := v.run("", "ls")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "new issue: Bad [2Jtitle") {
		t.Errorf("ls: %d %q", code, out)
	}
	if code, out, _ := v.run("", "show", "1"); code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "warning: w") {
		t.Errorf("show: %d %q", code, out)
	}
	code, out, _ = runWith(t, v.f, "-C", v.ws, "--json", "proposal", "ls")
	if want := `{"proposals":[{"id":1,"kind":"issue","state":"waiting","from_issue":0,"from_pr":0,"branch":"","base":"","worktree":"","answers":"","asked":0,"title":"Bad\u001b[2Jtitle"`; code != 0 || !strings.HasPrefix(out, want) || !strings.Contains(out, `"hash":"sha256:`) {
		t.Errorf("ls --json: %d %s", code, out)
	}
	if code, _, errs := v.run("", "cancel", "1"); code != 0 || v.get(1).State != "cancelled" {
		t.Errorf("cancel: %d %s", code, errs)
	}
	if code, _, errs := v.run("", "cancel", "1"); code != 1 || !strings.Contains(errs, "cancelled already") {
		t.Errorf("cancel twice: %d %s", code, errs)
	}
	if code, _, errs := v.approve(1); code != 1 || !strings.Contains(errs, "is cancelled") {
		t.Errorf("approve a cancelled one: %d %s", code, errs)
	}
	for _, args := range [][]string{{}, {"x"}, {"ls", "1"}, {"show"}, {"show", "x"}, {"approve", "1"}, {"run", "0"}} {
		if code, _, _ := v.run("", args...); code != 2 {
			t.Errorf("%q: exit %d; want 2", args, code)
		}
	}
}

// A card shows its whole text (D275): what a browser wouldn't draw, or
// would draw in another order, is refused.
func TestProposalInvisibleText(t *testing.T) {
	for text, ok := range map[string]bool{
		"Fix it 👩\u200d💻 ❤\ufe0f\n\tthen lint": true,
		"Fix it\U000e0072\U000e006d":           false, // tag characters: a model reads them, nobody sees them
		"Fix \u202egnihton":                    false,
		"Fix\u200b it":                         false,
		"Fix it\U000e0162\U000e0163":           false, // variation selectors: 240 of them, enough to spell a text
		"Fix it\u3164":                         false,
		"Fix it\u034f":                         false,
	} {
		for _, p := range []proposals.Proposal{{Kind: proposals.Work, Text: text}, {Kind: proposals.Issue, Title: "x", Text: text}} {
			if err := checkProposalText(p); (err == nil) != ok {
				t.Errorf("%s %q: %v", p.Kind, text, err)
			}
		}
	}
}

// D282: a proposal made from a request takes its files to the worktree, and
// the line that names them follows the text; the orchestrator keeps the
// request while another proposal needs it.
func TestProposalRequest(t *testing.T) {
	v := newProposalEnv(t)
	const id = "20261220-150000-0001"
	queueRequest(t, v.ws, "orchestrator", id)
	if err := attachments.Update(v.ws, "orchestrator", id, func(r *attachments.Record) { r.Status = attachments.Sent }); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		`{"worktree":"feat","text":"x","request":"20261220-150000-0002"}`:                                       "is gone",
		`{"worktree":"feat","text":"x","request":"../feat"}`:                                                    "is not a request id",
		`{"worktree":"feat","text":"` + strings.Repeat("x", lifecycle.MaxSend-10) + `","request":"` + id + `"}`: "names its request",
	} {
		if text, isErr := v.tool("propose_work", args); !isErr || !strings.Contains(text, want) {
			t.Errorf("%.80s: %q; want %q", args, text, want)
		}
	}
	v.tool("propose_worktree", `{"branch":"fix-footer","prompt":"Fix the footer","request":"`+id+`"}`)
	v.tool("propose_work", `{"worktree":"feat","text":"Then the header","request":"`+id+`"}`)
	first, second := v.get(1), v.get(2)
	if first.Request != id || second.Request != id {
		t.Fatalf("proposals %+v %+v", first, second)
	}
	has := func(slug string) bool {
		_, err := os.Stat(filepath.Join(attachments.Dir(v.ws, slug), id, "1.png"))
		return err == nil
	}
	line := "\n\n[Annotated request " + id + ": 1 annotation, details in ~/attachments/" + id + "/request.md]"
	do := func(verb func() (int, string, string)) {
		t.Helper()
		if code, out, errs := verb(); code != 0 {
			t.Fatalf("exit %d %s%s", code, out, errs)
		}
	}
	for _, slug := range []string{"fix-footer", "feat"} {
		v.f.On([]string{"podman", "container", "inspect", "--format", "{{range .Mounts}}{{.Destination}}\n{{end}}", "filial-" + slug + "-agent-probe"}, sys.Result{Stdout: []byte("/home/appuser/attachments\n")}, nil)
	}
	do(func() (int, string, string) { return v.approve(1) })
	do(func() (int, string, string) { return v.run("", "run", "1") })
	v.agent("fix-footer", `{"v":1,"state":"idle","message":"","ts":1}`)
	do(func() (int, string, string) { return v.run("", "run", "1") })
	if got := v.typed("fix-footer"); !slices.Equal(got, []string{"Fix the footer" + line}) {
		t.Errorf("typed %q", got)
	}
	if !has("fix-footer") || !has("orchestrator") {
		t.Error("the first approval: want the files in both")
	}
	v.agent("feat", `{"v":1,"state":"working","message":"","ts":1}`)
	do(func() (int, string, string) { return v.approve(2) })
	do(func() (int, string, string) { return v.run("", "run", "2") })
	q, err := requests.Read(v.ws, "feat")
	if err != nil || len(q.Waiting()) != 1 || q.Requests[0].Files != id || q.Requests[0].Text != "Then the header" {
		t.Errorf("feat's requests: %+v %v", q, err)
	}
	if r, err := attachments.Get(v.ws, "feat", id); err != nil || r.Status != attachments.Queued {
		t.Errorf("feat's request: %+v %v", r, err)
	}
	if !has("feat") || has("orchestrator") {
		t.Error("the last approval: want the files moved")
	}
}
