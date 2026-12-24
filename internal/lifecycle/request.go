package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/requests"
)

// AgentRequest checks annotated request data (D259) made on worktree page's
// app, writes its attachments to worktree slug's folder and sends it; slug
// is page, or the orchestrator's (D282). It returns at once with the
// request, waiting: the dashboard delivers it. A running default agent
// started before it had the attachments mount refuses it.
func (l *L) AgentRequest(ctx context.Context, page, slug string, data []byte) (requests.Request, error) {
	_, in, err := l.load(ctx, page)
	if err != nil {
		return requests.Request{}, err
	}
	c, err := attachments.Parse(data, in.Values["worktree.host"])
	if err != nil {
		return requests.Request{}, err
	}
	if err := l.checkAttachmentsMount(ctx, slug); err != nil {
		return requests.Request{}, err
	}
	now := time.Now()
	rec, err := attachments.Write(l.WS.Root, slug, attachments.NewID(now), c, render.AttachmentsMount, now)
	if err != nil {
		return requests.Request{}, err
	}
	r, err := l.sendRecord(ctx, slug, rec)
	if err != nil {
		return r, errors.Join(err, attachments.Remove(l.WS.Root, slug, rec.ID, true))
	}
	return r, nil
}

// sendRecord sends the request whose files rec is.
func (l *L) sendRecord(ctx context.Context, slug string, rec attachments.Record) (requests.Request, error) {
	r := requests.Request{ID: rec.ID, Kind: rec.Kind, Status: requests.Waiting, Text: rec.Text, Files: rec.ID, Created: rec.Created}
	return r, l.SendRequest(ctx, slug, r)
}

// checkAttachmentsMount refuses a request when worktree slug has no default
// agent, or the running one started before it had the attachments mount, so
// the path it would be typed names nothing.
func (l *L) checkAttachmentsMount(ctx context.Context, slug string) error {
	a, err := l.DefaultAgentRow(ctx, slug)
	if err != nil || a == nil || !a.Running {
		return err
	}
	if ok, err := l.agentMounts(ctx, slug, a.Name, render.AttachmentsMount); err != nil || ok {
		return err
	}
	stop := "railswitch agent stop " + a.Name
	if slug == naming.OrchestratorSlug {
		stop = "railswitch orchestrator stop"
	}
	return fmt.Errorf("agent request: agent %s in %s started before it had %s: stop it (%s) and start it again, then send the request", a.Name, slug, render.AttachmentsMount, stop)
}

// agentMounts reports whether running agent name of worktree slug was
// started with something mounted at target.
func (l *L) agentMounts(ctx context.Context, slug, name, target string) (bool, error) {
	m, err := l.model(ctx)
	if err != nil {
		return false, err
	}
	mounts, err := l.podman().Mounts(ctx, containerOf(m, slug, "agent-"+name))
	return slices.Contains(mounts, target), err
}
