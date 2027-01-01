package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/jobs"
)

var testHash = "sha256:" + strings.Repeat("ab", 32)

var projectShowJSON = `{"prefix":"ftest","name":"Ftest App","repo":"git@github.com:o/r.git","base_branch":"main","hash":"` + testHash + `",
 "options":[
  {"key":"cache","slot":true,"ref":"kv@1","choices":["kv@1","local:kv2@1","none"]},
  {"key":"analytics","slot":false,"ref":"stats@1","choices":["stats@1","none"]}],
 "add_choices":["kv@1","stats@1","local:kv2@1"],
 "env":[{"service":"","name":"BIND","value":"0.0.0.0"},{"service":"db","name":"PGTZ","value":"UTC"}],
 "versions":{"postgres":"16","redis":"8"},
 "worktrees":[{"slug":"b","versions":{"postgres":"18"},"env":[{"service":"","name":"BIND","value":"127.0.0.1"}]}],
 "links":[
  {"label":"Flipper","url":"{worktree.host}/flipper","from":"project","hidden":false},
  {"label":"Mailer previews","url":"{worktree.host}/rails/mailers","from":"pack web@1","hidden":true}],
 "tasks":[
  {"name":"console","command":"","source":"hidden","pack":"bin/rails console"},
  {"name":"lint","command":"bin/rubocop","source":"project","fresh":true,"terminal":true},
  {"name":"test","command":"bin/rspec","source":"project","pack":"bin/rails test"},
  {"name":"test:system","command":"bin/rails test:system","source":"pack","pack":"bin/rails test:system"}],
 "file":"\n# first line blank\nschema = 1\n"}`

const secretsJSON = `[
 {"name":"api_key","scope":"project","podman_secret":"ftest_api_key","delivery":"env API_KEY","driver":"file","set":true,"created":"2026-10-25T09:08:07Z","services":["web"],"driver_differs":false,"git_signing":false},
 {"name":"token","scope":"project","podman_secret":"ftest_token","delivery":"file","driver":"file","set":false,"created":null,"services":["web","db"],"driver_differs":false,"git_signing":false}]`

var previewJSON = `{"hash":"` + testHash + `","diff":"--- project.toml\n+++ project.toml\n@@ -1 +1 @@\n-cache = \"kv@1\"\n+cache = \"none\"\n",
 "edits":[
  {"index":0,"impact":"data","reasons":["volume cache-data is left behind"],"error":""},
  {"index":1,"impact":"check","reasons":["BIND changes for web"],"error":""},
  {"index":2,"impact":"blocked","reasons":[],"error":"worker needs cache: edit project.toml directly"}],
 "restart":["main","b"]}`

const previewKey = "--json -C /ws/ftest settings preview"

// settingsFixture is the fixture with the settings reads scripted.
func settingsFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest project show", projectShowJSON)
	f.cli.set("--json -C /ws/ftest secret ls", secretsJSON)
	f.cli.set(previewKey, previewJSON)
	return f
}

// stdinOf is the stdin of the last CLI call with args key.
func (f *fakeCLI) stdinOf(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if strings.Join(f.calls[i], " ") == key {
			return f.stdins[i], true
		}
	}
	return nil, false
}

// ended waits for the project's newest job to end.
func (f *fixture) ended(t *testing.T) jobs.Snapshot {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		js := f.s.c.Jobs.Jobs("ftest", "")
		if len(js) > 0 && js[0].State != jobs.StateRunning {
			return js[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no job of ftest ended: %+v", js)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// jsonPost is a POST of body as the page's script sends a preview.
func jsonPost(target, body string) *http.Request {
	r := httptest.NewRequest("POST", target, strings.NewReader(body))
	r.Host = testHost
	r.AddCookie(&http.Cookie{Name: "railswitch_dashboard", Value: testToken})
	r.Header.Set("Origin", "http://"+testHost)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func noCSPViolation(t *testing.T, what, body string) {
	t.Helper()
	if strings.Contains(body, " style=") || strings.Contains(body, "<style") || strings.Contains(body, "onclick") ||
		strings.Count(body, "<script") != strings.Count(body, `<script src="/static/app.js" type="module"></script>`)+strings.Count(body, `<script src="/static/stats.js" defer></script>`)+strings.Count(body, `<script src="/static/board.js" type="module"></script>`)+strings.Count(body, `<script src="/static/fonts.js"></script>`)+strings.Count(body, `<script src="/static/tab.js"></script>`) {
		t.Errorf("%s: inline style or script (CSP)", what)
	}
}

func TestSettingsPageRenders(t *testing.T) {
	f := settingsFixture(t)
	w := f.do(req("GET", "/p/ftest/settings", nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{
		"Ftest App", "git@github.com:o/r.git", `prefix <span class="mono">ftest</span>`,
		`class="sopt" data-key="cache" data-ref="kv@1"`,
		`<option value="kv@1" selected>kv@1</option>`,
		`value="local:kv2@1">`, `data-key="analytics"`, `<span class="muted">extra</span>`,
		`data-name="BIND" data-value="0.0.0.0"`,
		`data-label="Flipper" data-hidden="false"`, `<td class="muted">project</td>`,
		`data-label="Mailer previews" data-hidden="true"`, `<td class="muted">pack web@1</td>`,
		"{worktree.host}/flipper", "<code>{worktree.host}</code>, <code>{worktree.slug}</code>",
		`<span class="green">set 2026-10-25</span>`, `<span class="yellow">not set</span>`, `env <span class="mono">API_KEY</span>`, "web, db",
		`data-secret-edit="api_key"`, `action="/p/ftest/settings/secret/edit"`, `action="/p/ftest/settings/secret/rm" class="secret-rm" data-job="secret-rm" id="secret-rm-token" data-confirm="Remove the secret token?`,
		`<button class="ln danger" form="secret-rm-token"`, `<button class="ln main" form="secret-edit-api_key">Save</button>`,
		`to <span class="mono">web, db</span> · file <span class="mono">/run/secrets/token</span> · <span class="yellow">not set</span>`,
		// Set value opens in the secret's own row.
		`<div class="srow-body" data-secret-set-row hidden><form method="post" action="/p/ftest/settings/secret" class="secret-form secret-set" data-job="secret"><input type="hidden" name="name" value="token">`,
		`<input name="env" class="mono" autocomplete="off" value="API_KEY"`,
		`name="services" value="web"`, `name="services" value="db"`,
		`data-preview="/p/ftest/settings/preview"`, `action="/p/ftest/settings/secret"`, `href="/p/ftest/settings/file"`,
		`data-count="0" hidden>`, `data-open="tpl-save"`,
		`data-view="settings"`,
		`<form class="add-row" data-stage="service">`, `<option value="local:kv2@1">local:kv2@1</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// Remove only on the project's own link; a stack link gets Show.
	if n := strings.Count(body, "data-link-remove"); n != 1 {
		t.Errorf("%d Remove buttons on links, want 1", n)
	}
	if !strings.Contains(body, `class="link-show" aria-label="Show Mailer previews"`) {
		t.Error("the hidden stack link's Show box is not unticked")
	}
	noCSPViolation(t, "settings", body)

	main := f.do(req("GET", "/p/ftest", nil)).Body.String()
	if !strings.Contains(main, `<a class="hb" href="/p/ftest/settings">Settings</a>`) {
		t.Error("the header has no Settings link")
	}

	// project show failing still answers the page, with the error and the
	// raw editor's link.
	f.cli.fail("--json -C /ws/ftest project show", fmt.Errorf("project.toml: line 3: bad"))
	w = f.do(req("GET", "/p/ftest/settings", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "line 3: bad") || !strings.Contains(w.Body.String(), "Edit project.toml") {
		t.Errorf("broken project: %d %s", w.Code, w.Body)
	}
}

// The Tasks card (D156): each task by where it comes from, with the button
// its source takes; ?task= fills the Add name (the palette's "new task");
// task edits stage like any other and title by what they do.
func TestSettingsTasks(t *testing.T) {
	f := settingsFixture(t)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"options":[`, `"pack":{"ref":"local:filial-rails@1","choices":["local:filial-rails@1"]},"options":[`, 1))
	body := f.do(req("GET", "/p/ftest/settings?task=db:seed", nil)).Body.String()
	for _, want := range []string{
		`data-spanel="tasks" id="tasks" hidden>`, `data-stab="tasks" aria-expanded="false">`,
		`data-name="console" data-source="hidden" data-command=""`, `<span class="mono muted t-ro">bin/rails console</span>`, "filial-rails pack task, hidden", "data-task-restore", ">Show</button>",
		`data-name="lint" data-source="project"`, `value="bin/rubocop"`, `<button type="button" class="ln quiet" data-task-remove>Remove</button>`,
		`data-name="test" data-source="project"`, "project, replaces the filial-rails pack's", `bin/rails test">Use filial-rails pack's command</button>`, "from the filial-rails pack",
		`data-name="test:system" data-source="pack"`, "data-task-hide",
		`<input type="checkbox" class="task-fresh" checked aria-label="Run lint in a new container">`, `<input type="checkbox" class="task-fresh" aria-label="Run test in a new container">`,
		`<input type="checkbox" class="task-terminal" checked aria-label="Open lint in a terminal">`, `<input type="checkbox" class="task-terminal" aria-label="Open test in a terminal">`,
		`<form class="add-row" data-stage="task">`, `aria-label="Task name" value="db:seed"`, `aria-label="Task command" autofocus`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	noCSPViolation(t, "settings", body)
	if strings.Contains(f.do(req("GET", "/p/ftest/settings", nil)).Body.String(), `aria-label="Task command" autofocus`) {
		t.Error("no ?task=, yet the command box takes the focus")
	}

	f.cli.set(previewKey, `{"hash":"`+testHash+`","diff":"","edits":[`+strings.Repeat(`{"index":0,"impact":"none","reasons":[],"error":""},`, 8)+`{"index":8,"impact":"none","reasons":[],"error":""}],"restart":[]}`)
	list := `[{"op":"task.set","name":"lint","value":"bin/rubocop -a"},{"op":"task.set","name":"db:seed","value":"bin/rails db:seed"},{"op":"task.set","name":"test:system"},{"op":"task.unset","name":"test"},{"op":"task.unset","name":"console"},{"op":"task.fresh.add","name":"db:seed"},{"op":"task.fresh.remove","name":"lint"},{"op":"task.terminal.add","name":"db:seed"},{"op":"task.terminal.remove","name":"lint"}]`
	w := f.do(jsonPost("/p/ftest/settings/preview", list))
	if in, _ := f.cli.stdinOf(previewKey); w.Code != 200 || string(in) != list {
		t.Fatalf("%d %s; stdin %s", w.Code, w.Body, in)
	}
	for _, want := range []string{
		"Task lint: &#34;bin/rubocop&#34; → &#34;bin/rubocop -a&#34;", "Task db:seed: added, &#34;bin/rails db:seed&#34;",
		"Task test:system: hidden", "Task test: back to the pack&#39;s &#34;bin/rails test&#34;", "Task console: back to the pack&#39;s &#34;bin/rails console&#34;",
		"Task db:seed: runs in a new container", "Task lint: runs in the running app",
		"Task db:seed: opens in a terminal", "Task lint: runs as a job",
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("panel lacks %q", want)
		}
	}
}

func TestSettingsPreviewPost(t *testing.T) {
	f := settingsFixture(t)
	list := `[{"op":"option","key":"cache","ref":"none"},{"op":"env.set","name":"BIND","value":"127.0.0.1"},{"op":"link.add","label":"Admin","url":"{worktree.host}/admin"}]`
	w := f.do(jsonPost("/p/ftest/settings/preview", list))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	in, ok := f.cli.stdinOf(previewKey)
	if !ok {
		t.Fatalf("no preview call: %q", f.cli.Calls())
	}
	if string(in) != list {
		t.Errorf("preview stdin %s, want %s", in, list)
	}
	if got := w.Header().Get("X-Settings-Hash"); got != testHash {
		t.Errorf("X-Settings-Hash %q", got)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="staged"`, "3 staged changes", "data-blocked", "data-discard",
		"cache: kv@1 → none", `Env BIND: &#34;0.0.0.0&#34; → &#34;127.0.0.1&#34;`, "Link Admin: added, {worktree.host}/admin",
		`<span class="chip red">Data not carried over</span>`, "volume cache-data is left behind",
		`<span class="chip yellow">Check before applying</span>`, "BIND changes for web",
		`<span class="chip red">Blocked</span>`, "worker needs cache: edit project.toml directly",
		`data-undo="2"`, "Restart the 2 affected running worktrees now", "main, b",
		`<button class="ln main" disabled>Apply 3 changes</button>`,
		`value="` + testHash + `"`, "See the project.toml diff", "&#43;cache = &#34;none&#34;",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel lacks %q", want)
		}
	}
	noCSPViolation(t, "staged", body)

	// No blocked edit: Apply is on; no restart: no checkbox.
	f.cli.set(previewKey, `{"hash":"`+testHash+`","diff":"","edits":[{"index":0,"impact":"none","reasons":[],"error":""}],"restart":[]}`)
	body = f.do(jsonPost("/p/ftest/settings/preview", `[{"op":"link.hide","label":"Mailer previews"}]`)).Body.String()
	for _, want := range []string{`<span class="chip green">No data affected</span>`, `<button class="ln main">Apply 1 change</button>`, "Link Mailer previews: hidden"} {
		if !strings.Contains(body, want) {
			t.Errorf("unblocked panel lacks %q: %s", want, body)
		}
	}
	if strings.Contains(body, `name="restart"`) || strings.Contains(body, "data-blocked") {
		t.Errorf("unblocked panel: %s", body)
	}

	// The list is checked before anything runs.
	before := f.cli.count(previewKey)
	for _, bad := range []string{`{"op":"option"}`, `[{"op":"drop","key":"x"}]`, `[{"op":"option","key":"x","ref":"y","extra":1}]`, `[] []`, `not json`, `null`} {
		if w := f.do(jsonPost("/p/ftest/settings/preview", bad)); w.Code != 422 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	// Nothing staged: the empty panel, without a preview.
	w = f.do(jsonPost("/p/ftest/settings/preview", `[]`))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `data-count="0" hidden>`) {
		t.Errorf("empty: %d %s", w.Code, w.Body)
	}
	if n := f.cli.count(previewKey); n != before {
		t.Errorf("%d previews ran for bad or empty lists", n-before)
	}

	// A preview that fails as a whole keeps the cards (to undo) and blocks
	// Apply.
	f.cli.fail(previewKey, fmt.Errorf("edits: edit 0: option needs ref"))
	body = f.do(jsonPost("/p/ftest/settings/preview", `[{"op":"option","key":"cache","ref":"x"}]`)).Body.String()
	for _, want := range []string{"Preview failed: edits: edit 0: option needs ref", `data-undo="0"`, `disabled>Apply 1 change`} {
		if !strings.Contains(body, want) {
			t.Errorf("failed preview lacks %q: %s", want, body)
		}
	}
}

func TestSettingsApplyJob(t *testing.T) {
	f := settingsFixture(t)
	list := `[{"op":"option","key":"cache","ref":"none"}]`
	f.run.block = make(chan struct{})
	w := f.do(req("POST", "/p/ftest/settings/apply", form("edits", list, "hash", testHash, "restart", "1")))
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := f.run.wait(t, 1)[0]
	if want := []string{testExe, "-C", "/ws/ftest", "settings", "apply", "--if-hash", testHash, "--restart"}; !slices.Equal(got, want) {
		t.Errorf("argv %q, want %q", got, want)
	}
	if in := f.run.Stdins()[0]; string(in) != list {
		t.Errorf("stdin %q, want %q", in, list)
	}
	js := f.s.c.Jobs.Jobs("ftest", "")
	if len(js) != 1 || js[0].Spec.Slug != "" {
		t.Fatalf("not one project-level job: %+v", js)
	}
	// A project-level job blocks every worktree of the project.
	if w := f.do(req("POST", "/p/ftest/b/act/up", form())); w.Code != 409 {
		t.Errorf("worktree job during apply: %d", w.Code)
	}
	close(f.run.block)
	f.run.block = nil
	f.ended(t)

	f.do(req("POST", "/p/ftest/settings/apply", form("edits", list, "hash", testHash)))
	if got := f.run.wait(t, 2)[1]; slices.Contains(got, "--restart") {
		t.Errorf("--restart unticked: %q", got)
	}
	f.ended(t)

	for _, c := range []struct{ name, edits, hash string }{
		{"no hash", list, ""},
		{"flag as hash", list, "--restart"},
		{"empty list", `[]`, testHash},
		{"bad list", `[{"op":"nope"}]`, testHash},
	} {
		if w := f.do(req("POST", "/p/ftest/settings/apply", form("edits", c.edits, "hash", c.hash))); w.Code != 422 {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	time.Sleep(10 * time.Millisecond)
	if n := len(f.run.Argvs()); n != 2 {
		t.Errorf("%d jobs, want 2", n)
	}
}

// TestSettingsSecretNoLeak: a secret value reaches the job's stdin byte
// for byte and nothing else: not argv, the job log, log/slog output, the
// response, an event or the page.
func TestSettingsSecretNoLeak(t *testing.T) {
	const value = "s3cr\n'$(touch /tmp/x)\" `id` ; rm -rf ~ \\ é"
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)
	slog.Info("baseline") // slog's default handler goes through log

	f := settingsFixture(t)
	f.s.tick = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	sub := f.s.subscribe("ftest", "", parseSort("name"), usageDefault, "settings")
	defer f.s.unsubscribe(sub)

	var bodies []string
	for i, c := range []struct {
		form kv
		argv []string
	}{
		{kv{"name", "token", "value", value}, []string{testExe, "-C", "/ws/ftest", "secret", "set", "token"}},
		{kv{"add", "1", "name", "new_key", "services", "web", "services", "db", "env", "NEW_KEY", "value", value},
			[]string{testExe, "-C", "/ws/ftest", "secret", "add", "new_key", "--service", "web", "--service", "db", "--env", "NEW_KEY"}},
	} {
		r := req("POST", "/p/ftest/settings/secret", form(c.form...))
		r.Header.Set("Accept", "application/json")
		w := f.do(r)
		if w.Code != 202 {
			t.Fatalf("%v: %d %s", c.argv, w.Code, w.Body)
		}
		bodies = append(bodies, w.Body.String())
		if got := f.run.wait(t, i+1)[i]; !slices.Equal(got, c.argv) {
			t.Errorf("argv %q, want %q", got, c.argv)
		}
		if in := f.run.Stdins()[i]; string(in) != value {
			t.Errorf("stdin %q, want %q", in, value)
		}
		snap := f.ended(t)
		bodies = append(bodies, fmt.Sprintf("%+v", snap))
		b, _ := json.Marshal(snap)
		bodies = append(bodies, string(b))
	}
	time.Sleep(50 * time.Millisecond) // let the job events reach the page
	for drained := false; !drained; {
		select {
		case ev := <-sub.ch:
			b, _ := json.Marshal(ev)
			bodies = append(bodies, string(b))
		default:
			drained = true
		}
	}
	bodies = append(bodies, f.do(req("GET", "/p/ftest/settings", nil)).Body.String())
	logs, _ := filepath.Glob(filepath.Join(f.logs, "*.log"))
	if len(logs) != 2 {
		t.Errorf("%d job logs, want 2", len(logs))
	}
	for _, p := range logs {
		b, _ := os.ReadFile(p)
		bodies = append(bodies, string(b))
	}
	bodies = append(bodies, logBuf.String())
	for _, a := range f.run.Argvs() {
		bodies = append(bodies, strings.Join(a, " "))
	}
	for _, c := range f.cli.Calls() {
		bodies = append(bodies, strings.Join(c, " "))
	}
	for _, b := range bodies {
		for _, part := range []string{value, "s3cr", "touch /tmp/x"} {
			if strings.Contains(b, part) {
				t.Errorf("%q leaked into %q", part, b)
			}
		}
	}

	for _, c := range []struct {
		name string
		form kv
	}{
		{"no value", kv{"name", "token"}},
		{"flag name", kv{"name", "--machine", "value", "v"}},
		{"add without services", kv{"add", "1", "name", "k", "value", "v"}},
		{"flag service", kv{"add", "1", "name", "k", "services", "--machine", "value", "v"}},
		{"bad env", kv{"add", "1", "name", "k", "services", "web", "env", "A B", "value", "v"}},
	} {
		if w := f.do(req("POST", "/p/ftest/settings/secret", form(c.form...))); w.Code != 422 {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	time.Sleep(10 * time.Millisecond)
	if n := len(f.run.Argvs()); n != 2 {
		t.Errorf("%d jobs, want 2", n)
	}
}

// TestSettingsSecretEditRm: Edit runs secret edit with the delivery and
// every ticked service, Remove runs secret rm; neither has a value or a
// stdin.
func TestSettingsSecretEditRm(t *testing.T) {
	f := settingsFixture(t)
	for i, c := range []struct {
		path string
		form kv
		argv []string
	}{
		{"edit", kv{"name", "api_key", "delivery", "file", "env", "API_KEY", "services", "web", "services", "db"},
			[]string{testExe, "-C", "/ws/ftest", "secret", "edit", "api_key", "--file", "--service", "web", "--service", "db"}},
		{"edit", kv{"name", "token", "delivery", "env", "env", "TOKEN", "services", "web"},
			[]string{testExe, "-C", "/ws/ftest", "secret", "edit", "token", "--env", "TOKEN", "--service", "web"}},
		{"rm", kv{"name", "old_key"}, []string{testExe, "-C", "/ws/ftest", "secret", "rm", "old_key"}},
	} {
		r := req("POST", "/p/ftest/settings/secret/"+c.path, form(c.form...))
		r.Header.Set("Accept", "application/json")
		if w := f.do(r); w.Code != 202 {
			t.Fatalf("%v: %d %s", c.argv, w.Code, w.Body)
		}
		if got := f.run.wait(t, i+1)[i]; !slices.Equal(got, c.argv) {
			t.Errorf("argv %q, want %q", got, c.argv)
		}
		if in := f.run.Stdins()[i]; len(in) != 0 {
			t.Errorf("stdin %q, want none", in)
		}
		f.ended(t)
	}
	for _, c := range []struct {
		name, path string
		form       kv
	}{
		{"no delivery", "edit", kv{"name", "token", "services", "web"}},
		{"env without a name", "edit", kv{"name", "token", "delivery", "env", "services", "web"}},
		{"flag env", "edit", kv{"name", "token", "delivery", "env", "env", "--x", "services", "web"}},
		{"no services", "edit", kv{"name", "token", "delivery", "file"}},
		{"flag service", "edit", kv{"name", "token", "delivery", "file", "services", "--machine"}},
		{"flag name", "edit", kv{"name", "--x", "delivery", "file", "services", "web"}},
		{"flag name", "rm", kv{"name", "--x"}},
		{"no name", "rm", kv{}},
	} {
		if w := f.do(req("POST", "/p/ftest/settings/secret/"+c.path, form(c.form...))); w.Code != 422 {
			t.Errorf("%s %s: %d %s", c.path, c.name, w.Code, w.Body)
		}
	}
	// The add form's delivery: file leaves the env out, env needs one.
	r := req("POST", "/p/ftest/settings/secret", form("add", "1", "name", "k", "services", "web", "delivery", "file", "env", "K", "value", "v"))
	r.Header.Set("Accept", "application/json")
	if w := f.do(r); w.Code != 202 {
		t.Fatalf("add file: %d %s", w.Code, w.Body)
	}
	if got, want := f.run.wait(t, 4)[3], []string{testExe, "-C", "/ws/ftest", "secret", "add", "k", "--service", "web"}; !slices.Equal(got, want) {
		t.Errorf("argv %q, want %q", got, want)
	}
	f.ended(t)
	if w := f.do(req("POST", "/p/ftest/settings/secret", form("add", "1", "name", "k", "services", "web", "delivery", "env", "value", "v"))); w.Code != 422 {
		t.Errorf("add env without a name: %d", w.Code)
	}
	time.Sleep(10 * time.Millisecond)
	if n := len(f.run.Argvs()); n != 4 {
		t.Errorf("%d jobs, want 4", n)
	}
}

// kv is form's key, value list.
type kv []string

// TestSettingsGuard: the settings POSTs need the cookie and the page's
// Origin; refused, nothing runs.
func TestSettingsGuard(t *testing.T) {
	f := settingsFixture(t)
	posts := map[string]*http.Request{}
	for _, path := range []string{"/p/ftest/settings/preview", "/p/ftest/settings/apply", "/p/ftest/settings/secret", "/p/ftest/settings/secret/edit", "/p/ftest/settings/secret/rm", "/p/ftest/settings/file"} {
		posts[path] = req("POST", path, form("name", "token", "value", "v", "edits", "[]", "hash", testHash, "text", "x"))
	}
	for path, r := range posts {
		for _, c := range []struct {
			name   string
			mutate func(*http.Request)
			code   int
		}{
			{"no cookie", func(r *http.Request) { r.Header.Del("Cookie") }, 401},
			{"foreign Origin", func(r *http.Request) { r.Header.Set("Origin", "http://b.ftest.localhost") }, 403},
			{"no Origin", func(r *http.Request) { r.Header.Del("Origin") }, 403},
		} {
			rr := r.Clone(context.Background())
			c.mutate(rr)
			if w := f.do(rr); w.Code != c.code {
				t.Errorf("%s %s: %d, want %d", path, c.name, w.Code, c.code)
			}
		}
	}
	for _, path := range []string{"/p/ftest/settings", "/p/ftest/settings/file"} {
		r := req("GET", path, nil)
		r.Header.Del("Cookie")
		if w := f.do(r); w.Code != 401 {
			t.Errorf("GET %s without cookie: %d", path, w.Code)
		}
	}
	if calls := f.cli.Calls(); len(calls) != 0 {
		t.Errorf("CLI calls on refusal: %q", calls)
	}
	time.Sleep(10 * time.Millisecond)
	if got := f.run.Argvs(); len(got) != 0 {
		t.Errorf("jobs on refusal: %q", got)
	}
}

// TestSettingsFileConflict: the raw editor shows the file and its hash;
// Save runs project write with the text on stdin; a refusal for an
// outside change marks the job, which the page turns into its reload
// offer while the text stays.
func TestSettingsFileConflict(t *testing.T) {
	f := settingsFixture(t)
	w := f.do(req("GET", "/p/ftest/settings/file", nil))
	body := w.Body.String()
	for _, want := range []string{
		`<input type="hidden" name="hash" value="` + testHash + `">`,
		"aria-label=\"project.toml\">\n\n# first line blank\nschema = 1\n</textarea>",
		`id="file-conflict" class="red" hidden`, `<a href="/p/ftest/settings/file">Reload the file</a>`,
		`data-view="settingsfile"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("file page lacks %q", want)
		}
	}
	noCSPViolation(t, "file", body)

	f.run.out = "railswitch: project.toml changed since it was read; reload it\n"
	f.run.exit = 1
	text := "schema = 1\r\nname = \"x\"\r\n"
	w = f.do(req("POST", "/p/ftest/settings/file", form("hash", testHash, "text", text)))
	if w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got, want := f.run.wait(t, 1)[0], []string{testExe, "-C", "/ws/ftest", "project", "write", "--if-hash", testHash}; !slices.Equal(got, want) {
		t.Errorf("argv %q, want %q", got, want)
	}
	if in := f.run.Stdins()[0]; string(in) != "schema = 1\nname = \"x\"\n" {
		t.Errorf("stdin %q", in)
	}
	snap := f.ended(t)
	if snap.Spec.Slug != "" || snap.State != jobs.StateFailed {
		t.Errorf("job %+v", snap)
	}
	// The settings pages' jobs fragment marks it.
	sub := f.s.subscribe("ftest", "", parseSort("name"), usageDefault, "settings")
	defer f.s.unsubscribe(sub)
	f.s.mu.Lock()
	html, err := render("jobs", f.s.subJobs(sub, f.s.c.Jobs.Jobs("ftest", "")))
	f.s.mu.Unlock()
	if err != nil || !strings.Contains(html, `data-state="failed" data-conflict`) || !strings.Contains(html, "changed since it was read") {
		t.Errorf("jobs fragment %s (%v)", html, err)
	}

	for _, c := range []struct{ name, hash, text string }{
		{"no hash", "", "schema = 1\n"},
		{"empty", testHash, " \n"},
	} {
		if w := f.do(req("POST", "/p/ftest/settings/file", form("hash", c.hash, "text", c.text))); w.Code != 422 {
			t.Errorf("%s: %d", c.name, w.Code)
		}
	}
}

// TestSettingsViewJobs: a settings page's stream carries the project's
// jobs only, not a worktree's.
func TestSettingsViewJobs(t *testing.T) {
	f := settingsFixture(t)
	f.do(req("POST", "/p/ftest/main/act/up", form()))
	f.ended(t)
	f.do(req("POST", "/p/ftest/settings/apply", form("edits", `[{"op":"link.hide","label":"Mailer previews"}]`, "hash", testHash)))
	f.ended(t)
	sub := f.s.subscribe("ftest", "", parseSort("name"), usageDefault, "settings")
	defer f.s.unsubscribe(sub)
	var ids []string
	for drained := false; !drained; {
		select {
		case ev := <-sub.ch:
			ids = append(ids, ev.ID)
			if ev.ID == "jobs" && (strings.Contains(ev.HTML, "<b>up</b>") || !strings.Contains(ev.HTML, "settings apply")) {
				t.Errorf("settings jobs fragment %s", ev.HTML)
			}
		default:
			drained = true
		}
	}
	if !slices.Contains(ids, "jobs") || slices.Contains(ids, "list") || slices.Contains(ids, "detail") {
		t.Errorf("settings stream sent %q", ids)
	}
}

// TestStaleMarker: a worktree running older units says "restart to
// apply" in its row and its detail.
func TestStaleMarker(t *testing.T) {
	f := newFixture(t)
	ov := strings.Replace(ftestOverview("jb/b", "up", "null"), `"base":false,"state":"up"`, `"base":false,"state":"up","stale":true`, 1)
	f.cli.set("--json -C /ws/ftest overview", ov)
	body := f.do(req("GET", "/p/ftest/b", nil)).Body.String()
	row := body[strings.Index(body, `id="row-b"`):]
	row = row[:strings.Index(row, "</tr>")]
	if !strings.Contains(row, `<div class="stale">restart to apply</div>`) {
		t.Errorf("row b: %s", row)
	}
	main := body[strings.Index(body, `id="row-main"`):]
	main = main[:strings.Index(main, "</tr>")]
	if strings.Contains(main, "restart to apply") {
		t.Errorf("row main: %s", main)
	}
	detail := body[strings.Index(body, `id="detail"`):]
	if d := detail[:strings.Index(detail, "</section>")]; !strings.Contains(d, "restart to apply") || !strings.Contains(d, `apply the new ones"><svg`) {
		t.Error("detail of b has no marker, or no Restart button beside its menu's")
	}
	if body := f.do(req("GET", "/p/ftest/main", nil)).Body.String(); strings.Contains(body[strings.Index(body, `id="detail"`):strings.Index(body, `id="jobs"`)], "restart to apply") {
		t.Error("detail of main has the marker")
	}
}

// The Tasks tab names the pack by its ref without the source or version.
func TestPackName(t *testing.T) {
	for ref, want := range map[string]string{"rails@1": "rails", "local:filial-rails@1": "filial-rails", "lib:acme/django@2": "django", "": "app"} {
		if got := (packRow{Ref: ref}).Name(); got != want {
			t.Errorf("%q: %q, want %q", ref, got, want)
		}
	}
}

// TestSettingsNvim (D246): the nvim tab edits [tools.nvim]'s repo and ref
// when the project has nvim, and points at project.toml when it hasn't;
// a staged nvim.set reads as what it changes.
func TestSettingsNvim(t *testing.T) {
	f := settingsFixture(t)
	body := f.do(req("GET", "/p/ftest/settings", nil)).Body.String()
	for _, want := range []string{`data-stab="nvim" aria-expanded="false">`, `data-spanel="nvim"`, "This project has no nvim", "[tools.nvim]"} {
		if !strings.Contains(body, want) {
			t.Errorf("no nvim: page lacks %q", want)
		}
	}
	if strings.Contains(body, `class="mono nvim-key"`) {
		t.Errorf("no nvim: the page has nvim's fields")
	}

	f = newFixture(t)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"file":`, `"nvim":{"config_repo":"https://github.com/u/cfg.git","config_ref":""},"file":`, 1))
	f.cli.set("--json -C /ws/ftest secret ls", secretsJSON)
	f.cli.set(previewKey, `{"hash":"`+testHash+`","diff":"","edits":[{"index":0,"impact":"none","reasons":[],"error":""},{"index":1,"impact":"none","reasons":[],"error":""}],"restart":[]}`)
	body = f.do(req("GET", "/p/ftest/settings", nil)).Body.String()
	for _, want := range []string{
		`id="nvim-repo" class="mono nvim-key" data-key="config_repo" data-orig="https://github.com/u/cfg.git" value="https://github.com/u/cfg.git"`,
		`id="nvim-ref" class="mono nvim-key" data-key="config_ref" data-orig="" value=""`,
		"railswitch nvim reset-config", "Update nvim config",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("nvim: page lacks %q", want)
		}
	}
	if strings.Contains(body, "This project has no nvim") {
		t.Errorf("nvim: says the project has none")
	}
	noCSPViolation(t, "settings", body)

	list := `[{"op":"nvim.set","key":"config_repo","value":"https://github.com/u/new.git"},{"op":"nvim.set","key":"config_ref","value":"v2"}]`
	body = f.do(jsonPost("/p/ftest/settings/preview", list)).Body.String()
	for _, want := range []string{`nvim config repo: &#34;https://github.com/u/cfg.git&#34; → &#34;https://github.com/u/new.git&#34;`, `nvim config branch or tag: &#34;v2&#34;`} {
		if !strings.Contains(body, want) {
			t.Errorf("staged lacks %q: %s", want, body)
		}
	}
	if in, _ := f.cli.stdinOf(previewKey); string(in) != list {
		t.Errorf("preview stdin %s, want %s", in, list)
	}
}

// TestSettingsToolStart (D248): the Pack tab lists each tool service with
// when it starts; a staged service.start reads as what it changes.
func TestSettingsToolStart(t *testing.T) {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"file":`, `"tools":[{"service":"browser","start":"on-demand"},{"service":"mail","start":"up"}],"file":`, 1))
	f.cli.set("--json -C /ws/ftest secret ls", secretsJSON)
	f.cli.set(previewKey, `{"hash":"`+testHash+`","diff":"","edits":[{"index":0,"impact":"none","reasons":[],"error":""}],"restart":[]}`)
	body := f.do(req("GET", "/p/ftest/settings", nil)).Body.String()
	for _, want := range []string{
		`<label class="tool-start-pick" data-service="browser" data-orig="on-demand"><span class="sopt-key"><b>browser</b></span><select class="tool-start-sel" aria-label="When browser starts"><option value="up">Starts with up</option><option value="on-demand" selected>On demand</option></select></label>`,
		`<label class="tool-start-pick" data-service="mail" data-orig="up">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	noCSPViolation(t, "settings", body)

	list := `[{"op":"service.start","key":"mail","value":"on-demand"}]`
	body = f.do(jsonPost("/p/ftest/settings/preview", list)).Body.String()
	if want := "mail: starts on demand, not with up"; !strings.Contains(body, want) {
		t.Errorf("staged lacks %q: %s", want, body)
	}
}

// Each section's heading says what it holds, and warns where it needs you.
func TestSettingsFold(t *testing.T) {
	v := settingsView{
		Project: projectShow{Pack: packRow{Ref: "rails@1"}, Env: []envRow{{Name: "A"}}, Tasks: []task{{Name: "test"}, {Name: "old", Source: "hidden"}, {Name: "lint"}}},
		Options: []optionView{{Key: "database", Ref: "pg@1"}, {Key: "cache", Ref: "none", Unused: true}},
		Hooks:   []hookListView{{Name: "deps"}, {Name: "start", Text: "bin/x"}}, AgentSetups: []hookListView{{Name: "bot", Text: "y"}},
		Links:    []linkRowView{{Label: "App"}, {Label: "Mail", Hidden: true}},
		Firewall: newFirewallView(firewallShow{Default: "enforce", Effective: "log", Allow: map[string][]string{"app": {"a.example", "b.example"}}}, ""),
		Secrets:  []secretView{{Name: "a", Set: true}, {Name: "b"}},
	}
	for key, want := range map[string]foldView{
		"pack":     {Sum: "rails@1 and 1 option"},
		"firewall": {Sum: "Log only, 2 allowed hosts", Warn: true},
		"commands": {Sum: "start, bot"},
		"env":      {Sum: "1 variable"},
		"links":    {Sum: "1 link, 1 hidden"},
		"tasks":    {Sum: "test, lint"},
		"secrets":  {Sum: "1 of 2 not set", Warn: true},
		"nvim":     {Sum: "Not in this project"},
	} {
		if got := v.Fold(key); got.Sum != want.Sum || got.Warn != want.Warn || got.Label == "" {
			t.Errorf("%s: %+v, want %+v", key, got, want)
		}
	}
	v.Secrets[1].Set = true
	if got := v.Fold("secrets"); got.Sum != "All set" || got.Warn {
		t.Errorf("secrets all set: %+v", got)
	}
}

// A variable's title names the service it is for, and its old value is
// that service's own.
func TestEnvEditTitle(t *testing.T) {
	show := projectShow{Env: []envRow{{Name: "A", Value: "1"}, {Service: "db", Name: "A", Value: "2"}},
		Worktrees: []worktreeOverride{{Slug: "b", Env: []envRow{{Name: "A", Value: "4"}}}}}
	for want, e := range map[string]edit{
		`Env A: "1" → "3"`:              {Op: "env.set", Name: "A", Value: "3"},
		`Env A for db: "2" → "3"`:       {Op: "env.set", Key: "db", Name: "A", Value: "3"},
		`Env A for web: added, "3"`:     {Op: "env.set", Key: "web", Name: "A", Value: "3"},
		`Env A in b: "4" → "3"`:         {Op: "env.set", Worktree: "b", Name: "A", Value: "3"},
		`Env A for db in b: added, "3"`: {Op: "env.set", Worktree: "b", Key: "db", Name: "A", Value: "3"},
		`Env A for db: removed`:         {Op: "env.unset", Key: "db", Name: "A"},
	} {
		if got := editTitle(show, e); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// The worktree's Settings tab (D328): its own variables to edit, the
// project's to override unless it did, and both sides' pinned versions.
func TestWorktreeSettingsPanel(t *testing.T) {
	f := settingsFixture(t)
	w := f.do(req("GET", "/p/ftest/b/settings-panel", nil))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	contains(t, "panel", body,
		`<tr class="env" data-worktree="b" data-service="" data-name="BIND" data-value="127.0.0.1">`,
		`<input type="hidden" name="worktree" value="b">`, `<option>db</option>`,
		`replaced here`, `data-env-override data-name="PGTZ" data-value="UTC" data-service="db"`,
		`<td class="mono">postgres</td><td><b class="mono">18</b></td><td class="mono">16</td>`,
		`<td class="mono">redis</td><td><span class="muted">as the project</span></td><td class="mono">8</td>`,
		`href="/p/ftest/settings/file"`)
	if strings.Contains(body, `data-env-override data-name="BIND"`) {
		t.Error("BIND is replaced here, and still offered")
	}
	noCSPViolation(t, "panel", body)
	contains(t, "page", f.do(req("GET", "/p/ftest/b", nil)).Body.String(),
		`data-tab="settings"`, `<section id="wtset"`, `<section id="staged"`, `data-preview="/p/ftest/settings/preview"`)
}

// The staged bar's title line carries the strongest warning of its cards,
// so it still shows when they are folded away.
func TestStagedWorst(t *testing.T) {
	edits := []edit{{Op: "env.unset", Name: "A"}, {Op: "env.unset", Name: "B"}, {Op: "env.unset", Name: "C"}}
	for _, c := range []struct {
		impacts [3]string
		want    string
	}{
		{[3]string{"none", "none", "none"}, "No data affected"},
		{[3]string{"check", "network", "none"}, "Opens network access"},
		{[3]string{"network", "data", "none"}, "Data not carried over"},
		{[3]string{"blocked", "data", "check"}, "Blocked"},
		{[3]string{"data", "new-label", "blocked"}, "new-label"},
	} {
		var doc previewDoc
		for i, im := range c.impacts {
			doc.Edits = append(doc.Edits, editResult{Index: i, Impact: im})
		}
		if got := newStaged("", projectShow{}, edits, doc, nil).Worst.Label; got != c.want {
			t.Errorf("%v: %q, want %q", c.impacts, got, c.want)
		}
	}
}
