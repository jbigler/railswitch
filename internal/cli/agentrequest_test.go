package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
)

// queueRequest writes a request as AgentRequest does and queues it for worktree slug.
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
	if _, err := agentqueue.AddRequest(ws, slug, "Fix", id, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// D259: agent request ls lists the worktree's requests; removing one
// removes its queue item, and removing its queue item removes it.
func TestAgentRequestCLI(t *testing.T) {
	ws, _ := lockedWS(t)
	f := fakeHost()
	wt := []string{"-C", ws, "-w", "feat"}
	run := func(args ...string) (int, string, string) {
		return runWith(t, f, append(append([]string{}, wt...), args...)...)
	}
	queueRequest(t, ws, "feat", "20261220-150000-0001")
	queueRequest(t, ws, "feat", "20261220-150001-0002")
	code, out, errs := runWith(t, f, append([]string{"--json"}, append(wt, "agent", "request", "ls")...)...)
	var doc requestsDoc
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Slug != "feat" || len(doc.Requests) != 2 || doc.Requests[0].Status != "queued" {
		t.Fatalf("ls --json: %d %q %q", code, out, errs)
	}
	if code, out, _ := run("agent", "request", "ls"); code != 0 || !strings.Contains(out, "annotated  queued  1 marked  2 KB  Fix\n") {
		t.Errorf("ls: %d %q", code, out)
	}
	if code, _, errs := run("agent", "request", "rm", "20261220-150000-0001"); code != 0 {
		t.Fatalf("rm: %d %q", code, errs)
	}
	if q, _ := agentqueue.Read(ws, "feat"); len(q.Items) != 1 || q.Items[0].Request != "20261220-150001-0002" {
		t.Errorf("rm left the queue %+v", q.Items)
	}
	if code, _, _ := run("agent", "request", "rm", "../x"); code != 2 {
		t.Errorf("rm of a path: exit %d; want 2", code)
	}
	if code, _, _ := run("agent", "request", "rm"); code != 2 {
		t.Errorf("rm of nothing: exit %d; want 2", code)
	}
	if code, _, errs := run("agent", "queue", "clear"); code != 0 {
		t.Fatalf("queue clear: %d %q", code, errs)
	}
	if recs, _ := attachments.List(ws, "feat"); len(recs) != 0 {
		t.Errorf("queue clear left requests %+v", recs)
	}
}
