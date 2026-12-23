package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/workspace"
)

const agentQueueUsage = "usage: railswitch agent queue add [--issue <n>] [<text>...] (else the text on stdin) | railswitch [--json] agent queue ls | railswitch agent queue rm <id> | railswitch agent queue clear | railswitch agent queue next"

// queueDoc is agent queue ls --json.
type queueDoc struct {
	Slug      string            `json:"slug"`
	Delivered int64             `json:"delivered"`
	Items     []agentqueue.Item `json:"items"`
}

// railswitch agent queue add|ls|rm|clear|next: the worktree's agent work
// queue (D159), typed into its default agent one item at a time as it goes
// idle (next, which the dashboard runs).
func cmdAgentQueue(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", agentQueueUsage)
	}
	var fs *flag.FlagSet
	issue := new(int)
	switch args[0] {
	case "add":
		fs = e.flags("agent queue add")
		issue = fs.Int("issue", 0, "queue GitHub issue `n` as wt add --issue --agent words it")
	case "ls":
		fs = e.flags("agent queue ls")
	case "rm":
		fs = e.flags("agent queue rm")
	case "clear":
		fs = e.flags("agent queue clear")
	case "next":
		fs = e.flags("agent queue next")
	default:
		return e.usageErr("agent queue: unknown subcommand %q\n%s", args[0], agentQueueUsage)
	}
	pos, code, ok := parseMixed(fs, args[1:])
	if !ok {
		return code
	}
	switch {
	case args[0] == "rm" && len(pos) != 1,
		args[0] == "add" && (*issue < 0 || *issue > 0 && len(pos) > 0),
		args[0] != "rm" && args[0] != "add" && len(pos) > 0:
		return e.usageErr("%s", agentQueueUsage)
	}
	l, slug, code := e.lifecycle(ctx, "agent queue")
	if code != 0 {
		return code
	}
	ws := l.WS.Root
	switch args[0] {
	case "add":
		text, err := e.queueText(ctx, l.WS.Project.Project.Repo, *issue, pos)
		if err != nil {
			return e.fail(err)
		}
		it, err := agentqueue.Add(ws, slug, text, time.Now())
		if err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "queued #%d for the agent in %s\n", it.ID, slug)
	case "ls":
		q, err := agentqueue.Read(ws, slug)
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			if err := json.NewEncoder(e.stdout).Encode(queueDoc{Slug: slug, Delivered: q.Delivered, Items: q.Items}); err != nil {
				return e.fail(err)
			}
			return 0
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tTEXT")
		for _, it := range q.Items {
			first, _, _ := strings.Cut(it.Text, "\n")
			fmt.Fprintf(tw, "%d\t%s\n", it.ID, safefile.Printable(first))
		}
		if err := tw.Flush(); err != nil {
			return e.fail(err)
		}
	case "rm":
		id, err := strconv.Atoi(strings.TrimPrefix(pos[0], "#"))
		if err != nil {
			return e.usageErr("agent queue rm: %q is not an item id (agent queue ls)", pos[0])
		}
		var gone []agentqueue.Item
		if err := agentqueue.Update(ws, slug, func(q *agentqueue.Queue) error {
			gone = slices.DeleteFunc(slices.Clone(q.Items), func(it agentqueue.Item) bool { return it.ID != id })
			return agentqueue.Remove(q, id, false)
		}); err != nil {
			return e.fail(err)
		}
		if err := removeRequests(ws, slug, gone); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "removed #%d from %s's queue\n", id, slug)
	case "clear":
		var gone []agentqueue.Item
		if err := agentqueue.Update(ws, slug, func(q *agentqueue.Queue) error { gone, q.Items = q.Items, []agentqueue.Item{}; return nil }); err != nil {
			return e.fail(err)
		}
		if err := removeRequests(ws, slug, gone); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "cleared %s's queue\n", slug)
	case "next":
		lead := func(ctx context.Context) string { return e.prLead(ctx, l.WS, slug) }
		if slug == naming.OrchestratorSlug { // it is on no branch
			lead = nil
		}
		it, why, err := l.QueueNext(ctx, slug, lead)
		if err != nil {
			return e.fail(err)
		}
		if it == nil {
			fmt.Fprintf(e.stdout, "held: %s\n", why)
			return 0
		}
		fmt.Fprintf(e.stdout, "delivered #%d to the agent in %s\n", it.ID, slug)
	}
	return 0
}

// removeRequests removes the annotated requests that items delivered
// (D259): a request leaves the queue only by being typed or removed.
func removeRequests(ws, slug string, items []agentqueue.Item) error {
	var errs []error
	for _, it := range items {
		if it.Request != "" {
			errs = append(errs, attachments.Remove(ws, slug, it.Request, true))
		}
	}
	return errors.Join(errs...)
}

// queueText is what agent queue add queues: issue n's prompt, the words
// given, else stdin; checked as agent send checks its text.
func (e *env) queueText(ctx context.Context, repoURL string, n int, words []string) (string, error) {
	var text string
	switch {
	case n > 0:
		repo, err := prs.Repo(repoURL)
		if err != nil {
			return "", fmt.Errorf("agent queue add --issue: %w", err)
		}
		title, err := prs.IssueTitle(ctx, e.run, repo, n)
		if err != nil {
			return "", err
		}
		text = issuePrompt(n, safefile.Printable(title))
	case len(words) > 0:
		text = strings.Join(words, " ")
	default:
		var err error
		if text, err = e.readText(); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("agent queue add: no text")
	}
	return text, lifecycle.CheckSendText(text)
}

// readText is stdin as text for an agent: a CRLF is a line break (a browser
// form's), and one trailing line break is dropped.
func (e *env) readText() (string, error) {
	data, err := e.readStdin()
	return strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), err
}

// prLeadTimeout is how long a queue delivery waits for gh.
const prLeadTimeout = 5 * time.Second

// prLead is the line a queue delivery types before its item (D213): the
// state now of the pull request of worktree slug's branch, so an agent
// back after a while doesn't act on the state it remembers. "" when the
// project is on no GitHub repo or the worktree on no branch; a gh that
// fails or is slow gives an "unknown" line, never an error.
func (e *env) prLead(ctx context.Context, w *workspace.Workspace, slug string) string {
	repo, err := prs.Repo(w.Project.Project.Repo)
	if err != nil {
		return ""
	}
	m, err := e.model(ctx, w)
	if err != nil {
		return ""
	}
	i := slices.IndexFunc(m.Inputs.Worktrees, func(wt render.Worktree) bool { return wt.Slug == slug })
	if i < 0 || m.Inputs.Worktrees[i].Branch == "" {
		return ""
	}
	wt := m.Inputs.Worktrees[i]
	ctx, cancel := context.WithTimeout(ctx, prLeadTimeout)
	defer cancel()
	list, err := prs.List(ctx, e.run, repo, []string{wt.Branch})
	if err != nil {
		return "Pull request status: unknown (gh did not answer). Run `gh pr view` before you state it or act on it."
	}
	return prLeadLine(prs.ForBranch(list, wt.Branch, e.headCommit(ctx, wt.Dir)), wt.Branch, time.Now())
}

// prLeadLine words p (nil: branch has none) as of now.
func prLeadLine(p *prs.PR, branch string, now time.Time) string {
	if p == nil {
		return fmt.Sprintf("Pull request status: no pull request for branch %s. Checked %s.", safefile.Printable(branch), now.Format("15:04"))
	}
	state := p.State
	switch {
	case state == "draft":
		state = "open (draft)"
	case state == "merged" && !p.Merged.IsZero():
		state += " " + p.Merged.Local().Format("2006-01-02 15:04")
		if p.MergedBy != "" {
			state += " by " + strings.TrimSpace(safefile.Printable(p.MergedBy))
		}
	}
	return fmt.Sprintf("Pull request status: #%d %s, head `%.7s`. Checked %s.", p.Number, state, safefile.Printable(p.Head), now.Format("15:04"))
}
