package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/testfixture"
	"github.com/jbigler/railswitch/internal/workspace"
)

// filialEnv is the Filial fixture workspace, registered with its master and
// feat worktrees and locked, every unit running. prepare, when set, edits
// the workspace before the lock.
func filialEnv(t *testing.T, prepare func(ws string)) Env {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	ws := testfixture.Workspace(t, "../../testdata/fixtures/filial")
	if prepare != nil {
		prepare(ws)
	}
	dirs, err := machine.DefaultDirs()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := machine.Open(dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddProject("filial", ws, nil); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"master", "feat"} {
		if _, err := reg.AddWorktree("filial", slug, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	reg.Close()
	ctx := context.Background()
	if err := workspace.Lock(ctx, ws, workspace.Accept{All: true}); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.Load(ctx, ws, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := machine.Read(dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	return Env{WS: w, Reg: r, Host: workspace.LocalHost(), Running: func(string) bool { return true }}
}

func projectText(t *testing.T, e Env) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.WS.Root, "project.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func preview(t *testing.T, e Env, edits ...Edit) *Preview {
	t.Helper()
	p, err := e.Preview(projectText(t, e), edits)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Edits) != len(edits) {
		t.Fatalf("%d results for %d edits", len(p.Edits), len(edits))
	}
	return p
}

func hasReason(r EditResult, sub string) bool {
	return slices.ContainsFunc(r.Reasons, func(s string) bool { return strings.Contains(s, sub) })
}

func TestPreviewRedisNone(t *testing.T) {
	e := filialEnv(t, nil)
	p := preview(t, e, Edit{Op: "option", Key: "cache", Ref: "none"})
	r := p.Edits[0]
	if r.Impact != ImpactCheck || !hasReason(r, "REDIS_URL is no longer given to rails") || r.Error != "" {
		t.Fatalf("result = %+v", r)
	}
	if !slices.Equal(p.Restart, []string{"feat", "master"}) && !slices.Equal(p.Restart, []string{"master", "feat"}) {
		t.Errorf("Restart = %v", p.Restart)
	}
	if p.Hash != workspace.Hash(projectText(t, e)) {
		t.Errorf("Hash = %s", p.Hash)
	}
	if !strings.Contains(p.Diff, "-cache    = \"redis@1\"\n+cache    = \"none\"\n") || !strings.HasPrefix(p.Diff, "--- project.toml\n+++ project.toml\n@@ ") {
		t.Errorf("Diff:\n%s", p.Diff)
	}
	if !strings.Contains(p.NewText, `cache    = "none"`) {
		t.Errorf("NewText:\n%s", p.NewText)
	}
}

// Edit i is judged with edits before it applied: cache → none is fine on
// its own but not once sidekiq, which needs it, is on.
func TestPreviewSidekiqBlocks(t *testing.T) {
	e := filialEnv(t, nil)
	lock := filepath.Join(e.WS.Root, "stack.lock")
	before, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	p := preview(t, e,
		Edit{Op: "option", Key: "jobs", Ref: "sidekiq@1"},
		Edit{Op: "option", Key: "cache", Ref: "none"},
	)
	if after, err := os.ReadFile(lock); err != nil || string(after) != string(before) {
		t.Errorf("preview changed stack.lock: %v", err)
	}
	if r := p.Edits[0]; r.Impact == ImpactBlocked {
		t.Fatalf("jobs = sidekiq: %+v", r)
	}
	r := p.Edits[1]
	if r.Impact != ImpactBlocked || !strings.Contains(r.Error, "sidekiq needs cache, but options.cache is none") {
		t.Fatalf("cache = none after sidekiq: %+v", r)
	}
	if r.Index != 1 {
		t.Errorf("Index = %d", r.Index)
	}
}

func TestPreviewPinChangeData(t *testing.T) {
	e := filialEnv(t, nil)
	data := string(projectText(t, e))
	text := strings.Replace(data, `postgres = "16"`, `postgres = "17"`, 1)
	if text == data {
		t.Fatal("fixture has no postgres pin")
	}
	cur, err := e.render(e.WS)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.judge(cur, text, nil)
	if r.Impact != ImpactData || !hasReason(r, "filial-master-db-data-pg16 is left behind; filial-master-db-data-pg17 starts empty") || !hasReason(r, "run railswitch db dump first") {
		t.Fatalf("result = %+v", r)
	}
	// feat already runs 17 ([worktrees.feat.versions]): it loses nothing.
	if hasReason(r, "filial-feat-") {
		t.Errorf("feat named: %v", r.Reasons)
	}
}

func TestPreviewOptionNoneData(t *testing.T) {
	e := filialEnv(t, nil)
	p := preview(t, e,
		Edit{Op: "option", Key: "database", Ref: "none"},
		Edit{Op: "option", Key: "storage", Ref: "none"},
	)
	db, st := p.Edits[0], p.Edits[1]
	if db.Impact != ImpactData || !hasReason(db, "filial-master-db-data-pg16 is left behind") || !hasReason(db, "run railswitch db dump first") || !hasReason(db, "DATABASE_URL is no longer given to rails") {
		t.Errorf("database = none: %+v", db)
	}
	if st.Impact != ImpactData || !hasReason(st, "filial-master-rustfs-data is left behind") || hasReason(st, "db dump") || hasReason(st, "pg16") {
		t.Errorf("storage = none: %+v", st)
	}
}

// localOption writes options/scratch/ with one volume, data being its data
// line, and adds it to [options] as an extra key.
func localOption(data string) func(ws string) {
	return func(ws string) {
		dir := filepath.Join(ws, "options", "scratch")
		manifest := `name = "scratch"
version = 1
slot = "cache"
service = "scratch"
works_with = ["*"]

[image]
pull = "docker.io/library/busybox:1"

[[volumes]]
name = "scratch-files"
mount = "/scratch"
` + data + "\n"
		if err := os.MkdirAll(dir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "option.toml"), []byte(manifest), 0o644); err != nil {
			panic(err)
		}
		path := filepath.Join(ws, "project.toml")
		p, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		out, err := config.SetOption(string(p), "scratch", "local:scratch@1", false)
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			panic(err)
		}
	}
}

func TestPreviewCacheVolume(t *testing.T) {
	for data, want := range map[string]Impact{`data = "cache"`: ImpactNone, "": ImpactData} {
		e := filialEnv(t, localOption(data))
		r := preview(t, e, Edit{Op: "option", Key: "scratch", Ref: "none"}).Edits[0]
		if r.Impact != want {
			t.Errorf("%q: %+v, want %s", data, r, want)
		}
		if want == ImpactData && (!hasReason(r, "filial-master-scratch-files is left behind") || hasReason(r, "db dump")) {
			t.Errorf("%q: reasons %v", data, r.Reasons)
		}
	}
}

func TestPreviewLinkNone(t *testing.T) {
	e := filialEnv(t, nil)
	p := preview(t, e, Edit{Op: "link.add", Label: "Flipper", URL: "{worktree.host}/flipper"})
	if r := p.Edits[0]; r.Impact != ImpactNone || r.Reasons == nil || len(r.Reasons) != 0 {
		t.Fatalf("result = %+v; want none with an empty, non-null reason list", r)
	}
	if len(p.Restart) != 0 {
		t.Errorf("Restart = %v", p.Restart)
	}
}

// Task edits (D156) change no unit: none, and nothing restarts even with
// the app running. A reserved name is blocked by validation.
func TestPreviewTasks(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(string) bool { return true }
	p := preview(t, e, Edit{Op: "task.set", Name: "db:seed", Value: "bin/rails db:seed"}, Edit{Op: "task.set", Name: "console"},
		Edit{Op: "task.unset", Name: "console"}, Edit{Op: "task.set", Name: "ls", Value: "x"})
	for i, want := range []Impact{ImpactNone, ImpactNone, ImpactNone, ImpactBlocked} {
		if p.Edits[i].Impact != want {
			t.Errorf("edit %d: %+v; want %s", i, p.Edits[i], want)
		}
	}
	if len(p.Restart) != 0 {
		t.Errorf("Restart = %v", p.Restart)
	}
}

// TestPreviewNvim (D246): a new config repo changes nvim's env, so a
// running nvim restarts; an option or a remote helper as the repo, or an
// unknown key, is blocked.
func TestPreviewNvim(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(unit string) bool { return unit == "filial-master-rails.service" }
	p := preview(t, e,
		Edit{Op: "nvim.set", Key: "config_repo", Value: "https://github.com/u/new.git"},
		Edit{Op: "nvim.set", Key: "config_ref", Value: "v2"},
		Edit{Op: "nvim.set", Key: "config_repo", Value: "--upload-pack=x"},
		Edit{Op: "nvim.set", Key: "config_ref", Value: "ext::sh"},
		Edit{Op: "nvim.set", Key: "memory", Value: "1g"},
	)
	for i := range 2 {
		if r := p.Edits[i]; r.Impact == ImpactBlocked {
			t.Errorf("edit %d: %+v", i, r)
		}
	}
	for i, sub := range map[int]string{2: "config_repo", 3: "config_ref", 4: "unknown key"} {
		if r := p.Edits[i]; r.Impact != ImpactBlocked || !strings.Contains(r.Error, sub) {
			t.Errorf("edit %d: %+v, want blocked naming %q", i, r, sub)
		}
	}
	if !slices.Equal(p.Restart, []string{"master"}) {
		t.Errorf("Restart = %v, want the running master, whose nvim unit changes", p.Restart)
	}
}

func TestPreviewEnvCheckAndRestart(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(unit string) bool { return unit == "filial-master-rails.service" }
	p := preview(t, e, Edit{Op: "env.set", Name: "TZ", Value: "Europe/Paris"})
	if r := p.Edits[0]; r.Impact != ImpactCheck || !slices.Equal(r.Reasons, []string{"TZ changes for rails"}) {
		t.Fatalf("result = %+v", r)
	}
	if !slices.Equal(p.Restart, []string{"master"}) {
		t.Errorf("Restart = %v, want only the running master", p.Restart)
	}
}

// A service's own env is judged for that service, a new variable too.
func TestPreviewServiceEnv(t *testing.T) {
	p := preview(t, filialEnv(t, nil),
		Edit{Op: "env.set", Key: "db", Name: "PGDATA", Value: "/elsewhere"},
		Edit{Op: "env.set", Key: "db", Name: "EXTRA", Value: "1"},
		Edit{Op: "env.unset", Key: "db", Name: "EXTRA"},
		Edit{Op: "env.set", Key: "nope", Name: "A", Value: "1"},
	)
	for i, want := range []string{"PGDATA changes for db", "EXTRA is now given to db", "EXTRA is no longer given to db"} {
		if r := p.Edits[i]; r.Impact != ImpactCheck || !slices.Equal(r.Reasons, []string{want}) {
			t.Errorf("edit %d = %+v, want %q", i, r, want)
		}
	}
	if r := p.Edits[3]; r.Impact != ImpactBlocked || !strings.Contains(r.Error, "no such service") {
		t.Errorf("unknown service: %+v", r)
	}
}

// A worktree's env is judged in that worktree and restarts only it (D328);
// a PGDATA for every service still counts for the database.
func TestPreviewWorktreeEnv(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(unit string) bool { return strings.HasSuffix(unit, "-rails.service") }
	p := preview(t, e,
		Edit{Op: "env.set", Worktree: "feat", Name: "TZ", Value: "UTC"},
		Edit{Op: "env.set", Worktree: "feat", Name: "PGDATA", Value: "/elsewhere"},
		Edit{Op: "env.unset", Worktree: "feat", Name: "PGDATA"},
		Edit{Op: "env.set", Worktree: "feat", Key: "db", Name: "EXTRA", Value: "1"},
	)
	for i, want := range [][]string{{"TZ changes for rails"}, {"PGDATA changes for db"},
		{"PGDATA is no longer given to rails", "PGDATA changes for db"}, {"EXTRA is now given to db"}} {
		if r := p.Edits[i]; r.Impact != ImpactCheck || !slices.Equal(r.Reasons, want) {
			t.Errorf("edit %d = %+v, want %q", i, r, want)
		}
	}
	if !slices.Equal(p.Restart, []string{"feat"}) {
		t.Errorf("Restart = %v, want only feat", p.Restart)
	}
}

// An edit that lets containers out says so (D316), never "no data affected".
func TestPreviewNetwork(t *testing.T) {
	p := preview(t, filialEnv(t, nil),
		Edit{Op: "firewall.mode", Value: "enforce"},
		Edit{Op: "firewall.allow.add", Key: "agent", Value: "api.example.com"},
		Edit{Op: "firewall.allow.remove", Key: "agent", Value: "api.example.com"},
		Edit{Op: "firewall.mode", Value: "off"},
		Edit{Op: "firewall.mode", Value: "log"},
	)
	for i, want := range []string{"", "every agent and nvim can reach api.example.com, in every worktree", "", "the app, its workers, dependency installs and nvim can reach any host; agents stay enforced", ""} {
		r, impact := p.Edits[i], ImpactNetwork
		if want == "" {
			impact = ImpactNone
		}
		if r.Impact != impact || strings.Join(r.Reasons, "|") != want {
			t.Errorf("edit %d: %+v, want %s %q", i, r, impact, want)
		}
	}
}

func TestPreviewBlocked(t *testing.T) {
	e := filialEnv(t, nil)
	p := preview(t, e,
		Edit{Op: "env.unset", Name: "NOPE"},
		Edit{Op: "env.set", Name: "X", Value: "a\nb"},
		Edit{Op: "link.hide", Label: "Nope"},
		Edit{Op: "option", Key: "cache", Ref: "nope@1"},
		Edit{Op: "link.add", Label: "Ok", URL: "{worktree.host}/ok"},
	)
	for i, sub := range []string{"NOPE", "env.X", `no package link labelled "Nope"`, "nope"} {
		if r := p.Edits[i]; r.Impact != ImpactBlocked || !strings.Contains(r.Error, sub) {
			t.Errorf("edit %d: %+v, want blocked naming %q", i, r, sub)
		}
	}
	if r := p.Edits[4]; r.Impact != ImpactNone {
		t.Errorf("edit after blocked ones: %+v", r)
	}
}

// A shape the line editor can't edit is blocked naming its line.
func TestPreviewBlockedShape(t *testing.T) {
	e := filialEnv(t, nil)
	data := strings.Replace(string(projectText(t, e)), "[env]\nTZ = \"Asia/Bangkok\"\n", "", 1)
	data = strings.Replace(data, "schema = 1\n", "schema = 1\nenv = { TZ = \"Asia/Bangkok\" }\n", 1)
	p, err := e.Preview([]byte(data), []Edit{{Op: "env.set", Name: "TZ", Value: "UTC"}})
	if err != nil {
		t.Fatal(err)
	}
	r := p.Edits[0]
	var be *config.BlockedError
	if r.Impact != ImpactBlocked || !strings.Contains(r.Error, "project.toml:2:") || !strings.Contains(r.Error, "edit project.toml directly") {
		t.Fatalf("result = %+v", r)
	}
	if _, err := ApplyText(data, Edit{Op: "env.set", Name: "TZ", Value: "UTC"}); !errors.As(err, &be) || be.Line != 2 {
		t.Errorf("ApplyText = %v", err)
	}
	if p.Diff != "" || p.NewText != data {
		t.Errorf("nothing placed, yet Diff %q", p.Diff)
	}
}

func TestParseEditsStrict(t *testing.T) {
	good := `[{"op":"option","key":"cache","ref":"none"},{"op":"env.set","name":"A","value":""},{"op":"link.add","label":"L","url":"u"}]`
	got, err := ParseEdits(strings.NewReader(good))
	if err != nil || len(got) != 3 || !reflect.DeepEqual(got[0], Edit{Op: "option", Key: "cache", Ref: "none"}) {
		t.Fatalf("ParseEdits = %+v, %v", got, err)
	}
	for in, want := range map[string]string{
		`[{"op":"option","key":"cache","ref":"none","colour":"red"}]`: "unknown field",
		`[{"op":"rename","key":"cache"}]`:                             `unknown op "rename"`,
		`[{"op":"option","key":"cache"}]`:                             "edit 0: option needs ref",
		`[{"op":"env.unset"}]`:                                        "edit 0: env.unset needs name",
		`[{"op":"link.remove","label":"L","url":"u"}]`:                "edit 0: link.remove takes no url",
		`[{"op":"link.add","label":"L"}]`:                             "edit 0: link.add needs url",
		`{"op":"option"}`:                                             "cannot unmarshal",
		`[] []`:                                                       "one JSON array",
		`[{"op":"env.unset","name":"A","values":["x"]}]`:              "edit 0: env.unset takes no values",
		`[{"op":"hooks.set","values":["x"]}]`:                         "edit 0: hooks.set needs key",
	} {
		if _, err := ParseEdits(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}

// TestPreviewHooks (D126): a start hook restarts the running worktrees; a
// create hook restarts nothing; a bad command blocks; apply writes them.
func TestPreviewHooks(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(unit string) bool { return unit == "filial-master-rails.service" }
	p := preview(t, e, Edit{Op: "hooks.set", Key: "start", Values: []string{"bin/rails db:test:prepare"}})
	if r := p.Edits[0]; r.Impact == ImpactBlocked {
		t.Fatalf("result = %+v", r)
	}
	if !slices.Equal(p.Restart, []string{"master"}) {
		t.Errorf("start: Restart = %v, want the running master", p.Restart)
	}
	p = preview(t, e, Edit{Op: "hooks.set", Key: "create", Values: []string{"bin/rails db:seed"}})
	if len(p.Restart) != 0 || p.Edits[0].Impact == ImpactBlocked {
		t.Errorf("create: %+v, Restart = %v", p.Edits[0], p.Restart)
	}
	p = preview(t, e, Edit{Op: "hooks.set", Key: "deps", Values: []string{"-x"}})
	if r := p.Edits[0]; r.Impact != ImpactBlocked || !strings.Contains(r.Error, "starts with -") {
		t.Errorf("bad command: %+v", r)
	}
}

// The Tasks card's add form with New container (D171): the task, then
// fresh_tasks, both apply; the other order blocks the fresh_tasks edit,
// which names a task that doesn't exist yet.
func TestPreviewFreshTaskOrder(t *testing.T) {
	e := filialEnv(t, nil)
	set, fresh := Edit{Op: "task.set", Name: "retest", Value: "retest --rails"}, Edit{Op: "task.fresh.add", Name: "retest"}
	p := preview(t, e, set, fresh)
	for i, r := range p.Edits {
		if r.Impact == ImpactBlocked {
			t.Errorf("edit %d blocked: %+v", i, r)
		}
	}
	if !strings.Contains(p.NewText, `fresh_tasks = ["retest"]`) {
		t.Errorf("project.toml lacks fresh_tasks:\n%s", p.NewText)
	}
	if p := preview(t, e, fresh, set); p.Edits[0].Impact != ImpactBlocked {
		t.Errorf("fresh_tasks before its task: %+v; want blocked", p.Edits[0])
	}
}

// A terminal_tasks name with no task is blocked, like fresh_tasks (D175).
func TestPreviewTerminalTask(t *testing.T) {
	e := filialEnv(t, nil)
	p := preview(t, e, Edit{Op: "task.set", Name: "retest", Value: "retest --rails"}, Edit{Op: "task.terminal.add", Name: "retest"}, Edit{Op: "task.terminal.add", Name: "nope"})
	if p.Edits[1].Impact == ImpactBlocked || p.Edits[2].Impact != ImpactBlocked || !strings.Contains(p.Edits[2].Error, `terminal_tasks: no task named "nope"`) {
		t.Errorf("edits %+v", p.Edits)
	}
}

// TestApplyServiceStart (D248): service.start writes [services.<id>]
// start, and "up" takes it out again.
func TestApplyServiceStart(t *testing.T) {
	on, err := ApplyText("schema = 1\n", Edit{Op: "service.start", Key: "browser", Value: "on-demand"})
	if err != nil || !strings.Contains(on, "[services.browser]\nstart = \"on-demand\"\n") {
		t.Fatalf("on-demand: %q, %v", on, err)
	}
	off, err := ApplyText(on, Edit{Op: "service.start", Key: "browser", Value: "up"})
	if err != nil || strings.Contains(off, "start") {
		t.Errorf("up: %q, %v", off, err)
	}
	if _, err := ParseEdits(strings.NewReader(`[{"op":"service.start","key":"browser"}]`)); err == nil {
		t.Error("service.start without a value: want an error")
	}
}

// TestPreviewServiceStart (D248): an on-demand browser changes the app's
// unit (its Wants=), so a running app restarts; on the app, a data
// service or an unknown one, or with a bad value, it is blocked.
func TestPreviewServiceStart(t *testing.T) {
	e := filialEnv(t, nil)
	e.Running = func(unit string) bool { return unit == "filial-master-rails.service" }
	p := preview(t, e,
		Edit{Op: "service.start", Key: "browser", Value: "on-demand"},
		Edit{Op: "service.start", Key: "rails", Value: "on-demand"},
		Edit{Op: "service.start", Key: "db", Value: "on-demand"},
		Edit{Op: "service.start", Key: "nope", Value: "on-demand"},
		Edit{Op: "service.start", Key: "browser", Value: "later"},
	)
	if r := p.Edits[0]; r.Impact == ImpactBlocked {
		t.Errorf("browser: %+v", r)
	}
	for i, sub := range map[int]string{1: "only a tool service", 2: "only a tool service", 3: "no such service", 4: "on-demand"} {
		if r := p.Edits[i]; r.Impact != ImpactBlocked || !strings.Contains(r.Error, sub) {
			t.Errorf("edit %d: %+v, want blocked naming %q", i, r, sub)
		}
	}
	if !slices.Equal(p.Restart, []string{"master"}) {
		t.Errorf("Restart = %v, want the running master, whose app unit changes", p.Restart)
	}
}
