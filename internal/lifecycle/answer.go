package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// What the user does to a request the agent has or had (D305, D307).

// openRequest is worktree slug's open request id and its agent, with the
// delivery lock held: nothing moves the requests on until unlock.
func (l *L) openRequest(ctx context.Context, slug, id string) (r requests.Request, a *AgentRow, unlock func(), err error) {
	unlock, ok, err := requests.TryDeliver(l.WS.Root, slug)
	if err != nil {
		return r, nil, nil, err
	}
	if !ok {
		return r, nil, nil, fmt.Errorf("agent request: something is being typed into the agent in %s: try again", slug)
	}
	list, err := requests.Read(l.WS.Root, slug)
	if err == nil {
		if o := list.Open(); o == nil || o.ID != id {
			err = fmt.Errorf("agent request: the agent in %s doesn't have %s", slug, id)
		} else {
			r = *o
			a, err = l.DefaultAgentRow(ctx, slug)
		}
	}
	if err != nil {
		unlock()
		return r, nil, nil, err
	}
	return r, a, unlock, nil
}

// AnswerRequest types text into worktree slug's agent, which ended its turn
// on request id needing the user or without a report; the request is in
// progress again. An agent that went on or stopped meanwhile is refused.
func (l *L) AnswerRequest(ctx context.Context, slug, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("agent request answer: no text")
	}
	r, a, unlock, err := l.openRequest(ctx, slug, id)
	if err != nil {
		return err
	}
	defer unlock()
	switch {
	case !r.Asks():
		return fmt.Errorf("agent request: %s waits for no answer: it is %s", id, strings.ReplaceAll(r.Status, "_", " "))
	case a == nil || off(a):
		return fmt.Errorf("agent request: the agent in %s stopped, and a new one knows nothing of this: send the request again", slug)
	case a.TS != r.Judged:
		return fmt.Errorf("agent request: the agent in %s went on since: look at its terminal", slug)
	}
	if err := l.AgentSend(ctx, slug, a.Name, text); err != nil {
		return err
	}
	return requests.Update(l.WS.Root, slug, func(l *requests.List) error {
		if r := l.Find(id); r != nil && r.Open() {
			r.Status, r.Summary, r.Suggestions = requests.InProgress, "", nil
		}
		return nil
	})
}

// FinishRequest closes worktree slug's open request id as done, interrupting
// nothing, and lets the next one go.
func (l *L) FinishRequest(ctx context.Context, slug, id string) error {
	return l.closeRequest(ctx, slug, id, requests.Done)
}

// CancelRequest interrupts worktree slug's agent when it works and closes
// its open request id. What the agent changed stays, and the next one goes.
func (l *L) CancelRequest(ctx context.Context, slug, id string) error {
	return l.closeRequest(ctx, slug, id, requests.Cancelled)
}

func (l *L) closeRequest(ctx context.Context, slug, id, status string) error {
	_, a, unlock, err := l.openRequest(ctx, slug, id)
	if err != nil {
		return err
	}
	defer unlock()
	var free int64
	if a != nil && !off(a) {
		if free, err = l.freeAgent(ctx, slug, a, status == requests.Cancelled); err != nil {
			return err
		}
	}
	return requests.Update(l.WS.Root, slug, func(l *requests.List) error { return l.Close(id, status, free) })
}

// CanInterrupt reports whether railswitch can stop a turn of worktree slug's
// default agent: its package names the key.
func (l *L) CanInterrupt(ctx context.Context, slug string) bool {
	k, err := l.sessionKeys(ctx, slug)
	return err == nil && k.Interrupt != ""
}

// sessionKeys is the keys of worktree slug's default agent ("" for none).
func (l *L) sessionKeys(ctx context.Context, slug string) (keys pack.AgentSession, err error) {
	name := ""
	m, err := l.model(ctx)
	if slug == naming.OrchestratorSlug {
		m, _, _, err = l.orchestrator(ctx)
	} else if err == nil {
		name, err = l.CheckAgent(ctx, "")
	}
	if err != nil {
		return keys, err
	}
	for _, a := range m.Inputs.Stack.Agents {
		if name == "" || a.Name == name {
			return a.Agent.Session, nil
		}
	}
	return keys, nil
}

// freeAgent is the ts of the status after which worktree slug's agent takes
// the next request, 0 when its turn goes on. With stop it interrupts that
// turn first. No status says that an interrupted agent stopped: its screen
// does, by being still.
func (l *L) freeAgent(ctx context.Context, slug string, a *AgentRow, stop bool) (int64, error) {
	if a.State == "idle" || a.State == "done" {
		return a.TS, nil
	}
	keys, err := l.sessionKeys(ctx, slug)
	if err != nil {
		return 0, err
	}
	interrupt, clear := keys.Interrupt, keys.Clear
	if interrupt == "" { // its package doesn't promise that its screen moves
		if stop {
			return 0, fmt.Errorf("agent request: railswitch can't stop agent %s: stop it in its terminal and mark the request done", a.Name)
		}
		return 0, nil
	}
	_, ctr, err := l.serviceAgent(ctx, slug, a.Name, "agent request")
	if err != nil {
		return 0, err
	}
	asks := a.State == "permission" || a.State == "question" // still, but not free
	if !stop && asks {
		return 0, nil
	}
	pressed := false
	for range 3 {
		if !asks {
			if still, err := l.screenStill(ctx, slug, a.Name); err != nil || still {
				if err == nil && pressed && clear != "" {
					err = l.pressKey(ctx, ctr, clear)
				}
				if err != nil {
					return 0, err
				}
				if a, err = l.DefaultAgentRow(ctx, slug); err != nil || a == nil {
					return 0, err
				}
				return a.TS, nil
			}
		}
		if !stop {
			return 0, nil
		}
		if err := l.pressKey(ctx, ctr, interrupt); err != nil {
			return 0, err
		}
		asks, pressed = false, true
	}
	return 0, fmt.Errorf("agent request: agent %s in %s still works after %s: stop it in its terminal, then cancel again", a.Name, slug, interrupt)
}

func (l *L) pressKey(ctx context.Context, ctr, key string) error {
	if _, err := l.R.Run(ctx, sys.Cmd{Name: "podman", Args: sessionCmd(ctr, "send-keys", "-t", sessionTarget, key)}); err != nil {
		return fmt.Errorf("%s: press %s: %w", ctr, key, err)
	}
	return nil
}

// screenStill reports whether agent name's screen stays the same for
// settle.Still looks in a row, within three times as many.
func (l *L) screenStill(ctx context.Context, slug, name string) (bool, error) {
	last, same := "", 0
	for range 3*settle.Still + 1 {
		sc, err := l.AgentScreen(ctx, slug, name)
		if err != nil {
			return false, err
		}
		now := strings.Join(sc.Lines, "\n")
		if same++; now != last {
			same = 0
		}
		if last = now; same >= settle.Still {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(settle.Every):
		}
	}
	return false, nil
}

// SendAgain puts a copy of worktree slug's request id, finished or without a
// report, first among the waiting. One still open is closed as cancelled.
func (l *L) SendAgain(ctx context.Context, slug, id string) (requests.Request, error) {
	var again requests.Request
	list, err := requests.Read(l.WS.Root, slug)
	if err != nil {
		return again, err
	}
	r := list.Find(id)
	if r == nil || !r.Finished() && r.Status != requests.NoReport {
		return again, fmt.Errorf("agent request: %s has no finished request %s", slug, id)
	}
	if _, err := l.requestText(slug, *r); err != nil { // its files may be gone, to make room
		return again, err
	}
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil {
		return again, err
	}
	now := time.Now()
	again = requests.Request{ID: attachments.NewID(now), Kind: r.Kind, Status: requests.Waiting, Text: r.Text, Files: r.Files, Created: now.UnixMilli(), FollowUp: r.FollowUp || r.Told != 0}
	return again, requests.Update(l.WS.Root, slug, func(l *requests.List) error {
		r := l.Find(id)
		if r == nil || !r.Finished() && r.Status != requests.NoReport {
			return fmt.Errorf("agent request: %s changed meanwhile", id)
		}
		if r.Open() {
			if err := l.Close(id, requests.Cancelled, r.Judged); err != nil {
				return err
			}
		}
		l.Start = l.Start || slug != naming.OrchestratorSlug && (a == nil || off(a))
		return l.First(again)
	})
}
