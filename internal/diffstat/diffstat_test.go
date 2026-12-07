package diffstat

import (
	"context"
	"errors"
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
		tg, ok := Base(common, c.branch, "master")
		if tg.Name != c.want || ok != (c.want != "") {
			t.Errorf("Base(%s) = %q %v; want %q", c.branch, tg.Name, ok, c.want)
		}
		if ok && tg.OID != git(t, dir, "rev-parse", strings.Replace(tg.Name, "origin/", "refs/remotes/origin/", 1)) {
			t.Errorf("Base(%s) oid %s", c.branch, tg.OID)
		}
		if tg.Rewritable != (c.want == "jb/a") {
			t.Errorf("Base(%s) rewritable %v", c.branch, tg.Rewritable)
		}
	}
	// A stack on another branch: its bottom counts against that branch as
	// it is here, not origin's copy, which is behind it (loner's commit is
	// not pushed).
	git(t, dir, "update-ref", "refs/remotes/origin/loner", "master")
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a"},{"branch":"jb/b"}]},{"trunk":{"branch":"loner"},"branches":[{"branch":"top"}]}]}`)
	git(t, dir, "branch", "-q", "top", "loner")
	if tg, _ := Base(common, "top", "master"); tg.Name != "loner" || tg.OID != git(t, dir, "rev-parse", "loner") || !tg.Rewritable || tg.Remote != git(t, dir, "rev-parse", "master") {
		t.Errorf("Base(top) on loner = %+v; want the local loner, origin's behind it", tg)
	}
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a"},{"branch":"jb/b"}]}]}`)
	// jb/a gone locally: jb/b counts against the trunk.
	git(t, dir, "branch", "-q", "-D", "jb/a")
	if tg, _ := Base(common, "jb/b", "master"); tg.Name != "origin/master" || tg.Rewritable {
		t.Errorf("without jb/a: %+v", tg)
	}
	// No origin/master: the local one.
	git(t, dir, "update-ref", "-d", "refs/remotes/origin/master")
	if tg, _ := Base(common, "loner", "master"); tg.Name != "master" {
		t.Errorf("without origin: %q", tg.Name)
	}
	// A branch in two stacks, or a catalog that isn't JSON: none.
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"loner"}]},{"trunk":{"branch":"master"},"branches":[{"branch":"loner"}]}]}`)
	if _, ok := Base(common, "loner", "master"); ok {
		t.Error("a branch in two stacks has a base")
	}
	write(t, filepath.Join(common, "gh-stack"), `{not`)
	if _, ok := Base(common, "loner", "master"); ok {
		t.Error("an unreadable catalog gives a base")
	}
	// Hostile names in the catalog read as no branch.
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"../../x"},"branches":[{"branch":"../HEAD"},{"branch":"loner"}]}]}`)
	if tg, ok := Base(common, "loner", "master"); ok {
		t.Errorf("hostile catalog: %q", tg.Name)
	}
}

// TestBaseRecorded: the catalog's base for a branch is its Recorded
// commit when it names a commit, whatever the branch counts against.
func TestBaseRecorded(t *testing.T) {
	_, common := repo(t)
	oid := strings.Repeat("ab", 20)
	write(t, filepath.Join(common, "gh-stack"), `{"stacks":[{"trunk":{"branch":"master"},"branches":[{"branch":"jb/a","base":"`+oid+`"},{"branch":"gone","base":"`+oid+`"},{"branch":"jb/b","base":"`+oid+`"},{"branch":"loner","base":"--output=x"}]}]}`)
	if tg, _ := Base(common, "jb/a", "master"); tg.Name != "origin/master" || tg.Recorded != oid || tg.Rewritable {
		t.Errorf("jb/a: %+v; want origin/master, recorded", tg)
	}
	if tg, _ := Base(common, "jb/b", "master"); tg.Name != "jb/a" || tg.Recorded != oid || !tg.Rewritable {
		t.Errorf("jb/b over a missing gone: %+v; want jb/a, recorded", tg)
	}
	if tg, _ := Base(common, "loner", "master"); tg.Recorded != "" {
		t.Errorf("a base that is no commit name: %q", tg.Recorded)
	}
}

// TestCountRewritten: the branch under head rewritten (rebased onto a
// newer trunk), head counts against the commit it was stacked on, as it
// will once restacked; then origin's copy; none in head's history: no
// count. Not rewritten: its tip, even with a stale recorded base.
func TestCountRewritten(t *testing.T) {
	dir, common := repo(t)
	ctx := context.Background()
	rev := func(r string) string { return git(t, dir, "rev-parse", r) }
	oldA := rev("jb/a")
	git(t, dir, "update-ref", "refs/remotes/origin/jb/a", oldA)
	git(t, dir, "switch", "-q", "master")
	write(t, filepath.Join(dir, "m.txt"), "m\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "m")
	git(t, dir, "switch", "-q", "jb/a")
	git(t, dir, "rebase", "-q", "master")
	sh, err := gitshadow.New(ctx, sys.Exec{}, common)
	if err != nil {
		t.Fatal(err)
	}
	defer sh.Remove()
	env := sh.Env(os.Environ())
	count := func(tg Target) (Stat, error) { return Count(ctx, sys.Exec{}, dir, env, tg, rev("jb/b")) }
	mine := Stat{Files: 1, Additions: 1}

	tg := Target{Name: "jb/a", OID: rev("jb/a"), Rewritable: true, Recorded: oldA, Remote: oldA}
	if got, err := count(tg); err != nil || got != (Stat{Files: 1, Additions: 1, Base: "jb/a", Stacked: true}) {
		t.Errorf("recorded: %+v %v", got, err)
	}
	tg.Recorded = ""
	if got, err := count(tg); err != nil || got != (Stat{Files: 1, Additions: 1, Base: "origin/jb/a"}) {
		t.Errorf("origin's copy: %+v %v", got, err)
	}
	tg.Remote = rev("loner")
	if got, err := count(tg); !errors.Is(err, ErrRewritten) {
		t.Errorf("no base in its history: %+v %v", got, err)
	}
	// Not rewritten: the tip, whatever was recorded.
	if got, err := Count(ctx, sys.Exec{}, dir, env, Target{Name: "jb/a", OID: rev("jb/a"), Rewritable: true, Recorded: rev("master~1")}, rev("jb/a")+""); err != nil || got.Stacked || got.Files != 0 {
		t.Errorf("head is jb/a itself: %+v %v", got, err)
	}
	// jb/a squash-merged into master and deleted here: jb/b counts against
	// origin/master, from the commit it was stacked on, not since master's
	// old tip (that would count jb/a's commits).
	git(t, dir, "switch", "-q", "master")
	git(t, dir, "merge", "-q", "--squash", "jb/a")
	git(t, dir, "commit", "-q", "-m", "squash a")
	git(t, dir, "update-ref", "refs/remotes/origin/master", "master")
	om := Target{Name: "origin/master", OID: rev("master"), Recorded: oldA}
	if got, err := count(om); err != nil || got != (Stat{Files: 1, Additions: 1, Base: "origin/master", Stacked: true}) {
		t.Errorf("under a squash-merged branch: %+v %v", got, err)
	}
	om.Recorded = ""
	if got, err := count(om); err != nil || got.Files != 2 || got.Stacked {
		t.Errorf("nothing recorded: %+v %v; want since the merge base, as before", got, err)
	}
	// A plain git rebase onto newer master: the record is stale, before the
	// fork point; since the merge base it is.
	git(t, dir, "switch", "-q", "-c", "solo", "master~1")
	write(t, filepath.Join(dir, "s.txt"), "s\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "s")
	stale := rev("master~2")
	git(t, dir, "switch", "-q", "master")
	write(t, filepath.Join(dir, "n.txt"), "n\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "n")
	if got, err := Count(ctx, sys.Exec{}, dir, env, Target{Name: "master", OID: rev("master"), Recorded: stale}, rev("solo")); err != nil || got != (Stat{Files: 1, Additions: 1, Base: "master"}) {
		t.Errorf("stale record: %+v %v; want solo's own commit since the merge base", got, err)
	}
	git(t, dir, "switch", "-q", "jb/b")
	git(t, dir, "rebase", "-q", "--onto", "jb/a", oldA)
	if got, err := count(Target{Name: "jb/a", OID: rev("jb/a"), Rewritable: true, Recorded: oldA}); err != nil || got != (Stat{Files: 1, Additions: 1, Base: "jb/a"}) {
		t.Errorf("restacked, stale recorded base: %+v %v; want %+v against jb/a's tip", got, err, mine)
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
		got, err := diff(ctx, sys.Exec{}, dir, env, rev(c.base), rev(c.head))
		if err != nil || got != c.want {
			t.Errorf("%s...%s = %+v %v; want %+v", c.base, c.head, got, err, c.want)
		}
	}
	if _, err := diff(ctx, sys.Exec{}, dir, env, "master", rev("jb/a")); err == nil {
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
