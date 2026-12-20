package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/render"
)

// AgentRequest checks annotated request data (D259), writes its
// attachments to worktree slug's folder and queues its message for the
// default agent. It returns at once with the request's record, queued:
// the dashboard types the queue's next item when the agent has been idle
// QueueSettle (D159), and that marks the request sent. A running default
// agent started before it had the attachments mount refuses it.
func (l *L) AgentRequest(ctx context.Context, slug string, data []byte) (attachments.Record, error) {
	m, in, err := l.load(ctx, slug)
	if err != nil {
		return attachments.Record{}, err
	}
	c, err := attachments.Parse(data, in.Values["worktree.host"])
	if err != nil {
		return attachments.Record{}, err
	}
	if err := l.checkAttachmentsMount(ctx, m, slug); err != nil {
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

// checkAttachmentsMount refuses a request when the project has no default
// agent, or its running default agent started before it had the
// attachments mount, so the path it would be typed names nothing.
func (l *L) checkAttachmentsMount(ctx context.Context, m *render.Model, slug string) error {
	name, err := l.CheckAgent(ctx, "")
	if err != nil {
		return err
	}
	running, err := l.RunningAgents(ctx, m, slug)
	if err != nil {
		return err
	}
	if !slices.Contains(running, name) {
		return nil
	}
	mounts, err := l.podman().Mounts(ctx, containerOf(m, slug, "agent-"+name))
	if err != nil {
		return err
	}
	if !slices.Contains(mounts, render.AttachmentsMount) {
		return fmt.Errorf("agent request: agent %s in %s started before it had %s: stop it (railswitch agent stop %s) and start it again, then send the request", name, slug, render.AttachmentsMount, name)
	}
	return nil
}
