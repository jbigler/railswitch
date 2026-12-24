package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/requests"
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

// RequestNext moves worktree slug's requests on (D300): the open one is done
// once its agent is free, and the first waiting one is typed into the
// default agent through AgentPrompt (so its refusals apply). It returns the
// request it typed, or nil and why it held. One delivery runs at a time per
// worktree; another is a hold. An agent that is off is started only when a
// request was sent since (requests.List.Start, D306), and that is tried
// once. lead (nil: none) is asked once the request may go, for a line to
// type before it (D213: the PR's state now); a line that would take the
// text past MaxSend is left out, and a / command gets none.
func (l *L) RequestNext(ctx context.Context, slug string, lead func(context.Context) string) (*requests.Request, string, error) {
	ws := l.WS.Root
	unlock, ok, err := requests.TryDeliver(ws, slug)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "another delivery runs", nil
	}
	defer unlock()
	list, err := requests.Read(ws, slug)
	if err != nil {
		return nil, "", err
	}
	open, waiting := list.Open(), list.Waiting()
	if open == nil && len(waiting) == 0 {
		return nil, "no request waits", nil
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	start := time.Now()
	why := QueueHold(a, list.Delivered, start)
	off := a != nil && !a.Running
	if why != "" && !off {
		return nil, why, nil
	}
	if open != nil {
		id := open.ID
		if err := requests.Update(ws, slug, func(l *requests.List) error {
			if r := l.Find(id); r != nil && r.Open() {
				r.Status, r.Ended = requests.Done, start.UnixMilli()
			}
			return nil
		}); err != nil {
			return nil, "", err
		}
	}
	switch {
	case len(waiting) == 0:
		return nil, "no request waits", nil
	case list.Paused:
		return nil, "the requests are paused", nil
	case off && !list.Start:
		return nil, why, nil
	}
	if list.Start {
		if err := requests.Update(ws, slug, func(l *requests.List) error { l.Start = false; return nil }); err != nil {
			return nil, "", err
		}
	}
	r := waiting[0]
	text, err := l.requestText(slug, r)
	if err != nil {
		return nil, "", err
	}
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
	err = requests.Update(ws, slug, func(l *requests.List) error {
		l.Delivered = start.Unix()
		if d := l.Find(r.ID); d != nil { // nil: removed meanwhile, typed all the same
			d.Status, d.Sent = requests.InProgress, start.UnixMilli()
		}
		return nil
	})
	return &r, "", err
}

// requestText is what the agent is typed for r: its text, then the line that
// names its files.
func (l *L) requestText(slug string, r requests.Request) (string, error) {
	if r.Files == "" {
		return r.Text, nil
	}
	rec, err := attachments.Get(l.WS.Root, slug, r.Files)
	if err != nil {
		return "", fmt.Errorf("the files of request %s: %w", r.ID, err)
	}
	return rec.Message(r.Text, "~/attachments"), nil
}

// SendRequest puts r last among worktree slug's waiting requests, after
// checking that its agent can be typed it. The dashboard delivers it
// (RequestNext), which starts the agent when it is off now; the
// orchestrator's page alone starts that (D298).
func (l *L) SendRequest(ctx context.Context, slug string, r requests.Request) error {
	if slug != naming.OrchestratorSlug {
		if err := l.CheckPromptAgent(ctx); err != nil {
			return err
		}
	}
	text, err := l.requestText(slug, r)
	if err != nil {
		return err
	}
	if err := CheckSendText(text); err != nil {
		return err
	}
	if r.Files != "" {
		if err := l.checkAttachmentsMount(ctx, slug); err != nil {
			return err
		}
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return err
	}
	return requests.Update(l.WS.Root, slug, func(l *requests.List) error {
		l.Start = l.Start || slug != naming.OrchestratorSlug && (a == nil || !a.Running)
		return l.Add(r)
	})
}

// StartWork sends r to worktree slug and delivers it now when its agent is
// off or free: a new worktree's first prompt. It returns why r waits, "" when
// it was typed. One already in the list, from a try cut short, isn't sent
// twice.
func (l *L) StartWork(ctx context.Context, slug string, r requests.Request) (why string, err error) {
	if _, err := l.AgentWork(ctx, slug, r, 0); err != nil {
		return "", err
	}
	_, why, err = l.RequestNext(ctx, slug, nil)
	return why, err
}

// EditRequest gives waiting request id of worktree slug another text.
func (l *L) EditRequest(slug, id, text string) error {
	return requests.Update(l.WS.Root, slug, func(list *requests.List) error {
		r := list.Find(id)
		if r == nil || r.Status != requests.Waiting {
			return fmt.Errorf("agent request: %s does not wait", id)
		}
		r.Text = text
		full, err := l.requestText(slug, *r)
		if err != nil {
			return err
		}
		return CheckSendText(full)
	})
}

// NewRequest is a request of kind with text, sent now.
func NewRequest(kind, text string) requests.Request {
	now := time.Now()
	return requests.Request{ID: attachments.NewID(now), Kind: kind, Text: text, Created: now.UnixMilli()}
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

// AgentWork gives approved work r to worktree slug (D277): typed at once
// when asked says which question it answers (CheckAnswer), else sent as a
// request. It reports whether it was typed. One already in the list, from a
// try cut short, isn't sent twice.
func (l *L) AgentWork(ctx context.Context, slug string, r requests.Request, asked int64) (typed bool, err error) {
	if asked != 0 {
		text, err := l.requestText(slug, r)
		if err != nil {
			return false, err
		}
		if err := l.CheckAnswer(ctx, slug, asked); err != nil {
			return false, err
		}
		return true, l.AgentSend(ctx, slug, "", text)
	}
	list, err := requests.Read(l.WS.Root, slug)
	if err != nil {
		return false, err
	}
	if have := list.Find(r.ID); have != nil {
		if have.Status != requests.Waiting {
			return false, nil
		}
		return false, requests.Update(l.WS.Root, slug, func(l *requests.List) error { l.Start = true; return nil })
	}
	return false, l.SendRequest(ctx, slug, r)
}
