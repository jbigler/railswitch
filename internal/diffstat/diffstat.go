// Package diffstat counts a branch's committed changes against its base
// with the local git (D237): the files it changes and the lines it adds
// and removes, as GitHub counts a PR from the branch, before there is one
// and with commits not pushed yet.
package diffstat

import (
	"bytes"
	"context"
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

// Base is the base branch is counted against in the repository whose
// common dir is common, and that base's commit (D237):
//   - a branch in a gh stack (its catalog): the nearest branch under it
//     there is a local branch of, else the stack's trunk;
//   - any other branch: the project's base branch, projectBase;
//   - the project's base: Remote's branch of that name when there is one
//     (what a PR targets, often ahead of the local one), else the local
//     branch; a trunk that is another branch: the local one first, as for
//     the branches under it (its unpushed commits are not this branch's).
//
// ok is false when there is none to count against: branch is projectBase,
// the catalog can't tell (unreadable, or branch in several stacks), or no
// base commit can be read. Branch names from the catalog are hostile: a
// name that is no plain ref path reads as no branch.
func Base(common, branch, projectBase string) (name, oid string, ok bool) {
	if branch == "" || branch == projectBase {
		return "", "", false
	}
	below, trunk, in, known := prs.StackBelow(common, branch)
	if !known {
		return "", "", false
	}
	if in {
		for i := len(below) - 1; i >= 0; i-- {
			if c := workspace.RefCommit(common, "refs/heads/"+below[i]); c != "" {
				return below[i], c, true
			}
		}
		if trunk == "" || trunk == branch {
			return "", "", false
		}
		if trunk != projectBase {
			if c := workspace.RefCommit(common, "refs/heads/"+trunk); c != "" {
				return trunk, c, true
			}
		}
		projectBase = trunk
	}
	if c := workspace.RefCommit(common, "refs/remotes/"+Remote+"/"+projectBase); c != "" {
		return Remote + "/" + projectBase, c, true
	}
	if c := workspace.RefCommit(common, "refs/heads/"+projectBase); c != "" {
		return projectBase, c, true
	}
	return "", "", false
}

// Timeout bounds one Count.
const Timeout = 10 * time.Second

// Count is the changes of commit head against commit base, as GitHub
// counts a PR (base...head: since their merge base), with `git diff
// --numstat` in dir with env, which must be a gitshadow's: the repository
// is the containers' to write. Commit to commit only, never the working
// tree, and no external diff or textconv runs. A binary file counts as a
// file without lines.
func Count(ctx context.Context, r sys.Runner, dir string, env []string, base, head string) (Stat, error) {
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
