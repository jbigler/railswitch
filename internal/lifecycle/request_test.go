package lifecycle

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

func requestJSON(t *testing.T, host string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(attachments.Request{V: 1, Text: "Make it blue", Annotations: []attachments.Annotation{{
		Kind: "element", URL: "http://" + host + "/x", Viewport: attachments.Viewport{W: 800, H: 600, DPR: 1},
		Box: attachments.Box{W: 10, H: 10}, Screenshot: "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// D259: a request waits for the default agent and is typed by the next
// delivery; an agent started before the attachments mount is
// refused; a request that can't be typed waits.
func TestAgentRequest(t *testing.T) {
	old := settle
	t.Cleanup(func() { settle = old })
	settle.Every, settle.Max = time.Millisecond, time.Second
	e := setup(t)
	e.editProject(t, func(s string) string {
		return strings.Replace(s, "use = \"local:probe@1\"\nrun = \"service\"", "use = \"local:probe@1\"\nrun = \"service\"\ndefault = true", 1)
	})
	_, in, err := e.l.load(ctx, "feat")
	if err != nil {
		t.Fatal(err)
	}
	host := in.Values["worktree.host"]
	ws := e.l.WS.Root

	// not running: it waits, nothing typed
	r, err := e.l.AgentRequest(ctx, "feat", "feat", requestJSON(t, host))
	if err != nil || r.Status != requests.Waiting || r.Files != r.ID {
		t.Fatalf("stopped agent: %+v %v", r, err)
	}
	if l, _ := requests.Read(ws, "feat"); len(l.Requests) != 1 || l.Requests[0].ID != r.ID || l.Requests[0].Text != "Make it blue" {
		t.Fatalf("list: %+v", l)
	}
	shot := filepath.Join(attachments.Dir(ws, "feat"), r.ID, "1.png")
	if _, err := os.Stat(shot); err != nil {
		t.Fatal(err)
	}
	if err := requests.Update(ws, "feat", func(l *requests.List) error { l.Remove(r.ID); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(shot); err == nil {
		t.Error("a removed request's files are still there")
	}

	// running without the mount: refused, nothing written
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", "filial-feat-agent-probe.service")
	e.agentRunning(probeCtr)
	mounts := []string{"podman", "container", "inspect", "--format", "{{range .Mounts}}{{.Destination}}\n{{end}}", probeCtr}
	e.f.On(mounts, sys.Result{Stdout: []byte("/app\n/home/appuser/notes\n")}, nil)
	if _, err := e.l.AgentRequest(ctx, "feat", "feat", requestJSON(t, host)); err == nil || !strings.Contains(err.Error(), "stop it") {
		t.Fatalf("no mount: %v", err)
	}
	if recs, _ := attachments.List(ws, "feat"); len(recs) != 0 {
		t.Fatalf("a refused request was written: %+v", recs)
	}

	// running, mounted, idle: it waits and nothing is typed yet; the
	// delivery types it
	e.f.On(mounts, sys.Result{Stdout: []byte("/app\n/home/appuser/attachments\n")}, nil)
	e.f.On([]string{"podman", "exec", probeCtr, "tmux", "-L", "agent", "capture-pane"}, sys.Result{Stdout: []byte("> ready\n")}, nil)
	dir := filepath.Join(ws, ".railswitch", "status", "feat")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe.json"), fmt.Appendf(nil, `{"v":1,"state":"idle","message":"","ts":%d}`, time.Now().Add(-time.Minute).Unix()), 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := e.l.AgentRequest(ctx, "feat", "feat", requestJSON(t, host))
	if err != nil {
		t.Fatalf("idle agent: %+v %v", rec, err)
	}
	if strings.Contains(fmt.Sprint(e.calls()), "[Annotated request "+rec.ID) {
		t.Error("agent request typed the request itself")
	}
	if _, _, err := e.l.RequestNext(ctx, "feat", nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := requests.Read(ws, "feat"); l.Open() == nil || l.Open().ID != rec.ID {
		t.Fatalf("after delivery: %+v", l)
	}
	if f, err := attachments.Get(ws, "feat", rec.ID); err != nil || f.Status != attachments.Queued {
		t.Errorf("the open request's files may go: %+v %v", f, err)
	}
	if !strings.Contains(fmt.Sprint(e.calls()), "Make it blue\n\n[Annotated request "+rec.ID) {
		t.Error("the request's message was not typed")
	}

	// a page on another host is refused
	if _, err := e.l.AgentRequest(ctx, "feat", "feat", requestJSON(t, "evil.localhost")); err == nil {
		t.Error("a page of another host was accepted")
	}
}
