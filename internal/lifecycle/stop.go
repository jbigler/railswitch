package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/unithash"
)

func containerOf(m *render.Model, slug, svc string) string {
	return naming.Container(m.Prefix, slug, svc)
}

// Stop stops every unit of worktree slug, by exact name. A unit systemd
// has not loaded (never rendered or started) is already stopped.
func (l *L) Stop(ctx context.Context, slug string) error {
	m, err := l.model(ctx)
	if err != nil {
		return err
	}
	names, err := m.NamesFor(slug)
	if err != nil {
		return err
	}
	return l.systemd().StopLoaded(ctx, names.Units...)
}

// Restart is Stop, then Up.
func (l *L) Restart(ctx context.Context, slug string) error {
	if err := l.Stop(ctx, slug); err != nil {
		return err
	}
	return l.Up(ctx, slug)
}

// RestartService restarts service svc of worktree slug alone (`systemctl
// --user restart` of its unit): its container is replaced, the rest of
// the stack keeps running. Only a running long-lived service, a service
// agent included (D148: it has a unit; its session restarts with it): an
// on-demand service or agent or a oneshot (deps) is refused, and so is a
// unit that isn't active (up starts it). A unit older than its rendered
// file (a settings apply, secret edit or secret rm since the last up) is
// reloaded first, so the restart runs the new one (D241).
func (l *L) RestartService(ctx context.Context, slug, svc string) error {
	m, _, err := l.load(ctx, slug)
	if err != nil {
		return err
	}
	if svc == "" {
		return &UsageError{Msg: "restart: name a service"}
	}
	s, err := service(m, svc)
	if err != nil {
		return &UsageError{Msg: err.Error()}
	}
	if s.OnDemand || s.Oneshot {
		return &UsageError{Msg: fmt.Sprintf("restart: %s has no unit to restart (an on-demand or one-shot service)", svc)}
	}
	unit := unitOf(m, slug, svc)
	st, err := l.systemd().UnitState(ctx, unit)
	if err != nil {
		return err
	}
	if st.Active != "active" && st.Active != "activating" {
		return &UsageError{Msg: fmt.Sprintf("restart: %s is not running in %s (%s): %s starts it", svc, slug, st.Active, startHint(s))}
	}
	stale, err := l.unitStale(st, containerOf(m, slug, svc), unithash.Key(m.Prefix))
	if err != nil {
		return err
	}
	if stale {
		if err := l.systemd().DaemonReload(ctx); err != nil {
			return err
		}
	}
	return l.systemd().Restart(ctx, unit)
}

// startHint is the command that starts a stopped service s.
func startHint(s *render.Service) string {
	if s.Role == render.RoleTool {
		return "railswitch start " + s.ID
	}
	return "railswitch up"
}

// aloneService is service svc of m when it can start and stop on its own
// (D248): a tool (the browser, mail, a tool package). The app, workers,
// data and deps make up the stack the app needs, and start and stop with
// the worktree; an agent has railswitch agent and agent stop.
func aloneService(m *render.Model, verb, svc string) (*render.Service, error) {
	if svc == "" {
		return nil, &UsageError{Msg: verb + ": name a service"}
	}
	s, err := service(m, svc)
	if err != nil {
		return nil, &UsageError{Msg: err.Error()}
	}
	switch {
	case s.Role == render.RoleAgent && verb == "start":
		return nil, &UsageError{Msg: fmt.Sprintf("start: %s is an agent: railswitch agent %s starts it", svc, strings.TrimPrefix(svc, "agent-"))}
	case s.Role == render.RoleAgent:
		return nil, &UsageError{Msg: fmt.Sprintf("stop: %s is an agent: railswitch agent stop %s stops it", svc, strings.TrimPrefix(svc, "agent-"))}
	case s.Role != render.RoleTool:
		return nil, &UsageError{Msg: fmt.Sprintf("%s: %s is part of the stack (role %s): railswitch %s %ss the whole worktree; only a tool service %ss alone", verb, svc, s.Role, verb2(verb), verb, verb)}
	}
	return s, nil
}

// verb2 is the whole-worktree command for verb: up starts a worktree.
func verb2(verb string) string {
	if verb == "start" {
		return "up"
	}
	return verb
}

// StartService starts tool service svc of worktree slug alone (`systemctl
// --user start` of its unit), whether the rest of the worktree runs or
// not (D248): an on-demand browser, say. It runs what up runs before a
// unit of the worktree starts: the proxy subnet check and Preflight (the
// firewall's hook descriptor, secrets, mount sources, the worktree's
// directory); a unit older than its rendered file is reloaded first
// (D241); a routed one (the browser's VNC) gets the project's proxy
// network and Traefik on it, as up gives the app. It neither renders,
// pulls nor builds: a worktree with no rendered unit file is told to run
// up, and an image podman can't find fails the start, with the unit's
// journal. Running already is no error.
func (l *L) StartService(ctx context.Context, slug, svc string) error {
	m, _, err := l.load(ctx, slug)
	if err != nil {
		return err
	}
	s, err := aloneService(m, "start", svc)
	if err != nil {
		return err
	}
	ctr := containerOf(m, slug, s.ID)
	if _, err := os.Stat(filepath.Join(l.WS.Dirs.Quadlet, ctr+".container")); err != nil {
		return &UsageError{Msg: fmt.Sprintf("start: %s has no unit file in %s yet: railswitch up sets the worktree up first", svc, slug)}
	}
	if err := l.checkProxySubnet(ctx); err != nil {
		return err
	}
	if err := l.Preflight(ctx, m, slug); err != nil {
		return err
	}
	sd := l.systemd()
	unit := unitOf(m, slug, s.ID)
	st, err := sd.UnitState(ctx, unit)
	if err != nil {
		return err
	}
	if st.Active == "active" || st.Active == "activating" {
		fmt.Fprintf(l.Out, "%s runs already in %s\n", svc, slug)
		return nil
	}
	stale, err := l.unitStale(st, ctr, unithash.Key(m.Prefix))
	if err != nil {
		return err
	}
	if stale {
		if err := sd.DaemonReload(ctx); err != nil {
			return err
		}
	}
	if sd.Timeout, err = l.startTimeout([]string{ctr}); err != nil {
		return err
	}
	units := []string{unit}
	if slices.Contains(s.Networks, "proxy") { // as up does for the app
		proxyNet := strings.TrimSuffix(naming.ProxyNetworkUnit(m.Prefix), ".network") + "-network.service"
		units = append(units, proxyNet, traefikService)
		if err := sd.Start(ctx, proxyNet); err != nil {
			return l.startFailure(ctx, sd, slug, units, err)
		}
		if err := l.AttachTraefik(ctx); err != nil {
			return err
		}
	}
	if err := sd.Start(ctx, unit); err != nil {
		return l.startFailure(ctx, sd, slug, units, err)
	}
	fmt.Fprintf(l.Out, "started %s in %s\n", svc, slug)
	return nil
}

// StopService stops tool service svc of worktree slug alone (D248); the
// rest of the worktree keeps running. A stopped or never loaded unit is
// already stopped. up starts it again unless it is on demand.
func (l *L) StopService(ctx context.Context, slug, svc string) error {
	m, _, err := l.load(ctx, slug)
	if err != nil {
		return err
	}
	s, err := aloneService(m, "stop", svc)
	if err != nil {
		return err
	}
	if err := l.systemd().StopLoaded(ctx, unitOf(m, slug, s.ID)); err != nil {
		return err
	}
	fmt.Fprintf(l.Out, "stopped %s in %s\n", svc, slug)
	return nil
}
