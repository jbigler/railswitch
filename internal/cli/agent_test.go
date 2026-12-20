package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/term"
)

func TestAgentArgs(t *testing.T) {
	e := &env{stderr: &bytes.Buffer{}}
	for _, c := range []struct {
		args []string
		name string
		argv []string
	}{
		{[]string{"--", "--version"}, "", []string{"--version"}},
		{[]string{"claude", "--", "-p", "a b"}, "claude", []string{"-p", "a b"}},
		{[]string{"claude"}, "claude", nil},
		{nil, "", nil},
		{[]string{"ls"}, "ls", nil},
		{[]string{"claude", "--", "x", "--", "y"}, "claude", []string{"x", "--", "y"}},
	} {
		a, code, ok := agentArgs(e, c.args)
		name, argv := a.name, a.argv
		if !ok || code != 0 || name != c.name || !slices.Equal(argv, c.argv) {
			t.Errorf("%q: name %q argv %q code %d ok %v; want %q %q", c.args, name, argv, code, ok, c.name, c.argv)
		}
	}
	for _, args := range [][]string{{"a", "b"}, {"a", "b", "--", "x"}, {"--bogus"}} {
		if _, code, ok := agentArgs(e, args); ok || code != 2 {
			t.Errorf("%q: code %d ok %v; want a usage error", args, code, ok)
		}
	}
}

func TestAgentLsJSON(t *testing.T) {
	ws, _ := lockedWS(t)
	mustRun(t, "-C", ws, "render")
	if err := os.WriteFile(filepath.Join(ws, ".railswitch", "status", "feat", "claude.json"), []byte(`{"v":1,"state":"working","message":"editing","ts":42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runIn(t, "-C", ws, "-w", "feat", "--json", "agent", "ls")
	if code != 0 {
		t.Fatalf("agent ls: exit %d: %s", code, errs)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	want := map[string]any{"name": "claude", "package": "claude@1", "run": "on-demand", "state": "working", "message": "editing", "ts": float64(42), "reply": false, "running": false, "config": true, "default": nil, "default_pending": true, "usage": nil}
	for k, v := range want {
		if rows[0][k] != v {
			t.Errorf("claude %s = %v; want %v", k, rows[0][k], v)
		}
	}
	if len(rows[0]) != len(want) {
		t.Errorf("claude fields %v; want exactly %v", rows[0], want)
	}
	if rows[1]["name"] != "probe" || rows[1]["run"] != "service" || rows[1]["state"] != "off" {
		t.Errorf("probe row %v", rows[1])
	}

	code, out, errs = runIn(t, "-C", ws, "-w", "feat", "agent", "ls")
	if code != 0 {
		t.Fatalf("agent ls: exit %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "NAME PACKAGE RUN RUNNING STATE MESSAGE" ||
		strings.Join(strings.Fields(lines[1]), " ") != "claude claude@1 on-demand - working editing" {
		t.Errorf("text:\n%s", out)
	}
	if code, _, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "ls", "--", "x"); code != 2 {
		t.Errorf("agent ls -- x: exit %d; want 2", code)
	}
}

// D62: the running agent is decided by podman, not by a status file.
func TestAgentLsRunning(t *testing.T) {
	ws, _ := lockedWS(t)
	mustRun(t, "-C", ws, "render")
	f := fakeHost()
	f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}", "filial-feat-agent-probe"}, sys.Result{Stdout: []byte("true\n")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "-w", "feat", "--json", "agent", "ls")
	if code != 0 {
		t.Fatalf("agent ls: exit %d: %s", code, errs)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(rows) != 2 || rows[0]["name"] != "claude" || rows[0]["running"] != false || rows[1]["name"] != "probe" || rows[1]["running"] != true {
		t.Errorf("rows %v", rows)
	}
	code, out, _ = runWith(t, f, "-C", ws, "-w", "feat", "agent", "ls")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if code != 0 || len(lines) != 3 || strings.Join(strings.Fields(lines[2]), " ") != "probe local:probe@1 service * running -" {
		t.Errorf("text:\n%s", out)
	}
}

func TestAgentStopCLI(t *testing.T) {
	ws, _ := lockedWS(t)
	code, out, errs := runIn(t, "-C", ws, "-w", "feat", "agent", "stop")
	if code != 0 || !strings.Contains(out, "no agent is running in feat") {
		t.Errorf("agent stop: exit %d out %q err %q", code, out, errs)
	}
	if code, _, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "stop", "a", "b"); code != 2 {
		t.Errorf("agent stop a b: exit %d; want 2", code)
	}
	if code, _, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "stop", "--", "x"); code != 2 {
		t.Errorf("agent stop -- x: exit %d; want 2", code)
	}
}

// TestAgentSetupCLI: --again is required; no setup list is a usage error;
// a home with markers loses them and says when setup runs.
func TestAgentSetupCLI(t *testing.T) {
	ws, _ := lockedWS(t)
	for _, args := range [][]string{{"agent", "setup"}, {"agent", "setup", "--again", "a", "b"}} {
		if code, _, _ := runIn(t, append([]string{"-C", ws, "-w", "feat"}, args...)...); code != 2 {
			t.Errorf("%q: exit %d; want 2", args, code)
		}
	}
	if code, _, errs := runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--again", "claude"); code != 2 || !strings.Contains(errs, "no setup commands") {
		t.Errorf("no setup list: exit %d err %q", code, errs)
	}
	toml := filepath.Join(ws, "project.toml")
	data, err := os.ReadFile(toml)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toml, []byte(strings.Replace(string(data), "[agents.claude]\n", "[agents.claude]\nsetup = [\"true\"]\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "-C", ws, "lock")
	code, out, errs := runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--again")
	if code != 0 || !strings.Contains(out, "has not run here yet") {
		t.Errorf("no home: exit %d out %q err %q", code, out, errs)
	}
	mustRun(t, "-C", ws, "render")
	home := filepath.Join(ws, ".railswitch", "agent-home", "feat", "claude")
	marker := filepath.Join(home, ".railswitch-setup-00")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--log"); code != 0 || out != "claude has no setup log in feat\n" {
		t.Errorf("--log without one: exit %d out %q", code, out)
	}
	// The log is the agent's: control characters are printed as spaces.
	if err := os.WriteFile(filepath.Join(home, ".railswitch-setup.log"), []byte("setup claude: true\nsetup claude: exit 1: \x1b[2Jx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--log", "claude"); code != 0 || out != "setup claude: true\nsetup claude: exit 1:  [2Jx\n" {
		t.Errorf("--log: exit %d out %q", code, out)
	}
	if code, _, _ := runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--log", "--again"); code != 2 {
		t.Errorf("--log --again: exit %d; want 2", code)
	}
	code, out, errs = runIn(t, "-C", ws, "-w", "feat", "agent", "setup", "--again", "claude")
	if code != 0 || out != "the last setup run's end (railswitch agent setup --log claude):\nsetup claude: true\nsetup claude: exit 1:  [2Jx\nsetup runs again at claude's next start in: feat\n" {
		t.Errorf("agent setup --again: exit %d out %q err %q", code, out, errs)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Errorf("marker: %v", err)
	}
}

func TestCompleteAgent(t *testing.T) {
	ws, _ := lockedWS(t)
	t.Chdir(ws)
	if got, want := complete(t, "agent", ""), []string{"add", "claude", "default", "ls", "probe", "queue", "request", "screen", "send", "setup", "stop", "update", "usage"}; !slices.Equal(got, want) {
		t.Errorf("agent: %q; want %q", got, want)
	}
	if got := complete(t, "agent", "claude", ""); len(got) != 0 {
		t.Errorf("agent claude: %q; want nothing", got)
	}
	if got, want := complete(t, "agent", "stop", ""), []string{"claude", "probe"}; !slices.Equal(got, want) {
		t.Errorf("agent stop: %q; want %q", got, want)
	}
	if got := complete(t, "agent", "ls", ""); len(got) != 0 {
		t.Errorf("agent ls: %q; want nothing", got)
	}
}

func TestAgentNewTerm(t *testing.T) {
	ws, _ := lockedWS(t)
	var gotTitle, gotDir string
	var gotArgv []string
	oldExe, oldLaunch := executable, launchTerm
	t.Cleanup(func() { executable, launchTerm = oldExe, oldLaunch })
	executable = func() (string, error) { return "/bin/railswitch", nil }
	launchTerm = func(_ context.Context, _ *env, title, dir string, argv []string) error {
		gotTitle, gotDir, gotArgv = title, dir, argv
		return nil
	}
	code, _, errs := runIn(t, "-C", filepath.Join(ws, "worktrees", "feat"), "agent", "--new-term", "claude", "--", "-p", "x")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	want := []string{"/bin/railswitch", "-C", ws, "-w", "feat", "agent", "claude", "--", "-p", "x"}
	if !slices.Equal(gotArgv, want) {
		t.Errorf("argv %q; want %q", gotArgv, want)
	}
	if gotDir != filepath.Join(ws, "worktrees", "feat") || gotTitle == "" {
		t.Errorf("title %q dir %q", gotTitle, gotDir)
	}
}

func TestAgentNewTermExitCode(t *testing.T) {
	ws, _ := lockedWS(t)
	old := launchTerm
	t.Cleanup(func() { launchTerm = old })
	launchTerm = func(context.Context, *env, string, string, []string) error { return &term.ExitError{Code: 3} }
	code, _, errs := runIn(t, "-C", filepath.Join(ws, "worktrees", "feat"), "agent", "--new-term", "claude")
	if code != 3 || errs != "" {
		t.Fatalf("exit %d stderr %q; want 3, silent", code, errs)
	}
}

// B-M2: a bad name, or --watch with arguments, fail in this terminal
// before any new one opens.
func TestAgentNewTermChecksFirst(t *testing.T) {
	ws, _ := lockedWS(t)
	old := launchTerm
	t.Cleanup(func() { launchTerm = old })
	launchTerm = func(context.Context, *env, string, string, []string) error {
		t.Error("terminal launched")
		return nil
	}
	if code, _, errs := runIn(t, "-C", filepath.Join(ws, "worktrees", "feat"), "agent", "--new-term", "clade"); code == 0 || !strings.Contains(errs, "clade") {
		t.Errorf("unknown agent: exit %d stderr %q", code, errs)
	}
	if code, _, errs := runIn(t, "-C", filepath.Join(ws, "worktrees", "feat"), "agent", "--new-term", "--watch", "probe", "--", "x"); code != 2 || !strings.Contains(errs, "--watch") {
		t.Errorf("--watch with argv: exit %d stderr %q; want a usage error", code, errs)
	}
}

// --no-token comes before or after the agent's name, never from its argv.
func TestAgentArgsNoToken(t *testing.T) {
	e := &env{stderr: &bytes.Buffer{}}
	for _, args := range [][]string{{"--no-token", "claude"}, {"claude", "--no-token"}} {
		a, _, ok := agentArgs(e, args)
		name, noToken := a.name, a.noToken
		if !ok || name != "claude" || !noToken {
			t.Errorf("%q: name %q noToken %v ok %v", args, name, noToken, ok)
		}
	}
	if a, _, _ := agentArgs(e, []string{"claude", "--", "--no-token"}); a.noToken || !slices.Equal(a.argv, []string{"--no-token"}) {
		t.Errorf("after --: noToken %v argv %q", a.noToken, a.argv)
	}
}

// D144: agent send reads a browser form's CRLF as a line break and drops
// the trailing one; screen --json is the lifecycle document.
func TestAgentScreenSendCLI(t *testing.T) {
	ws, _ := lockedWS(t)
	mustRun(t, "-C", ws, "render")
	f := fakeHost()
	f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}", "filial-feat-agent-probe"}, sys.Result{Stdout: []byte("true\n")}, nil)
	if code, _, errs := runStdin(t, f, "one\r\ntwo\r\n", "-C", ws, "-w", "feat", "agent", "send", "probe"); code != 0 {
		t.Fatalf("agent send: exit %d: %s", code, errs)
	}
	want := "podman exec filial-feat-agent-probe tmux -L agent set-buffer -b railswitch-send-"
	if !slices.ContainsFunc(f.Calls, func(c []string) bool {
		j := strings.Join(c, " ")
		return strings.HasPrefix(j, want) && strings.HasSuffix(j, " -- one\ntwo")
	}) {
		t.Errorf("no %q in %q", want, f.Calls)
	}
	if code, _, _ := runStdin(t, f, "x\x1b", "-C", ws, "-w", "feat", "agent", "send", "probe"); code != 1 {
		t.Errorf("escape: exit %d; want 1", code)
	}
	code, out, errs := runWith(t, f, "-C", ws, "-w", "feat", "--json", "agent", "screen", "probe")
	if code != 0 || out != `{"agent":"probe","running":true,"session":true,"lines":[]}`+"\n" {
		t.Errorf("agent screen: exit %d out %q err %q", code, out, errs)
	}
	if code, _, errs := runWith(t, f, "-C", ws, "-w", "feat", "agent", "screen", "claude"); code != 1 || !strings.Contains(errs, "service agent") {
		t.Errorf("on-demand: exit %d err %q", code, errs)
	}
}
