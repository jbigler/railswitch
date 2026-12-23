package lifecycle

import (
	"context"
	"fmt"

	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/unithash"
)

// orchestrator loads the project as its orchestrator sees it (D288): its
// model, instance and only service. An error says why there is none.
func (l *L) orchestrator(ctx context.Context) (*render.Model, *render.Instance, *render.Service, error) {
	m, err := l.model(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	o := m.Orchestrator
	if o == nil {
		return nil, nil, nil, noOrchestrator(m)
	}
	in, err := o.Instance(o.Inputs.Worktrees[0])
	if err != nil {
		return nil, nil, nil, err
	}
	return o, in, &o.Services[0], nil
}

// noOrchestrator says why m has no orchestrator.
func noOrchestrator(m *render.Model) error {
	can := 0
	for _, a := range m.Inputs.Stack.Agents {
		if a.Agent.Orchestrator != nil {
			can++
		}
	}
	switch {
	case can == 0:
		return fmt.Errorf("project %s has no agent that can be its orchestrator: its package needs [orchestrator] (docs/packs.md). If a package update waits for your review, it may add it: railswitch lock", m.Prefix)
	case m.Inputs.Stack.Orchestrator == nil:
		return fmt.Errorf("project %s has several agents that can be its orchestrator: set orchestrator = true on one [agents.<name>] in project.toml", m.Prefix)
	}
	for _, w := range m.Inputs.Worktrees {
		if w.Slug == naming.OrchestratorSlug {
			return fmt.Errorf("a worktree is named %s, which the orchestrator needs for itself: railswitch wt rm it and add its branch under another name (--name)", w.Slug)
		}
	}
	return fmt.Errorf("project %s has no base worktree, whose image the orchestrator runs on", m.Prefix)
}

// Orchestrator joins the project's orchestrator in this terminal, starting
// it first when it isn't running (D273): its image is built when missing,
// and its config taken when it changed. It starts no worktree. A new
// session is a new conversation.
func (l *L) Orchestrator(ctx context.Context) error {
	if _, err := l.render(ctx); err != nil {
		return err
	}
	m, in, s, err := l.orchestrator(ctx)
	if err != nil {
		return err
	}
	if err := requireDescriptor(m.Inputs.Workspace, m.Prefix); err != nil {
		return err
	}
	if _, wrote, err := l.pinBases(ctx, in, false); err != nil {
		return err
	} else if wrote { // a new FROM digest gives new build tags (D36)
		if _, err := l.render(ctx); err != nil {
			return err
		}
		if m, in, s, err = l.orchestrator(ctx); err != nil {
			return err
		}
	}
	if err := l.build(ctx, in.Builds, func(int) bool { return false }); err != nil {
		return err
	}
	slug := in.Worktree.Slug
	if err := checkSecrets(ctx, l.podman(), m, slug, func(*render.Service) bool { return true }, nil); err != nil {
		return err
	}

	ctr, key := containerOf(m, slug, s.ID), unithash.Key(m.Prefix)
	unit := ctr + ".service"
	changed, err := l.WS.WriteOrchestratorUnits(m.Inputs.Host.RuntimeDir, unit)
	if err != nil {
		return err
	}
	sd := l.systemd()
	st, err := sd.UnitState(ctx, unit)
	if err != nil {
		return err
	}
	stale, err := l.unitStale(st, ctr, key)
	if err != nil {
		return err
	}
	if changed || stale {
		if err := sd.DaemonReload(ctx); err != nil {
			return err
		}
	}
	if st.Active == "active" {
		live, err := l.agentSession(ctx, ctr)
		if err != nil {
			return err
		}
		if live {
			if old, err := l.staleContainer(ctx, ctr, ctr+".container", key); err != nil {
				return err
			} else if old {
				fmt.Fprintln(l.Err, "warning: the orchestrator runs an older setup until it is stopped: railswitch orchestrator stop, then start it again")
			}
			return l.joinSession(ctx, in, s, ctr, nil, false)
		}
		// Nothing runs in it: a new session starts from today's unit.
		if err := sd.Stop(ctx, unit); err != nil {
			return err
		}
	}
	if err := l.takeOrchestratorConfig(m, in); err != nil { // no reason not to start
		fmt.Fprintf(l.Err, "warning: the orchestrator starts without what changed in its saved config: %v\n", err)
	}
	if err := l.startAgentUnit(ctx, slug, ctr); err != nil {
		return err
	}
	return l.joinSession(ctx, in, s, ctr, nil, false)
}

// OrchestratorStop stops the orchestrator, and ends its conversation; its
// socket stops with it.
func (l *L) OrchestratorStop(ctx context.Context) error {
	m, in, s, err := l.orchestrator(ctx)
	if err != nil {
		return err
	}
	return l.systemd().StopLoaded(ctx, containerOf(m, in.Worktree.Slug, s.ID)+".service")
}
