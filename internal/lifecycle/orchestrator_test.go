package lifecycle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/unithash"
)

const orchCtr = "filial-orchestrator-agent-claude"

func (e *tenv) orchestrator(t *testing.T) error {
	t.Helper()
	e.reset()
	return e.l.Orchestrator(ctx)
}

// D273, D274: it starts from the base worktree's image with its socket, on
// its own, and no worktree is started.
func TestOrchestratorStart(t *testing.T) {
	e := setup(t)
	if err := e.orchestrator(t); err != nil {
		t.Fatal(err)
	}
	calls := e.calls()
	wantInOrder(t, calls, "systemctl --user daemon-reload", "systemctl --user start "+orchCtr+".service",
		"podman exec "+orchCtr+" tmux -L agent list-sessions", "podman exec -it")
	last := joined(calls[len(calls)-1])
	if !strings.Contains(last, orchCtr) || !strings.HasSuffix(last, "new-session -A -s agent -e COLORTERM=truecolor -- /usr/local/bin/entrypoint-claude.sh") {
		t.Errorf("joined with %s", last)
	}
	for _, c := range calls {
		if j := joined(c); strings.Contains(j, "systemctl --user start") && !strings.HasSuffix(j, orchCtr+".service") {
			t.Errorf("it started something else: %s", j)
		}
	}
	d := e.l.WS.Dirs
	socket, err := os.ReadFile(filepath.Join(d.SystemdUser, "railswitch-orchestrator-filial.socket"))
	if err != nil || !strings.Contains(string(socket), "PartOf="+orchCtr+".service\n") || !strings.Contains(string(socket), "/railswitch/filial/mcp.sock\nSocketMode=0600\nDirectoryMode=0700\n") {
		t.Errorf("socket: %v\n%s", err, socket)
	}
	service, err := os.ReadFile(filepath.Join(d.SystemdUser, "railswitch-orchestrator-filial@.service"))
	if err != nil || !strings.Contains(string(service), " -C "+e.ws+" orchestrator mcp\nStandardInput=socket\nStandardOutput=socket\nStandardError=journal\n") {
		t.Errorf("service: %v\n%s", err, service)
	}
	if fi, err := os.Stat(machine.OrchestratorConfigDir(d.Config, "claude")); err != nil || !fi.IsDir() {
		t.Error("no config folder to put skills in", err)
	}
}

// A unit rendered since systemd loaded it (a settings change, a new base
// digest) is reloaded before the start, though its socket's units are the
// same; an unchanged one isn't.
func TestOrchestratorReloads(t *testing.T) {
	e := setup(t)
	if err := e.orchestrator(t); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(e.l.WS.Dirs.Quadlet, orchCtr+".container"))
	if err != nil {
		t.Fatal(err)
	}
	for h, want := range map[string]int{unithash.Read(data, unithash.Key("filial")): 0, "000000000000": 1} {
		e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=inactive\nExecStart={ path=/usr/bin/podman ; argv[]=/usr/bin/podman run --label filial.unit-hash="+h+" x ; }\n", orchCtr+".service")
		if err := e.orchestrator(t); err != nil {
			t.Fatal(err)
		}
		if n := count(e.calls(), "systemctl --user daemon-reload"); n != want {
			t.Errorf("hash %s: %d reloads; want %d", h, n, want)
		}
	}
}

// A running one is joined, never restarted under its conversation.
func TestOrchestratorJoins(t *testing.T) {
	e := setup(t)
	e.f.On([]string{"systemctl", "--user", "show"}, sys.Result{Stdout: []byte("LoadState=loaded\nActiveState=active\nNeedDaemonReload=no\n")}, nil)
	if err := e.orchestrator(t); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user stop") + count(e.calls(), "systemctl --user start"); n != 0 {
		t.Errorf("a live session was touched:\n%s", dump(e.calls()))
	}
	if n := count(e.calls(), "podman exec -it"); n != 1 {
		t.Errorf("%d joins", n)
	}
	// Without a session it starts again.
	e.f.On([]string{"podman", "exec", orchCtr, "tmux", "-L", "agent", "has-session"}, sys.Result{ExitCode: 1}, fmt.Errorf("podman: %w (exit 1)", sys.ErrExit))
	if err := e.orchestrator(t); err != nil {
		t.Fatal(err)
	}
	wantInOrder(t, e.calls(), "systemctl --user stop "+orchCtr+".service", "podman exec -it")
}

// orchConfig is a test's hands on the orchestrator config and its home.
type orchConfig struct {
	t         *testing.T
	e         *tenv
	home, dir string
}

func newOrchConfig(t *testing.T) *orchConfig {
	e := setup(t)
	return &orchConfig{t, e, filepath.Join(e.ws, ".railswitch", "agent-home", "orchestrator", "claude"), machine.OrchestratorConfigDir(e.l.WS.Dirs.Config, "claude")}
}

func (o *orchConfig) start() {
	o.t.Helper()
	if err := o.e.orchestrator(o.t); err != nil {
		o.t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(o.home, pack.AgentDefaultRequest)); err == nil {
		o.t.Error("the home still asks for the config")
	}
}

func (o *orchConfig) write(dir, p, text string) {
	o.t.Helper()
	f := filepath.Join(dir, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		o.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
		o.t.Fatal(err)
	}
}

func (o *orchConfig) want(dir, p, text string) {
	o.t.Helper()
	if data, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p))); string(data) != text {
		o.t.Errorf("%s holds %q; want %q", p, data, text)
	}
}

// changes are the unsaved ones, as "<change> <id>".
func (o *orchConfig) changes() (out []string, hash string) {
	o.t.Helper()
	c, err := o.e.l.OrchestratorConfigChanges(o.t.Context())
	if err != nil {
		o.t.Fatal(err)
	}
	if c.Pending {
		out = append(out, "pending")
	}
	for _, ch := range c.Changes {
		out = append(out, ch.Change+" "+ch.ID)
	}
	return out, c.Hash
}

// D279, D297: at each start the home takes what changed in the saved
// config, item by item, and keeps what was changed in it.
func TestOrchestratorConfigTaken(t *testing.T) {
	o := newOrchConfig(t)
	const triage, mine = ".claude/skills/triage/SKILL.md", ".claude/skills/mine/SKILL.md"
	o.write(o.dir, triage, "one")
	o.write(o.dir, ".claude/settings.json", `{"theme": "dark", "model": "a"}`)
	if c, _ := o.changes(); !slices.Equal(c, []string{"pending"}) {
		t.Errorf("before its first start: %q", c)
	}
	o.start()
	o.want(o.home, triage, "one")
	if c, _ := o.changes(); c != nil {
		t.Errorf("a new home: %q", c)
	}

	// Made inside: a skill, a theme, and state that is no config.
	o.write(o.home, mine, "mine")
	o.write(o.home, ".claude/settings.json", `{"theme": "light", "model": "a", "hooks": {"Stop": [{"hooks": [{"command": "/usr/local/bin/claude-status-hook.sh"}]}]}}`)
	o.write(o.home, ".claude.json", `{"numStartups": 12345678901234567890}`)
	// Meanwhile in the saved one: a new version, a new skill, a new model.
	o.write(o.dir, triage, "two")
	o.write(o.dir, ".claude/skills/new/SKILL.md", "new")
	o.write(o.dir, ".claude/settings.json", `{"theme": "dark", "model": "b"}`)
	o.write(o.dir, ".claude.json", `{"diffTool": "x"}`)
	unsaved := []string{"changed .claude/settings.json#theme", "added .claude/skills/mine"}
	for range 2 {
		o.start()
		o.want(o.home, triage, "two")
		o.want(o.home, ".claude/skills/new/SKILL.md", "new")
		o.want(o.home, mine, "mine")
		o.want(o.home, ".claude.json", "{\n  \"diffTool\": \"x\",\n  \"numStartups\": 12345678901234567890\n}\n")
		var got struct {
			Theme, Model string
			Hooks        map[string]any
		}
		if data, err := os.ReadFile(filepath.Join(o.home, ".claude", "settings.json")); err != nil || json.Unmarshal(data, &got) != nil || got.Theme != "light" || got.Model != "b" || got.Hooks["Stop"] == nil {
			t.Errorf("settings %+v, %v", got, err)
		}
		if c, _ := o.changes(); !slices.Equal(c, unsaved) {
			t.Errorf("unsaved %q", c)
		}
	}

	// Taken out of the saved one: gone, but for what was changed here.
	o.write(o.home, triage, "three")
	if err := os.RemoveAll(filepath.Join(o.dir, ".claude", "skills")); err != nil {
		t.Fatal(err)
	}
	o.start()
	o.want(o.home, ".claude/skills/new/SKILL.md", "")
	o.want(o.home, triage, "three")
}

func TestOrchestratorConfigSave(t *testing.T) {
	o := newOrchConfig(t)
	const mine = ".claude/skills/mine"
	o.write(o.dir, "README", "my notes")
	o.write(o.dir, ".claude/CLAUDE.md", "Be brief.\n")
	o.start()
	o.write(o.home, mine+"/SKILL.md", "mine")
	o.write(o.home, ".claude/settings.json", `{"theme": "light", "model": "a"}`)
	if err := os.Remove(filepath.Join(o.home, ".claude", "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	all, hash := o.changes()
	if want := []string{"removed .claude/CLAUDE.md", "added .claude/settings.json#model", "added .claude/settings.json#theme", "added " + mine}; !slices.Equal(all, want) {
		t.Fatalf("unsaved %q", all)
	}
	save := func(hash string, items ...string) error {
		_, err := o.e.l.OrchestratorConfigSave(t.Context(), items, hash)
		return err
	}
	if err := save(hash, mine, ".claude/settings.json#theme"); err != nil {
		t.Fatal(err)
	}
	o.want(o.dir, mine+"/SKILL.md", "mine")
	o.want(o.dir, ".claude/settings.json", "{\n  \"theme\": \"light\"\n}\n")
	o.want(o.dir, "README", "my notes")
	o.want(o.dir, ".claude/CLAUDE.md", "Be brief.\n")
	if err := save(hash, ".claude/settings.json#model"); err == nil || !strings.Contains(err.Error(), "changed since it was listed") {
		t.Errorf("an old list: %v", err)
	}
	if err := save("", "nope"); err == nil || !strings.Contains(err.Error(), "is no change") {
		t.Errorf("no change: %v", err)
	}
	// A saved item is taken from now on, like any other.
	o.write(o.dir, mine+"/SKILL.md", "theirs")
	o.start()
	o.want(o.home, mine+"/SKILL.md", "theirs")

	// A link the user made in the folder isn't replaced unasked.
	if err := errors.Join(os.RemoveAll(filepath.Join(o.dir, mine)), os.Symlink("/etc", filepath.Join(o.dir, mine))); err != nil {
		t.Fatal(err)
	}
	o.write(o.home, mine+"/SKILL.md", "again")
	if err := save("", mine); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("over a link: %v", err)
	}
	if to, _ := os.Readlink(filepath.Join(o.dir, mine)); to != "/etc" {
		t.Errorf("the link is now %q", to)
	}

	// All that is left, the removed file with it.
	if err := os.Remove(filepath.Join(o.dir, mine)); err != nil {
		t.Fatal(err)
	}
	if err := save(""); err != nil {
		t.Fatal(err)
	}
	if c, _ := o.changes(); c != nil {
		t.Errorf("all saved: %q", c)
	}
	if _, err := os.Lstat(filepath.Join(o.dir, ".claude", "CLAUDE.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the removed file: %v", err)
	}
}

func TestOrchestratorConfigDiscard(t *testing.T) {
	o := newOrchConfig(t)
	o.write(o.dir, ".claude/settings.json", `{"theme": "dark"}`)
	o.start()
	o.write(o.home, ".claude/skills/mine/SKILL.md", "mine")
	o.write(o.home, ".claude/settings.json", `{"theme": "light"}`)
	// Where the backup goes, the agent planted a way out of its home.
	out := t.TempDir()
	if err := os.Symlink(out, filepath.Join(o.home, ".railswitch-default-backup")); err != nil {
		t.Fatal(err)
	}
	if err := o.e.l.OrchestratorConfigDiscard(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c, _ := o.changes(); !slices.Equal(c, []string{"pending"}) {
		t.Errorf("discarded: %q", c)
	}
	if _, err := o.e.l.OrchestratorConfigSave(t.Context(), nil, ""); err == nil || !strings.Contains(err.Error(), "nothing to save until then") {
		t.Errorf("saving what is discarded: %v", err)
	}
	o.start()
	o.want(o.home, ".claude/settings.json", "{\n  \"theme\": \"dark\"\n}\n")
	o.want(o.home, ".claude/skills/mine/SKILL.md", "")
	o.want(o.home, ".railswitch-default-backup/.claude/skills/mine/SKILL.md", "mine")
	o.want(o.home, ".railswitch-default-backup/.claude/settings.json", "{\n  \"theme\": \"light\"\n}\n")
	if ents, _ := os.ReadDir(out); len(ents) != 0 {
		t.Errorf("written outside the home: %v", ents)
	}
}

// What can't be taken is said, and stops no start.
func TestOrchestratorConfigWarns(t *testing.T) {
	o := newOrchConfig(t)
	errs := o.e.l.Err.(*bytes.Buffer)
	o.write(o.dir, "README", "x")
	o.write(o.dir, ".claude/unknown/x.md", "x")
	o.write(o.dir, ".claude/skills/a/SKILL.md", "a")
	if err := os.Symlink("/etc/passwd", filepath.Join(o.dir, ".claude", "skills", "a", "link")); err != nil {
		t.Fatal(err)
	}
	o.start()
	o.want(o.home, ".claude/skills/a/SKILL.md", "a")
	for want, n := range map[string]int{"copy the file there": 1, "unknown is no part of the config": 1, "README": 0} {
		if got := strings.Count(errs.String(), want); got != n {
			t.Errorf("%q %d times; want %d:\n%s", want, got, n, errs)
		}
	}
	errs.Reset()
	o.write(o.dir, ".claude/settings.json", "{ oops")
	o.start()
	if !strings.Contains(errs.String(), "settings.json is not a JSON object") {
		t.Errorf("a broken file: %s", errs)
	}
}

func TestNoOrchestrator(t *testing.T) {
	e := setup(t)
	e.editProject(t, func(s string) string {
		return s + "\n[agents.second]\nuse = \"claude@1\"\n"
	})
	if err := e.orchestrator(t); err == nil || !strings.Contains(err.Error(), "set orchestrator = true on one") {
		t.Errorf("two that can: %v", err)
	}
	e = setup(t, "master", "orchestrator")
	if err := e.orchestrator(t); err == nil || !strings.Contains(err.Error(), "a worktree is named orchestrator") {
		t.Errorf("a worktree of its name: %v", err)
	}
}

// D282: a request made on a worktree's app goes to the orchestrator's own
// folder and queue, and is typed into it while it is idle; delivering one
// never starts it.
func TestOrchestratorRequest(t *testing.T) {
	old := settle
	t.Cleanup(func() { settle = old })
	settle.Every, settle.Max = time.Millisecond, time.Second
	e := setup(t)
	_, in, err := e.l.load(ctx, "feat")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := e.l.AgentRequest(ctx, "feat", "orchestrator", requestJSON(t, in.Values["worktree.host"]))
	if err != nil || rec.Status != requests.Waiting {
		t.Fatalf("%+v %v", rec, err)
	}
	if recs, _ := attachments.List(e.ws, "feat"); len(recs) != 0 {
		t.Errorf("the page's worktree has it: %+v", recs)
	}
	if it, why, err := e.l.RequestNext(ctx, "orchestrator", nil); it != nil || err != nil || !strings.Contains(why, "is not running") {
		t.Fatalf("stopped: %v %q %v", it, why, err)
	}
	mounts := []string{"podman", "container", "inspect", "--format", "{{range .Mounts}}{{.Destination}}\n{{end}}", orchCtr}
	e.agentRunning(orchCtr)
	e.f.On(mounts, sys.Result{Stdout: []byte("/home/appuser\n")}, nil)
	if _, err := e.l.AgentRequest(ctx, "feat", "orchestrator", requestJSON(t, in.Values["worktree.host"])); err == nil || !strings.Contains(err.Error(), "railswitch orchestrator stop") {
		t.Errorf("one from before the mount: %v", err)
	}
	e.f.On([]string{"podman", "exec", orchCtr, "tmux", "-L", "agent", "capture-pane"}, sys.Result{Stdout: []byte("> ready\n")}, nil)
	dir := filepath.Join(e.ws, ".railswitch", "status", "orchestrator")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude.json"), fmt.Appendf(nil, `{"v":1,"state":"idle","message":"","ts":%d}`, time.Now().Add(-time.Minute).Unix()), 0o600); err != nil {
		t.Fatal(err)
	}
	e.reset()
	if it, why, err := e.l.RequestNext(ctx, "orchestrator", nil); it == nil || err != nil {
		t.Fatalf("idle: %q %v", why, err)
	}
	if !strings.Contains(fmt.Sprint(e.calls()), "Make it blue\n\n[Annotated request "+rec.ID) || count(e.calls(), "systemctl --user start") != 0 {
		t.Errorf("not typed, or something was started:\n%s", dump(e.calls()))
	}
	if l, err := requests.Read(e.ws, "orchestrator"); err != nil || l.Start || l.Open() == nil || l.Open().ID != rec.ID {
		t.Errorf("after delivery: %+v %v", l, err)
	}
}
