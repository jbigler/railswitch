package diffstat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/gitshadow"
	"github.com/jbigler/railswitch/internal/sys"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir(),
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// repo: master (a.txt), then jb/a on it (+2 lines in a.txt, new b.txt),
// jb/b on jb/a (+1 line), loner on master (+3 lines); the catalog has the
// stack master <- jb/a <- jb/b; origin/master is master's commit.
func repo(t *testing.T) (dir, common string) {
	t.Helper()
	dir = t.TempDir()
	git(t, dir, "init", "-q", "-b", "master")
	write(t, filepath.Join(dir, "a.txt"), "1\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	git(t, dir, "switch", "-q", "-c", "jb/a")
	write(t, filepath.Join(dir, "a.txt"), "1\n2\n3\n")
	write(t, filepath.Join(dir, "b.txt"), "b\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "a")
	git(t, dir, "switch", "-q", "-c", "jb/b")
	write(t, filepath.Join(dir, "b.txt"), "b\nc\n")
	git(t, dir, "commit", "-q", "-am", "b")
	git(t, dir, "switch", "-q", "-c", "loner", "master")
	write(t, filepath.Join(dir, "a.txt"), "1\nx\ny\nz\n")
	git(t, dir, "commit", "-q", "-am", "loner")
	git(t, dir, "update-ref", "refs/remotes/origin/master", "master")
	common = filepath.Join(dir, ".git")
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a"},{"branch":"jb/b"}]}]}`)
	return dir, common
}

// TestBase: a stacked branch counts against the branch under it, the
// bottom one against origin's trunk; another branch against origin's
// project base; none for the base itself or when the catalog can't tell.
func TestBase(t *testing.T) {
	dir, common := repo(t)
	for _, c := range []struct{ branch, want string }{
		{"jb/b", "jb/a"},
		{"jb/a", "origin/master"},
		{"loner", "origin/master"},
		{"master", ""},
	} {
		name, oid, ok := Base(common, c.branch, "master")
		if name != c.want || ok != (c.want != "") {
			t.Errorf("Base(%s) = %q %v; want %q", c.branch, name, ok, c.want)
		}
		if ok && oid != git(t, dir, "rev-parse", strings.Replace(name, "origin/", "refs/remotes/origin/", 1)) {
			t.Errorf("Base(%s) oid %s", c.branch, oid)
		}
	}
	// A stack on another branch: its bottom counts against that branch as
	// it is here, not origin's copy, which is behind it (loner's commit is
	// not pushed).
	git(t, dir, "update-ref", "refs/remotes/origin/loner", "master")
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a"},{"branch":"jb/b"}]},{"trunk":{"branch":"loner"},"branches":[{"branch":"top"}]}]}`)
	git(t, dir, "branch", "-q", "top", "loner")
	if name, oid, _ := Base(common, "top", "master"); name != "loner" || oid != git(t, dir, "rev-parse", "loner") {
		t.Errorf("Base(top) on loner = %q %s; want the local loner", name, oid)
	}
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a"},{"branch":"jb/b"}]}]}`)
	// jb/a gone locally: jb/b counts against the trunk.
	git(t, dir, "branch", "-q", "-D", "jb/a")
	if name, _, _ := Base(common, "jb/b", "master"); name != "origin/master" {
		t.Errorf("without jb/a: %q", name)
	}
	// No origin/master: the local one.
	git(t, dir, "update-ref", "-d", "refs/remotes/origin/master")
	if name, _, _ := Base(common, "loner", "master"); name != "master" {
		t.Errorf("without origin: %q", name)
	}
	// A branch in two stacks, or a catalog that isn't JSON: none.
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"loner"}]},{"trunk":{"branch":"master"},"branches":[{"branch":"loner"}]}]}`)
	if _, _, ok := Base(common, "loner", "master"); ok {
		t.Error("a branch in two stacks has a base")
	}
	write(t, filepath.Join(common, "gh-stack"), `{not`)
	if _, _, ok := Base(common, "loner", "master"); ok {
		t.Error("an unreadable catalog gives a base")
	}
	// Hostile names in the catalog read as no branch.
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"../../x"},"branches":[{"branch":"../HEAD"},{"branch":"loner"}]}]}`)
	if name, _, ok := Base(common, "loner", "master"); ok {
		t.Errorf("hostile catalog: %q", name)
	}
}

// TestCount: through a gitshadow, as GitHub counts a PR: base...head.
func TestCount(t *testing.T) {
	dir, common := repo(t)
	ctx := context.Background()
	sh, err := gitshadow.New(ctx, sys.Exec{}, common)
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Remove()
	env := sh.Env(os.Environ())
	rev := func(r string) string { return git(t, dir, "rev-parse", r) }
	for _, c := range []struct {
		base, head string
		want       Stat
	}{
		{"master", "jb/a", Stat{Files: 2, Additions: 3}},
		{"jb/a", "jb/b", Stat{Files: 1, Additions: 1}},
		{"master", "loner", Stat{Files: 1, Additions: 3}},
		// Three dots: what loner added to master since jb/a branched off it doesn't count.
		{"loner", "jb/a", Stat{Files: 2, Additions: 3}},
	} {
		got, err := Count(ctx, sys.Exec{}, dir, env, rev(c.base), rev(c.head))
		if err != nil || got != c.want {
			t.Errorf("%s...%s = %+v %v; want %+v", c.base, c.head, got, err, c.want)
		}
	}
	if _, err := Count(ctx, sys.Exec{}, dir, env, "master", rev("jb/a")); err == nil {
		t.Error("a name that isn't a commit id was passed to git")
	}
}

func TestParse(t *testing.T) {
	out := "3\t1\ta.go\x00-\t-\timg.png\x000\t0\t\x00old name\x00new\tname\x00"
	got, err := parse([]byte(out))
	if err != nil || got != (Stat{Files: 3, Additions: 3, Deletions: 1}) {
		t.Errorf("parse = %+v %v", got, err)
	}
	if _, err := parse([]byte("x\ty\tz\x00")); err == nil {
		t.Error("garbage parsed")
	}
}
