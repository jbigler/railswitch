package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/workspace"
	"github.com/jbigler/railswitch/internal/worktree"
)

const wtUsage = `usage: railswitch wt add [--name <name>] [--up] <branch|PR number|new branch>
       railswitch wt add --issue <number> [--name <name>] [--up | --agent [--prompt]]
       railswitch wt add --agent --prompt [--name <name>] <branch|PR number|new branch>  (the prompt on stdin)
       railswitch wt rename [--up] <path|branch|name> <new name>
       railswitch wt rm [--force] <path|branch|name>
       railswitch wt ls`

// railswitch wt add|rename|rm|ls: the project's worktrees.
func cmdWt(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", wtUsage)
	}
	switch args[0] {
	case "add":
		return wtAdd(ctx, e, args[1:])
	case "rename":
		return wtRename(ctx, e, args[1:])
	case "rm":
		return wtRm(ctx, e, args[1:])
	case "ls":
		return wtLs(ctx, e, args[1:])
	}
	return e.usageErr("%s", wtUsage)
}

// manager loads the workspace and wires a worktree.Manager to it.
func (e *env) manager(ctx context.Context) (*worktree.Manager, error) {
	w, err := workspace.Load(ctx, e.dir, "")
	if err != nil {
		return nil, err
	}
	tty := false
	if f, ok := e.stdin.(*os.File); ok && isTerminal(f) {
		tty = true
	}
	return &worktree.Manager{
		R:         e.run,
		WS:        w.Root,
		Pfx:       w.Project.Project.Prefix,
		Data:      w.Dirs.Data,
		Proc:      procRoot,
		Base:      w.Project.Project.BaseBranch,
		Repo:      w.Project.Project.Repo,
		SeedFiles: w.Project.Project.SeedFiles,
		In:        e.stdin,
		Out:       e.stdout,
		TTY:       tty,
		Render: func(ctx context.Context) error {
			_, err := e.render(ctx, w, false)
			return err
		},
		Names: func(slug string) (render.Names, error) {
			m, err := e.model(ctx, w)
			if err != nil {
				return render.Names{}, err
			}
			return m.NamesFor(slug)
		},
		Ports: func(reg *machine.Registry) (map[string]int, error) {
			// The bases only: the host values change no port.
			m, err := w.Model(reg, render.Host{})
			if err != nil {
				return nil, err
			}
			return m.PortBases(), nil
		},
		Unshare: func(ctx context.Context, slug string) error {
			l := &lifecycle.L{R: e.run, WS: w, Out: e.stdout, Err: e.stderr, In: e.stdin}
			return l.DropShare(ctx, slug)
		},
		WorktreeVolumes: worktree.VolumeDirs(w.Stack.Pack),
	}, nil
}

// railswitch wt add [--name <name>] [--up] <target>: add a worktree; with
// --up, then run up in it. --issue <n>: the target is the issue's branch
// (prs.IssueBranch: new, or the one an earlier add made). --agent then
// starts the default agent in the background (up first) and types its first
// prompt: the issue's, or with --prompt the text on stdin (D277).
func wtAdd(ctx context.Context, e *env, args []string) int {
	fs := e.flags("wt add")
	name := fs.String("name", "", "the worktree's `name` (default: the branch, sanitized)")
	up := fs.Bool("up", false, "run up in the new worktree")
	issue := fs.Int("issue", 0, "a worktree for GitHub issue `number`, on a branch named after it")
	agent := fs.Bool("agent", false, "start the default agent in the background, working on the --issue or the --prompt (runs up)")
	ownPrompt := fs.Bool("prompt", false, "with --agent: its first prompt is the text on stdin, with --issue instead of the usual one")
	pos, code, ok := parseMixed(fs, args)
	if !ok {
		return code
	}
	if *issue < 0 || (*issue > 0) == (len(pos) == 1) || len(pos) > 1 ||
		(*agent && *issue == 0 && !*ownPrompt) || (*ownPrompt && !*agent) {
		return e.usageErr("%s", wtUsage)
	}
	var prompt string
	if *ownPrompt { // read and checked before anything is made
		var err error
		if prompt, err = e.readText(); err != nil {
			return e.fail(err)
		}
		if strings.TrimSpace(prompt) == "" {
			return e.fail(fmt.Errorf("wt add --prompt: no text on stdin"))
		}
		if err := lifecycle.CheckSendText(prompt); err != nil {
			return e.fail(err)
		}
	}
	if *agent {
		l, code := e.projectLifecycle(ctx)
		if code != 0 {
			return code
		}
		if err := l.CheckPromptAgent(ctx); err != nil {
			return e.fail(err)
		}
	}
	m, err := e.manager(ctx)
	if err != nil {
		return e.fail(err)
	}
	if *issue > 0 {
		w, err := workspace.Load(ctx, e.dir, "")
		if err != nil {
			return e.fail(err)
		}
		repo, err := prs.Repo(w.Project.Project.Repo)
		if err != nil {
			return e.fail(fmt.Errorf("wt add --issue: %w", err))
		}
		title, err := prs.IssueTitle(ctx, e.run, repo, *issue)
		if err != nil {
			return e.fail(err)
		}
		title = safefile.Printable(title)
		pos = []string{prs.IssueBranch(*issue, title)}
		if !*ownPrompt {
			prompt = issuePrompt(*issue, title)
		}
	}
	var slug string // the worktree: an issue's existing one, or the new one
	if *issue > 0 {
		have, branch, err := m.IssueBranch(ctx, *issue)
		if err != nil {
			return e.fail(err)
		}
		if branch != "" {
			pos[0] = branch // its branch, named from the title it had then
		}
		if slug = have; slug != "" {
			fmt.Fprintf(e.stdout, "issue #%d has worktree %s already (branch %s)\n", *issue, slug, safefile.Printable(branch))
		}
	}
	if slug == "" {
		w, err := m.Add(ctx, pos[0], *name)
		if err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "added worktree %s (ID %d, branch %s) at %s\n", w.Slug, w.ID, w.Branch, w.Dir)
		slug = w.Slug
	}
	if *agent {
		e.slug = slug
		l, slug, code := e.lifecycle(ctx, "agent")
		if code != 0 {
			return code
		}
		what, kind := "your prompt", requests.KindText
		if !*ownPrompt {
			what, kind = fmt.Sprintf("issue #%d", *issue), requests.KindIssue
		}
		r := lifecycle.NewRequest(kind, prompt)
		why, err := l.StartWork(ctx, slug, r)
		if err != nil { // out of the list: another try sends it again
			err = errors.Join(err, requests.Update(l.WS.Root, slug, func(l *requests.List) error { l.Remove(r.ID); return nil }))
			return e.fail(fmt.Errorf("worktree %s is there, but its agent did not get the prompt: %w", slug, err))
		}
		if why != "" {
			fmt.Fprintf(e.stdout, "%s waits for the agent in %s as request %s (%s)\n", what, slug, r.ID, why)
			return 0
		}
		fmt.Fprintf(e.stdout, "the agent works on %s in %s: railswitch -w %s agent joins it\n", what, slug, slug)
		return 0
	}
	if !*up {
		return 0
	}
	e.slug = slug // up in the new worktree, wherever -C points
	l, slug, code := e.lifecycle(ctx, "up")
	if code != 0 {
		return code
	}
	if err := l.Up(ctx, slug); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch wt rename [--up] <target> <new name>: rename a worktree and all
// that is named after it (D336); with --up, then start it.
func wtRename(ctx context.Context, e *env, args []string) int {
	fs := e.flags("wt rename")
	up := fs.Bool("up", false, "start the worktree under its new name")
	pos, code, ok := parseMixed(fs, args)
	if !ok {
		return code
	}
	if len(pos) != 2 {
		return e.usageErr("%s", wtUsage)
	}
	m, err := e.manager(ctx)
	if err != nil {
		return e.fail(err)
	}
	m.Render = func(ctx context.Context) error { // project.toml changed since m was made
		w, err := workspace.Load(ctx, m.WS, "")
		if err != nil {
			return err
		}
		_, err = e.render(ctx, w, false)
		return err
	}
	from, to, err := m.Rename(ctx, pos[0], pos[1])
	if err != nil {
		return e.fail(err)
	}
	fmt.Fprintf(e.stdout, "renamed worktree %s to %s\n", from, to)
	if !*up {
		fmt.Fprintf(e.stdout, "it is stopped: railswitch -w %s up starts it\n", to)
		return 0
	}
	e.dir, e.slug = m.WS, to // e.dir may be in the old checkout
	l, slug, code := e.lifecycle(ctx, "up")
	if code != 0 {
		return code
	}
	if err := l.Up(ctx, slug); err != nil {
		return e.fail(err)
	}
	return 0
}

func wtRm(ctx context.Context, e *env, args []string) int {
	fs := e.flags("wt rm")
	force := fs.Bool("force", false, "remove a dirty worktree, discarding its changes, and its nvim and agent homes (agent logins)")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return e.usageErr("%s", wtUsage)
	}
	m, err := e.manager(ctx)
	if err != nil {
		return e.fail(err)
	}
	if err := m.Remove(ctx, fs.Arg(0), *force); err != nil {
		return e.fail(err)
	}
	fmt.Fprintf(e.stdout, "removed worktree %s\n", fs.Arg(0))
	return 0
}

func wtLs(ctx context.Context, e *env, args []string) int {
	fs := e.flags("wt ls")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("%s", wtUsage)
	}
	m, err := e.manager(ctx)
	if err != nil {
		return e.fail(err)
	}
	rows, err := m.List(ctx)
	if err != nil {
		return e.fail(err)
	}
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(rows); err != nil {
			return e.fail(err)
		}
		return 0
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SLUG\tID\tBRANCH\tDIRTY\tDIR")
	for _, r := range rows {
		dirty := ""
		if r.Dirty {
			dirty = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Slug, strconv.Itoa(r.ID), r.Branch, dirty, r.Dir)
	}
	if err := tw.Flush(); err != nil {
		return e.fail(err)
	}
	return 0
}

// issuePrompt is the agent's input for GitHub issue n (wt add --issue
// --agent, agent request add --issue); title is Printable.
func issuePrompt(n int, title string) string {
	return fmt.Sprintf("Work on GitHub issue #%d: %s\nRead it first, with its comments: gh issue view %d --comments. Then plan the change, implement it on this branch and test it.", n, title, n)
}
