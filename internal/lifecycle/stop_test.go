package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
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
