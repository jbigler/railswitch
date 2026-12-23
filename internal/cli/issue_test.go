package cli

import (
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/sys"
)

// D144: issue ls asks gh for project.toml's repo; the title on a terminal
// is printable.
func TestIssueLs(t *testing.T) {
	ws, _ := gitWS(t)
	f := fakeHost()
	f.On([]string{"gh", "issue", "list"}, sys.Result{Stdout: []byte(`[{"number":3,"title":"Bad\u001b[2Jtitle","url":"https://github.com/o/n/issues/3","labels":[],"assignees":[],"author":{"login":"ann"},"updatedAt":"2026-10-31T00:00:00Z"}]`)}, nil)
	f.On([]string{"gh", "api", "user"}, sys.Result{Stdout: []byte("ann\n")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "--json", "issue", "ls")
	if code != 0 || !strings.HasPrefix(out, `{"me":"ann","issues":[{"number":3,`) || !strings.Contains(out, `"labels":[],"assignees":[]`) {
		t.Fatalf("issue ls --json: exit %d out %s err %s", code, out, errs)
	}
	if c := f.Calls[len(f.Calls)-2]; strings.Join(c[:5], " ") != "gh issue list --repo [ORG]/[REPO]" {
		t.Errorf("gh argv %q", c)
	}
	code, out, _ = runWith(t, f, "-C", ws, "issue", "ls")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "Bad [2Jtitle") {
		t.Errorf("issue ls: exit %d %q", code, out)
	}
	if code, _, _ := runWith(t, f, "-C", ws, "issue", "ls", "x"); code != 2 {
		t.Errorf("issue ls x: exit %d; want 2", code)
	}
}

// pr ls --all: every open PR with who it is for, and who gh signs in as.
func TestPrLsAll(t *testing.T) {
	ws, _ := gitWS(t)
	f := fakeHost()
	f.On([]string{"gh", "pr", "list"}, sys.Result{Stdout: []byte(`[{"number":3,"title":"Add\u001b[2Jbilling","url":"https://github.com/o/n/pull/3","headRefName":"billing","isDraft":true,"author":{"login":"ann"},"assignees":[],"reviewRequests":[{"login":"bob"}],"reviewDecision":"","updatedAt":"2026-11-01T00:00:00Z"}]`)}, nil)
	f.On([]string{"gh", "api", "user"}, sys.Result{Stdout: []byte("bob\n")}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "--json", "pr", "ls", "--all")
	if code != 0 || !strings.HasPrefix(out, `{"me":"bob","prs":[{"number":3,`) || !strings.Contains(out, `"reviewers":["bob"]`) {
		t.Fatalf("pr ls --all --json: exit %d out %s err %s", code, out, errs)
	}
	code, out, _ = runWith(t, f, "-C", ws, "pr", "ls", "--all")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "[draft] Add [2Jbilling") {
		t.Errorf("pr ls --all: exit %d %q", code, out)
	}
}

// D281: issue show gives one issue with its text and comments; a pull
// request's number is refused, and a terminal gets printable text.
func TestIssueShow(t *testing.T) {
	ws, _ := gitWS(t)
	f := fakeHost()
	f.On([]string{"gh", "issue", "view", "42"}, sys.Result{Stdout: []byte(`{"number":42,"title":"Bad\u001b[2Jtitle","url":"https://github.com/o/n/issues/42","state":"OPEN","body":"One\r\nTwo\u001b[2J","labels":[{"name":"bug"}],"assignees":[],"author":{"login":"ann"},"createdAt":"2026-10-30T00:00:00Z","updatedAt":"2026-10-31T00:00:00Z","comments":[{"author":{"login":"bo"},"body":"Same here","createdAt":"2026-10-31T00:00:00Z","url":"javascript:x"}]}`)}, nil)
	f.On([]string{"gh", "issue", "view", "7"}, sys.Result{Stdout: []byte(`{"number":7,"title":"A PR","url":"https://github.com/o/n/pull/7"}`)}, nil)
	code, out, errs := runWith(t, f, "-C", ws, "--json", "issue", "show", "#42")
	want := `{"number":42,"title":"Bad\u001b[2Jtitle","url":"https://github.com/o/n/issues/42","labels":["bug"],"assignees":[],"author":"ann","updated":"2026-10-31T00:00:00Z","state":"open","body":"One\r\nTwo\u001b[2J","created":"2026-10-30T00:00:00Z","comments":[{"author":"bo","body":"Same here","created":"2026-10-31T00:00:00Z","url":""}]}` + "\n"
	if code != 0 || out != want {
		t.Fatalf("issue show --json: exit %d out %s err %s", code, out, errs)
	}
	code, out, _ = runWith(t, f, "-C", ws, "issue", "show", "42")
	if code != 0 || strings.Contains(out, "\x1b") || !strings.Contains(out, "  One\n  Two") || !strings.Contains(out, "  Same here\n") {
		t.Errorf("issue show: exit %d %q", code, out)
	}
	if code, _, errs := runWith(t, f, "-C", ws, "issue", "show", "7"); code != 1 || !strings.Contains(errs, "#7 is a pull request") {
		t.Errorf("issue show of a PR: exit %d %s", code, errs)
	}
	for _, args := range [][]string{{"show"}, {"show", "x"}, {"show", "0"}, {"show", "1", "2"}, {"create", "x"}, {"rm"}, {}} {
		if code, _, _ := runWith(t, f, append([]string{"-C", ws, "issue"}, args...)...); code != 2 {
			t.Errorf("issue %q: exit %d; want 2", args, code)
		}
	}
}

// D281: issue create posts stdin's title and description, none of it in
// argv; a text that is not title, empty line, description opens nothing.
func TestIssueCreate(t *testing.T) {
	ws, _ := gitWS(t)
	f := fakeHost()
	f.On([]string{"gh", "api"}, sys.Result{Stdout: []byte(`{"number":43,"html_url":"https://github.com/o/n/issues/43"}`)}, nil)
	code, out, errs := runStdin(t, f, "Footer is broken\r\n\r\nOn mobile.\r\n\r\nSee \"it\".\n", "-C", ws, "issue", "create")
	if code != 0 || out != "opened #43: https://github.com/o/n/issues/43\n" {
		t.Fatalf("issue create: exit %d out %s err %s", code, out, errs)
	}
	if c := strings.Join(f.Calls[len(f.Calls)-1], " "); c != "gh api --method POST repos/[ORG]/[REPO]/issues --input -" {
		t.Errorf("gh argv %q", c)
	}
	if in := string(f.Stdins[len(f.Stdins)-1]); in != `{"body":"On mobile.\n\nSee \"it\".","title":"Footer is broken"}` {
		t.Errorf("gh stdin %s", in)
	}
	n := len(f.Calls)
	for _, in := range []string{"", "\n\nonly a description", "title\nno gap", strings.Repeat("é", 257), "t\n\n" + strings.Repeat("x", 65537), "bad\xff"} {
		if code, _, errs := runStdin(t, f, in, "-C", ws, "issue", "create"); code != 1 || errs == "" {
			t.Errorf("issue create with %.20q: exit %d %s", in, code, errs)
		}
	}
	if len(f.Calls) != n {
		t.Errorf("a refused text reached gh: %q", f.Calls[n:])
	}
	if code, out, _ := runStdin(t, f, "Title only", "-C", ws, "issue", "create"); code != 0 || !strings.HasPrefix(out, "opened #43") {
		t.Errorf("a title alone: exit %d %s", code, out)
	}
}
