// Package diffstat counts a branch's committed changes against its base
// with the local git (D237): the files it changes and the lines it adds
// and removes, as GitHub counts a PR from the branch, before there is one
// and with commits not pushed yet.
package diffstat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/workspace"
)

// Stat is a branch's committed changes against Base.
type Stat = prs.DiffStat

// Remote is the remote whose branches are a base: the one `branch fetch`
// keeps (D228).
const Remote = "origin"

// Target is what a branch is counted against: the branch Name and its
// commit OID; Rewritable when Name can be rewritten under the branch (a
// branch of its stack, or a trunk that is not the project's base);
// Recorded, for a branch in a stack, the commit gh-stack last stacked it
// on (the catalog's "base", checked to be a commit name); Remote, a
// Rewritable Name's commit on Remote. Counted against the tip of a Name
// rewritten under it, or of a trunk a branch under it was squash-merged
// into, the branch would count the old commits it still holds as its own.
type Target struct {
	Name       string
	OID        string
	Rewritable bool
	Recorded   string
	Remote     string
}

// Key is the commits Count's answer depends on besides the head: what a
// cache of counts is kept by.
func (t Target) Key() string {
	return t.OID + " " + t.Recorded + " " + t.Remote
}

// Base is what branch is counted against in the repository whose common
// dir is common (D237, D238):
//   - a branch in a gh stack (its catalog): the nearest branch under it
//     there is a local branch of, else the stack's trunk;
//   - any other branch: the project's base branch, projectBase;
//   - the project's base: Remote's branch of that name when there is one
//     (what a PR targets, often ahead of the local one), else the local
//     branch; a trunk that is another branch: the local one first, as for
//     the branches under it (its unpushed commits are not this branch's).
//
// A branch of the stack, or a trunk that is another branch, is
// Rewritable: Count checks its tip is still in the branch's history.
// ok is false when there is none to count against: branch is projectBase,
// the catalog can't tell (unreadable, or branch in several stacks), or no
// base commit can be read. Branch names from the catalog are hostile: a
// name that is no plain ref path reads as no branch; a recorded base that
// is no commit name reads as none.
func Base(common, branch, projectBase string) (Target, bool) {
	if branch == "" || branch == projectBase {
		return Target{}, false
	}
	below, trunk, recorded, in, known := prs.StackBelow(common, branch)
	if !known {
		return Target{}, false
	}
	if !isOID(recorded) {
		recorded = ""
	}
	rewritable := func(name, oid string) Target {
		return Target{Name: name, OID: oid, Rewritable: true, Recorded: recorded,
			Remote: workspace.RefCommit(common, "refs/remotes/"+Remote+"/"+name)}
	}
	if in {
		for i := len(below) - 1; i >= 0; i-- {
			if c := workspace.RefCommit(common, "refs/heads/"+below[i]); c != "" {
				return rewritable(below[i], c), true
			}
		}
		if trunk == "" || trunk == branch {
			return Target{}, false
		}
		if trunk != projectBase {
			if c := workspace.RefCommit(common, "refs/heads/"+trunk); c != "" {
				return rewritable(trunk, c), true
			}
		}
		projectBase = trunk
	}
	if c := workspace.RefCommit(common, "refs/remotes/"+Remote+"/"+projectBase); c != "" {
		return Target{Name: Remote + "/" + projectBase, OID: c, Recorded: recorded}, true
	}
	if c := workspace.RefCommit(common, "refs/heads/"+projectBase); c != "" {
		return Target{Name: projectBase, OID: c, Recorded: recorded}, true
	}
	return Target{}, false
}

// Timeout bounds one git call of Count.
const Timeout = 10 * time.Second

// ErrRewritten is Count's error when t's branch was rewritten under head
// and no commit to fall back on is in head's history either.
var ErrRewritten = errors.New("diffstat: the branch under it was rewritten; no base in its history")

// Count is commit head's changes against t (D237, D238), as GitHub counts
// a PR, base...head, with `git diff --numstat` in dir with env, which
// must be a gitshadow's: the repository is the containers' to write. The
// base is the first that holds of:
//   - t's tip, when it is in head's history (the usual case);
//   - Recorded, when it is in head's history and its fork point from t's
//     tip (their merge base) is in Recorded's: the commit head was
//     stacked on, after the commits the tip lost (a branch under head
//     rebased, amended, or squash-merged and deleted) and not before ones
//     it gained (a stale record after a plain git rebase);
//   - a Rewritable t's Remote, when it is in head's history;
//   - t's tip, since their merge base, when t is not Rewritable (the
//     project's base: its new commits are new, not copies);
//
// else ErrRewritten. What a PR from head shows once restacked. Commit to
// commit only, never the working tree, and no external diff or textconv
// runs. A binary file counts as a file without lines.
func Count(ctx context.Context, r sys.Runner, dir string, env []string, t Target, head string) (Stat, error) {
	count := func(base, name string, stacked bool) (Stat, error) {
		s, err := diff(ctx, r, dir, env, base, head)
		s.Base, s.Stacked = name, stacked
		return s, err
	}
	if !t.Rewritable && t.Recorded == "" {
		return count(t.OID, t.Name, false)
	}
	fork, err := mergeBase(ctx, r, dir, env, t.OID, head)
	if err != nil {
		return Stat{}, err
	}
	if fork == t.OID {
		return count(t.OID, t.Name, false)
	}
	if t.Recorded != "" && fork != "" {
		if in, err := ancestor(ctx, r, dir, env, t.Recorded, head); err != nil {
			return Stat{}, err
		} else if in {
			if after, err := ancestor(ctx, r, dir, env, fork, t.Recorded); err != nil {
				return Stat{}, err
			} else if after {
				return count(t.Recorded, t.Name, t.Recorded != fork)
			}
		}
	}
	if t.Rewritable && t.Remote != "" {
		if in, err := ancestor(ctx, r, dir, env, t.Remote, head); err != nil {
			return Stat{}, err
		} else if in {
			return count(t.Remote, Remote+"/"+t.Name, false)
		}
	}
	if !t.Rewritable {
		return count(t.OID, t.Name, false)
	}
	return Stat{}, ErrRewritten
}

// mergeBase is commits a and b's best common ancestor, "" when they have
// none (`git merge-base` exits 1).
func mergeBase(ctx context.Context, r sys.Runner, dir string, env []string, a, b string) (string, error) {
	if !isOID(a) || !isOID(b) {
		return "", fmt.Errorf("diffstat: not commit names: %q, %q", a, b)
	}
	res, err := r.Run(ctx, sys.Cmd{Name: "git", Args: []string{"merge-base", a, b}, Dir: dir, Env: env, Timeout: Timeout})
	out := strings.TrimSpace(string(res.Stdout))
	if err != nil {
		if res.ExitCode == 1 && out == "" {
			return "", nil
		}
		return "", fmt.Errorf("git merge-base: %w", err)
	}
	if !isOID(out) {
		return "", fmt.Errorf("git merge-base: unexpected %q", out)
	}
	return out, nil
}

// ancestor reports whether commit a is in commit b's history.
func ancestor(ctx context.Context, r sys.Runner, dir string, env []string, a, b string) (bool, error) {
	m, err := mergeBase(ctx, r, dir, env, a, b)
	return m == a, err
}

// diff is commit head's changes against commit base, base...head.
func diff(ctx context.Context, r sys.Runner, dir string, env []string, base, head string) (Stat, error) {
	if !isOID(base) || !isOID(head) {
		return Stat{}, fmt.Errorf("diffstat: not commit names: %q, %q", base, head)
	}
	res, err := r.Run(ctx, sys.Cmd{
		Name:    "git",
		Args:    []string{"diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", "--no-color", base + "..." + head, "--"},
		Dir:     dir,
		Env:     env,
		Timeout: Timeout,
	})
	if err != nil {
		return Stat{}, fmt.Errorf("git diff: %w", err)
	}
	return parse(res.Stdout)
}

// parse sums `git diff --numstat -z`: "<added>\t<deleted>\t<path>\0" a
// file, "<added>\t<deleted>\t\0<from>\0<to>\0" a rename; "-" for a binary
// file's lines.
func parse(out []byte) (Stat, error) {
	var s Stat
	recs := bytes.Split(out, []byte{0})
	for i := 0; i < len(recs); i++ {
		rec := string(recs[i])
		if rec == "" {
			continue
		}
		a, rest, ok1 := strings.Cut(rec, "\t")
		d, path, ok2 := strings.Cut(rest, "\t")
		if !ok1 || !ok2 {
			return Stat{}, fmt.Errorf("git diff --numstat: unexpected %q", rec)
		}
		if a != "-" || d != "-" {
			an, err1 := strconv.Atoi(a)
			dn, err2 := strconv.Atoi(d)
			if err1 != nil || err2 != nil || an < 0 || dn < 0 {
				return Stat{}, fmt.Errorf("git diff --numstat: unexpected %q", rec)
			}
			s.Additions += an
			s.Deletions += dn
		}
		s.Files++
		if path == "" { // a rename: its two paths follow
			i += 2
		}
	}
	return s, nil
}

func isOID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}
