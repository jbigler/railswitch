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

// D300: the Requests tab's forms run agent request add|edit|move|pause|resume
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

// D300, D306: the dashboard runs agent request next for a worktree with
// something to move on, once its agent has been free a while, once per
// status and list; for an agent that is off only when a request was sent
// meanwhile; never for one working or waiting on the user.
func TestRequestsDue(t *testing.T) {
	const waits, open, none = `{"waiting":1}`, `{"open":{"id":"` + reqID + `","status":"in_progress"}}`, `{}`
	f := newFixture(t)
	if err := f.s.loadProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := f.clock.Now().Unix()
	ovOf := func(running bool, state string, ts int64, reply bool, reqs string) overview {
		t.Helper()
		js := ftestOverview("jb/b", "up", fmt.Sprintf(`{"name":"bot","state":%q,"message":"","ts":%d,"reply":%t,"running":%t}`, state, ts, reply, running))
		js = strings.Replace(js, `"links":[{"label":"App","url":"http://b.`, `"requests":`+reqs+`,"links":[{"label":"App","url":"http://b.`, 1)
		var o overview
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	ov := func(state string, ts int64, reply bool, reqs string) overview {
		return ovOf(true, state, ts, reply, reqs)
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
	apply("working", ov("working", now-60, false, waits), false)
	apply("permission", ov("permission", now-60, false, waits), false)
	apply("asks", ov("done", now-60, true, waits), false)
	apply("settling", ov("idle", now-2, false, waits), false)
	apply("nothing", ov("idle", now-60, false, none), false)
	apply("paused", ov("idle", now-60, false, `{"waiting":1,"paused":true}`), false)
	apply("off, only waiting", ovOf(false, "off", now-60, false, waits), false)
	apply("off, sent but paused", ovOf(false, "off", now-60, false, `{"waiting":1,"start":true,"paused":true}`), false)
	apply("idle", ov("idle", now-60, false, waits), true)
	apply("the same status", ov("idle", now-60, false, waits), false)
	apply("another request", ov("idle", now-60, false, `{"waiting":2}`), true)
	apply("the open one's turn over", ov("done", now-30, false, open), true)
	apply("off, one sent", ovOf(false, "off", now-60, false, `{"waiting":1,"start":true}`), true)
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
	if strings.Count(html, `/requests/move"`) != 2 || strings.Contains(html, `value="20261224-100000-0001"`) {
		t.Errorf("want one move each way, and none for the open one:\n%s", html)
	}
}
