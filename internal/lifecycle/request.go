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
// default agent, then tries the queue once (QueueNext, so the queue's
// rules decide whether it is typed now; lead as there). It returns the
// request's record, its status Sent when it was typed, and a warning when
// typing it failed (it stays queued).
func (l *L) AgentRequest(ctx context.Context, slug string, data []byte, lead func(context.Context) string) (attachments.Record, string, error) {
	m, in, err := l.load(ctx, slug)
	if err != nil {
		return attachments.Record{}, "", err
	}
	c, err := attachments.Parse(data, in.Values["worktree.host"])
	if err != nil {
		return attachments.Record{}, "", err
	}
	name, err := l.CheckAgent(ctx, "")
	if err != nil {
		return attachments.Record{}, "", err
	}
	running, err := l.RunningAgents(ctx, m, slug)
	if err != nil {
		return attachments.Record{}, "", err
	}
	if slices.Contains(running, name) {
		mounts, err := l.podman().Mounts(ctx, containerOf(m, slug, "agent-"+name))
		if err != nil {
			return attachments.Record{}, "", err
		}
		if !slices.Contains(mounts, render.AttachmentsMount) {
			return attachments.Record{}, "", fmt.Errorf("agent request: agent %s in %s started before it had %s: stop it (railswitch agent stop %s) and start it again, then send the request", name, slug, render.AttachmentsMount, name)
		}
	}
	ws := l.WS.Root
	now := time.Now()
	id := attachments.NewID(now)
	rec, err := attachments.Write(ws, slug, id, c, render.AttachmentsMount, now)
	if err != nil {
		return attachments.Record{}, "", err
	}
	msg := attachments.Message(c.Text, id, len(c.Annotations), "~/attachments")
	it, err := agentqueue.AddRequest(ws, slug, msg, id, now)
	if err != nil {
		return attachments.Record{}, "", errors.Join(err, attachments.Remove(ws, slug, id, true))
	}
	if err := attachments.Update(ws, slug, id, func(r *attachments.Record) { r.Queue = it.ID }); err != nil {
		return attachments.Record{}, "", err
	}
	rec.Queue = it.ID
	got, _, err := l.QueueNext(ctx, slug, lead)
	if err != nil { // queued all the same: the queue tries again as the agent goes idle
		return rec, fmt.Sprintf("typing it failed, so it waits in the queue: %v", err), nil
	}
	if got != nil && got.ID == it.ID {
		rec.Status, rec.Queue = attachments.Sent, 0
	}
	return rec, "", nil
}
