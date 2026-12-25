package web

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// D300: the Requests tab's forms run agent request add|edit|move|pause|resume|
// answer|done|cancel|again
// (a text on stdin), and Send to agent runs pr agent; bad input runs nothing.
func TestRequestActions(t *testing.T) {
	wsb := []string{testExe, "-C", "/ws/ftest", "-w", "b"}
	for _, c := range []struct {
		name, path string
		form       []string
		code       int
		argv       []string // nil: no job
		stdin      string
	}{
		{"add", "/p/ftest/b/requests/add", []string{"text", "fix the tests\r\nthen lint"}, 202, []string{"agent", "request", "add"}, "fix the tests\r\nthen lint"},
		{"add issue", "/p/ftest/b/requests/add", []string{"issue", "#42", "text", "ignored"}, 202, []string{"agent", "request", "add", "--issue", "42"}, ""},
		{"add marked", "/p/ftest/b/requests/add", []string{"text", "lint", "follow_up", "1"}, 202, []string{"agent", "request", "add", "--follow-up"}, "lint"},
		{"mark", "/p/ftest/b/requests/follow-up", []string{"id", reqID, "on", "on"}, 202, []string{"agent", "request", "follow-up", reqID, "on"}, ""},
		{"unmark", "/p/ftest/b/requests/follow-up", []string{"id", reqID, "on", "off"}, 202, []string{"agent", "request", "follow-up", reqID, "off"}, ""},
		{"mark checks", "/p/ftest/b/requests/follow-up", []string{"id", "checks", "on", "on"}, 202, []string{"agent", "request", "follow-up", "checks", "on"}, ""},
		{"checks are no request", "/p/ftest/b/requests/done", []string{"id", "checks"}, 400, nil, ""},
		{"mark how", "/p/ftest/b/requests/follow-up", []string{"id", reqID, "on", "maybe"}, 400, nil, ""},
		{"add nothing", "/p/ftest/b/requests/add", []string{"text", "  "}, 400, nil, ""},
		{"add bad issue", "/p/ftest/b/requests/add", []string{"issue", "--x"}, 400, nil, ""},
		{"add too long", "/p/ftest/b/requests/add", []string{"text", strings.Repeat("x", 8193)}, 413, nil, ""},
		{"edit", "/p/ftest/b/requests/edit", []string{"id", reqID, "text", "lint"}, 202, []string{"agent", "request", "edit", reqID}, "lint"},
		{"edit to nothing", "/p/ftest/b/requests/edit", []string{"id", reqID, "text", ""}, 400, nil, ""},
		{"edit what", "/p/ftest/b/requests/edit", []string{"id", "--x", "text", "lint"}, 400, nil, ""},
		{"move", "/p/ftest/b/requests/move", []string{"id", reqID, "to", "2"}, 202, []string{"agent", "request", "move", reqID, "2"}, ""},
		{"move nowhere", "/p/ftest/b/requests/move", []string{"id", reqID, "to", "0"}, 400, nil, ""},
		{"pause", "/p/ftest/b/requests/pause", nil, 202, []string{"agent", "request", "pause"}, ""},
		{"resume", "/p/ftest/b/requests/resume", nil, 202, []string{"agent", "request", "resume"}, ""},
		{"answer", "/p/ftest/b/requests/answer", []string{"id", reqID, "text", "French"}, 202, []string{"agent", "request", "answer", reqID}, "French"},
		{"answer nothing", "/p/ftest/b/requests/answer", []string{"id", reqID, "text", " "}, 400, nil, ""},
		{"done", "/p/ftest/b/requests/done", []string{"id", reqID}, 202, []string{"agent", "request", "done", reqID}, ""},
		{"cancel", "/p/ftest/b/requests/cancel", []string{"id", reqID}, 202, []string{"agent", "request", "cancel", reqID}, ""},
		{"again", "/p/ftest/b/requests/again", []string{"id", "20261224-000000-0000", "again", reqID}, 202, []string{"agent", "request", "again", reqID}, ""},
		{"again what", "/p/ftest/b/requests/again", []string{"id", reqID}, 400, nil, ""},
		{"next is the dashboard's", "/p/ftest/b/requests/next", nil, 404, nil, ""},
		{"unknown worktree", "/p/ftest/nope/requests/pause", nil, 404, nil, ""},
		{"pr agent", "/p/ftest/b/pr/agent", []string{"number", "2141"}, 202, []string{"pr", "agent", "2141"}, ""},
	} {
		f := newFixture(t)
		w := f.do(req("POST", c.path, form(c.form...)))
		if w.Code != c.code {
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, w.Body, c.code)
			continue
		}
		if c.argv == nil {
			time.Sleep(10 * time.Millisecond)
			if got := f.run.Argvs(); len(got) != 0 {
				t.Errorf("%s: ran %q", c.name, got)
			}
			continue
		}
		if got, want := f.run.wait(t, 1)[0], append(slices.Clone(wsb), c.argv...); !slices.Equal(got, want) {
			t.Errorf("%s: argv %q, want %q", c.name, got, want)
		}
		f.run.mu.Lock()
		in := string(f.run.stdins[0])
		f.run.mu.Unlock()
		if in != c.stdin {
			t.Errorf("%s: stdin %q, want %q", c.name, in, c.stdin)
		}
	}
}

const reqID = "20261224-101502-a3f9"

// D300: the dashboard runs agent request next for a worktree whose requests
// can move on (the overview says so), once per agent status and list.
func TestRequestsDue(t *testing.T) {
	f := newFixture(t)
	if err := f.s.loadProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	ov := func(ts int64, reqs string) overview {
		t.Helper()
		js := ftestOverview("jb/b", "up", fmt.Sprintf(`{"name":"bot","state":"idle","message":"","ts":%d,"running":true}`, ts))
		js = strings.Replace(js, `"links":[{"label":"App","url":"http://b.`, `"requests":`+reqs+`,"links":[{"label":"App","url":"http://b.`, 1)
		var o overview
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	ran := 0
	apply := func(name string, o overview, runs bool) {
		t.Helper()
		f.s.applyOverview("ftest", o, nil)
		if runs {
			ran++
			want := []string{testExe, "-C", "/ws/ftest", "-w", "b", "agent", "request", "next"}
			if got := f.run.wait(t, ran); !slices.Equal(got[ran-1], want) {
				t.Fatalf("%s: ran %q, want %q", name, got, want)
			}
			for hub := f.s.c.Jobs; hub.Running(); {
				time.Sleep(time.Millisecond)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
		if got := f.run.Argvs(); len(got) != ran {
			t.Fatalf("%s: ran %q", name, got)
		}
	}
	apply("nothing to do", ov(5, `{"waiting":1}`), false)
	apply("due", ov(5, `{"waiting":1,"next":true}`), true)
	apply("still due: it held", ov(5, `{"waiting":1,"next":true}`), false)
	apply("another request", ov(5, `{"waiting":2,"next":true}`), true)
	apply("another status", ov(6, `{"waiting":2,"next":true}`), true)
	apply("not due meanwhile", ov(6, `{"waiting":2}`), false)
	apply("due again", ov(6, `{"waiting":2,"next":true}`), true)
}

// D301: a request that needs the user puts its worktree in Needs you,
// notifies once with what it needs, and says so on its tab; a turn that
// ended isn't the user's until its request is judged.
func TestRequestNeedsYou(t *testing.T) {
	f := newFixture(t)
	if err := f.s.loadProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	sub := f.s.subscribe("ftest", "b", parseSort("name"), usageDefault, "")
	notes := func(state, open string) (titles []string) {
		t.Helper()
		js := ftestOverview("jb/b", "up", fmt.Sprintf(`{"name":"bot","state":%q,"message":"last words?","ts":5,"reply":true,"running":true}`, state))
		js = strings.Replace(js, `"links":[{"label":"App","url":"http://b.`, `"requests":{"open":`+open+`},"links":[{"label":"App","url":"http://b.`, 1)
		var o overview
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatal(err)
		}
		f.s.applyOverview("ftest", o, nil)
		for _, e := range drain(sub) {
			if e.Type == "notify" {
				titles = append(titles, e.Title+": "+e.Body)
			}
		}
		return titles
	}
	const at = `{"id":"` + reqID + `","status":"in_progress","reports":true}`
	notes("working", at)
	if got := notes("done", at); len(got) != 0 {
		t.Errorf("notified before the request was judged: %q", got)
	}
	needs := `{"id":"` + reqID + `","status":"needs_you","text":"Greet <all>\nmore","summary":"Which one?","suggestions":["This one"],"reports":true}`
	if got := notes("done", needs); !slices.Equal(got, []string{"ftest / b needs you: Which one?"}) {
		t.Errorf("notified %q", got)
	}
	if got := notes("done", needs); len(got) != 0 {
		t.Errorf("notified again: %q", got)
	}
	html := f.do(req("GET", "/p/ftest/b", nil)).Body.String()
	for _, want := range []string{"Requests · needs you", "Agent · needs you", "</svg>Needs you</div>", "Needs you", "request: Which one?"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// Reply, on its row and in the head, opens the question, not the terminal
	// (D317); the header's chip goes there, and the Overview shows it.
	if n := strings.Count(html, `data-wait="b" data-wait-tab="requests"`); n != 4 { // the chip, the row, the head, "Write your own answer"
		t.Errorf("%d controls go to the question, want 4", n)
	}
	for _, want := range []string{`href="/p/ftest/b#requests" data-wait="b"`, "1 needs input", `<p class="req-line">Greet &lt;all&gt;</p>`, `<form method="post" action="/p/ftest/b/requests/answer" class="req-suggest"`, `name="text" value="This one"`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[
		{"id":"`+reqID+`","kind":"text","status":"needs_you","text":"Greet","summary":"Which <one>?","suggestions":["French, \"please\"","Spanish"]},
		{"id":"20261224-090000-0001","kind":"text","status":"cancelled","text":"old","summary":"half"}]}`)
	html = f.do(req("GET", "/p/ftest/b/requests-panel", nil)).Body.String()
	for _, want := range []string{"Which &lt;one&gt;?", `name="text" value="French, &#34;please&#34;"`, `action="/p/ftest/b/requests/done"`, `action="/p/ftest/b/requests/cancel"`, `name="again" value="20261224-090000-0001"`, `<span class="pill muted">cancelled</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %q:\n%s", want, html)
		}
	}
	// at work, on an agent whose package names no key: no Cancel
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[{"id":"`+reqID+`","kind":"text","status":"in_progress","text":"Greet"}]}`)
	if html = f.do(req("GET", "/p/ftest/b/requests-panel", nil)).Body.String(); strings.Contains(html, "/cancel") || strings.Contains(html, "/answer") || !strings.Contains(html, "/done") {
		t.Errorf("at work:\n%s", html)
	}
}

// D300: the Agent tab says how many wait and links to the tab; the tab shows
// the open one, the waiting with their forms, and the rest; the dialog posts
// to add.
func TestRequestsView(t *testing.T) {
	wt := worktree{Slug: "b", State: "up", Requests: requestsState{Waiting: 2, Paused: true}}
	d := newDetail("ftest", row{WT: wt}, "")
	d.AgentTerms = []agentTerm{{Name: "bot"}}
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-goto-tab="requests">2 waiting, paused</a>`, "Requests · 2 waiting"} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %q:\n%s", want, html)
		}
	}
	f := newFixture(t)
	w := f.do(req("GET", "/p/ftest/b/new-request", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `action="/p/ftest/b/requests/add"`) {
		t.Errorf("dialog: %d %q", w.Code, w.Body)
	}
	f.cli.out["--json -C /ws/ftest -w b agent request ls"] = `{"slug":"b","paused":true,"requests":[
		{"id":"20261224-100000-0001","kind":"issue","status":"in_progress","text":"Issue 42"},
		{"id":"20261224-100000-0002","kind":"text","status":"waiting","text":"fix <the> tests\nsecond line"},
		{"id":"20261224-100000-0003","kind":"work","status":"waiting","text":"then lint"},
		{"id":"20261224-100000-0004","kind":"text","status":"done","text":"old one"}]}`
	html = f.do(req("GET", "/p/ftest/b/requests-panel", nil)).Body.String()
	for _, want := range []string{
		`action="/p/ftest/b/requests/resume"`, "<h3>In progress</h3>", "Issue 42 <span", "fix &lt;the&gt; tests <span", ">fix &lt;the&gt; tests\nsecond line</textarea>",
		`value="20261224-100000-0002"><button class="ln" name="to" value="2"`, `value="20261224-100000-0003"><button class="ln" name="to" value="1"`,
		`aria-label="Select request 20261224-100000-0004"`, `<span class="pill green">done</span>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %q:\n%s", want, html)
		}
	}
	if strings.Count(html, `/requests/move"`) != 2 || strings.Count(html, `value="20261224-100000-0001"`) != 1 {
		t.Errorf("want one move each way, and only Mark done for the open one:\n%s", html)
	}
}
