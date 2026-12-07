package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/sys"
)

func TestStatusAndExecCLI(t *testing.T) {
	ws, _ := filialWS(t)
	mustRun(t, "-C", ws, "lock")
	f := fakeHost()
	f.On([]string{"systemctl", "--user", "show"}, sys.Result{Stdout: []byte("ActiveState=inactive\nSubState=dead\n")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "-w", "feat", "--json", "status")
	if code != 0 {
		t.Fatalf("status: exit %d: %s", code, errs)
	}
	var rows []struct{ Service, Role, State, Health string }
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) == 0 || rows[0].State != "inactive/dead" {
		t.Fatalf("rows %v %v: %s", rows, err, out)
	}
	if code, _, errs := runWith(t, f, "-C", ws, "exec", "--", "ls"); code != 2 || !strings.Contains(errs, "not in a worktree") {
		t.Fatalf("exec at root: exit %d: %s", code, errs)
	}
	if code, _, _ := runWith(t, f, "-C", ws, "-w", "feat", "deps"); code != 2 {
		t.Fatalf("deps without a command: exit %d", code)
	}
}

func TestOverviewCLI(t *testing.T) {
	ws, _ := filialWS(t)
	mustRun(t, "-C", ws, "lock")
	f := fakeHost()
	f.On([]string{"podman", "ps"}, sys.Result{Stdout: []byte("[]")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "--json", "overview")
	if code != 0 {
		t.Fatalf("overview: exit %d: %s", code, errs)
	}
	var ov struct {
		Prefix    string
		Worktrees []struct{ Slug, State string }
	}
	if err := json.Unmarshal([]byte(out), &ov); err != nil || ov.Prefix != "filial" || len(ov.Worktrees) == 0 || ov.Worktrees[0].State != "stopped" {
		t.Fatalf("overview %+v %v: %s", ov, err, out)
	}
	if code, _, _ := runWith(t, f, "-C", ws, "overview", "x"); code != 2 {
		t.Fatalf("overview x: exit %d; want 2", code)
	}
}

// TestExecDepsExitCode: exec and deps exit with the container command's
// exit code, without a railswitch error line.
func TestExecDepsExitCode(t *testing.T) {
	ws, _ := filialWS(t)
	mustRun(t, "-C", ws, "lock")
	mustRun(t, "-C", ws, "render")
	f := fakeHost()
	f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}"}, sys.Result{Stdout: []byte("true\n")}, nil)
	exit3 := fmt.Errorf("podman: %w (exit 3)", sys.ErrExit)
	f.On([]string{"podman", "exec"}, sys.Result{ExitCode: 3}, exit3)
	f.On([]string{"podman", "--hooks-dir"}, sys.Result{ExitCode: 3}, exit3)
	for _, args := range [][]string{{"exec", "--", "false"}, {"deps", "--", "false"}} {
		code, _, errs := runWith(t, f, append([]string{"-C", ws, "-w", "feat"}, args...)...)
		if code != 3 || errs != "" {
			t.Errorf("%s: exit %d, stderr %q; want 3 and no stderr", args[0], code, errs)
		}
	}
}

// TestOverviewDiffCache (D237): overview counts a worktree's committed
// changes with git only when its head or base commit moved; the counts
// carry over otherwise.
func TestOverviewDiffCache(t *testing.T) {
	ws, _ := gitWS(t)
	feat := filepath.Join(ws, "worktrees", "feat")
	commit := func(name string) {
		writeFile(t, filepath.Join(feat, name), "a\nb\n")
		gitIn(t, feat, "add", name)
		gitIn(t, feat, "commit", "-q", "-m", name)
	}
	commit("one.txt")
	read := func() (map[string]any, int) {
		t.Helper()
		f := unitsFake()
		f.Passthrough = []string{"git"}
		f.On([]string{"podman", "ps"}, sys.Result{Stdout: []byte("[]")}, nil)
		code, out, errs := runWith(t, f, "-C", ws, "--json", "overview")
		if code != 0 {
			t.Fatalf("overview: exit %d %s", code, errs)
		}
		var ov struct {
			Worktrees []struct {
				Slug string         `json:"slug"`
				Diff map[string]any `json:"diff"`
			} `json:"worktrees"`
		}
		if err := json.Unmarshal([]byte(out), &ov); err != nil {
			t.Fatal(err)
		}
		diffs := 0
		for _, c := range f.Calls {
			if len(c) > 1 && c[0] == "git" && c[1] == "diff" {
				diffs++
			}
		}
		for _, w := range ov.Worktrees {
			if w.Slug == "master" && w.Diff != nil {
				t.Errorf("the base worktree has counts: %v", w.Diff)
			}
			if w.Slug == "feat" {
				return w.Diff, diffs
			}
		}
		t.Fatal("no feat")
		return nil, 0
	}
	want := func(d map[string]any, files, adds float64) bool {
		return d != nil && d["files"] == files && d["additions"] == adds && d["deletions"] == 0.0 && d["base"] == "master"
	}
	if d, n := read(); !want(d, 1, 2) || n != 1 {
		t.Errorf("first: %v, %d git diffs; want 1 file +2, 1 diff", d, n)
	}
	if d, n := read(); !want(d, 1, 2) || n != 0 {
		t.Errorf("again: %v, %d git diffs; want the same from the cache, none", d, n)
	}
	commit("two.txt")
	if d, n := read(); !want(d, 2, 4) || n != 1 {
		t.Errorf("after a commit: %v, %d git diffs; want 2 files +4, 1 diff", d, n)
	}
}
