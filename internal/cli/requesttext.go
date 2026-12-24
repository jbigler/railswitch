package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/workspace"
)

// requestText is what agent request add sends: issue n's prompt, the words
// given, else stdin; checked as agent send checks its text.
func (e *env) requestText(ctx context.Context, repoURL string, n int, words []string) (string, error) {
	var text string
	switch {
	case n > 0:
		repo, err := prs.Repo(repoURL)
		if err != nil {
			return "", fmt.Errorf("agent request add --issue: %w", err)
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
		return "", fmt.Errorf("agent request: no text")
	}
	return text, lifecycle.CheckSendText(text)
}

// readText is stdin as text for an agent: a CRLF is a line break (a browser
// form's), and one trailing line break is dropped.
func (e *env) readText() (string, error) {
	data, err := e.readStdin()
	return strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), err
}

// prLeadTimeout is how long a delivery waits for gh.
const prLeadTimeout = 5 * time.Second

// prLead is the line a delivery types before its request (D213): the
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
