package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/sys/systest"
)

// TestSessionEnv: the session's display, agent and terminal variables
// from systemctl --user show-environment over the dashboard's own.
func TestSessionEnv(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"systemctl", "--user", "show-environment"}, sys.Result{Stdout: []byte(
		"DISPLAY=:0\n" +
			"SSH_AUTH_SOCK=$'/run/user/1000/a b'\n" +
			"TERMINAL=$'my\\tterm\\x21\\'\\\\'\n" +
			"WAYLAND_DISPLAY=wayland-1\n" +
			"PATH=/session/bin\n" +
			"FOO=bar\n" +
			"garbage\n")}, nil)
	got := sessionEnv(context.Background(), f, []string{"HOME=/home/u", "DISPLAY=:1", "PATH=/usr/bin", "XDG_RUNTIME_DIR=/run/user/1000"})
	want := []string{"HOME=/home/u", "PATH=/usr/bin", "XDG_RUNTIME_DIR=/run/user/1000", "DISPLAY=:0", "WAYLAND_DISPLAY=wayland-1", "SSH_AUTH_SOCK=/run/user/1000/a b", "TERMINAL=my\tterm!'\\"}
	if !slices.Equal(got, want) {
		t.Errorf("env\n got %q\nwant %q", got, want)
	}
	if len(f.Cmds) != 1 || f.Cmds[0].Timeout != 10*time.Second {
		t.Errorf("calls %+v", f.Cmds)
	}

	f = &systest.Fake{}
	f.On([]string{"systemctl"}, sys.Result{}, errors.New("no session bus"))
	base := []string{"HOME=/home/u", "DISPLAY=:1"}
	if got := sessionEnv(context.Background(), f, base); !slices.Equal(got, base) {
		t.Errorf("on failure: %q", got)
	}
}

func TestUnquoteEnv(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:            "plain",
		`$'a b'`:           "a b",
		`$'\n\t\\\'\"'`:    "\n\t\\'\"",
		`$'\x41\101\e'`:    "AA\x1b",
		`"x \"y\" \$z \\"`: `x "y" $z \`,
		`$'unterminated`:   `$'unterminated`,
	} {
		if got := unquoteEnv(in); got != want {
			t.Errorf("unquoteEnv(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSelfCLI: the dashboard's reads run its own executable; a failure
// is the command's last stderr line.
func TestSelfCLI(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"/bin/rs", "--json", "project", "ls"}, sys.Result{Stdout: []byte("[]\n")}, nil)
	f.On([]string{"/bin/rs", "--json", "-C", "/ws", "pr", "ls"}, sys.Result{Stderr: []byte("warning: x\nrailswitch: pr ls: gh: not logged in\n"), ExitCode: 1}, fmt.Errorf("/bin/rs: %w (exit 1)", sys.ErrExit))
	c := selfCLI{r: f, exe: "/bin/rs"}
	out, err := c.Run(context.Background(), "--json", "project", "ls")
	if err != nil || string(out) != "[]\n" {
		t.Errorf("project ls: %q %v", out, err)
	}
	if _, err := c.Run(context.Background(), "--json", "-C", "/ws", "pr", "ls"); err == nil || err.Error() != "pr ls: gh: not logged in" {
		t.Errorf("pr ls error %v", err)
	}
	if f.Cmds[0].Timeout <= 0 || f.Cmds[0].Stdin != nil {
		t.Errorf("cmd %+v", f.Cmds[0])
	}
}

// TestSelfCLICancelTERM: a cancelled read gets SIGTERM first, so
// railswitch's signal handling can stop git and remove its temp dir.
func TestSelfCLICancelTERM(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "cleaned")
	exe := filepath.Join(dir, "rs")
	script := "#!/bin/bash\ntrap 'touch " + marker + "; exit 0' TERM\nsleep 10 & wait\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := (selfCLI{r: sys.Exec{}, exe: exe}).Run(ctx, "project", "detect", "x"); err == nil {
		t.Fatal("cancelled read: no error")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the read never saw SIGTERM: %v", err)
	}
}

// TestSelfCLIInput: stdin reaches the command's stdin and is not in argv.
func TestSelfCLIInput(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"/bin/rs", "secret", "set", "tok"}, sys.Result{}, nil)
	c := selfCLI{r: f, exe: "/bin/rs"}
	if _, err := c.RunInput(context.Background(), []byte("v4lue\n"), "secret", "set", "tok"); err != nil {
		t.Fatal(err)
	}
	if string(f.Stdins[0]) != "v4lue\n" {
		t.Errorf("stdin %q", f.Stdins[0])
	}
	if strings.Contains(strings.Join(f.Cmds[0].Args, " "), "v4lue") {
		t.Errorf("argv %v", f.Cmds[0].Args)
	}
}

// TestWatchExe: a changed executable ends the watch, but not while a job
// runs.
func TestWatchExe(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "railswitch")
	if err := os.WriteFile(exe, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	busy := make(chan bool, 1)
	busy <- true
	running := func() bool {
		select {
		case b := <-busy:
			busy <- b
			return b
		default:
			return false
		}
	}
	done := make(chan bool, 1)
	go func() { done <- watchExe(context.Background(), exe, 5*time.Millisecond, running) }()
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(exe, []byte("version 2"), 0o755); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("watch ended while a job runs")
	case <-time.After(30 * time.Millisecond):
	}
	<-busy
	busy <- false
	select {
	case changed := <-done:
		if !changed {
			t.Error("watch ended without a change")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watch did not end after the change")
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { done <- watchExe(ctx, exe, 5*time.Millisecond, running) }()
	cancel()
	if changed := <-done; changed {
		t.Error("cancelled watch reports a change")
	}
}

// TestDashboardServeUsage: serve takes no arguments.
func TestDashboardServeUsage(t *testing.T) {
	dashEnv(t)
	if code, _, errs := runWith(t, &systest.Fake{}, "dashboard", "serve", "x"); code != 2 || errs == "" {
		t.Errorf("serve x: %d %q", code, errs)
	}
}

// zeros is an endless stream of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// D265: RunStream streams stdin to the real command as it reads it, and a
// command that refuses without reading answers at once with its message.
func TestSelfCLIStream(t *testing.T) {
	dir := t.TempDir()
	reads := filepath.Join(dir, "reads")
	refuses := filepath.Join(dir, "refuses")
	if err := os.WriteFile(reads, []byte("#!/bin/sh\nn=$(wc -c)\necho \"{\\\"bytes\\\":$n}\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refuses, []byte("#!/bin/sh\necho 'railswitch: agent request: the agent started before it had attachments' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	const size = 64 << 20
	out, err := (selfCLI{r: sys.Exec{}, exe: reads}).RunStream(context.Background(), io.LimitReader(zeros{}, size))
	if err != nil || strings.TrimSpace(string(out)) != fmt.Sprintf(`{"bytes":%d}`, size) {
		t.Fatalf("streamed: %q %v", out, err)
	}
	start := time.Now()
	_, err = (selfCLI{r: sys.Exec{}, exe: refuses}).RunStream(context.Background(), io.LimitReader(zeros{}, 1<<40))
	if err == nil || !strings.Contains(err.Error(), "started before it had attachments") {
		t.Fatalf("refusal: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a refusal without reading took %s", d)
	}
}
