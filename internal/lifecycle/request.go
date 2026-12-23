package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/render"
)

// AgentRequest checks annotated request data (D259) made on worktree page's
// app, writes its attachments to worktree slug's folder and queues its
// message for the default agent; slug is page, or the orchestrator's (D282).
// It returns at once with the request's record, queued:
// the dashboard types the queue's next item when the agent has been idle
// QueueSettle (D159), and that marks the request sent. A running default
// agent started before it had the attachments mount refuses it.
func (l *L) AgentRequest(ctx context.Context, page, slug string, data []byte) (attachments.Record, error) {
	_, in, err := l.load(ctx, page)
	if err != nil {
		return attachments.Record{}, err
	}
	c, err := attachments.Parse(data, in.Values["worktree.host"])
	if err != nil {
		return attachments.Record{}, err
	}
	if err := l.checkAttachmentsMount(ctx, slug); err != nil {
		return attachments.Record{}, err
	}
	ws := l.WS.Root
	now := time.Now()
	id := attachments.NewID(now)
	rec, err := attachments.Write(ws, slug, id, c, render.AttachmentsMount, now)
	if err != nil {
		return attachments.Record{}, err
	}
	msg := attachments.Message(c.Text, id, len(c.Annotations), "~/attachments")
	it, err := agentqueue.AddRequest(ws, slug, msg, id, now)
	if err != nil {
		return attachments.Record{}, errors.Join(err, attachments.Remove(ws, slug, id, true))
	}
	if err := attachments.Update(ws, slug, id, func(r *attachments.Record) { r.Queue = it.ID }); err != nil {
		return attachments.Record{}, err
	}
	rec.Queue = it.ID
	return rec, nil
}

// checkAttachmentsMount refuses a request when worktree slug has no default
// agent, or the running one started before it had the attachments mount, so
// the path it would be typed names nothing.
func (l *L) checkAttachmentsMount(ctx context.Context, slug string) error {
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil || a == nil || !a.Running {
		return err
	}
	m, err := l.model(ctx)
	if err != nil {
		return err
	}
	mounts, err := l.podman().Mounts(ctx, containerOf(m, slug, "agent-"+a.Name))
	if err != nil {
		return err
	}
	if !slices.Contains(mounts, render.AttachmentsMount) {
		stop := "railswitch agent stop " + a.Name
		if slug == naming.OrchestratorSlug {
			stop = "railswitch orchestrator stop"
		}
		return fmt.Errorf("agent request: agent %s in %s started before it had %s: stop it (%s) and start it again, then send the request", a.Name, slug, render.AttachmentsMount, stop)
	}
	return nil
}
