package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/unithash"
)

// TestRestartService: a running service's unit alone is restarted, a
// service agent's too (D148); a stopped one, an on-demand agent, a
// oneshot or an unknown name is refused and nothing restarts.
func TestRestartService(t *testing.T) {
	e := setup(t)
	unit := "filial-feat-db.service"
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", unit)
	if err := e.l.RestartService(ctx, "feat", "db"); err != nil {
		t.Fatal(err)
	}
	calls := e.calls()
	if n := count(calls, "systemctl --user restart "+unit); n != 1 {
		t.Fatalf("restarts of %s: %d\n%s", unit, n, dump(calls))
	}
	if n := count(calls, "systemctl --user restart"); n != 1 {
		t.Errorf("other units restarted:\n%s", dump(calls))
	}

	e = setup(t)
	agent := "filial-feat-agent-probe.service"
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", agent)
	if err := e.l.RestartService(ctx, "feat", "agent-probe"); err != nil {
		t.Fatalf("a service agent: %v", err)
	}
	if n := count(e.calls(), "systemctl --user restart "+agent); n != 1 {
		t.Errorf("restarts of %s: %d", agent, n)
	}
	var u *UsageError
	if err := e.l.RestartService(ctx, "feat", "agent-claude"); !errors.As(err, &u) { // on-demand: no unit
		t.Errorf("an on-demand agent: %v; want a usage error", err)
	}

	e = setup(t)
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=inactive\n", unit)
	for _, svc := range []string{"db", "deps", "agent-claude", "nope", ""} {
		var u *UsageError
		if err := e.l.RestartService(ctx, "feat", svc); !errors.As(err, &u) {
			t.Errorf("%q: %v; want a usage error", svc, err)
		}
	}
	if n := count(e.calls(), "systemctl --user restart"); n != 0 {
		t.Errorf("%d restarts after refusals", n)
	}
}

// TestRestartServiceReloadsStale (D241): a unit older than its rendered
// file (a secret edit or rm since the last up) is reloaded before the
// restart, so it runs the new one; a current one is restarted alone.
func TestRestartServiceReloadsStale(t *testing.T) {
	e := setup(t)
	if err := e.l.Up(ctx, "feat"); err != nil { // renders the units
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(e.l.WS.Dirs.Quadlet, "filial-feat-db.container"))
	if err != nil {
		t.Fatal(err)
	}
	rendered := unithash.Read(data, unithash.Key("filial"))
	if rendered == "" {
		t.Fatal("the rendered unit has no hash")
	}
	for _, c := range []struct {
		name, hash string
		reloads    int
	}{{"stale", "000000000000", 1}, {"current", rendered, 0}} {
		e.reset()
		unit := "filial-feat-db.service"
		e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\nExecStart={ path=/usr/bin/podman ; argv[]=/usr/bin/podman run --label filial.unit-hash="+c.hash+" x ; }\n", unit)
		if err := e.l.RestartService(ctx, "feat", "db"); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		calls := e.calls()
		if n := count(calls, "systemctl --user daemon-reload"); n != c.reloads {
			t.Errorf("%s: %d daemon-reloads, want %d:\n%s", c.name, n, c.reloads, dump(calls))
		}
		if n := count(calls, "systemctl --user restart "+unit); n != 1 {
			t.Errorf("%s: %d restarts:\n%s", c.name, n, dump(calls))
		}
	}
}

// onDemandBrowser sets the fixture's browser to start on demand (D248).
func onDemandBrowser(s string) string { return s + "\n[services.browser]\nstart = \"on-demand\"\n" }

// TestUpLeavesOnDemandTool (D248): up starts every tool but an on-demand
// one, and the app's unit no longer wants it; it keeps its unit.
func TestUpLeavesOnDemandTool(t *testing.T) {
	e := setup(t)
	e.editProject(t, onDemandBrowser)
	if err := e.l.Up(ctx, "feat"); err != nil {
		t.Fatal(err)
	}
	browser := "filial-feat-browser.service"
	for _, c := range e.calls() {
		if j := joined(c); strings.HasPrefix(j, "systemctl --user start") && slices.Contains(c, browser) {
			t.Errorf("up started the on-demand browser: %s", j)
		}
	}
	if n := count(e.calls(), "systemctl --user start"); n == 0 {
		t.Fatalf("up started nothing:\n%s", dump(e.calls()))
	}
	dir := e.l.WS.Dirs.Quadlet
	if _, err := os.Stat(filepath.Join(dir, "filial-feat-browser.container")); err != nil {
		t.Errorf("the on-demand browser has no unit: %v", err)
	}
	app, err := os.ReadFile(filepath.Join(dir, "filial-feat-rails.container"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(app), browser) {
		t.Errorf("the app still wants the on-demand browser:\n%s", app)
	}
	if !strings.Contains(string(app), "filial-feat-nvim.service") {
		t.Errorf("the app no longer wants nvim (up's tool):\n%s", app)
	}
}

// TestStartStopService (D248): a tool starts and stops alone; a running
// one is left alone; one never set up is told to run up; deps, agents
// and unknown names are refused and nothing starts or stops.
func TestStartStopService(t *testing.T) {
	e := setup(t)
	e.editProject(t, onDemandBrowser)
	if err := e.l.Up(ctx, "feat"); err != nil { // renders the units
		t.Fatal(err)
	}
	unit := "filial-feat-browser.service"

	e.reset()
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=inactive\n", unit)
	if err := e.l.StartService(ctx, "feat", "browser"); err != nil {
		t.Fatal(err)
	}
	calls := e.calls()
	if n := count(calls, "systemctl --user start "+unit); n != 1 {
		t.Fatalf("starts of %s: %d\n%s", unit, n, dump(calls))
	}
	// The browser is routed (VNC): the project's proxy network starts
	// first, as up starts it for the app, and nothing else.
	if n := count(calls, "systemctl --user start filial-proxy-network.service"); n != 1 {
		t.Errorf("proxy network starts: %d\n%s", n, dump(calls))
	}
	if n := count(calls, "systemctl --user start"); n != 2 {
		t.Errorf("other units started:\n%s", dump(calls))
	}

	e.reset()
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", unit)
	if err := e.l.StartService(ctx, "feat", "browser"); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user start"); n != 0 {
		t.Errorf("a running browser started again:\n%s", dump(e.calls()))
	}

	e.reset()
	e.units("LoadState=not-found\nNeedDaemonReload=no\nActiveState=inactive\n", unit)
	if err := e.l.StartService(ctx, "feat", "browser"); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user daemon-reload"); n != 1 {
		t.Errorf("a unit not loaded yet: %d daemon-reloads, want 1:\n%s", n, dump(e.calls()))
	}

	e.reset()
	if err := e.l.StopService(ctx, "feat", "browser"); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user stop "+unit); n != 1 {
		t.Errorf("stops of %s: %d\n%s", unit, n, dump(e.calls()))
	}

	e.reset()
	var u *UsageError
	for _, svc := range []string{"deps", "agent-claude", "agent-probe", "nope", ""} {
		if err := e.l.StartService(ctx, "feat", svc); !errors.As(err, &u) {
			t.Errorf("start %q: %v; want a usage error", svc, err)
		}
		if err := e.l.StopService(ctx, "feat", svc); !errors.As(err, &u) {
			t.Errorf("stop %q: %v; want a usage error", svc, err)
		}
	}
	if n := count(e.calls(), "systemctl --user st"); n != 0 {
		t.Errorf("units started or stopped after refusals:\n%s", dump(e.calls()))
	}

	f := setup(t) // never rendered: no unit file
	if err := f.l.StartService(ctx, "feat", "browser"); !errors.As(err, &u) || !strings.Contains(err.Error(), "railswitch up") {
		t.Errorf("never set up: %v; want a usage error naming up", err)
	}

	// Rendered but never up (wt add, railswitch render, a failed up): the
	// unit file is there, so it starts; podman pulls a missing image.
	g := setup(t)
	g.editProject(t, onDemandBrowser)
	g.render(t)
	g.reset()
	g.units("LoadState=not-found\nNeedDaemonReload=no\nActiveState=inactive\n", unit)
	if err := g.l.StartService(ctx, "feat", "browser"); err != nil {
		t.Fatalf("rendered, never up: %v", err)
	}
	if n := count(g.calls(), "systemctl --user start "+unit); n != 1 {
		t.Errorf("rendered, never up: starts of %s: %d\n%s", unit, n, dump(g.calls()))
	}
}

// TestStartStopStack (D248): the app and a data service start and stop
// alone too. Stopping the database says what stops with it (the app
// Requires= it); starting the app waits for up while a volume it needs
// is missing, since up seeds and restores new volumes.
func TestStartStopStack(t *testing.T) {
	e := setup(t)
	if err := e.l.Up(ctx, "feat"); err != nil {
		t.Fatal(err)
	}
	app, db := "filial-feat-rails.service", "filial-feat-db.service"

	e.reset()
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=active\n", app)
	e.out.Reset()
	if err := e.l.StopService(ctx, "feat", "db"); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user stop "+db); n != 1 {
		t.Errorf("stops of %s: %d\n%s", db, n, dump(e.calls()))
	}
	if got := e.out.String(); !strings.Contains(got, "stopped db in feat, and rails, which need it") {
		t.Errorf("stop db said %q", got)
	}

	e.reset()
	e.units("LoadState=loaded\nNeedDaemonReload=no\nActiveState=inactive\n", app)
	if err := e.l.StartService(ctx, "feat", "rails"); err != nil {
		t.Fatal(err)
	}
	if n := count(e.calls(), "systemctl --user start "+app); n != 1 {
		t.Errorf("starts of %s: %d\n%s", app, n, dump(e.calls()))
	}

	e.reset()
	e.missing("podman", "volume", "exists", "filial-feat-db-data-pg17")
	var u *UsageError
	if err := e.l.StartService(ctx, "feat", "rails"); !errors.As(err, &u) || !strings.Contains(err.Error(), "railswitch up creates it") {
		t.Errorf("rails with no database volume: %v; want a usage error naming up", err)
	}
	if err := e.l.StartService(ctx, "feat", "db"); !errors.As(err, &u) {
		t.Errorf("db with no volume: %v; want a usage error", err)
	}
	if n := count(e.calls(), "systemctl --user start"); n != 0 {
		t.Errorf("started with a volume missing:\n%s", dump(e.calls()))
	}
}
