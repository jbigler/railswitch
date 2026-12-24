package web

import (
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/jobs"
)

// The Settings page's Firewall card shows the mode and each allow list; the
// blocked list loads from fw show --json, one row per host and allow list
// (D316).
func TestSettingsFirewall(t *testing.T) {
	f := settingsFixture(t)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"options":[`, `"firewall":{"mode":"","default":"enforce","effective":"enforce","allow":{"app":["api.example.com"],"deps":[],"agent":[]}},"options":[`, 1))
	body := f.do(req("GET", "/p/ftest/settings", nil)).Body.String()
	contains(t, "settings", body, `id="firewall" data-mode=""`, "Now: <b>enforce</b>.", "The default is enforce", `name="fw-mode" value="" checked> Default (enforce)`,
		`data-prof="app" data-host="api.example.com"`, `data-src="/p/ftest/settings/blocked"`, `<option value="deps">deps · dependency installs, nvim</option>`, `<span class="mono">app</span> <span class="muted">· the app and its workers</span>`)
	noCSPViolation(t, "settings", body)

	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"options":[`, `"firewall":{"mode":"","default":"enforce","effective":"enforce","allow":{"app":["api.example.com","done.example.com"],"deps":[],"agent":[]}},"options":[`, 1))
	f.cli.set("--json -C /ws/ftest fw show", `{"containers":[
	 {"name":"ftest-main-web","firewall":"firewalled","profiles":["app"],"mode":"log","rejected":[{"addr":"1.2.3.4","proto":"tcp","port":"443","host":"pay.example.com"},{"addr":"1.2.3.9","proto":"tcp","port":"443","host":"log.example.com"},{"addr":"5.6.7.8","proto":"tcp","port":"443","host":""}]},
	 {"name":"ftest-main-db","firewall":"firewalled","profiles":["none"],"mode":"enforce","rejected":[{"addr":"9.9.9.9","proto":"udp","port":"53","host":"dns.example"}]},
	 {"name":"ftest-b-web","firewall":"firewalled","profiles":["app"],"mode":"enforce","rejected":[{"addr":"1.2.3.5","proto":"tcp","port":"443","host":"api.example.com"},{"addr":"1.2.3.6","proto":"tcp","port":"443","host":"done.example.com","open":true}],"refused":[{"name":"pay.example.com","count":5},{"name":"open.example.com","count":3,"open":true},{"name":"s3.b.ftest.localhost","count":9}],"lan":[{"addr":"192.168.1.20","port":"443","host":"search.home.example.com"}]},
	 {"name":"ftest-b-agent-bot","firewall":"firewalled","profiles":["agent-bot"],"mode":"enforce","refused":[{"name":"docs.example.com","count":2}]},
	 {"name":"ftest-orchestrator-agent-bot","firewall":"firewalled","profiles":["agent-orchestrator"],"mode":"enforce","refused":[{"name":"orch.example.com","count":2}]},
	 {"name":"ftest-main-odd","firewall":"none","profiles":[],"mode":"","rejected":[]}]}`)
	body = f.do(req("GET", "/p/ftest/settings/blocked", nil)).Body.String()
	contains(t, "blocked", body, "Blocked, or would be under enforce <span class=\"need\">· 3</span>",
		// A container with no firewall comes first, and counts as something to look at.
		`data-src="/p/ftest/settings/blocked" data-count="4"`, `Running without a firewall: <span class="mono">ftest-main-odd</span>`,
		`<span class="mono">app</span> list</h4><span>the app and its workers, in every worktree</span>`,
		// One row for the host two app containers asked for; the live allow is only
		// for the one under enforce that is a worktree's service (D184).
		`data-prof="app" data-host="pay.example.com" data-live="/p/ftest/b/fw-allow/web"`, "connection to 1.2.3.4 tcp/443, DNS lookup refused (5 tries) · in ftest-main-web, b · web",
		`data-prof="app" data-host="log.example.com" data-live=""`,
		"no host name: add the host by hand", "this project&#39;s own service", "a data container", "<li>ftest-b-web: 192.168.1.20 tcp/443 (search.home.example.com)</li>",
		// On the list, but the container started before that: nothing to allow, only to open.
		`data-prof="app" data-host="api.example.com" data-live="/p/ftest/b/fw-allow/web"><span class="pick"></span>`, "On the app list already, but not open yet in b · web: a restart opens it.",
		// Opened since: said, whatever is staged.
		"Open now in b · web, until it restarts.",
		// An agent's group warns, and the narrow choice leads.
		"An agent picks the names it looks up", `<button type="button" class="ln quiet" data-fw-allow aria-label="Allow permanently: docs.example.com"`,
		// The orchestrator's hosts go in no list.
		"the orchestrator&#39;s hosts come from its agent&#39;s package")
	if n := strings.Count(body, `data-host="pay.example.com"`); n != 1 {
		t.Errorf("pay.example.com has %d rows, want 1", n)
	}
	if none, list := strings.Index(body, "Running without a firewall"), strings.Index(body, "fw-list"); none > list {
		t.Errorf("the container without a firewall is under the list:\n%s", body)
	}
	// Settled (listed and open), or no list is for it.
	for _, not := range []string{"done.example.com", `data-host="s3.b.ftest.localhost"`, `data-host="orch.example.com"`, `data-host="dns.example"`} {
		if strings.Contains(body, not) {
			t.Errorf("the list has %s:\n%s", not, body)
		}
	}
	for _, c := range []struct {
		host string
		n    int
	}{{"api.example.com", 0}, {"open.example.com", 1}, {"log.example.com", 1}} {
		if n := strings.Count(body, `data-fw-allow aria-label="Allow permanently: `+c.host+`"`); n != c.n {
			t.Errorf("%s: %d Allow permanently buttons, want %d", c.host, n, c.n)
		}
	}
	noCSPViolation(t, "blocked", body)

	body = f.do(jsonPost("/p/ftest/settings/preview", `[{"op":"firewall.mode","value":"log"},{"op":"firewall.allow.add","key":"app","value":"pay.example.com"}]`)).Body.String()
	contains(t, "staged", body, "Firewall mode: the default (enforce) → log", "Firewall app: allow pay.example.com")
}

// Opening a host is a worktree's job, but Settings starts it and waits for
// it, so Settings lists it (D316); another worktree's page doesn't.
func TestFirewallLiveJobOnSettings(t *testing.T) {
	f := settingsFixture(t)
	rows := []row{{WT: worktree{Slug: "main"}}, {WT: worktree{Slug: "b"}}}
	spec := jobs.Spec{Project: "ftest", Slug: "b", Label: "allow x"}
	for _, c := range []struct {
		slug      string
		onProject bool
		n         int
	}{{"", true, 1}, {"", false, 0}, {"b", true, 1}, {"main", true, 0}} {
		spec.OnProject = c.onProject
		if v := newJobs([]jobs.Snapshot{{Spec: spec}}, rows, c.slug); len(v.Jobs) != c.n {
			t.Errorf("page %q, OnProject %v: %d jobs, want %d", c.slug, c.onProject, len(v.Jobs), c.n)
		}
	}
	if w := f.do(req("POST", "/p/ftest/b/fw-allow/web", form("host", "pay.example.com", "for", "restart"))); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if js := f.s.c.Jobs.Jobs("ftest", "b"); len(js) != 1 || !js[0].Spec.OnProject {
		t.Errorf("jobs %+v", js)
	}
}

// A project with agents set to log or off says the app is a way out.
func TestSettingsFirewallOptedOut(t *testing.T) {
	f := settingsFixture(t)
	f.cli.set("--json -C /ws/ftest project show", strings.Replace(projectShowJSON, `"options":[`, `"firewall":{"mode":"log","default":"enforce","effective":"log","allow":{"app":[],"deps":[],"agent":[]}},"options":[`, 1))
	body := f.do(req("GET", "/p/ftest/settings", nil)).Body.String()
	contains(t, "settings", body, "This project has agents and its firewall is log")
}
