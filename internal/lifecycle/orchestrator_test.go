package lifecycle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/pack"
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
		t.Error("no config folder to mount", err)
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

// D279: the home takes the config when it is new and when the folder
// changed since, not at every start.
func TestOrchestratorConfig(t *testing.T) {
	e := setup(t)
	request := filepath.Join(e.ws, ".railswitch", "agent-home", "orchestrator", "claude", pack.AgentDefaultRequest)
	asked := func() bool {
		t.Helper()
		if err := e.orchestrator(t); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(request)
		os.Remove(request) // as the entrypoint does
		return err == nil
	}
	if !asked() {
		t.Error("a new home doesn't take the config")
	}
	if asked() {
		t.Error("an unchanged config is taken again")
	}
	skill := filepath.Join(machine.OrchestratorConfigDir(e.l.WS.Dirs.Config, "claude"), ".claude", "skills", "triage", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !asked() || asked() {
		t.Error("a new skill isn't taken once")
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(filepath.Dir(skill), "link")); err != nil {
		t.Fatal(err)
	}
	errs := e.l.Err.(*bytes.Buffer)
	errs.Reset()
	if !asked() || !strings.Contains(errs.String(), "copy the file there") {
		t.Errorf("a link: %s", errs)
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
