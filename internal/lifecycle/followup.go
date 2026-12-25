package lifecycle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// Follow-ups (D321, D322): the orchestrator is told when a request marked
// Follow up is done or stuck, or a marked pull request's checks failed (D326),
// as a request of its own that is written when it goes.

// How long a follow-up waits: after the first change, after the last
// follow-up, and after someone typed in the orchestrator's terminal.
const (
	followUpGather = time.Minute
	followUpEvery  = 10 * time.Minute
	followUpTyped  = 2 * time.Minute
	followUpMax    = 20 // changes one names
)

// change is a marked request the orchestrator wasn't told of as it is now, or
// with PR the marked pull request whose checks failed at commit Head.
type change struct {
	Slug, ID, Status string
	Turn             int64 // the request's Judged
	At               int64 // since when, Unix milliseconds
	PR               int
	Head             string
}

// toTell is what list, of worktree slug with default agent a, has to tell.
// One that asked something its agent is at work on again has nothing, nor have
// failed checks while it works: it may be fixing them.
func toTell(slug string, list *requests.List, a *AgentRow) (out []change) {
	for _, r := range list.Requests {
		switch r = RequestShown(r, a); {
		case !r.FollowUp:
		case r.Status == requests.Done:
			out = append(out, change{Slug: slug, ID: r.ID, Status: r.Status, Turn: r.Judged, At: r.Ended})
		case r.Asks() && r.Judged != r.ToldTurn:
			out = append(out, change{Slug: slug, ID: r.ID, Status: r.Status, Turn: r.Judged, At: r.Judged * 1000})
		}
	}
	if a != nil && a.Running && a.State == "working" {
		return out
	}
	for _, c := range list.Checks {
		if c.Failed != 0 && c.Head != c.Told {
			out = append(out, change{Slug: slug, PR: c.PR, Head: c.Head, At: c.Failed})
		}
	}
	return out
}

// allToTell is every worktree's toTell.
func (l *L) allToTell(ctx context.Context) (out []change, err error) {
	m, err := l.model(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range m.Inputs.Worktrees {
		list, err := requests.Read(l.WS.Root, w.Slug)
		if err != nil {
			return nil, err
		}
		if len(toTell(w.Slug, list, nil)) == 0 {
			continue // nothing its agent's state could take back
		}
		a, err := l.DefaultAgentRow(ctx, w.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, toTell(w.Slug, list, a)...)
	}
	return out, nil
}

// followUpHold is why a follow-up on told (at least one) must wait, given
// the orchestrator's requests and its agent; "" when it may go.
func (l *L) followUpHold(ctx context.Context, list *requests.List, a *AgentRow, told []change, now time.Time) (string, error) {
	f, err := proposals.Read(l.WS.Root)
	if err != nil {
		return "", err
	}
	at := slices.MinFunc(told, func(a, b change) int { return cmp.Compare(a.At, b.At) }).At + followUpGather.Milliseconds()
	for _, r := range list.Requests {
		if r.Kind == requests.KindFollowUp {
			at = max(at, r.Sent+followUpEvery.Milliseconds())
		}
	}
	hold := nextHold(list, a, now)
	switch {
	case list.Paused:
		return "the orchestrator's requests are paused", nil
	case list.Open() != nil || len(list.Waiting()) > 0:
		return "the orchestrator's other requests go first", nil
	case hold != "":
		return hold, nil
	case slices.ContainsFunc(f.Proposals, proposals.Proposal.Waits):
		return "a proposal waits for you", nil
	case now.UnixMilli() < at: // the minute it is over in
		return "until " + time.UnixMilli(at+time.Minute.Milliseconds()-1).Format("15:04"), nil
	}
	_, ctr, err := l.serviceAgent(ctx, naming.OrchestratorSlug, a.Name, "a follow-up")
	if err != nil {
		return "", err
	}
	res, err := l.R.Run(ctx, sys.Cmd{Name: "podman", Args: sessionCmd(ctr, "list-clients", "-F", "#{client_activity}")})
	if err != nil {
		return "", fmt.Errorf("%s: when its terminal was last typed in: %w", ctr, err)
	}
	for _, line := range strings.Fields(string(res.Stdout)) {
		typed, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return "", fmt.Errorf("%s: when its terminal was last typed in: %w", ctr, err)
		}
		if now.Sub(time.Unix(typed, 0)) < followUpTyped {
			return "nobody may have typed in its terminal for 2 minutes", nil
		}
	}
	return "", nil
}

// followUp is the orchestrator's next follow-up and what it tells, or why
// none goes.
func (l *L) followUp(ctx context.Context, list *requests.List, a *AgentRow, now time.Time) (r requests.Request, told []change, why string, err error) {
	if told, err = l.allToTell(ctx); err != nil || len(told) == 0 {
		return r, nil, "no request waits", err
	}
	if why, err = l.followUpHold(ctx, list, a, told, now); err != nil || why != "" {
		return r, nil, "a follow-up waits: " + why, err
	}
	slices.SortStableFunc(told, func(a, b change) int { return cmp.Compare(a.At, b.At) })
	told = told[:min(len(told), followUpMax)]
	return NewRequest(requests.KindFollowUp, followUpText(told)), told, "", nil
}

// followUpText is what the orchestrator is typed: railswitch's words, names
// and ids, and nothing an agent wrote (D323).
func followUpText(told []change) string {
	var is []string
	prs, tools := failedChecks(told), "the request tool"
	switch prs {
	case 0:
	case len(told):
		tools = "the pull_request tool"
	default:
		tools = "the request and pull_request tools"
	}
	for _, c := range told {
		if c.PR != 0 {
			is = append(is, fmt.Sprintf("checks failed on pull request #%d of %s", c.PR, c.Slug))
			continue
		}
		is = append(is, fmt.Sprintf("request %s of %s %s", c.ID, c.Slug, map[string]string{
			requests.Done: "is done", requests.NeedsYou: "needs the user", requests.NoReport: "ended without a report",
		}[c.Status]))
	}
	return "[Follow-up from railswitch: " + strings.Join(is, "; ") + ". Read these with " + tools + ", then propose what comes next, or say in one line that nothing is needed.]"
}

// failedChecks is how many of told are pull requests.
func failedChecks(told []change) (n int) {
	for _, c := range told {
		if c.PR != 0 {
			n++
		}
	}
	return n
}

// markTold records that the orchestrator was told of told: a done request's
// mark is used up, one that waits for the user keeps it, as does a pull
// request.
func (l *L) markTold(told []change, now time.Time) error {
	var errs []error
	for _, c := range told {
		errs = append(errs, requests.Update(l.WS.Root, c.Slug, func(list *requests.List) error {
			if c.PR != 0 {
				for i := range list.Checks {
					if list.Checks[i].PR == c.PR {
						list.Checks[i].Told = c.Head
					}
				}
				return nil
			}
			switch r := list.Find(c.ID); {
			case r == nil: // removed meanwhile
			case c.Status == requests.Done:
				r.FollowUp, r.Told = false, now.UnixMilli()
			default:
				r.ToldTurn = c.Turn
			}
			return nil
		}))
	}
	return errors.Join(errs...)
}

// stash puts aside what the user left in the orchestrator's input box, when
// its package names the key; its agent puts it back after the follow-up.
// shortcut: with an empty box the key brings back what the user stashed
// before, which then goes with the follow-up; look at the box once an agent's
// screen can tell.
func (l *L) stash(ctx context.Context, name string) error {
	keys, err := l.sessionKeys(ctx, naming.OrchestratorSlug)
	if err != nil || keys.Stash == "" {
		return err
	}
	_, ctr, err := l.serviceAgent(ctx, naming.OrchestratorSlug, name, "a follow-up")
	if err != nil {
		return err
	}
	return l.pressKey(ctx, ctr, keys.Stash)
}

// checkFollowUp reports why a request of worktree slug can't be marked.
func (l *L) checkFollowUp(ctx context.Context, slug string) error {
	if slug == naming.OrchestratorSlug {
		return errors.New("agent request: a request to the orchestrator has no follow-up")
	}
	_, _, _, err := l.orchestrator(ctx)
	return err
}

// MarkRequest sets or clears the mark of worktree slug's request id, which
// waits or is open.
func (l *L) MarkRequest(ctx context.Context, slug, id string, on bool) error {
	if on {
		if err := l.checkFollowUp(ctx, slug); err != nil {
			return err
		}
	}
	return requests.Update(l.WS.Root, slug, func(list *requests.List) error {
		r := list.Find(id)
		if r == nil || r.Finished() {
			return fmt.Errorf("agent request: %s has no waiting or open request %s", slug, id)
		}
		r.FollowUp = on
		return nil
	})
}

// MarkChecks sets or clears the mark of worktree slug's pull requests: that of
// the branch it is on, whichever that is, and those of its stack (D326).
func (l *L) MarkChecks(ctx context.Context, slug string, on bool) error {
	if on {
		if err := l.checkFollowUp(ctx, slug); err != nil {
			return err
		}
	}
	return requests.Update(l.WS.Root, slug, func(list *requests.List) error {
		if list.FollowChecks = on; !on {
			list.Checks = nil
		}
		return nil
	})
}
