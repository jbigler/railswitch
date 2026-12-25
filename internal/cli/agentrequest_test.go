package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// queueRequest writes a request as AgentRequest does; it waits for worktree slug.
func queueRequest(t *testing.T, ws, slug, id string) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(attachments.Request{V: 1, Text: "Fix\nthis", Annotations: []attachments.Annotation{{
		Kind: "area", URL: "http://h/", Viewport: attachments.Viewport{W: 1, H: 1, DPR: 1},
		Screenshot: "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()),
	}}})
	c, err := attachments.Parse(data, "h")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attachments.Write(ws, slug, id, c, "~", time.Now()); err != nil {
		t.Fatal(err)
	}
	r := requests.Request{ID: id, Kind: attachments.KindAnnotated, Text: c.Text, Files: id, Created: time.Now().UnixMilli()}
	if err := requests.Update(ws, slug, func(l *requests.List) error { return l.Add(r) }); err != nil {
		t.Fatal(err)
	}
}

// D259, D300: agent request ls lists the worktree's requests, the waiting in
// their order; removing one removes its files.
func TestAgentRequestCLI(t *testing.T) {
	ws, _ := lockedWS(t)
	editProject(t, ws, "use = \"local:probe@1\"", "use = \"local:probe@1\"\ndefault = true")
	f := fakeHost()
	f.On([]string{"gh", "issue", "view", "42"}, sys.Result{Stdout: []byte("Login\x1b[2J times out\n")}, nil)
	req := func(args ...string) []string {
		return append([]string{"-C", ws, "-w", "feat", "agent", "request"}, args...)
	}
	do := func(stdin string, want int, args ...string) string {
		t.Helper()
		code, out, errs := runStdin(t, f, stdin, req(args...)...)
		if code != want {
			t.Fatalf("%q: exit %d %q %q; want %d", args, code, out, errs, want)
		}
		return out
	}
	list := func() requestsDoc {
		t.Helper()
		code, out, errs := runWith(t, f, append([]string{"--json"}, req("ls")...)...)
		var doc requestsDoc
		if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Slug != "feat" {
			t.Fatalf("ls --json: %d %q %q", code, out, errs)
		}
		return doc
	}
	const one, two = "20261220-150000-0001", "20261220-150001-0002"
	queueRequest(t, ws, "feat", one)
	queueRequest(t, ws, "feat", two)
	if out := do("", 0, "ls"); !strings.Contains(out, "annotated  waiting  1 marked  2 KB  Fix\n") {
		t.Errorf("ls: %q", out)
	}
	do("", 0, "add", "fix", "the", "tests")
	do("one\r\ntwo\r\n", 0, "add")
	do("", 0, "add", "--issue", "42")
	do("x\x1b[2J", 1, "add")
	do(" \n", 1, "add")
	do("", 2, "add", "--issue", "42", "and", "words")
	doc := list()
	if len(doc.Requests) != 5 || doc.Paused || doc.Requests[0].Annotations != 1 || doc.Requests[0].Bytes == 0 {
		t.Fatalf("list %+v", doc)
	}
	r := doc.Requests
	if r[2].Text != "fix the tests" || r[2].Kind != "text" || r[3].Text != "one\ntwo" || r[4].Kind != "issue" || !strings.HasPrefix(r[4].Text, "Work on GitHub issue #42: Login [2J times out\n") {
		t.Errorf("added %+v", r[2:])
	}
	do("", 0, "move", r[3].ID, "1")
	do("Fix that", 0, "edit", two)
	do("", 1, "edit", two) // no text
	do("x", 1, "edit", "20261220-150001-ffff")
	do("", 2, "move", two, "0")
	do("", 0, "pause")
	doc = list()
	if !doc.Paused || doc.Requests[0].ID != r[3].ID || doc.Requests[1].ID != one || doc.Requests[2].Text != "Fix that" {
		t.Errorf("after move, edit and pause: %+v", doc)
	}
	if out := do("", 0, "ls"); !strings.HasPrefix(out, "paused:") {
		t.Errorf("ls, paused: %q", out)
	}
	do("", 0, "resume")
	do("", 0, "follow-up", one, "on")
	do("", 0, "add", "--follow-up", "then lint")
	if out := do("", 0, "ls"); strings.Count(out, "waiting, follow up") != 2 {
		t.Errorf("ls, marked: %q", out)
	}
	do("", 0, "follow-up", one, "off")
	if out := do("", 0, "show", one); strings.Contains(out, "follow up") {
		t.Errorf("show, unmarked: %q", out)
	}
	do("", 2, "follow-up", one)
	do("", 2, "follow-up", one, "yes")
	do("", 2, "follow-up", "checks", "yes")
	do("", 2, "done", "checks")
	do("", 0, "follow-up", "checks", "on")
	if l, err := requests.Read(ws, "feat"); err != nil || !l.FollowChecks {
		t.Errorf("failed checks aren't marked: %+v %v", l, err)
	}
	do("", 0, "follow-up", "checks", "off")
	do("", 1, "follow-up", "20261220-150001-ffff", "on")
	if code, _, errs := runWith(t, f, "-C", ws, "-w", "orchestrator", "agent", "request", "add", "--follow-up", "x"); code != 1 || !strings.Contains(errs, "has no follow-up") {
		t.Errorf("to the orchestrator: %d %s", code, errs)
	}
	marked := list().Requests
	do("", 0, "rm", marked[len(marked)-1].ID)
	do("", 1, "done", one) // it waits
	do("", 1, "cancel", one)
	do("", 1, "again", one)
	do("French", 1, "answer", one)
	do("", 2, "answer")
	if out := do("", 0, "show", two); !strings.Contains(out, "annotated  waiting  2 KB\n\nFix that\n") {
		t.Errorf("show: %q", out)
	}
	do("", 0, "rm", one, r[2].ID, r[3].ID, r[4].ID)
	if recs, _ := attachments.List(ws, "feat"); len(recs) != 1 || recs[0].ID != two {
		t.Errorf("rm left the files of %+v", recs)
	}
	do("", 1, "rm", one)
	do("", 2, "rm", "../x")
	do("", 2, "rm")
	do("", 0, "rm", two)
	if out := do("", 0, "next"); !strings.Contains(out, "held: no request waits") {
		t.Errorf("next, empty: %q", out)
	}
}

// What isn't in the list still shows: a recording not processed yet, and a
// request sent before there was a list (D300), which is done.
func TestRequestRowsUnlisted(t *testing.T) {
	ws, _ := lockedWS(t)
	const old, failed, waits = "20261220-150000-0001", "20261220-150001-0002", "20261220-150002-0003"
	for _, id := range []string{old, failed, waits} {
		queueRequest(t, ws, "feat", id)
	}
	if err := os.Remove(filepath.Join(requests.Dir(ws, "feat"), "requests.json")); err != nil {
		t.Fatal(err)
	}
	for id, st := range map[string]string{old: attachments.Sent, failed: attachments.Failed} {
		if err := attachments.Update(ws, "feat", id, func(r *attachments.Record) { r.Status, r.Error = st, "no speech" }); err != nil {
			t.Fatal(err)
		}
	}
	if err := requests.Update(ws, "feat", func(l *requests.List) error { return l.Add(requests.Request{ID: waits, Files: waits}) }); err != nil {
		t.Fatal(err)
	}
	_, rows, err := requestRows(ws, "feat")
	if err != nil || len(rows) != 3 || rows[0].ID != waits || rows[1].ID != failed || rows[1].Status != "failed" || rows[2].ID != old || rows[2].Status != "done" {
		t.Fatalf("%+v %v", rows, err)
	}
	f := fakeHost()
	if code, _, errs := runWith(t, f, "-C", ws, "-w", "feat", "agent", "request", "rm", old, failed); code != 0 {
		t.Fatalf("rm: %d %q", code, errs)
	}
	if recs, _ := attachments.List(ws, "feat"); len(recs) != 1 {
		t.Errorf("left %+v", recs)
	}
}
