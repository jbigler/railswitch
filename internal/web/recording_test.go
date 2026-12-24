package web

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
)

// recordingUpload is a multipart upload as the extension sends it: the
// request JSON, then the video; parts in another order with first.
func recordingUpload(t *testing.T, first, meta string, video []byte) (string, *bytes.Buffer) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	parts := []struct {
		name string
		data []byte
	}{{"request", []byte(meta)}, {"video", video}}
	if first == "video" {
		parts[0], parts[1] = parts[1], parts[0]
	}
	for _, p := range parts {
		w, err := mw.CreateFormFile(p.name, p.name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(p.data)
	}
	mw.Close()
	return mw.FormDataContentType(), &b
}

// D265: a recording is streamed to agent request --recording as one JSON
// line, then the video; only an extension of protocol 2 records.
func TestExtensionRecording(t *testing.T) {
	f := newFixture(t)
	f.s.c.Data = t.TempDir()
	tok, err := f.s.extToken(true)
	if err != nil {
		t.Fatal(err)
	}
	key := "--json -C /ws/ftest -w b agent request --recording"
	f.cli.set(key, `{"id":"20261221-101500-a3f9","status":"processing"}`)
	video := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, bytes.Repeat([]byte{9}, 5000)...)
	send := func(protocol, first, meta string) *http.Response {
		ct, body := recordingUpload(t, first, meta, video)
		r := extReq("POST", "/ext/recordings?host=b.ftest.localhost", tok, "moz-extension://x", "")
		r.Body = http.NoBody
		r2, _ := http.NewRequest("POST", r.URL.String(), body)
		r2.Host, r2.Header = r.Host, r.Header.Clone()
		r2.Header.Set("Content-Type", ct)
		r2.Header.Set("X-Railswitch-Extension-Protocol", protocol)
		r2.RemoteAddr = r.RemoteAddr
		r2.ContentLength = int64(body.Len())
		w := f.do(r2)
		return w.Result()
	}
	res := send("2", "request", "{\n  \"v\": 1,\n  \"text\": \"make it green\"\n}")
	var got map[string]string
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&got) != nil || got["status"] != "processing" || !strings.HasSuffix(got["requests"], "/p/ftest/b#requests") {
		t.Fatalf("recording: %d %v", res.StatusCode, got)
	}
	in, ok := f.cli.stdinOf(key)
	if want := append([]byte(`{"v":1,"text":"make it green"}`+"\n"), video...); !ok || !bytes.Equal(in, want) {
		t.Errorf("stdin %q…, want the request on one line, then the video", in[:min(len(in), 60)])
	}
	for name, c := range map[string]struct {
		protocol, first, meta string
		code                  int
	}{
		"an old extension":   {"1", "request", `{"v":1}`, http.StatusConflict},
		"the video first":    {"2", "video", `{"v":1}`, http.StatusBadRequest},
		"a request not JSON": {"2", "request", `{"v":`, http.StatusBadRequest},
	} {
		if res := send(c.protocol, c.first, c.meta); res.StatusCode != c.code {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, c.code)
		}
	}
	// past the 32 MiB of an annotated request: nothing in front caps it
	video = append(video[:4], bytes.Repeat([]byte{3}, 40<<20)...)
	if res := send("2", "request", `{"v":1}`); res.StatusCode != 200 {
		t.Fatalf("40 MB: %d", res.StatusCode)
	}
	if in, _ := f.cli.stdinOf(key); len(in) != len(`{"v":1}`)+1+len(video) {
		t.Errorf("40 MB: the command read %d bytes", len(in))
	}
	r := extReq("POST", "/ext/recordings?host=b.ftest.localhost", tok, "moz-extension://x", "")
	r.Header.Set("X-Railswitch-Extension-Protocol", "2")
	r.ContentLength = maxRecordingBody + 1
	if w := f.do(r); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", w.Code)
	}
}

// D266: a recording still processing is processed as a side job, once a
// dashboard, beside the worktree's other jobs.
func TestProcessDue(t *testing.T) {
	f := newFixture(t)
	if err := f.s.loadProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	js := ftestOverview("jb/b", "up", agentJSON("idle", "", false))
	js = strings.Replace(js, `"links":[{"label":"App","url":"http://b.`, `"processing":["20261221-101500-a3f9","../x"],"links":[{"label":"App","url":"http://b.`, 1)
	var ov overview
	if err := json.Unmarshal([]byte(js), &ov); err != nil {
		t.Fatal(err)
	}
	f.run.mu.Lock()
	f.run.block = make(chan struct{}) // jobs keep running
	f.run.mu.Unlock()
	f.s.applyOverview("ftest", ov, nil)
	want := []string{testExe, "-C", "/ws/ftest", "-w", "b", "agent", "request", "process", "20261221-101500-a3f9"}
	if got := f.run.wait(t, 1); !slices.Equal(got[0], want) {
		t.Fatalf("ran %q, want %q", got, want)
	}
	// a worktree job starts beside it, and the same overview again starts nothing
	if w := f.do(req("POST", "/p/ftest/b/requests/pause", form())); w.Code != http.StatusAccepted {
		t.Errorf("a job beside processing: %d %s", w.Code, w.Body)
	}
	f.s.applyOverview("ftest", ov, nil)
	time.Sleep(20 * time.Millisecond)
	if got := f.run.Argvs(); len(got) != 2 {
		t.Errorf("ran %q: processing started twice", got)
	}
}

// A recording a job already processes (Process again, after a dashboard
// restart forgot what it tried) gets no second job from the overview.
func TestProcessDueSkipsRunning(t *testing.T) {
	f := newFixture(t)
	if err := f.s.loadProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	const id = "20261221-090000-0000"
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[
		{"schema":1,"id":"`+id+`","kind":"recorded","created_ms":1797740000000,"status":"failed","error":"x","text":"x","annotations":0,"bytes":5000}]}`)
	f.run.mu.Lock()
	f.run.block = make(chan struct{}) // jobs keep running
	f.run.mu.Unlock()
	if w := f.do(req("POST", "/p/ftest/b/requests/process", form("process", id))); w.Code != http.StatusAccepted {
		t.Fatalf("process again: %d %s", w.Code, w.Body)
	}
	f.run.wait(t, 1)
	js := ftestOverview("jb/b", "up", agentJSON("idle", "", false))
	js = strings.Replace(js, `"links":[{"label":"App","url":"http://b.`, `"processing":["`+id+`"],"links":[{"label":"App","url":"http://b.`, 1)
	var ov overview
	if err := json.Unmarshal([]byte(js), &ov); err != nil {
		t.Fatal(err)
	}
	f.s.applyOverview("ftest", ov, nil)
	time.Sleep(20 * time.Millisecond)
	if got := f.run.Argvs(); len(got) != 1 {
		t.Errorf("ran %q: processing started twice", got)
	}
}

// D269: the Requests tab plays a processed recording with its timeline,
// shows why one failed with Process again, and serves the video by exact
// name with range requests.
func TestRequestsTabRecordings(t *testing.T) {
	f := newFixture(t)
	ws := t.TempDir()
	f.cli.set("--json project ls", strings.ReplaceAll(projectLS, "/ws/ftest", ws))
	f.cli.set("--json -C "+ws+" overview", ftestOverview("jb/b", "up", agentJSON("idle", "", false)))
	pre := "--json -C " + ws + " -w b agent request "
	f.cli.set(pre+"ls", `{"slug":"b","requests":[
		{"schema":1,"id":"20261221-101500-a3f9","files":"20261221-101500-a3f9","kind":"recorded","created_ms":1797750000000,"status":"done","text":"","annotations":0,"duration_ms":83000,"bytes":9000000},
		{"schema":1,"id":"20261221-090000-0000","files":"20261221-090000-0000","kind":"recorded","created_ms":1797740000000,"status":"failed","text":"x","annotations":0,"error":"nothing was said \u001b[2J and there is no note","bytes":5000}]}`)
	f.cli.set(pre+"show 20261221-101500-a3f9", `{"slug":"b","request":{"files":"20261221-101500-a3f9"},"timeline":{"duration_ms":83000,"narrated":true,"entries":[
		{"start_ms":12000,"end_ms":19000,"path":"/products","said":"this <b>button</b> should be bigger","steps":[{"t_ms":12500,"kind":"click","text":"clicked \"Buy\""}],"frames":[{"name":"4.jpg","t_ms":12350,"why":"before the click"},{"name":"../x","t_ms":1,"why":"bad"}]}]}}`)
	w := f.do(req("GET", "/p/ftest/b/requests-panel", nil))
	body := w.Body.String()
	for _, want := range []string{
		"1:23", "(recorded, no note)", `data-timeline="/p/ftest/b/request-timeline?id=20261221-101500-a3f9"`,
		"Processing failed: nothing was said", `formaction="/p/ftest/b/requests/process"`, `value="20261221-090000-0000"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "\x1b") || strings.Contains(body, "20261221-090000-0000/request.md") || strings.Contains(body, "<video") {
		t.Error("the panel shows a control character, a failed recording's request.md, or a player before its row opens")
	}
	// opened: the player and the timeline
	w = f.do(req("GET", "/p/ftest/b/request-timeline?id=20261221-101500-a3f9", nil))
	body = w.Body.String()
	for _, want := range []string{
		`src="/p/ftest/b/request-video?id=20261221-101500-a3f9"`, `data-seek="12.0"`,
		"this &lt;b&gt;button&lt;/b&gt; should be bigger", "0:12 clicked", "request-file?id=20261221-101500-a3f9&amp;file=4.jpg",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("timeline lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "../x") {
		t.Error("the timeline links a frame name it shouldn't")
	}
	if w := f.do(req("GET", "/p/ftest/b/request-timeline?id=../x", nil)); w.Code != http.StatusNotFound {
		t.Errorf("timeline of a bad id: %d", w.Code)
	}
	// the video, with a range
	dir := filepath.Join(attachments.Dir(ws, "b"), "20261221-101500-a3f9")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, attachments.VideoFile), []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := req("GET", "/p/ftest/b/request-video?id=20261221-101500-a3f9", nil)
	r.Header.Set("Range", "bytes=2-5")
	if w := f.do(r); w.Code != http.StatusPartialContent || w.Body.String() != "2345" || w.Header().Get("Content-Type") != "video/webm" {
		t.Errorf("range: %d %q %v", w.Code, w.Body, w.Header())
	}
	// a video that is a link is no video
	linked := filepath.Join(attachments.Dir(ws, "b"), "20261221-090000-0000")
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, attachments.VideoFile), filepath.Join(linked, attachments.VideoFile)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/p/ftest/b/request-video?id=../x", "/p/ftest/b/request-video?id=20261221-090000-0000"} {
		if w := f.do(req("GET", bad, nil)); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

// D267: Process again processes only a failed recording, as a side job.
func TestProcessAgain(t *testing.T) {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[
		{"schema":1,"id":"20261221-101500-a3f9","files":"20261221-101500-a3f9","kind":"recorded","created_ms":1797750000000,"status":"done","text":"","annotations":0,"duration_ms":83000,"bytes":9000000},
		{"schema":1,"id":"20261221-090000-0000","files":"20261221-090000-0000","kind":"recorded","created_ms":1797740000000,"status":"failed","text":"x","annotations":0,"error":"no","bytes":5000}]}`)
	if w := f.do(req("POST", "/p/ftest/b/requests/process", form("process", "20261221-101500-a3f9"))); w.Code != http.StatusBadRequest {
		t.Errorf("process a finished one: %d", w.Code)
	}
	if w := f.do(req("POST", "/p/ftest/b/requests/process", form("process", "20261221-090000-0000"))); w.Code != http.StatusAccepted {
		t.Fatalf("process again: %d %s", w.Code, w.Body)
	}
	want := []string{testExe, "-C", "/ws/ftest", "-w", "b", "agent", "request", "process", "20261221-090000-0000"}
	if got := f.run.wait(t, 1); !slices.Equal(got[0], want) {
		t.Errorf("ran %q, want %q", got[0], want)
	}
}

// A recording left processing with no job on it (its run killed outright)
// can be processed now; one a job is processing can't.
func TestProcessStuck(t *testing.T) {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest -w b agent request ls", `{"slug":"b","requests":[
		{"schema":1,"id":"20261221-090000-0000","files":"20261221-090000-0000","kind":"recorded","created_ms":1797740000000,"status":"processing","text":"x","annotations":0,"bytes":5000}]}`)
	if w := f.do(req("GET", "/p/ftest/b/requests-panel", nil)); !strings.Contains(w.Body.String(), "Process now") {
		t.Errorf("a stuck recording has no Process now:\n%s", w.Body)
	}
	f.run.mu.Lock()
	f.run.block = make(chan struct{})
	f.run.mu.Unlock()
	if w := f.do(req("POST", "/p/ftest/b/requests/process", form("process", "20261221-090000-0000"))); w.Code != http.StatusAccepted {
		t.Fatalf("process now: %d %s", w.Code, w.Body)
	}
	f.run.wait(t, 1)
	if w := f.do(req("GET", "/p/ftest/b/requests-panel", nil)); strings.Contains(w.Body.String(), "Process now") {
		t.Error("Process now offered while a job processes it")
	}
	if w := f.do(req("POST", "/p/ftest/b/requests/process", form("process", "20261221-090000-0000"))); w.Code != http.StatusBadRequest {
		t.Errorf("processed twice at once: %d", w.Code)
	}
}

// D266: Prepare recordings builds the transcription image as a machine job.
func TestRecordingsPrepare(t *testing.T) {
	f := newFixture(t)
	if w := f.do(req("POST", "/machine/recordings/prepare", form())); w.Code != http.StatusAccepted {
		t.Fatalf("prepare: %d %s", w.Code, w.Body)
	}
	if got, want := f.run.wait(t, 1)[0], []string{testExe, "machine", "transcribe"}; !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if w := f.do(req("GET", "/machine", nil)); !strings.Contains(w.Body.String(), `action="/machine/recordings/prepare"`) {
		t.Error("the Machine page has no Prepare recordings")
	}
}
