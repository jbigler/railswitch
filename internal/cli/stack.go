package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/jbigler/railswitch/internal/diffstat"
	"github.com/jbigler/railswitch/internal/gitshadow"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/workspace"
)

const stackUsage = "usage: railswitch [--json] stack ls [--no-detail] | railswitch stack switch <branch> | railswitch stack checkout <pr>"

// stackDoc is `stack ls --json` (docs/json.md).
type stackDoc struct {
	Available bool       `json:"available"` // gh has the gh-stack extension
	Worktrees []stackRow `json:"worktrees"`
}

// stackRow is one worktree's stack: nil when its branch is in none (or it
// has no branch); Error when gh stack couldn't say.
type stackRow struct {
	Slug   string     `json:"slug"`
	Branch string     `json:"branch"`
	Stack  *prs.Stack `json:"stack"`
	Error  string     `json:"error"`
}

// railswitch stack ls: each worktree of the project (-C), in registry
// order, with its branch's stack as GitHub's gh-stack extension sees it;
// with -w only that worktree. --no-detail leaves out the GitHub queries
// for draft, checks and review: the dashboard's quick read after a
// checkout (#254). Without the extension, available is false and no
// worktree is asked.
func cmdStack(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", stackUsage)
	}
	switch args[0] {
	case "ls":
	case "switch":
		return cmdStackSwitch(ctx, e, args[1:])
	case "checkout":
		return cmdStackCheckout(ctx, e, args[1:])
	default:
		return e.usageErr("%s", stackUsage)
	}
	fs := e.flags("stack ls")
	noDetail := fs.Bool("no-detail", false, "leave out draft, checks and review (no GitHub query per branch)")
	if code, ok := parse(fs, args[1:]); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("%s", stackUsage)
	}
	w, err := workspace.Load(ctx, e.dir, "")
	if err != nil {
		return e.fail(err)
	}
	m, err := e.model(ctx, w)
	if err != nil {
		return e.fail(err)
	}
	wts := m.Inputs.Worktrees
	if e.slug != "" {
		i := slices.IndexFunc(wts, func(wt render.Worktree) bool { return wt.Slug == e.slug })
		if i < 0 {
			return e.fail(fmt.Errorf("worktree %s is not registered", e.slug))
		}
		wts = wts[i : i+1]
	}
	doc := stackDoc{Available: prs.StackAvailable(ctx, e.run), Worktrees: []stackRow{}}
	// gh-stack writes into the repository's common dir and runs git with
	// its config; both are the containers' to write: it sees the repository
	// only through a private shadow, or runs not at all.
	var env []string
	var shadowErr error
	var gitDir string
	if doc.Available && len(wts) > 0 {
		var in *render.Instance
		if in, err = m.Instance(m.Inputs.Worktrees[0]); err != nil {
			return e.fail(err)
		}
		gitDir = in.Values["base.git"]
		sh, err := gitshadow.New(ctx, e.run, gitDir)
		if err == nil {
			defer sh.Remove()
			env = sh.Env(os.Environ())
		}
		shadowErr = err
	}
	// gh stack view asks GitHub about the stack's PRs, seconds a call (D234):
	// a worktree whose branch gh-stack's catalog has in no stack is not
	// asked, and the worktrees of one stack share one view. The views of
	// different stacks run at once (D239): each waits on GitHub, and
	// gh-stack's writes in the shadow, which takes its lock for them, are
	// thrown away with it.
	stackOf, catalogOK := prs.StackOf(gitDir)
	doc.Worktrees = make([]stackRow, len(wts))
	var ask []int         // the worktrees to run gh stack view in
	lead := map[int]int{} // a stack's index: the worktree asked for it
	for k, wt := range wts {
		doc.Worktrees[k] = stackRow{Slug: wt.Slug, Branch: wt.Branch}
		i, listed := stackOf[wt.Branch]
		switch {
		case !doc.Available || wt.Branch == "":
		case shadowErr != nil:
			doc.Worktrees[k].Error = shadowErr.Error()
		case catalogOK && !listed:
		case listed && i >= 0:
			if _, ok := lead[i]; !ok {
				lead[i] = k
				ask = append(ask, k)
			}
		default:
			ask = append(ask, k)
		}
	}
	view := func(k int) {
		r := &doc.Worktrees[k]
		var err error
		if r.Stack, err = prs.ViewStack(ctx, e.run, wts[k].Dir, env); err != nil {
			r.Error = err.Error()
		} else if r.Stack != nil {
			r.Stack.Number = prs.StackNumber(gitDir, r.Stack.Current)
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxViews)
	for _, k := range ask {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			view(k)
		}()
	}
	wg.Wait()
	// The other worktrees of an asked stack: its view from their branch,
	// or their own when it lacks the branch.
	for k, wt := range wts {
		i, listed := stackOf[wt.Branch]
		l, led := lead[i]
		if !listed || i < 0 || !led || l == k {
			continue
		}
		if v := doc.Worktrees[l].Stack; v != nil && v.Has(wt.Branch) {
			doc.Worktrees[k].Stack = v.At(wt.Branch)
		} else {
			view(k)
		}
	}
	// gh-stack knows only open, merged and queued: draft, checks and
	// review come from GitHub. Without them the stacks still show.
	var stacks []*prs.Stack
	for _, r := range doc.Worktrees {
		if r.Stack != nil {
			stacks = append(stacks, r.Stack)
		}
	}
	// Each open branch's committed changes against the branch under it,
	// with the local git (D237): before gh stack submit too, and with or
	// without GitHub's details (they are the branch's, not the PR's).
	if env != nil {
		localCounts(ctx, e, gitDir, env, m.Inputs.Worktrees[0].Dir, w.Project.Project.BaseBranch, stacks)
	}
	if repo, err := prs.Repo(w.Project.Project.Repo); err == nil && len(stacks) > 0 && !*noDetail {
		if err := prs.Detail(ctx, e.run, repo, stacks); err != nil {
			fmt.Fprintf(e.stderr, "warning: stack PRs' review and checks: %v\n", err)
		}
	}
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(doc); err != nil {
			return e.fail(err)
		}
		return 0
	}
	if !doc.Available {
		fmt.Fprintln(e.stdout, "gh stack is not installed: gh extension install github/gh-stack")
		return 0
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKTREE\tBRANCH\tSTACK")
	for _, r := range doc.Worktrees {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Slug, safefile.Printable(r.Branch), safefile.Printable(stackText(r)))
	}
	if err := tw.Flush(); err != nil {
		return e.fail(err)
	}
	return 0
}

// stackText is a row's stack in gh stack view's words: "#10350, base
// master, 22 branches (8 merged)", with "restack needed" when a branch
// needs a rebase.
func stackText(r stackRow) string {
	switch {
	case r.Error != "":
		return "? " + r.Error
	case r.Stack == nil:
		return "-"
	}
	merged, rebase := 0, false
	for _, b := range r.Stack.Branches {
		if b.Merged {
			merged++
		}
		rebase = rebase || b.NeedsRebase
	}
	var parts []string
	if r.Stack.Number > 0 {
		parts = append(parts, fmt.Sprintf("#%d", r.Stack.Number))
	}
	parts = append(parts, "base "+r.Stack.Trunk, fmt.Sprintf("%d branches (%d merged)", len(r.Stack.Branches), merged))
	if rebase {
		parts = append(parts, "restack needed")
	}
	return strings.Join(parts, ", ")
}

// railswitch stack switch <branch>: check branch out in the worktree (-w,
// or the working directory's) with git switch --no-guess, the dashboard's
// click on a branch of a worktree's stack. Git runs through a private
// shadow of the repository's common dir (gitshadow), as gh stack does for
// stack ls: no hook, filter or fsmonitor a container wrote runs. A switch
// writes only the worktree's own HEAD and index, which are not in it.
func cmdStackSwitch(ctx context.Context, e *env, args []string) int {
	fs := e.flags("stack switch")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return e.usageErr("usage: railswitch stack switch <branch>")
	}
	branch := fs.Arg(0)
	if err := sys.GitArg("branch", branch); err != nil {
		return e.usageErr("%v", err)
	}
	w, err := workspace.Load(ctx, e.dir, e.slug)
	if err != nil {
		return e.fail(err)
	}
	if w.Slug == "" {
		return e.usageErr("stack switch: not in a worktree; run it in <workspace>/worktrees/<worktree>/ or pass -w <worktree>")
	}
	m, err := e.model(ctx, w)
	if err != nil {
		return e.fail(err)
	}
	i := slices.IndexFunc(m.Inputs.Worktrees, func(wt render.Worktree) bool { return wt.Slug == w.Slug })
	if i < 0 {
		return e.fail(fmt.Errorf("worktree %s is not registered", w.Slug))
	}
	in, err := m.Instance(m.Inputs.Worktrees[i])
	if err != nil {
		return e.fail(err)
	}
	sh, err := gitshadow.New(ctx, e.run, in.Values["base.git"])
	if err != nil {
		return e.fail(err)
	}
	defer sh.Remove()
	c := sys.Cmd{Name: "git", Args: []string{"switch", "--no-guess", branch}, Dir: m.Inputs.Worktrees[i].Dir, Env: sh.Env(os.Environ()), Stdout: e.stdout, Stderr: e.stderr, Timeout: 2 * time.Minute}
	if res, err := e.run.Run(ctx, c); err != nil {
		if errors.Is(err, sys.ErrExit) && res.ExitCode > 0 {
			return res.ExitCode
		}
		return e.fail(err)
	}
	return 0
}

// railswitch stack checkout <pr>: bring pull request <pr>'s whole gh stack
// into the worktree (-w) with gh stack checkout, which fetches the stack
// from GitHub, makes a local branch per branch and checks the PR's out
// (D230). It runs through a private shadow of the common dir, as stack
// switch does, with git limited to the https, ssh, git and file transports
// (origin's URL is in a config containers write) and no prompt; then the
// shadow's new gh-stack catalog and branch upstreams are copied back
// (gitshadow.Persist), nothing else.
func cmdStackCheckout(ctx context.Context, e *env, args []string) int {
	fs := e.flags("stack checkout")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return e.usageErr("usage: railswitch stack checkout <pr>")
	}
	n, err := strconv.Atoi(fs.Arg(0))
	if err != nil || n <= 0 {
		return e.usageErr("stack checkout: %q is not a pull request number", fs.Arg(0))
	}
	w, err := workspace.Load(ctx, e.dir, e.slug)
	if err != nil {
		return e.fail(err)
	}
	if w.Slug == "" {
		return e.usageErr("stack checkout: not in a worktree; run it in <workspace>/worktrees/<worktree>/ or pass -w <worktree>")
	}
	if !prs.StackAvailable(ctx, e.run) {
		return e.fail(errors.New("gh stack is not installed: gh extension install github/gh-stack"))
	}
	m, err := e.model(ctx, w)
	if err != nil {
		return e.fail(err)
	}
	i := slices.IndexFunc(m.Inputs.Worktrees, func(wt render.Worktree) bool { return wt.Slug == w.Slug })
	if i < 0 {
		return e.fail(fmt.Errorf("worktree %s is not registered", w.Slug))
	}
	in, err := m.Instance(m.Inputs.Worktrees[i])
	if err != nil {
		return e.fail(err)
	}
	gitDir := in.Values["base.git"]
	sh, err := gitshadow.NewForWrite(ctx, e.run, gitDir)
	if err != nil {
		return e.fail(err)
	}
	defer sh.Remove()
	env, err := sys.GitNetEnv(ctx, e.run, sh.Env(os.Environ()))
	if err != nil {
		return e.fail(err)
	}
	env = append(env, "GIT_ALLOW_PROTOCOL=https:ssh:git:file", "GH_PROMPT_DISABLED=1")
	c := sys.Cmd{Name: "gh", Args: []string{"stack", "checkout", strconv.Itoa(n)}, Dir: m.Inputs.Worktrees[i].Dir, Env: env, Stdout: e.stdout, Stderr: e.stderr, Timeout: 3 * time.Minute}
	if res, err := e.run.Run(ctx, c); err != nil {
		if errors.Is(err, sys.ErrExit) && res.ExitCode > 0 {
			return res.ExitCode
		}
		return e.fail(err)
	}
	if err := sh.Persist(ctx, e.run, gitDir); err != nil {
		return e.fail(err)
	}
	return 0
}

// maxViews bounds the gh stack views stack ls runs at once.
const maxViews = 4

// maxLocal bounds localCounts' git diffs, as maxDetail bounds Detail's
// queries: the stacks come from the container-writable catalog.
const maxLocal = 50

// localCounts sets Local of each open branch of stacks, each branch
// counted once (diffstat.Base, diffstat.Count), at most maxLocal; one it
// can't count stays nil. dir is any worktree's (git runs there with env,
// the shadow's).
func localCounts(ctx context.Context, e *env, gitDir string, env []string, dir, projectBase string, stacks []*prs.Stack) {
	done := map[string]*diffstat.Stat{}
	for _, s := range stacks {
		for i := range s.Branches {
			b := &s.Branches[i]
			if b.Merged {
				continue
			}
			st, seen := done[b.Name]
			if !seen {
				if len(done) >= maxLocal {
					continue
				}
				if t, ok := diffstat.Base(gitDir, b.Name, projectBase); ok {
					if head := workspace.RefCommit(gitDir, "refs/heads/"+b.Name); head != "" {
						if c, err := diffstat.Count(ctx, e.run, dir, env, t, head); err == nil {
							st = &c
						}
					}
				}
				done[b.Name] = st
			}
			b.Local = st
		}
	}
}
