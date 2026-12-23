package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
)

// QueueSettle is how long an agent's status must have said idle (or a
// finished turn) before the queue's next item is typed into it (D159).
const QueueSettle = 5 * time.Second

// QueueHold is why the queue's next item must wait for agent a, given the
// last delivery's start; "" when it may go. Only an idle agent, or one
// whose turn ended without asking the user something, takes the next
// item; its status must have changed since the last delivery (so one
// delivery is never typed twice) and be QueueSettle old.
func QueueHold(a *AgentRow, delivered int64, now time.Time) string {
	switch {
	case a == nil:
		return "the worktree has no agent"
	case !a.Running:
		return fmt.Sprintf("agent %s is not running", a.Name)
	case a.State == "done" && a.Reply:
		return fmt.Sprintf("agent %s asks you something", a.Name)
	case a.State != "idle" && a.State != "done":
		return fmt.Sprintf("agent %s is %s", a.Name, a.State)
	case a.TS <= delivered: // seconds: a status from the delivery's own second may predate the prompt
		return fmt.Sprintf("agent %s has not reported since the last delivery", a.Name)
	case now.Sub(time.Unix(a.TS, 0)) < QueueSettle:
		return fmt.Sprintf("agent %s has been idle for less than %s", a.Name, QueueSettle)
	}
	return ""
}

// QueueNext types worktree slug's next queued item into its default agent
// through AgentPrompt (so its refusals apply), and removes the item only
// once it was typed. It returns the item delivered, or nil and why it
// held. One delivery runs at a time per worktree; another is a hold.
// lead (nil: none) is asked once the item may go, for a line to type before
// it (D213: the PR's state now); a line that would take the text past
// MaxSend is left out, and a / command gets none.
func (l *L) QueueNext(ctx context.Context, slug string, lead func(context.Context) string) (*agentqueue.Item, string, error) {
	ws := l.WS.Root
	unlock, ok, err := agentqueue.TryDeliver(ws, slug)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "another delivery runs", nil
	}
	defer unlock()
	q, err := agentqueue.Read(ws, slug)
	if err != nil {
		return nil, "", err
	}
	if len(q.Items) == 0 {
		return nil, "the queue is empty", nil
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	start := time.Now()
	if why := QueueHold(a, q.Delivered, start); why != "" {
		return nil, why, nil
	}
	it := q.Items[0]
	text := it.Text
	if lead != nil && !strings.HasPrefix(text, "/") { // D276: a command must come first
		if line := lead(ctx); line != "" && len(line)+2+len(text) <= MaxSend {
			text = line + "\n\n" + text
		}
	}
	give := l.AgentPrompt
	if slug == naming.OrchestratorSlug { // it runs: only its page starts it
		give = l.orchestratorPrompt
	}
	if err := give(ctx, slug, a.Name, text); err != nil {
		return nil, "", err
	}
	err = agentqueue.Update(ws, slug, func(q *agentqueue.Queue) error {
		q.Delivered = start.Unix()
		return agentqueue.Remove(q, it.ID, true) // removed meanwhile: typed all the same
	})
	if it.Request != "" { // D259: the request was typed
		err = errors.Join(err, attachments.Update(ws, slug, it.Request, func(r *attachments.Record) {
			r.Status, r.Queue = attachments.Sent, 0
		}))
	}
	return &it, "", err
}

// DefaultAgentRow is worktree slug's default agent, nil when AgentList
// doesn't have it; the orchestrator's is the one that runs it.
func (l *L) DefaultAgentRow(ctx context.Context, slug string) (*AgentRow, error) {
	if slug == naming.OrchestratorSlug {
		m, in, _, err := l.orchestrator(ctx)
		if err != nil {
			return nil, err
		}
		running, err := l.RunningAgents(ctx, m, slug)
		if err != nil {
			return nil, err
		}
		return &agentRows(m, in, running)[0], nil
	}
	name, err := l.CheckAgent(ctx, "")
	if err != nil {
		return nil, err
	}
	rows, err := l.AgentList(ctx, slug)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(rows, func(r AgentRow) bool { return r.Name == name }); i >= 0 {
		return &rows[i], nil
	}
	return nil, nil
}

// CheckPromptAgent reports whether the project's default agent can be
// typed into at all: one that runs on demand can't.
func (l *L) CheckPromptAgent(ctx context.Context) error {
	_, _, err := l.serviceAgent(ctx, "", "", "a prompt")
	return err
}

// CheckAnswer reports whether worktree slug's agent still waits for the
// answer to the message its turn ended with at asked (its status's ts).
func (l *L) CheckAnswer(ctx context.Context, slug string, asked int64) error {
	a, err := l.DefaultAgentRow(ctx, slug)
	switch {
	case err != nil:
		return err
	case a == nil || !a.Running || !a.Reply || a.TS != asked:
		return fmt.Errorf("the agent in %s has moved on from the question this answers", slug)
	}
	return nil
}

// AgentWork gives text to worktree slug's default agent (D277): typed at
// once when asked says which question it answers (CheckAnswer), queued
// while the agent has a session, else the agent is started on it. queued is
// the queue's item, 0 when the text was typed. request ("": none) is the
// request the text delivers, which the worktree has by now (D282).
func (l *L) AgentWork(ctx context.Context, slug, text, request string, asked int64) (queued int, err error) {
	if err := l.CheckPromptAgent(ctx); err != nil {
		return 0, err
	}
	if request != "" {
		if err := l.checkAttachmentsMount(ctx, slug); err != nil {
			return 0, err
		}
	}
	if asked != 0 {
		if err := l.CheckAnswer(ctx, slug, asked); err != nil {
			return 0, err
		}
		return 0, l.AgentSend(ctx, slug, "", text)
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return 0, err
	}
	if a != nil && a.Running && a.State != "off" {
		it, err := agentqueue.AddRequest(l.WS.Root, slug, text, request, time.Now())
		if err == nil && request != "" {
			err = attachments.Update(l.WS.Root, slug, request, func(r *attachments.Record) { r.Status, r.Queue = attachments.Queued, it.ID })
		}
		return it.ID, err
	}
	return 0, l.AgentPrompt(ctx, slug, "", text)
}
