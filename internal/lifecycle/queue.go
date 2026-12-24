package lifecycle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/render"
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

// off reports whether agent a has no session to type into: its container
// doesn't run, or it said it ended.
func off(a *AgentRow) bool { return !a.Running || a.State == "off" && a.TS != 0 }

// nextHold is QueueHold with what the requests know: a status that ended a
// request marked done, or that an interrupt left behind, holds nothing.
func nextHold(list *requests.List, a *AgentRow, now time.Time) string {
	if a != nil && a.Running && !off(a) && list.Free != 0 && a.TS == list.Free {
		return ""
	}
	return QueueHold(a, list.Delivered, now)
}

// judge is what became of list's open request once agent a's turn is over;
// ok false while it isn't (D302). A report counts when it was made after the
// turn before ended.
func judge(list *requests.List, a *AgentRow, now time.Time) (r requests.Request, ok bool) {
	r = *list.Open()
	since := max(r.Judged, list.Delivered)
	switch {
	case a == nil:
		return r, false
	case !r.Reports: // it is done once the agent is free, or gone
		if !off(a) && QueueHold(a, list.Delivered, now) != "" {
			return r, false
		}
		r.Status, r.Ended = requests.Done, now.UnixMilli()
		return r, true
	case !a.Running || off(a) && a.TS > since:
		if r.Status == requests.NoReport {
			return r, false
		}
		asked := r.Summary
		if r.Summary = "The agent stopped."; r.Status == requests.NeedsYou {
			r.Summary = requests.Line("The agent stopped after it asked: "+asked, requests.MaxSummary)
		}
		r.Status, r.Suggestions, r.Judged = requests.NoReport, nil, a.TS
		return r, true
	case a.State != "idle" && a.State != "done" || a.TS <= since || now.Sub(time.Unix(a.TS, 0)) < QueueSettle:
		return r, false
	}
	before := r.Judged
	r.Judged = a.TS
	switch rep := a.report; {
	case rep == nil || rep.ID != r.ID || rep.TS <= before:
		r.Status, r.Summary, r.Suggestions = requests.NoReport, requests.Line(a.Message, requests.MaxSummary), nil
	case rep.State == "done":
		r.Status, r.Summary, r.Suggestions, r.Ended = requests.Done, rep.Summary, nil, now.UnixMilli()
	default:
		r.Status, r.Summary, r.Suggestions = requests.NeedsYou, rep.Summary, rep.Suggestions
	}
	return r, true
}

// RequestsDue reports whether RequestNext would do something now: close or
// mark the open request, or type the next one.
func RequestsDue(list *requests.List, a *AgentRow, now time.Time) bool {
	if list.Open() != nil {
		_, over := judge(list, a, now)
		return over
	}
	if a == nil || len(list.Waiting()) == 0 || list.Paused {
		return false
	}
	return nextHold(list, a, now) == "" || off(a) && list.Start
}

// RequestShown is open request r as it is now: its agent may be at work on
// it again, on what the user typed in its terminal.
func RequestShown(r requests.Request, a *AgentRow) requests.Request {
	if r.Asks() && a != nil && a.Running && a.TS > r.Judged &&
		slices.Contains([]string{"working", "permission", "question"}, a.State) {
		r.Status, r.Summary, r.Suggestions = requests.InProgress, "", nil
	}
	return r
}

// RequestNext moves worktree slug's requests on (D300, D302): once its
// agent's turn is over it says what became of the open one, and when none is
// open it types the first waiting one into the default agent through
// AgentPrompt (so its refusals apply). It returns the request it typed, or
// nil and why it held. One delivery runs at a time per worktree; another is a
// hold. An agent that is off is started only when a request was sent since
// (requests.List.Start, D306), and that is tried once. lead (nil: none) is
// asked once the request may go, for a line to type before it (D213: the PR's
// state now); a line that would take the text past MaxSend is left out, and a
// / command gets none. The orchestrator's next one may be a follow-up.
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
	if list.Open() == nil && len(list.Waiting()) == 0 && slug != naming.OrchestratorSlug {
		return nil, "no request waits", nil
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	start := time.Now()
	if list.Open() != nil {
		r, over := judge(list, a, start)
		if !over {
			return nil, fmt.Sprintf("the agent has request %s", r.ID), nil
		}
		if err := requests.Update(ws, slug, func(l *requests.List) error {
			if cur := l.Find(r.ID); cur != nil && cur.Open() {
				if *cur = r; r.Finished() {
					l.Free = a.TS
				}
			}
			list = l
			return nil
		}); err != nil {
			return nil, "", err
		}
		if !r.Finished() {
			return nil, fmt.Sprintf("request %s: %s", r.ID, strings.ReplaceAll(r.Status, "_", " ")), nil
		}
	}
	waiting := list.Waiting()
	var told []change // what a follow-up tells
	if len(waiting) == 0 && slug == naming.OrchestratorSlug {
		r, t, why, err := l.followUp(ctx, list, a, start)
		if err != nil || why != "" {
			return nil, why, err
		}
		waiting, told = []requests.Request{r}, t
	}
	switch why := nextHold(list, a, start); {
	case len(waiting) == 0:
		return nil, "no request waits", nil
	case list.Paused:
		return nil, "the requests are paused", nil
	case why != "" && (a == nil || !off(a) || !list.Start):
		return nil, why, nil
	}
	r := waiting[0]
	text, err := l.requestText(slug, r)
	if err != nil {
		return nil, "", err
	}
	if r.Reports, err = l.reports(ctx, slug, a); err != nil {
		return nil, "", err
	}
	if !strings.HasPrefix(text, "/") { // D276: a command must come first, and takes the rest as its arguments
		if line := reportLine(r.ID); r.Reports && len(line)+2+len(text) <= MaxSend {
			text += "\n\n" + line
		}
		if lead != nil {
			if line := lead(ctx); line != "" && len(line)+2+len(text) <= MaxSend {
				text = line + "\n\n" + text
			}
		}
	}
	// Its agent can look up the request from its first turn on.
	if err := requests.Update(ws, slug, func(l *requests.List) error {
		if l.Start, l.Sending = false, ""; r.Reports {
			l.Sending = r.ID
		}
		return nil
	}); err != nil {
		return nil, "", err
	}
	give := l.agentPrompt
	if slug == naming.OrchestratorSlug { // it runs: only its page starts it
		give = l.orchestratorPrompt
	}
	if told != nil {
		if err := l.stash(ctx, a.Name); err != nil {
			return nil, "", err
		}
	}
	gaveErr := give(ctx, slug, a.Name, text, list.Free)
	err = requests.Update(ws, slug, func(l *requests.List) error {
		if l.Sending = ""; gaveErr != nil {
			return nil
		}
		l.Delivered = start.Unix()
		if told != nil { // in the list from now on: what waits there has a text already
			l.Requests = append(l.Requests, r)
		}
		if d := l.Find(r.ID); d != nil { // nil: removed meanwhile, typed all the same
			d.Status, d.Sent, d.Reports = requests.InProgress, start.UnixMilli(), r.Reports
		}
		return nil
	})
	if gaveErr == nil {
		err = errors.Join(err, l.markTold(told, start))
	}
	if err := errors.Join(gaveErr, err); err != nil {
		return nil, "", err
	}
	return &r, "", nil
}

// reportLine asks the agent to report on request id.
func reportLine(id string) string {
	return fmt.Sprintf("[Request %[1]s. When it is finished, or you need something from the user, run: railswitch-report %[1]s done|needs-you \"<summary>\". With needs-you, add --suggest \"<answer>\" for each answer you would suggest, if there is a choice.]", id)
}

// reports reports whether agent a of worktree slug can report on a request:
// not the orchestrator, which has no shell, nor an agent that runs since
// before it had the command. One that is off is started with it.
func (l *L) reports(ctx context.Context, slug string, a *AgentRow) (bool, error) {
	if slug == naming.OrchestratorSlug || !a.Running {
		return slug != naming.OrchestratorSlug, nil
	}
	return l.agentMounts(ctx, slug, a.Name, render.ReportCommand)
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
	if r.FollowUp {
		if err := l.checkFollowUp(ctx, slug); err != nil {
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
		l.Start = l.Start || slug != naming.OrchestratorSlug && (a == nil || off(a))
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

// Asks is what worktree slug's agent a waits for the user to answer, its
// turn over: what its open request needs, whose id it gives too (D301), or
// the question its last message ends with. ok is false when it is neither.
func (l *L) Asks(slug string, a *AgentRow) (text, request string, ok bool, err error) {
	if a == nil || off(a) {
		return "", "", false, nil
	}
	list, err := requests.Read(l.WS.Root, slug)
	if err != nil {
		return "", "", false, err
	}
	if o := list.Open(); o != nil && o.Asks() && o.Judged == a.TS {
		return cmp.Or(o.Summary, a.Message), o.ID, true, nil
	}
	return a.Message, "", a.Reply, nil
}

// CheckAnswer is the id of the open request ("" for none) that an answer
// typed into worktree slug's agent now is for; an error when the agent's
// turn didn't end at asked (its status's ts) or it waits for no answer.
func (l *L) CheckAnswer(ctx context.Context, slug string, asked int64) (request string, err error) {
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return "", err
	}
	_, request, ok, err := l.Asks(slug, a)
	if err == nil && (!ok || a.TS != asked) {
		err = fmt.Errorf("the agent in %s has moved on from the question this answers", slug)
	}
	return request, err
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
		id, err := l.CheckAnswer(ctx, slug, asked)
		if err != nil {
			return false, err
		}
		if id != "" { // the request is in progress again
			return true, l.AnswerRequest(ctx, slug, id, text)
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
