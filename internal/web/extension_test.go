package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/attachments"
)

func extReq(method, target, token, origin, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = testHost
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("X-Railswitch-Extension-Protocol", "1")
	return r
}

// D257, D258: the /ext/ routes take only an extension's Origin and the
// extension token, never the cookie; the token works nowhere else.
func TestExtensionRoutes(t *testing.T) {
	f := newFixture(t)
	f.s.c.Data = t.TempDir()
	const moz = "moz-extension://4b1c0e2a-1111-2222-3333-444455556666"

	// no token yet: refused, and the cookie doesn't help
	r := extReq("GET", "/ext/hello?host=b.ftest.localhost", "", moz, "")
	r.AddCookie(&http.Cookie{Name: "railswitch_dashboard", Value: testToken})
	if w := f.do(r); w.Code != http.StatusUnauthorized {
		t.Fatalf("cookie only: %d", w.Code)
	}
	// the Machine page makes and shows it
	w := f.do(req("GET", "/machine/extension-token", nil))
	tok := strings.TrimSpace(w.Body.String())
	if w.Code != 200 || len(tok) != 64 {
		t.Fatalf("token: %d %q", w.Code, tok)
	}
	if fi, err := os.Stat(filepath.Join(f.s.c.Data, "dashboard", "extension-token")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", fi, err)
	}
	// a web page's origin is refused even with the token
	for _, o := range []string{"null", "http://evil.localhost", "moz-extension://", "chrome-extension://x/y"} {
		if w := f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, o, "")); w.Code != http.StatusForbidden {
			t.Errorf("origin %q: %d", o, w.Code)
		}
	}
	// no origin at all (Firefox's GET): the token decides
	if w := f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, "", "")); w.Code != 200 {
		t.Errorf("no origin: %d", w.Code)
	}
	if w := f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", "", "", "")); w.Code != http.StatusUnauthorized {
		t.Errorf("no origin, no token: %d", w.Code)
	}
	// preflight
	if w := f.do(extReq("OPTIONS", "/ext/requests", "", moz, "")); w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != moz {
		t.Errorf("preflight: %d %v", w.Code, w.Header())
	}
	// hello for a worktree's app, and for another page
	w = f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, moz, ""))
	var hello struct {
		Protocol int `json:"protocol"`
		Worktree *extWorktree
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &hello) != nil || hello.Worktree == nil || hello.Worktree.Slug != "b" || hello.Worktree.Prefix != "ftest" || hello.Worktree.Agent == nil {
		t.Fatalf("hello: %d %s", w.Code, w.Body)
	}
	w = f.do(extReq("GET", "/ext/hello?host=example.com", tok, moz, ""))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"worktree":null`) {
		t.Errorf("hello elsewhere: %d %s", w.Code, w.Body)
	}
	// an old extension
	r = extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, moz, "")
	r.Header.Set("X-Railswitch-Extension-Protocol", "0")
	if w := f.do(r); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "extension_too_old") {
		t.Errorf("old extension: %d %s", w.Code, w.Body)
	}
	// a request goes to agent request on stdin
	f.cli.mu.Lock()
	f.cli.out["--json -C /ws/ftest -w b agent request"] = `{"id":"20261220-150000-abcd","status":"queued"}`
	f.cli.mu.Unlock()
	w = f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost", tok, moz, `{"v":1}`))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"queued"`) || !strings.Contains(w.Body.String(), "/p/ftest/b#requests") {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	f.cli.mu.Lock()
	last := string(f.cli.stdins[len(f.cli.stdins)-1])
	f.cli.mu.Unlock()
	if last != `{"v":1}` {
		t.Errorf("stdin %q", last)
	}
	if w := f.do(extReq("POST", "/ext/requests?host=evil.localhost", tok, moz, `{}`)); w.Code != http.StatusNotFound {
		t.Errorf("request elsewhere: %d", w.Code)
	}
	// the extension token is no cookie
	r = httptest.NewRequest("GET", "/", nil)
	r.Host = testHost
	r.AddCookie(&http.Cookie{Name: "railswitch_dashboard", Value: tok})
	if w := f.do(r); w.Code != http.StatusUnauthorized {
		t.Errorf("token as cookie: %d", w.Code)
	}
	// New token: the old one stops working
	w = f.do(req("POST", "/machine/extension-token/new", url.Values{}))
	if nt := strings.TrimSpace(w.Body.String()); w.Code != 200 || nt == tok || len(nt) != 64 {
		t.Fatalf("new token: %d %q", w.Code, nt)
	}
	if w := f.do(extReq("GET", "/ext/hello?host=b.ftest.localhost", tok, moz, "")); w.Code != http.StatusUnauthorized {
		t.Errorf("old token: %d", w.Code)
	}
}

// D260: the Requests tab lists requests, shows their screenshots by
// exact name and deletes the selected ones as a job.
func TestRequestsTab(t *testing.T) {
	f := newFixture(t)
	f.cli.mu.Lock()
	f.cli.out["--json -C /ws/ftest -w b agent request ls"] = `{"slug":"b","requests":[{"schema":1,"id":"20261220-150000-abcd","created_ms":1797750000000,"status":"queued","text":"Make it <b>blue</b>\nplease","annotations":2,"bytes":2048,"queue":3}]}`
	f.cli.mu.Unlock()
	w := f.do(req("GET", "/p/ftest/b/requests-panel", nil))
	body := w.Body.String()
	for _, want := range []string{"Make it &lt;b&gt;blue&lt;/b&gt;", "/p/ftest/b/request-file?id=20261220-150000-abcd&amp;file=2.png", "1 queued", `value="20261220-150000-abcd"`, `data-select-all="id"`} {
		if !strings.Contains(body, want) {
			t.Errorf("panel lacks %q:\n%s", want, body)
		}
	}
	for _, bad := range []string{"/p/ftest/b/request-file?id=20261220-150000-abcd&file=..%2f..%2fx", "/p/ftest/b/request-file?id=x&file=1.png", "/p/ftest/b/request-file?id=20261220-150000-abcd&file=request.md", "/p/ftest/b/request-file?id=20261220-150000-abcd&file=1.png"} {
		if w := f.do(req("GET", bad, nil)); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := f.do(req("POST", "/p/ftest/b/requests/rm", url.Values{"id": {"20261220-999999-0000"}})); w.Code != http.StatusBadRequest {
		t.Errorf("rm of an unlisted request: %d", w.Code)
	}
	if w := f.do(req("POST", "/p/ftest/b/requests/rm", url.Values{"id": {"20261220-150000-abcd"}})); w.Code != http.StatusAccepted {
		t.Errorf("rm: %d %s", w.Code, w.Body)
	}
}

// The Requests tab reads the records agent request ls prints: every field
// it shows comes through, a failed recording's too (the contract fixture's
// request didn't fail, D197).
func TestRequestRecordRoundTrip(t *testing.T) {
	in := attachments.Record{Schema: 1, ID: "20261220-150000-abcd", Created: 1797750000123, Status: attachments.Failed, Text: "t", Annotations: 3, Bytes: 4096, Queue: 2,
		Kind: attachments.KindRecorded, DurationMS: 83000, Error: "why"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out requestRecord
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	want := requestRecord{ID: in.ID, Kind: in.Kind, CreatedMS: in.Created, Status: in.Status, Text: in.Text, Annotations: in.Annotations, DurationMS: in.DurationMS, Error: in.Error, Bytes: in.Bytes}
	if out != want {
		t.Errorf("got %+v, want %+v", out, want)
	}
}

// A refusal from agent request reaches the extension as its message.
func TestExtensionRequestRefused(t *testing.T) {
	f := newFixture(t)
	f.s.c.Data = t.TempDir()
	tok, err := f.s.extToken(true)
	if err != nil {
		t.Fatal(err)
	}
	f.cli.mu.Lock()
	f.cli.errs["--json -C /ws/ftest -w b agent request"] = errors.New("railswitch: the agent in b started before annotated requests: stop it and start it again")
	f.cli.mu.Unlock()
	w := f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost", tok, "moz-extension://x", `{"v":1}`))
	var b struct{ Message string }
	if w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &b) != nil || !strings.Contains(b.Message, "stop it and start it again") {
		t.Errorf("refusal: %d %s", w.Code, w.Body)
	}
}

// Output before the document (a note a step printed) doesn't hide it;
// output without one is shown in the refusal.
func TestExtensionRequestOutput(t *testing.T) {
	f := newFixture(t)
	f.s.c.Data = t.TempDir()
	tok, err := f.s.extToken(true)
	if err != nil {
		t.Fatal(err)
	}
	key := "--json -C /ws/ftest -w b agent request"
	f.cli.mu.Lock()
	f.cli.out[key] = "note: something\n{\"id\":\"20261220-150000-abcd\",\"status\":\"sent\"}\n"
	f.cli.mu.Unlock()
	if w := f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost", tok, "moz-extension://x", `{"v":1}`)); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"sent"`) {
		t.Errorf("with a note first: %d %s", w.Code, w.Body)
	}
	f.cli.mu.Lock()
	f.cli.out[key] = "queued request 20261220-150000-abcd\n"
	f.cli.mu.Unlock()
	if w := f.do(extReq("POST", "/ext/requests?host=b.ftest.localhost", tok, "moz-extension://x", `{"v":1}`)); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "queued request 20261220") {
		t.Errorf("no document: %d %s", w.Code, w.Body)
	}
}
