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
	if Startable(s) {
		return "railswitch start " + s.ID
	}
	return "railswitch up"
}

// Startable reports whether railswitch start and stop take service s
// alone (D248): a tool, the app, a worker or a data service. Not deps, a
// oneshot that runs before the app and isn't running afterwards
// (railswitch deps reruns it), and not an agent (railswitch agent, agent
// stop).
func Startable(s *render.Service) bool {
	switch s.Role {
	case render.RoleTool, render.RoleApp, render.RoleWorker, render.RoleData:
		return true
	}
	return false
}

// RequiredBy are the services of m whose units Require= service id, so
// stopping it stops them too (the app and workers need deps and the data
// services, D23).
func RequiredBy(m *render.Model, id string) []string {
	var out []string
	for _, s := range m.Services {
		if slices.Contains(s.Requires, id) {
			out = append(out, s.ID)
		}
	}
	return out
}

// aloneService is service svc of m when it is Startable.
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
	case !Startable(s):
		return nil, &UsageError{Msg: fmt.Sprintf("%s: %s runs once before the app and isn't running afterwards: railswitch deps -- <command> runs in it, and the app's next start runs it again", verb, svc)}
	}
	return s, nil
}

// missingVolumes are the per-worktree volumes of services ids that don't
// exist yet: up creates them, seeding one from db-dumps/ and restoring
// the database's dumps (D18, D122), which a lone start must not skip.
func (l *L) missingVolumes(ctx context.Context, m *render.Model, in *render.Instance, ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		s, err := service(m, id)
		if err != nil {
			return nil, err
		}
		for _, v := range s.Volumes {
			if v.Cache || v.Shared {
				continue
			}
			name, err := in.VolumeName(s.ID, v)
			if err != nil {
				return nil, err
			}
			ok, err := l.podman().VolumeExists(ctx, name)
			if err != nil {
				return nil, err
			}
			if !ok {
				out = append(out, name)
			}
		}
	}
	return out, nil
}

// StartService starts service svc of worktree slug alone (`systemctl
// --user start` of its unit), whether the rest of the worktree runs or
// not (D248): an on-demand browser, or the app again after stop rails.
// Starting the app or a worker also starts what it Requires= (deps, the
// data services), as up does; a worker beside a running app starts alone
// (up's StartOnly), so deps doesn't rerun under the live app.
//
// It runs what up runs before a unit of the worktree starts: the proxy
// subnet check and Preflight (the firewall's hook descriptor, secrets,
// mount sources, the worktree's directory); a unit older than its
// rendered file is reloaded first (D241); a routed one (the app, the
// browser's VNC) gets the project's proxy network and Traefik on it. It
// neither renders, pulls nor builds, and it never creates a worktree's
// own volume (up seeds and restores those): with no rendered unit file
// or a volume missing, it says to run up. An image podman can't find
// fails the start, with the unit's journal. Running already is no error.
func (l *L) StartService(ctx context.Context, slug, svc string) error {
	m, in, err := l.load(ctx, slug)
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
	if missing, err := l.missingVolumes(ctx, m, in, append([]string{s.ID}, s.Requires...)); err != nil {
		return err
	} else if len(missing) > 0 {
		return &UsageError{Msg: fmt.Sprintf("start: %s in %s has no volume %s yet: railswitch up creates it (seeding and restoring dumps first)", svc, slug, strings.Join(missing, ", "))}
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
	ctrs := []string{ctr}
	for _, id := range s.Requires {
		ctrs = append(ctrs, containerOf(m, slug, id))
	}
	if sd.Timeout, err = l.startTimeout(ctrs); err != nil {
		return err
	}
	start := sd.Start
	if s.Role == render.RoleWorker { // beside a running app: alone, as up starts it
		app, err := sd.UnitState(ctx, unitOf(m, slug, m.Services[0].ID))
		if err != nil {
			return err
		}
		if app.Active == "active" {
			start = sd.StartOnly
		}
	}
	units := []string{unit}
	for _, id := range s.Requires {
		units = append(units, unitOf(m, slug, id))
	}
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
	if err := start(ctx, unit); err != nil {
		return l.startFailure(ctx, sd, slug, units, err)
	}
	fmt.Fprintf(l.Out, "started %s in %s\n", svc, slug)
	return nil
}

// StopService stops service svc of worktree slug alone (D248); the rest
// of the worktree keeps running, except what Requires= it: stopping a
// data service stops the app and workers too, which systemd does and this
// says. A stopped or never loaded unit is already stopped. up starts it
// again unless it is an on-demand tool.
func (l *L) StopService(ctx context.Context, slug, svc string) error {
	m, _, err := l.load(ctx, slug)
	if err != nil {
		return err
	}
	s, err := aloneService(m, "stop", svc)
	if err != nil {
		return err
	}
	sd := l.systemd()
	var with []string // what runs now and stops with it
	for _, id := range RequiredBy(m, s.ID) {
		st, err := sd.UnitState(ctx, unitOf(m, slug, id))
		if err != nil {
			return err
		}
		if st.Active == "active" || st.Active == "activating" {
			with = append(with, id)
		}
	}
	if err := sd.StopLoaded(ctx, unitOf(m, slug, s.ID)); err != nil {
		return err
	}
	if len(with) > 0 {
		fmt.Fprintf(l.Out, "stopped %s in %s, and %s, which need it\n", svc, slug, strings.Join(with, ", "))
	} else {
		fmt.Fprintf(l.Out, "stopped %s in %s\n", svc, slug)
	}
	return nil
}
