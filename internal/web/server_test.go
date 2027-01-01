package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func form(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return v
}

// TestActions: each POST runs the job argv it names, or refuses with the
// right status and runs nothing.
func TestActions(t *testing.T) {
	ws := []string{testExe, "-C", "/ws/ftest"}
	wsb := append(slices.Clone(ws), "-w", "b")
	for _, c := range []struct {
		name   string
		path   string
		form   url.Values
		code   int
		argv   []string // nil = no job
		bodyIn string
	}{
		{"add", "/p/ftest/worktrees", form("branch", "jb/x", "name", "x", "up", "on"), 202, append(slices.Clone(ws), "wt", "add", "--name", "x", "--up", "jb/x"), ""},
		{"add plain", "/p/ftest/worktrees", form("branch", "jb/x"), 202, append(slices.Clone(ws), "wt", "add", "jb/x"), ""},
		{"add no branch", "/p/ftest/worktrees", form("name", "x"), 422, nil, "branch"},
		{"add flag branch", "/p/ftest/worktrees", form("branch", "--force"), 422, nil, "branch"},
		{"add unknown project", "/p/nope/worktrees", form("branch", "jb/x"), 404, nil, ""},
		{"remove", "/p/ftest/b/remove", form(), 202, append(slices.Clone(ws), "wt", "rm", "b"), ""},
		{"remove force wrong", "/p/ftest/b/remove", form("force", "1", "confirm", "wrong"), 422, nil, "type"},
		{"remove force", "/p/ftest/b/remove", form("force", "1", "confirm", "b"), 202, append(slices.Clone(ws), "wt", "rm", "--force", "b"), ""},
		{"remove base", "/p/ftest/main/remove", form(), 422, nil, "base"},
		{"rename", "/p/ftest/b/rename", form("name", "new-b"), 202, append(slices.Clone(ws), "wt", "rename", "--up", "b", "new-b"), ""},
		{"rename to a flag", "/p/ftest/b/rename", form("name", "--up"), 422, nil, "name"},
		{"rename base", "/p/ftest/main/rename", form("name", "x"), 422, nil, "base"},
		{"down", "/p/ftest/b/down", form(), 202, append(slices.Clone(wsb), "down", "--yes"), ""},
		{"down unknown", "/p/ftest/nope/down", form(), 404, nil, ""},
		{"remove unknown", "/p/ftest/nope/remove", form(), 404, nil, ""},
		{"act unknown slug", "/p/ftest/nope/act/up", form(), 404, nil, ""},
		{"act unknown project", "/p/nope/b/act/up", form(), 404, nil, ""},
		{"act unknown action", "/p/ftest/b/act/down", form(), 404, nil, ""},
		{"stop", "/p/ftest/b/act/stop", form(), 202, append(slices.Clone(wsb), "stop"), ""},
		{"restart", "/p/ftest/main/act/restart", form(), 202, append(slices.Clone(ws), "-w", "main", "restart"), ""},
		{"terminal", "/p/ftest/b/act/term", form(), 202, append(slices.Clone(wsb), "term"), ""},
		{"nvim", "/p/ftest/b/act/nvim", form(), 202, append(slices.Clone(wsb), "nvim", "--new-term"), ""},
		{"agent console", "/p/ftest/b/act/agent", form(), 202, append(slices.Clone(wsb), "agent", "--new-term"), ""},
		{"restart a service", "/p/ftest/b/restart/web", form(), 202, append(slices.Clone(wsb), "restart", "web"), ""},
		{"restart an unknown service", "/p/ftest/b/restart/nope", form(), 404, nil, ""},
		{"start a tool service", "/p/ftest/b/start/browser", form(), 202, append(slices.Clone(wsb), "start", "browser"), ""},
		{"stop a tool service", "/p/ftest/b/stop/browser", form(), 202, append(slices.Clone(wsb), "stop", "browser"), ""},
		{"start the app alone", "/p/ftest/b/start/web", form(), 202, append(slices.Clone(wsb), "start", "web"), ""},
		{"stop a data service", "/p/ftest/b/stop/db", form(), 202, append(slices.Clone(wsb), "stop", "db"), ""},
		{"stop deps", "/p/ftest/b/stop/deps", form(), 404, nil, ""},
		{"start an unknown service", "/p/ftest/b/start/nope", form(), 404, nil, ""},
		{"a oneshot's logs", "/p/ftest/b/logs/deps", form(), 202, append(slices.Clone(wsb), "logs", "deps"), ""},
		{"logs of a service Dozzle shows", "/p/ftest/b/logs/web", form(), 404, nil, ""},
		{"logs of a stopped service", "/p/ftest/b/logs/db", form(), 202, append(slices.Clone(wsb), "logs", "db"), ""},
		{"logs of an unknown service", "/p/ftest/b/logs/nope", form(), 404, nil, ""},
		{"allow live for a while", "/p/ftest/b/fw-allow/web", form("host", "pay.example.com", "for", "10m"), 202, append(slices.Clone(wsb), "fw", "allow", "--for", "10m", "web", "pay.example.com"), ""},
		{"allow live until restart", "/p/ftest/b/fw-allow/web", form("host", "pay.example.com", "for", "restart"), 202, append(slices.Clone(wsb), "fw", "allow", "web", "pay.example.com"), ""},
		{"allow live, other time", "/p/ftest/b/fw-allow/web", form("host", "pay.example.com", "for", "2h"), 422, nil, "for:"},
		{"allow live flag host", "/p/ftest/b/fw-allow/web", form("host", "--for", "for", "10m"), 422, nil, "not a host"},
		{"allow live range", "/p/ftest/b/fw-allow/web", form("host", "203.0.113.0/24", "for", "10m"), 422, nil, "not a host"},
		{"allow live meta", "/p/ftest/b/fw-allow/web", form("host", "meta:github", "for", "10m"), 422, nil, "not a host"},
		{"allow live floor", "/p/ftest/b/fw-allow/web", form("host", "169.254.169.254", "for", "10m"), 422, nil, "not a host"},
		{"allow live unknown service", "/p/ftest/b/fw-allow/nope", form("host", "pay.example.com", "for", "10m"), 404, nil, ""},
		{"agent config save", "/p/ftest/b/agent-default/promote", form("name", "claude", "hash", "sha256:h", "shared", "1", "item", ".claude/skills/x", "item", "--all"), 202, append(slices.Clone(wsb), "agent", "default", "promote", "claude", "--hash=sha256:h", "--item=.claude/skills/x", "--item=--all", "--shared"), ""},
		{"agent config save for the project", "/p/ftest/b/agent-default/promote", form("name", "claude", "hash", "sha256:h", "item", "a"), 202, append(slices.Clone(wsb), "agent", "default", "promote", "claude", "--hash=sha256:h", "--item=a"), ""},
		{"agent config save and update the others", "/p/ftest/b/agent-default/promote", form("name", "claude", "hash", "sha256:h", "shared", "", "item", "a", "all", "1"), 202, append(slices.Clone(wsb), "agent", "default", "promote", "claude", "--hash=sha256:h", "--item=a", "--all"), ""},
		{"agent config save nothing", "/p/ftest/b/agent-default/promote", form("name", "claude", "hash", "sha256:h"), 422, nil, "Tick what to save"},
		{"agent config save unseen", "/p/ftest/b/agent-default/promote", form("name", "claude", "item", "a"), 422, nil, "Tick what to save"},
		{"agent config take", "/p/ftest/b/agent-default/apply", form("name", "claude"), 202, append(slices.Clone(wsb), "agent", "default", "apply", "claude"), ""},
		{"agent config take everywhere", "/p/ftest/b/agent-default/apply", form("name", "claude", "all", "1"), 202, append(slices.Clone(wsb), "agent", "default", "apply", "claude", "--all"), ""},
		{"agent config drop own", "/p/ftest/b/agent-default/rm", form("name", "claude"), 202, append(slices.Clone(wsb), "agent", "default", "rm", "claude"), ""},
		{"agent config other", "/p/ftest/b/agent-default/changes", form("name", "claude"), 404, nil, ""},
		{"agent config flag", "/p/ftest/b/agent-default/apply", form("name", "--all"), 422, nil, "bad agent"},
		{"snapshot", "/p/ftest/b/snapshots/take", form(), 202, append(slices.Clone(wsb), "db", "snapshot"), ""},
		{"snapshot named", "/p/ftest/b/snapshots/take", form("name", "pre"), 202, append(slices.Clone(wsb), "db", "snapshot", "pre"), ""},
		{"snapshot flag", "/p/ftest/b/snapshots/take", form("name", "--yes"), 422, nil, "bad snapshot"},
		{"snapshot restore", "/p/ftest/b/snapshots/restore", form("name", "before-migrate"), 202, append(slices.Clone(wsb), "db", "snapshot", "restore", "--yes", "before-migrate"), ""},
		{"db dump", "/p/ftest/b/snapshots/dump", form(), 202, append(slices.Clone(wsb), "db", "dump"), ""},
		{"db dump rm", "/p/ftest/b/snapshots/clear", form(), 202, append(slices.Clone(ws), "db", "dump", "rm"), ""},
		{"snapshot rm", "/p/ftest/b/snapshots/rm", form("name", "before-migrate"), 202, append(slices.Clone(wsb), "db", "snapshot", "rm", "before-migrate"), ""},
		{"snapshot restore unknown", "/p/ftest/b/snapshots/restore", form("name", "nope"), 404, nil, "unknown snapshot"},
		{"snapshot other verb", "/p/ftest/b/snapshots/ls", form(), 404, nil, ""},
		{"no stack up button", "/p/ftest/b/act/stack-up", form(), 404, nil, ""},
		{"no push button", "/p/ftest/b/act/stack-push", form(), 404, nil, ""},
		{"no restack button", "/p/ftest/b/act/restack", form(), 404, nil, ""},
		{"stack switch, no stack read", "/p/ftest/b/stack/switch", form("branch", "jb/next"), 422, nil, "not another open branch"},
		{"stack switch flag", "/p/ftest/b/stack/switch", form("branch", "--orphan"), 422, nil, "bad branch"},
		{"task", "/p/ftest/b/task", form("task", "test", "args", `a "b c"`), 202, append(slices.Clone(wsb), "task", "test", "a", "b c"), ""},
		{"task term", "/p/ftest/b/task", form("task", "console", "term", "1"), 202, append(slices.Clone(wsb), "task", "--new-term", "console"), ""},
		{"task unknown", "/p/ftest/b/task", form("task", "nope"), 404, nil, ""},
		{"task bad args", "/p/ftest/b/task", form("task", "test", "args", `"x`), 422, nil, "unterminated"},
		{"agent stop", "/p/ftest/b/agent-stop", form("agent", "claude"), 202, append(slices.Clone(wsb), "agent", "stop", "claude"), ""},
		{"agent stop unknown", "/p/ftest/b/agent-stop", form("agent", "nope"), 404, nil, ""},
		{"agent stop flag", "/p/ftest/b/agent-stop", form("agent", "--all"), 404, nil, ""},
		{"agent setup", "/p/ftest/b/agent-setup", form("agent", "claude"), 202, append(slices.Clone(wsb), "agent", "setup", "--again", "claude"), ""},
		{"agent setup unknown", "/p/ftest/b/agent-setup", form("agent", "nope"), 404, nil, ""},
		{"agent update", "/p/ftest/b/agent-update", form("agent", "claude"), 202, append(slices.Clone(wsb), "agent", "update", "claude"), ""},
		{"agent update unknown", "/p/ftest/b/agent-update", form("agent", "nope"), 404, nil, ""},
		{"agent update flag", "/p/ftest/b/agent-update", form("agent", "--all"), 404, nil, ""},
	} {
		f := newFixture(t)
		w := f.do(req("POST", c.path, c.form))
		if w.Code != c.code {
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, w.Body, c.code)
			continue
		}
		if !strings.Contains(w.Body.String(), c.bodyIn) {
			t.Errorf("%s: body %q lacks %q", c.name, w.Body, c.bodyIn)
		}
		if c.argv == nil {
			time.Sleep(10 * time.Millisecond)
			if got := f.run.Argvs(); len(got) != 0 {
				t.Errorf("%s: ran %q", c.name, got)
			}
			continue
		}
		if got := f.run.wait(t, 1)[0]; !slices.Equal(got, c.argv) {
			t.Errorf("%s: argv %q, want %q", c.name, got, c.argv)
		}
	}
}

// TestNvimUpdateAction (D245): Update config runs `nvim update
// --restart` only for a project with a config_repo (nvim_update) and a
// worktree whose nvim has a unit; otherwise it is 404 and runs nothing.
func TestNvimUpdateAction(t *testing.T) {
	nvim := `{"service":"nvim","role":"tool","state":"active/running","container":"ftest-b-nvim","restartable":true},`
	ov := func(update bool, svc string) string {
		o := strings.Replace(ftestOverview("jb/b", "up", "null"), `"services":[{"service":"web","role":"app","state":"active/running","container"`, `"services":[`+svc+`{"service":"web","role":"app","state":"active/running","container"`, 1)
		if update {
			o = strings.Replace(o, `{"prefix":"ftest",`, `{"prefix":"ftest","nvim_update":true,`, 1)
		}
		return o
	}
	want := []string{testExe, "-C", "/ws/ftest", "-w", "b", "nvim", "update", "--restart"}
	for _, c := range []struct {
		name   string
		update bool
		svc    string
		code   int
	}{
		{"config_repo and nvim", true, nvim, 202},
		{"no config_repo", false, nvim, 404},
		{"no nvim", true, "", 404},
		{"nvim on demand", true, strings.Replace(nvim, `"restartable":true`, `"restartable":false`, 1), 404},
	} {
		f := newFixture(t)
		f.cli.set("--json -C /ws/ftest overview", ov(c.update, c.svc))
		w := f.do(req("POST", "/p/ftest/b/nvim-update", form()))
		if w.Code != c.code {
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, w.Body, c.code)
			continue
		}
		if c.code != 202 {
			time.Sleep(10 * time.Millisecond)
			if got := f.run.Argvs(); len(got) != 0 {
				t.Errorf("%s: ran %q", c.name, got)
			}
			continue
		}
		if got := f.run.wait(t, 1)[0]; !slices.Equal(got, want) {
			t.Errorf("%s: argv %q, want %q", c.name, got, want)
		}
	}
}

// TestAcceptedJSON: a fetch gets the job id as JSON.
func TestAcceptedJSON(t *testing.T) {
	f := newFixture(t)
	r := req("POST", "/p/ftest/b/act/up", form())
	r.Header.Set("Accept", "application/json")
	w := f.do(r)
	var got struct{ ID, Label string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != 202 || err != nil || got.ID == "" || got.Label != "start" {
		t.Errorf("%d %q (%v)", w.Code, w.Body, err)
	}
	r = req("POST", "/jobs/"+got.ID+"/cancel", form())
	if w := f.do(r); w.Code != 202 {
		t.Errorf("cancel: %d %q", w.Code, w.Body)
	}
	if w := f.do(req("POST", "/jobs/nope/cancel", form())); w.Code != 404 {
		t.Errorf("cancel unknown: %d", w.Code)
	}
}

// TestBusy: a second job for a busy worktree is 409.
func TestBusy(t *testing.T) {
	f := newFixture(t)
	f.run.block = make(chan struct{})
	if w := f.do(req("POST", "/p/ftest/b/act/up", form())); w.Code != 202 {
		t.Fatalf("first: %d", w.Code)
	}
	w := f.do(req("POST", "/p/ftest/b/act/stop", form()))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "busy: start") {
		t.Errorf("second: %d %q", w.Code, w.Body)
	}
	if w := f.do(req("POST", "/p/ftest/worktrees", form("branch", "jb/y"))); w.Code != 409 {
		t.Errorf("project job while b busy: %d", w.Code)
	}
	if w := f.do(req("POST", "/p/ftest/main/act/up", form())); w.Code != 202 {
		t.Errorf("other worktree: %d %q", w.Code, w.Body)
	}
}

// TestColors: the editor runs `dashboard colors set|reset` through the
// CLI, synchronously, and refuses bad input.
func TestColors(t *testing.T) {
	f := newFixture(t)
	f.cli.set("dashboard colors set --base paper accent=#7C3AED", "")
	f.cli.set("dashboard colors set --dark --base solar", "")
	f.cli.set("dashboard colors reset --dark", "")
	for _, c := range []struct {
		path string
		form url.Values
		code int
		call string
	}{
		{"/colors", form("mode", "light", "base", "paper", "accent", "#7C3AED", "sel", "#000000", "nope", "#000000"), 200, "dashboard colors set --base paper accent=#7C3AED"},
		{"/colors", form("mode", "dark", "base", "solar"), 200, "dashboard colors set --dark --base solar"},
		{"/colors", form("mode", "light", "base", "paper", "accent", "red"), 422, ""},
		{"/colors", form("mode", "light", "base", "nope"), 422, ""},
		{"/colors", form("mode", "sepia", "base", "paper"), 422, ""},
	} {
		before := len(f.cli.Calls())
		w := f.do(req("POST", c.path, c.form))
		if w.Code != c.code {
			t.Errorf("%s %v: %d %q, want %d", c.path, c.form, w.Code, w.Body, c.code)
			continue
		}
		calls := f.cli.Calls()[before:]
		if c.call == "" {
			if len(calls) != 0 {
				t.Errorf("%v: ran %q", c.form, calls)
			}
			continue
		}
		if len(calls) == 0 || strings.Join(calls[0], " ") != c.call {
			t.Errorf("%v: calls %q, want %q first", c.form, calls, c.call)
		}
	}
	time.Sleep(10 * time.Millisecond)
	if got := f.run.Argvs(); len(got) != 0 {
		t.Errorf("colors ran jobs: %q", got)
	}
}

// TestPages: the pages and fragments render from the CLI's JSON.
func TestPages(t *testing.T) {
	f := newFixture(t)
	w := f.do(req("GET", "/", nil))
	if w.Code != 303 || w.Header().Get("Location") != "/p/ftest" {
		t.Errorf("/: %d %q", w.Code, w.Header().Get("Location"))
	}
	// A removed worktree's URL goes to its project, keeping the order.
	for path, want := range map[string]string{"/p/ftest/gone?sort=-pr": "/p/ftest?sort=-pr", "/p/ftest/gone": "/p/ftest"} {
		if w := f.do(req("GET", path, nil)); w.Code != 303 || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, want 303 %s", path, w.Code, w.Header().Get("Location"), want)
		}
	}
	for _, c := range []struct {
		path string
		code int
		want []string
	}{
		{"/p/ftest", 200, []string{`id="row-main"`, `id="row-b"`, `id="detail"`, `/static/app.js`, `/theme.css`, "<h1>main</h1>", `data-pane="list"`, `<a class="back" href="/p/ftest">`, `<form method="post" action="/p/ftest/prs/refresh" data-post><button class="ln">Refresh PRs</button></form>`, `<div id="conn" class="msgbar conn" hidden></div>`}},
		{"/p/ftest/images", 200, []string{`<nav class="hd-group" aria-label="Project">`, `<a class="hb" href="/p/ftest">Worktrees</a>`, `<span data-setup>Setup</span>`, `href="/p/ftest/notes"`, `>Office</a>`, `<details class="menu" data-keep="machine"><summary class="hb">Machine<svg`}},
		{"/p/ftest/b?sort=-name", 200, []string{"<h1>b</h1>", `data-pane="detail"`, `<a class="back" href="/p/ftest?sort=-name">`, `<button type="button" data-tab="database"`, `<section id="dbpanel"`, `id="row-b" class="w3 sel"`, `id="row-main" class="w0"`, `<section id="detail" class="detail w3"`, "Flipper", `href="/p/ftest/b?sort=name"`}},
		{"/p/nope", 404, nil},
		{"/p/nope/b", 404, nil},
		{"/p/ftest/b/remove", 200, []string{"Discard changes", `name="confirm"`, "/ws/ftest/b"}},
		{"/p/ftest/main/remove", 422, nil},
		{"/p/ftest/b/rename", 200, []string{"Rename b", `action="/p/ftest/b/rename"`, `value="b"`, "starts again"}},
		{"/p/ftest/main/rename", 422, nil},
		{"/p/ftest/b/down", 200, []string{"Take b down?", `action="/p/ftest/b/down"`, `href="/p/ftest/b/snapshots" data-dialog="snapshots"`}},
		{"/p/ftest/b/tasks", 200, []string{`<a class="pal-task" data-opens href="http://b.ftest.localhost/" target="_blank"`, `data-opens data-term="/p/ftest/tty/b/shell" data-term-label="shell" data-term-tab="terminals">`, "console", "bin/rails test", `name="args"`, `<button formaction="/p/ftest/b/act/restart" class="pal-task" data-action>`, `<button formaction="/p/ftest/b/act/term" class="pal-task" data-action><span class="pal-kind">action</span> <b>terminal window</b>`, `<a href="/p/ftest/main" class="pal-task"><span class="pal-kind">worktree</span>`, `<a href="/p/ftest/notes" class="pal-task"><span class="pal-kind">page</span> <b>notes</b>`, `href="/machine"`, `<li class="pal-new" hidden><a class="pal-task" href="/p/ftest/settings#tasks" data-base="/p/ftest/settings">`}},
		{"/p/ftest/palette", 200, []string{`href="/p/ftest/b"`, `href="/p/ftest/virtual-office"`}},
		{"/p/ftest/b/snapshots", 200, []string{"before-migrate", "2.5 MB", `action="/p/ftest/b/snapshots/restore"`, `data-confirm="Restore before-migrate into b?`, `action="/p/ftest/b/snapshots/take"`}},
		{"/p/ftest/b/database-panel", 200, []string{"before-migrate", "2.5 MB", `action="/p/ftest/b/snapshots/restore"`, `action="/p/ftest/b/snapshots/take"`, "2 files, 3.1 MB, last written", "<code>app_dev.dump</code>, <code>rustfs_data.tar.gz</code>", `action="/p/ftest/b/snapshots/dump"`, `action="/p/ftest/b/snapshots/clear"`, "Clear starting data"}},
		{"/p/ftest/b/agent-default", 200, []string{"<h3>claude</h3>", "Uses this project's own config, last saved from <b>main</b>", "claude takes the saved config when it next starts.", `action="/p/ftest/b/agent-stop"`,
			"Uses the config for all projects, last saved from <b>elsewhere</b> / <b>feat</b>", `action="/p/ftest/b/agent-default/promote"`, `name="hash" value="sha256:h1"`, `name="item" value=".x/skills/&lt;b&gt;" checked aria`, "value=\".x/set.json#a\u202e\" aria-label=\"Save .x/set.json#a&lt;U&#43;202E&gt;\"", "runs commands", "replaces a newer version", `<span class="dl add">&#43;&lt;script&gt;</span>`, "isn't known, so every difference is listed", `<span class="mono">.x/link</span>`,
			`name="shared" value="1" checked> All projects`, `name="shared" value=""> This project only`, `name="all" value="1"> Also update this project's other worktrees`, `data-save="">Save 1 change</button>`, `name="all" value="1">Update every worktree…</button>`}},
		{"/p/ftest/main/agent-default", 200, []string{">Save 1 change for this project</button>", `href="/p/ftest/main/agent-default?shared=claude"`, `action="/p/ftest/main/agent-default/rm"`, ">Replace with the saved config…</button>"}},
		{"/p/ftest/main/agent-default?shared=claude", 200, []string{"Compared with the config for all projects, which this project doesn't use", `<input type="hidden" name="shared" value="1">`, ">Save 1 change for all projects</button>", `<a href="/p/ftest/main/agent-default" data-agentcfg>`}},
		{"/p/ftest/b/agent-default-unsaved", 200, []string{"2"}},
		{"/colors", 200, []string{`value="#BC5215"`, "Catppuccin", "Gruvbox", "Kanagawa", "Rosé Pine", "Tokyo Night", "Solarized", `value="flexoki" data-colors="{&#34;accent&#34;`, `name="magenta"`, `data-font="page"`}},
		{"/theme.css?mode=dark&base=gruvbox&cyan=%23123456", 200, []string{"--bg:#1D2021;", "--cyan:#123456;", ".w4{--w:#123456;--w-ink:#FFFFFF;", "--accent:#BC5215"}},
		{"/theme.css?mode=dark&base=nope", 422, []string{"unknown preset"}},
		{"/theme.css?mode=dark&base=solar&red=x%3B%7D", 422, []string{"not #RRGGBB"}},
		{"/theme.css", 200, []string{"--accent:#BC5215", "prefers-color-scheme: dark", "--accent:#DA702C", ".w0{--w:#6F6E69;--w-ink:#FFFFFF;--w-soft:#302F2D;--w-soft-ink:#CECDC3}"}},
		{"/static/app.js", 200, []string{"EventSource"}},
		{"/static/app.css", 200, []string{"--accent"}},
	} {
		w := f.do(req("GET", c.path, nil))
		if w.Code != c.code {
			t.Errorf("%s: %d %q", c.path, w.Code, w.Body)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s lacks %q", c.path, want)
			}
		}
		html := strings.HasPrefix(w.Header().Get("Content-Type"), "text/html")
		if body := w.Body.String(); html && (strings.Contains(body, " style=") || strings.Contains(body, "<style") || strings.Contains(body, "onclick") || (strings.Contains(body, "<script") && !strings.Contains(body, `<script src="/static/app.js" type="module"></script>`))) {
			t.Errorf("%s: inline style or script (CSP)", c.path)
		}
	}
}

// TestEventsStream: /events sends the current state, then pings.
func TestEventsStream(t *testing.T) {
	f := newFixture(t)
	f.s.tick = 10 * time.Millisecond
	f.s.ping = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.s.Run(ctx) }()
	ts := httptest.NewServer(f.s.Handler())
	defer ts.Close()

	r, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/events?p=ftest&w=b&sort=name", nil)
	r.Host = testHost
	r.AddCookie(&http.Cookie{Name: "railswitch_dashboard", Value: testToken})
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %q %q", ct, resp.Header.Get("Cache-Control"))
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 1<<20)
	seen := map[string]bool{}
	pinged := false
	deadline := time.AfterFunc(2*time.Second, cancel)
	defer deadline.Stop()
	for sc.Scan() && !(pinged && seen["detail"]) {
		line := sc.Text()
		if line == ": ping" {
			pinged = true
		}
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var ev event
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				t.Fatalf("event %q: %v", data, err)
			}
			seen[ev.ID] = true
		}
	}
	if !pinged || !seen["header"] || !seen["list"] || !seen["detail"] {
		t.Errorf("pinged %t, seen %v", pinged, seen)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
	if w := f.do(req("GET", "/events?p=nope", nil)); w.Code != 404 {
		t.Errorf("events for unknown project: %d", w.Code)
	}
}

// TestUnknownPrefixReloadLimited: requests for a prefix project ls lacks
// read it again at most once per 5 s; /new/registered always reads it, so
// a project created moments after a read still opens.
func TestUnknownPrefixReloadLimited(t *testing.T) {
	f := newFixture(t)
	const ls = "--json project ls"
	f.do(req("GET", "/p/nope", nil))
	n := f.cli.count(ls)
	for range 5 {
		if w := f.do(req("GET", "/p/nope", nil)); w.Code != http.StatusNotFound {
			t.Fatalf("/p/nope: %d", w.Code)
		}
	}
	if got := f.cli.count(ls); got != n {
		t.Errorf("5 more requests within 5 s ran project ls %d more times; want 0", got-n)
	}
	f.clock.Add(5 * time.Second)
	f.do(req("GET", "/p/nope", nil))
	if got := f.cli.count(ls); got != n+1 {
		t.Errorf("after 5 s: project ls ran %d more times; want 1", got-n)
	}
	f.cli.set(ls, `[{"prefix":"nope","workspace":"/ws/nope","worktrees":1,"workspace_missing":false}]`)
	f.cli.set("--json -C /ws/nope overview", `{"prefix":"nope","workspace":"/ws/nope","worktrees":[]}`)
	f.do(req("GET", "/new/registered?prefix=nope", nil))
	if w := f.do(req("GET", "/p/nope", nil)); w.Code != 200 {
		t.Errorf("/p/nope after /new/registered: %d", w.Code)
	}
}

// TestSecretsCard: the project page asks for the unset secrets and offers
// to start the base worktree; with every secret set there is no card.
func TestSecretsCard(t *testing.T) {
	f := newFixture(t)
	if body := f.do(req("GET", "/p/ftest", nil)).Body.String(); strings.Contains(body, "secrets-needed") {
		t.Error("a card although secret ls fails")
	}
	// An on-demand agent's unset token alone: up starts, no card.
	f.cli.set("--json -C /ws/ftest secret ls", secretsJSON)
	if body := f.do(req("GET", "/p/ftest", nil)).Body.String(); strings.Contains(body, "secrets-needed") {
		t.Error("a card for a secret up doesn't need")
	}
	f.cli.set("--json -C /ws/ftest secret ls", `[
 {"name":"agent_token","set":false,"up":false,"services":["agent-x"],"delivery":"file"},
 {"name":"api_key","set":true,"up":true,"services":["web"],"delivery":"env API_KEY"},
 {"name":"token","set":false,"up":true,"services":["web","db"],"delivery":"file"}]`)
	body := f.do(req("GET", "/p/ftest/b", nil)).Body.String()
	for _, want := range []string{
		"Set these secrets to start main",
		`action="/p/ftest/settings/secret" class="secret-form" data-secret-needed data-blocks><input type="hidden" name="name" value="token">`,
		`agent-x <span class="muted">(when it runs; not needed to start)</span>`,
		`data-secret-needed><input type="hidden" name="name" value="agent_token">`,
		`<form method="post" action="/p/ftest/main/act/up" data-start-base data-base="main"><button class="ln main" disabled>Start main</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, `value="api_key"`) {
		t.Error("the card asks for a secret that is set")
	}
	f.cli.set("--json -C /ws/ftest secret ls", `[{"name":"token","set":true,"up":true,"services":["web"],"delivery":"file"}]`)
	if body := f.do(req("GET", "/p/ftest", nil)).Body.String(); strings.Contains(body, "secrets-needed") {
		t.Error("a card although every secret is set")
	}
}

// TestPaletteTerminalTask: a terminal_tasks task is marked for the script,
// which always opens it in a terminal (D175); the form carries the
// worktree's terminal path.
func TestPaletteTerminalTask(t *testing.T) {
	f := newFixture(t)
	f.cli.set("--json -C /ws/ftest -w b task ls", `[{"name":"rails:test watcher","command":"retest --rails","source":"project","terminal":true},{"name":"test","command":"bin/rails test","source":"pack"}]`)
	body := f.do(req("GET", "/p/ftest/b/tasks", nil)).Body.String()
	for _, want := range []string{
		`data-tty="/p/ftest/tty/b/"`,
		`<button name="task" value="rails:test watcher" class="pal-task" data-terminal title="Always in a terminal (Settings → Tasks)"><span class="pal-kind">task</span> <b>rails:test watcher</b> ▣`,
		`<button name="task" value="test" class="pal-task">`,
		`in a terminal panel`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("palette lacks %q:\n%s", want, body)
		}
	}
}
