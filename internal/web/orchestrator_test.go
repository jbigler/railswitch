package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/jobs"
)

// orchFixture is ftest with an orchestrator and these proposals in its
// overview (JSON), and ls as its `proposal ls`.
func orchFixture(t *testing.T, steps, ls string) *fixture {
	t.Helper()
	f := newFixture(t)
	f.orch(steps)
	f.cli.set("--json -C /ws/ftest proposal ls", `{"proposals":[`+ls+`]}`)
	return f
}

func (f *fixture) orch(steps string) {
	ov := ftestOverview("jb/b", "up", agentJSON("idle", "", false))
	f.cli.set("--json -C /ws/ftest overview", strings.TrimSuffix(ov, "}")+
		`,"orchestrator":{"agent":"bot","running":true,"tools":false,"state":"idle"},"proposals":[`+steps+`]}`)
}

const (
	cardNew = `{"id":1,"kind":"worktree","state":"waiting","branch":"fix-<b>","base":"main","text":"\nFix the footer","warnings":["From a fork"],"hash":"sha256:h1"}`
	cardAsk = `{"id":2,"kind":"work","state":"approved","worktree":"b","answers":"A or B?","text":"B","step":"send","approved":5,"error":"the agent has moved on","hash":"sha256:h2"}`
	cardRun = `{"id":3,"kind":"worktree","state":"approved","branch":"c","worktree":"c","text":"Go","step":"start","approved":5,"started":6,"hash":"sha256:h3"}`
	cardEnd = `{"id":4,"kind":"issue","state":"done","title":"Slow login","text":"x","number":12,"url":"https://github.com/o/r/issues/12","ended":7,"hash":"sha256:h4"}`
)

// D307: a worktree's request that needs the user has a card with the Requests
// tab's buttons, run at once, so that a refusal shows on it.
func TestOrchestratorAsks(t *testing.T) {
	f := orchFixture(t, "", "")
	ov := strings.TrimSuffix(ftestOverview("jb/b", "up", agentJSON("done", "", false)), "}") +
		`,"orchestrator":{"agent":"bot","running":true,"tools":true,"state":"idle"},"proposals":[]}`
	const id = "20261224-101502-a3f9"
	f.cli.set("--json -C /ws/ftest overview", strings.Replace(ov, `"slug":"b",`,
		`"slug":"b","requests":{"waiting":0,"open":{"id":"`+id+`","status":"needs_you","text":"Greet in <b>\nx","summary":"Which language?","suggestions":["French","It's Spanish"],"reports":true,"judged":75}},`, 1))
	page := f.do(req("GET", "/p/ftest/orchestrator", nil)).Body.String()
	for _, want := range []string{
		`Needs you: <a href="/p/ftest/b">b</a>`, "Greet in &lt;b&gt;<", "Which language?", `data-id="b ` + id + ` 75"`,
		`name="text" value="It&#39;s Spanish" formaction="/p/ftest/orchestrator/request/b/answer"`, `class="muted orch-none" hidden`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, "/request/b/again") {
		t.Error("Send again on a request with a report")
	}
	post := func(verb string, form url.Values) int {
		r := req("POST", "/p/ftest/orchestrator/request/b/"+verb, form)
		r.Header.Set("Accept", "application/json")
		return f.do(r).Code
	}
	key := "-C /ws/ftest -w b agent request "
	f.cli.set(key+"answer "+id, "")
	f.cli.set(key+"done "+id, "")
	if c := post("answer", url.Values{"id": {id}, "text": {"French", ""}}); c != 204 || !slices.ContainsFunc(f.cli.stdins, func(in []byte) bool { return string(in) == "French" }) {
		t.Errorf("a suggested answer: %d, stdin %q", c, f.cli.stdins)
	}
	if c := post("done", url.Values{"id": {id}, "text": {""}}); c != 204 {
		t.Errorf("mark done: %d", c)
	}
	f.cli.errs[key+"cancel "+id] = errors.New("the agent went on")
	for _, c := range []struct {
		verb string
		form url.Values
		want int
	}{{"cancel", url.Values{"id": {id}}, 422}, {"answer", url.Values{"id": {id}, "text": {" "}}, 400}, {"done", url.Values{"id": {"-x"}}, 400}, {"rm", url.Values{"id": {id}}, 404}} {
		if got := post(c.verb, c.form); got != c.want {
			t.Errorf("%s %v: %d; want %d", c.verb, c.form, got, c.want)
		}
	}
}

// D275, D280: the page shows each proposal whole with the hash it is
// approved by, and the header counts those that wait for the user.
func TestOrchestratorPage(t *testing.T) {
	f := orchFixture(t, `{"id":1,"state":"waiting"},{"id":2,"state":"approved","step":"send","worktree":"b","error":"x"},{"id":3,"state":"approved","step":"start","worktree":"c","started":6}`,
		strings.Join([]string{cardNew, cardAsk, cardRun, cardEnd}, ","))
	w := f.do(req("GET", "/p/ftest/orchestrator", nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	page := w.Body.String()
	for _, want := range []string{
		`data-term="/p/ftest/tty/orchestrator/agent"`,
		`·2</span></a>`,
		`value="sha256:h1"`, `name="branch" class="mono" value="fix-&lt;b&gt;"`, "\n\nFix the footer</textarea>", "From a fork",
		"A or B?", "the agent has moved on", ">Try again</button>",
		"Starting c and its agent…", `under Jobs on <a href="/p/ftest/c">its page</a>`,
		`<a href="https://github.com/o/r/issues/12" target="_blank" rel="noopener">#12 Slow login</a>`,
		"bot isn't connected",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// A running step's card can be neither approved nor cancelled.
	run := page[strings.Index(page, `data-id="3"`):]
	if run = run[:strings.Index(run, "</form>")]; strings.Contains(run, "<button") || strings.Contains(run, "<textarea") {
		t.Errorf("the running card has a control:\n%s", run)
	}
	if w := f.do(req("GET", "/p/ftest/orchestrator/cards", nil)); w.Code != 200 || strings.Contains(w.Body.String(), "<html") || !strings.Contains(w.Body.String(), `data-id="1"`) {
		t.Errorf("cards: %d %s", w.Code, w.Body)
	}
	// What waits comes first, so nothing that happens to the rest moves it (D290).
	if run, failed := strings.Index(page, `data-id="3"`), strings.Index(page, `data-id="2"`); failed > strings.Index(page, `class="orch-run"`) || run < strings.Index(page, `class="orch-run"`) {
		t.Error("a card is in the wrong list")
	}
	// Proposals that can't be read aren't an empty list: the page would take
	// every card for withdrawn.
	f.cli.set("--json -C /ws/ftest proposal ls", "broken")
	if w := f.do(req("GET", "/p/ftest/orchestrator/cards", nil)); w.Code != 500 {
		t.Errorf("unreadable proposals: %d, want 500", w.Code)
	}
}

// A project with a worktree called orchestrator has no orchestrator, and
// the worktree keeps its page and its buttons (D288).
func TestOrchestratorWorktreeKeepsItsPage(t *testing.T) {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest overview", strings.ReplaceAll(ftestOverview("jb/b", "up", agentJSON("idle", "", false)), `"slug":"b"`, `"slug":"orchestrator"`))
	w := f.do(req("GET", "/p/ftest/orchestrator", nil))
	if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, `data-sel="orchestrator"`) || strings.Contains(body, "orch-link") {
		t.Errorf("page: %d", w.Code)
	}
	if w := f.do(req("GET", "/p/ftest/orchestrator/cards", nil)); w.Code != 404 {
		t.Errorf("cards: %d, want 404", w.Code)
	}
	if w := f.do(req("POST", "/p/ftest/orchestrator/act/stop", nil)); w.Code != 202 {
		t.Fatalf("its Stop: %d %s", w.Code, w.Body)
	}
	if got, want := f.run.wait(t, 1)[0], []string{testExe, "-C", "/ws/ftest", "-w", "orchestrator", "stop"}; !slices.Equal(got, want) {
		t.Errorf("its Stop ran %q, want %q", got, want)
	}
}

func TestOrchestratorActions(t *testing.T) {
	f := orchFixture(t, "", cardNew)
	approve := "-C /ws/ftest proposal approve 1 --hash sha256:h1 --edit"
	f.cli.set(approve, "approved")
	f.cli.set("-C /ws/ftest proposal cancel 1", "cancelled")
	// An emptied field is sent as emptied; one not in the form is left out.
	r := req("POST", "/p/ftest/orchestrator/approve", form("id", "1", "hash", "sha256:h1", "branch", "", "text", "Fix\r\nit"))
	r.Header.Set("Accept", "application/json")
	w := f.do(r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	f.cli.mu.Lock()
	i := slices.IndexFunc(f.cli.calls, func(c []string) bool { return strings.Join(c, " ") == approve })
	in := f.cli.stdins[i]
	f.cli.mu.Unlock()
	var edit map[string]string
	if err := json.Unmarshal(in, &edit); err != nil || len(edit) != 2 || edit["branch"] != "" || edit["text"] != "Fix\r\nit" {
		t.Errorf("approve's stdin: %v %v", edit, err)
	}
	if w := f.do(req("POST", "/p/ftest/orchestrator/cancel", form("id", "1"))); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/p/ftest/orchestrator" {
		t.Errorf("cancel without the script: %d %s", w.Code, w.Body)
	}
	for _, id := range []string{"", "0", "--x"} {
		if w := f.do(req("POST", "/p/ftest/orchestrator/cancel", form("id", id))); w.Code != 400 {
			t.Errorf("cancel %q: %d, want 400", id, w.Code)
		}
	}
	if w := f.do(req("POST", "/p/ftest/orchestrator/approve", form("id", "9", "hash", "h", "text", "x"))); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a refused approve: %d, want 422", w.Code)
	}
	if w := f.do(req("POST", "/p/ftest/orchestrator/stop", nil)); w.Code != 202 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	if got, want := f.run.wait(t, 1)[0], []string{testExe, "-C", "/ws/ftest", "orchestrator", "stop"}; !slices.Equal(got, want) {
		t.Errorf("stop ran %q, want %q", got, want)
	}
}

// D321, D322: the ticks, what a waiting follow-up waits for, and one
// notification for the proposals made during one.
func TestFollowUp(t *testing.T) {
	const id = "20261224-101502-a3f9"
	f := orchFixture(t, `{"id":1,"state":"waiting"}`, strings.Replace(cardNew, `"id":1`, `"id":1,"follow_up":true`, 1)+","+strings.Replace(cardAsk, `"id":2`, `"id":2,"follow_up":false`, 1))
	page := f.do(req("GET", "/p/ftest/orchestrator", nil)).Body.String()
	if strings.Count(page, `name="follow_up" value="1"`) != 1 || !strings.Contains(page, `name="follow_up" value="1" checked>`) {
		t.Error("the tick is not on the new worktree's card alone")
	}
	for _, c := range []struct {
		ticks []string
		want  string
	}{{[]string{"", "1"}, `{"follow_up":true,"text":"x"}`}, {[]string{""}, `{"follow_up":false,"text":"x"}`}, {nil, `{"text":"x"}`}} {
		f.cli.set("-C /ws/ftest proposal approve 1 --hash h --edit", "")
		r := req("POST", "/p/ftest/orchestrator/approve", url.Values{"id": {"1"}, "hash": {"h"}, "text": {"x"}, "follow_up": c.ticks})
		r.Header.Set("Accept", "application/json")
		f.do(r)
		f.cli.mu.Lock()
		if got := string(f.cli.stdins[len(f.cli.stdins)-1]); !slices.ContainsFunc(f.cli.stdins, func(in []byte) bool { return string(in) == c.want }) {
			t.Errorf("ticks %q sent %s; want %s", c.ticks, got, c.want)
		}
		f.cli.mu.Unlock()
	}

	if w := f.do(req("GET", "/p/ftest/b/new-request", nil)); !strings.Contains(w.Body.String(), `name="follow_up"`) {
		t.Error("New request lacks the tick")
	}
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[{"id":"`+id+`","status":"waiting","text":"x","follow_up":true},{"id":"20261224-101502-0001","status":"done","text":"y","told_ms":1000}]}`)
	if body := f.do(req("GET", "/p/ftest/b/requests-panel", nil)).Body.String(); !strings.Contains(body, `value="off" role="checkbox" aria-checked="true"`) || !strings.Contains(body, "Orchestrator told ") {
		t.Errorf("the Requests tab: %s", body)
	}
	if body := f.do(req("GET", "/p/ftest/b/requests-panel", nil)).Body.String(); !strings.Contains(body, `name="id" value="checks"><button class="ln" name="on" value="on" role="checkbox" aria-checked="false"`) {
		t.Errorf("no tick for failed checks: %s", body)
	}
	ov := func(orch, steps string) overview {
		var o overview
		if err := json.Unmarshal([]byte(`{"prefix":"ftest","workspace":"/ws/ftest","worktrees":[],"orchestrator":{"agent":"bot","running":true,"state":"working","requests":`+orch+`},"proposals":[`+steps+`]}`), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	f.cli.set("--json -C /ws/ftest overview", `{"prefix":"ftest","workspace":"/ws/ftest","worktrees":[],"orchestrator":{"agent":"bot","running":true,"requests":{"follow_up":{"requests":2,"hold":"until 14:05"}}},"proposals":[]}`)
	f.s.mu.Lock()
	f.s.state["ftest"].ovAt = time.Time{}
	f.s.mu.Unlock()
	f.s.applyOverview("ftest", ov(`{"follow_up":{"requests":1,"checks":1,"hold":""}}`, ""), nil)
	f.cli.set("--json -C /ws/ftest -w orchestrator agent request ls", `{"slug":"orchestrator","requests":[]}`)
	if body := f.do(req("GET", "/p/ftest/orchestrator/requests-panel", nil)).Body.String(); !strings.Contains(body, "A follow-up on 1 request and the failed checks of 1 pull request waits.") {
		t.Errorf("both: %s", body)
	}
	f.s.applyOverview("ftest", ov(`{"follow_up":{"requests":2,"hold":"until 14:05"}}`, ""), nil)
	f.cli.set("--json -C /ws/ftest -w orchestrator agent request ls", `{"slug":"orchestrator","requests":[]}`)
	if body := f.do(req("GET", "/p/ftest/orchestrator/requests-panel", nil)).Body.String(); !strings.Contains(body, "A follow-up on 2 requests waits: until 14:05.") || !strings.Contains(body, "/requests/pause") || strings.Contains(body, `role="checkbox"`) {
		t.Errorf("the orchestrator's requests: %s", body)
	}

	sub := f.s.subscribe("ftest", "", parseSort("name"), usageDefault, "")
	defer f.s.unsubscribe(sub)
	noted := func() (urls []string) {
		for _, ev := range notifies(drain(sub)) {
			urls = append(urls, ev.URL)
		}
		return urls
	}
	open := func(kind, id string) string {
		return `{"open":{"id":"` + id + `","kind":"` + kind + `","status":"in_progress"}}`
	}
	f.s.applyOverview("ftest", ov(open("annotated", "r1"), `{"id":1,"state":"waiting"}`), nil)
	f.s.applyOverview("ftest", ov(open("follow_up", "r2"), ""), nil)
	if got := noted(); len(got) != 0 {
		t.Errorf("notified of %q", got)
	}
	f.s.applyOverview("ftest", ov(open("follow_up", "r2"), `{"id":2,"state":"waiting"}`), nil)
	f.s.applyOverview("ftest", ov(open("follow_up", "r2"), `{"id":2,"state":"waiting"},{"id":3,"state":"waiting"}`), nil)
	if got := noted(); !slices.Equal(got, []string{"/p/ftest/orchestrator"}) {
		t.Errorf("notified of %q; want the page once", got)
	}
}

// D275, D289: adding is one at a time in the order approved and waits for
// no worktree's job; starting is a job of the new worktree.
func TestProposalsDue(t *testing.T) {
	f := newFixture(t)
	p := &projectState{row: projectRow{Prefix: "ftest", Workspace: "/ws/ftest"}}
	due := func(steps ...proposalStep) []jobs.Spec { return f.s.proposalsDue(p, overview{Proposals: steps}) }
	add := func(id int, at int64) proposalStep {
		return proposalStep{ID: id, State: "approved", Step: "add", Approved: at}
	}
	start := proposalStep{ID: 3, State: "approved", Step: "start", Worktree: "c", Approved: 1}
	specs := due(
		proposalStep{ID: 7, State: "waiting"},
		proposalStep{ID: 8, State: "approved", Step: "send", Worktree: "b", Error: "x"},
		start, add(1, 20), add(2, 10),
		proposalStep{ID: 5, State: "approved", Step: "open", Approved: 30},
	)
	var got []string
	for _, s := range specs {
		got = append(got, s.Argv[len(s.Argv)-1]+" "+s.Slug)
	}
	if want := []string{"3 c", "2 ", "5 "}; !slices.Equal(got, want) {
		t.Fatalf("due %q, want %q", got, want)
	}
	if specs[0].Beside || specs[0].Side || !specs[1].Beside || !specs[2].Side {
		t.Errorf("kinds: %+v", specs)
	}
	if want := []string{testExe, "-C", "/ws/ftest", "proposal", "run", "2"}; !slices.Equal(specs[1].Argv, want) {
		t.Errorf("argv %q, want %q", specs[1].Argv, want)
	}
	// Tried already: left alone, and the next one to add still waits.
	if s := due(start, add(1, 20), add(2, 10)); len(s) != 0 {
		t.Errorf("due again at once: %+v", s)
	}
	// Still due: tried again a minute later, then two.
	for _, c := range []struct {
		after time.Duration
		n     int
	}{{59 * time.Second, 0}, {time.Second, 1}, {time.Minute, 0}, {time.Minute, 1}} {
		f.clock.Add(c.after)
		if s := due(add(2, 10)); len(s) != c.n {
			t.Errorf("after %s: %d due, want %d", c.after, len(s), c.n)
		}
	}
	// Failed, then approved again within the same second: due at once.
	failed := add(2, 10)
	failed.Error = "x"
	if s := due(failed); len(s) != 0 {
		t.Errorf("a failed step is due: %+v", s)
	}
	if s := due(add(2, 10)); len(s) != 1 {
		t.Errorf("approved again: %d due, want 1", len(s))
	}
	// The step after it is a new one, due at once.
	next := add(2, 10)
	next.Step, next.Worktree = "start", "d"
	if s := due(next); len(s) != 1 || s[0].Slug != "d" {
		t.Errorf("the next step: %+v", s)
	}
}

// An approved proposal's step starts from the overview; busy, it is tried
// at the next one, and no other proposal's try is forgotten.
func TestProposalStepStarts(t *testing.T) {
	f := orchFixture(t, `{"id":1,"state":"approved","step":"start","worktree":"b","approved":5}`, "")
	f.run.block = make(chan struct{})
	if _, err := f.s.c.Jobs.Start(t.Context(), jobs.Spec{Project: "ftest", Slug: "b", Label: "start", Argv: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	ov := func(steps ...proposalStep) {
		f.s.applyOverview("ftest", overview{Prefix: "ftest", Proposals: steps}, nil)
	}
	if w := f.do(req("GET", "/p/ftest", nil)); w.Code != 200 {
		t.Fatal(w.Code)
	}
	st := f.s.state["ftest"]
	st.stepTried = map[string]stepTry{"9": {key: "k"}}
	ov(proposalStep{ID: 1, State: "approved", Step: "start", Worktree: "b", Approved: 5})
	if _, tried := st.stepTried["1"]; tried || len(st.stepTried) != 1 {
		t.Errorf("after busy: %v", st.stepTried)
	}
	ov(proposalStep{ID: 2, State: "approved", Step: "add", Approved: 5})
	if _, tried := st.stepTried["2"]; !tried {
		t.Error("adding waited for a worktree's job")
	}
}

// An overview read while a step ran, applied after its job ended, still
// shows the step as running: it starts no second job.
func TestProposalStaleOverview(t *testing.T) {
	f := orchFixture(t, "", "")
	if w := f.do(req("GET", "/p/ftest", nil)); w.Code != 200 {
		t.Fatal(w.Code)
	}
	step := proposalStep{ID: 1, State: "approved", Step: "start", Worktree: "b", Approved: 5}
	apply := func() {
		f.s.applyOverview("ftest", overview{Prefix: "ftest", Proposals: []proposalStep{step}}, nil)
	}
	apply()
	f.s.jobEvent(jobs.Event{Job: f.ended(t)}) // as Run passes the hub's events on
	step.Started = 6
	apply()
	if n := len(f.s.c.Jobs.Jobs("ftest", "")); n != 1 {
		t.Errorf("%d jobs for one step", n)
	}
	// The next overview still shows it: it was cut short, and says so.
	f.s.state["ftest"].ovAt = f.clock.Now()
	apply()
	if n := len(f.s.c.Jobs.Jobs("ftest", "")); n != 2 {
		t.Errorf("a step cut short: %d jobs, want 2", n)
	}
}

func TestOrchestratorTerminal(t *testing.T) {
	f := orchFixture(t, "", "")
	cmd := func(path string) ([]string, *ttyRefusal) {
		r := req("GET", path+"?rows=24&cols=80", nil)
		parts := strings.Split(path, "/")
		r.SetPathValue("prefix", parts[2])
		r.SetPathValue("slug", parts[4])
		r.SetPathValue("kind", parts[5])
		argv, _, _, _, no := f.s.ttyCommand(t.Context(), r)
		return argv, no
	}
	if got, no := cmd("/p/ftest/tty/orchestrator/agent"); no != nil || !slices.Equal(got, []string{testExe, "-C", "/ws/ftest", "orchestrator"}) {
		t.Errorf("agent: %q %v", got, no)
	}
	if _, no := cmd("/p/ftest/tty/orchestrator/shell"); no == nil {
		t.Error("a shell in the orchestrator was not refused")
	}
	if _, no := cmd("/p/hello/tty/orchestrator/agent"); no == nil {
		t.Error("a project without one was not refused")
	}
}

// D297: the config dialog lists what this project's orchestrator changed,
// and saves what is ticked, by the hash of that list.
func TestOrchestratorConfig(t *testing.T) {
	f := orchFixture(t, "", "")
	const read = "--json -C /ws/ftest orchestrator config changes"
	get := func(p string) string {
		t.Helper()
		w := f.do(req("GET", "/p/ftest/orchestrator/"+p, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body)
		}
		return w.Body.String()
	}
	doc := func(pending, changes string) {
		f.cli.set(read, `{"agent":"bot","shared":true,"used":true,"pending":`+pending+`,"recorded":true,"changes":[`+changes+`],"hash":"sha256:h1","skipped":[]}`)
	}
	doc("false", `{"id":".x/skills/t","change":"added","runs":true,"newer":false,"pick":true,"diff":"--- saved\n+++ unsaved\n@@ -0,0 +1 @@\n+<b>\n"}`)
	body := get("config")
	for _, want := range []string{`action="/p/ftest/orchestrator/config/save"`, `name="hash" value="sha256:h1"`, `name="item" value=".x/skills/t" checked`, "runs commands", "&#43;&lt;b&gt;", `action="/p/ftest/orchestrator/config/discard"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the dialog lacks %s:\n%s", want, body)
		}
	}
	if n := get("config-unsaved"); n != "1" {
		t.Errorf("%s unsaved", n)
	}
	doc("true", "")
	if body := get("config"); !strings.Contains(body, "takes the saved config when it next starts (it runs now: press Stop, then Reopen)") || strings.Contains(body, "<form") {
		t.Errorf("pending:\n%s", body)
	}
	doc("false", "")
	if body := get("config"); !strings.Contains(body, "No unsaved changes") || get("config-unsaved") != "0" {
		t.Errorf("nothing changed:\n%s", body)
	}

	for i, c := range []struct {
		verb string
		form url.Values
		code int
		argv []string
	}{
		{"save", form("hash", "sha256:h1", "item", ".x/skills/t", "item", ".x/a"), 202, []string{"save", "--hash=sha256:h1", "--item=.x/skills/t", "--item=.x/a"}},
		{"save", form("hash", "sha256:h1"), 422, nil},
		{"save", form("item", "a"), 422, nil},
		{"discard", form(), 202, []string{"discard"}},
		{"changes", form(), 404, nil},
	} {
		had := len(f.run.Argvs())
		if w := f.do(req("POST", "/p/ftest/orchestrator/config/"+c.verb, c.form)); w.Code != c.code {
			t.Errorf("%d %s: %d %s", i, c.verb, w.Code, w.Body)
		} else if c.argv != nil {
			if got, want := f.run.wait(t, had+1)[had], append([]string{testExe, "-C", "/ws/ftest", "orchestrator", "config"}, c.argv...); !slices.Equal(got, want) {
				t.Errorf("%d %s runs %q", i, c.verb, got)
			}
		}
	}
}

// D282: a request from a worktree's app can go to the orchestrator, whose
// page lists it; its requests and recordings are worked off as a worktree's.
func TestRequestToOrchestrator(t *testing.T) {
	f := orchFixture(t, "", "")
	f.s.c.Data = t.TempDir()
	const moz, id = "moz-extension://4b1c0e2a-1111-2222-3333-444455556666", "20261220-150000-abcd"
	tok := strings.TrimSpace(f.do(req("GET", "/machine/extension-token", nil)).Body.String())
	if w := f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, moz, "")); !strings.Contains(w.Body.String(), `"orchestrator":{"name":"bot","state":"idle"}`) {
		t.Errorf("hello: %s", w.Body)
	}
	f.cli.set("--json -C /ws/ftest -w b agent request --orchestrator", `{"id":"`+id+`","status":"waiting"}`)
	if w := f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost&to=orchestrator", tok, moz, `{"v":1}`)); w.Code != 200 || !strings.Contains(w.Body.String(), `/p/ftest/orchestrator#requests"`) {
		t.Errorf("request: %d %s", w.Code, w.Body)
	}
	if w := f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost&to=other", tok, moz, `{"v":1}`)); w.Code != http.StatusBadRequest {
		t.Errorf("to another: %d", w.Code)
	}

	f.cli.set("--json -C /ws/ftest -w orchestrator agent request ls", `{"slug":"orchestrator","requests":[]}`)
	if w := f.do(req("GET", "/p/ftest/orchestrator/requests-panel", nil)); w.Code != 200 || strings.Contains(w.Body.String(), "Requests") {
		t.Errorf("no requests: %d %s", w.Code, w.Body)
	}
	f.cli.set("--json -C /ws/ftest -w orchestrator agent request ls", `{"slug":"orchestrator","requests":[{"id":"`+id+`","files":"`+id+`","bytes":9,"created_ms":1,"status":"waiting","text":"Make it blue","annotations":1}]}`)
	if w := f.do(req("GET", "/p/ftest/orchestrator/requests-panel", nil)); w.Code != 200 || !strings.Contains(w.Body.String(), "/p/ftest/orchestrator/request-file?id="+id+"&amp;file=1.png") {
		t.Errorf("its requests: %d %s", w.Code, w.Body)
	}

	var ov overview
	js := fmt.Sprintf(`{"prefix":"ftest","workspace":"/ws/ftest","worktrees":[],"orchestrator":{"agent":"bot","running":true,"state":"idle","ts":%d,"requests":{"waiting":1,"next":true},"processing":["%s"]}}`, f.clock.Now().Unix()-60, id)
	if err := json.Unmarshal([]byte(js), &ov); err != nil {
		t.Fatal(err)
	}
	f.s.applyOverview("ftest", ov, nil)
	var got []string
	for _, a := range f.run.wait(t, 2) {
		got = append(got, strings.Join(a, " "))
	}
	slices.Sort(got)
	if want := []string{testExe + " -C /ws/ftest -w orchestrator agent request next", testExe + " -C /ws/ftest -w orchestrator agent request process " + id}; !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
}
