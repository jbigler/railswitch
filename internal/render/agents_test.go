package render

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/pack"
)

// noAgents turns the fixture's agents off.
func noAgents(p *config.Project) {
	p.Agents = nil
	delete(p.Secrets, "probe_key")
}

func TestAgentServices(t *testing.T) {
	m, in := filial(t, nil)
	var ids []string
	for _, s := range m.Agents() {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"agent-claude", "agent-probe"}) {
		t.Errorf("Agents() = %v", ids)
	}

	c := service(t, m, "agent-claude")
	if c.Role != RoleAgent || !c.OnDemand || !slices.Equal(c.Networks, []string{"dev", "proxy"}) ||
		!slices.Equal(c.Firewall, []string{"agent-claude"}) || c.FirewallMode != "enforce" {
		t.Errorf("agent-claude role %s on-demand %v networks %v firewall %v mode %q", c.Role, c.OnDemand, c.Networks, c.Firewall, c.FirewallMode)
	}
	if !c.Worktree || c.Workdir != "/app" || c.Unit.Memory != "4g" || c.Unit.PidsLimit != 4096 || !c.Unit.TTY || !c.DropsAllCaps() {
		t.Errorf("agent-claude worktree %v workdir %q unit %+v", c.Worktree, c.Workdir, c.Unit)
	}
	if c.Entrypoint != "/usr/local/bin/entrypoint-claude.sh" {
		t.Errorf("agent-claude entrypoint %q", c.Entrypoint)
	}
	if p := service(t, m, "agent-probe"); p.OnDemand || p.Role != RoleAgent {
		t.Errorf("agent-probe role %s on-demand %v", p.Role, p.OnDemand)
	}

	ws := m.Inputs.Workspace
	vols, err := in.VolumeSpecs(c)
	if err != nil {
		t.Fatal(err)
	}
	master := filepath.Join(ws, "worktrees", "master")
	for _, want := range []string{
		master + ":/app:z",
		master + ":" + master + ":z",
		filepath.Join(ws, ".railswitch", "status", "master") + ":/run/railswitch/status:rw,z",
		filepath.Join(ws, ".railswitch", "assets", "claude", "CLAUDE.md") + ":/opt/railswitch/agent/CLAUDE.md:ro,z",
		filepath.Join(ws, ".railswitch", "assets", "claude", "entrypoints", "entrypoint-claude.sh") + ":/usr/local/bin/entrypoint-claude.sh:ro,z",
		filepath.Join(ws, ".railswitch", "agent-home", "master", "claude") + ":/home/appuser:z",
		"filial-master-node-modules:/app/node_modules:U",
		"filial_gems_ruby3.3.6:/usr/local/bundle",
		"filial_claude_plugins_cache:/home/appuser/.claude/plugins/cache:U",
	} {
		if !slices.Contains(vols, want) {
			t.Errorf("agent-claude volumes lack %q:\n%s", want, strings.Join(vols, "\n"))
		}
	}

	_, units := renderUnits(t, fixtureDir, nil)
	var wants string
	for _, l := range unitLines(t, units, "filial-feat-rails.container") {
		if v, ok := strings.CutPrefix(l, "Wants="); ok {
			wants = v
		}
	}
	if w := strings.Fields(wants); slices.Contains(w, "filial-feat-agent-probe.service") || slices.Contains(w, "filial-feat-agent-claude.service") {
		t.Errorf("rails Wants=%s", wants)
	}
	if _, ok := units["filial-feat-agent-claude.container"]; ok {
		t.Error("an on-demand agent has a unit")
	}
	hasLine(t, units, "filial-feat-agent-probe.container", "PodmanArgs=--hosts-file=none --cpus=4 --tty --interactive")
}

// D55: an agent's firewall is enforced whatever [firewall] mode says; the
// other services keep the project mode.
func TestAgentAnnotations(t *testing.T) {
	logMode := func(p *config.Project) { p.Firewall.Mode = "log" }
	_, units := renderUnits(t, fixtureDir, logMode)
	hasLine(t, units, "filial-master-agent-probe.container", "Annotation=filial.firewall=agent-probe")
	hasLine(t, units, "filial-master-agent-probe.container", "Annotation=filial.firewall.mode=enforce")
	hasLine(t, units, "filial-master-nvim.container", "Annotation=filial.firewall.mode=log")

	// The on-demand agent's transient container gets the same annotations.
	m, in := filial(t, logMode)
	if ann := in.FirewallAnnotations(service(t, m, "agent-claude"), []string{"filial-master-dev"}); !slices.Contains(ann, "filial.firewall.mode=enforce") {
		t.Errorf("agent-claude annotations %v", ann)
	}
}

// C11: a service that mounts the base .git writable also mounts the worktree
// at its own host path.
func TestWorktreeHostPath(t *testing.T) {
	ws, units := renderUnits(t, fixtureDir, nil)
	feat := filepath.Join(ws, "worktrees", "feat")
	line := "Volume=" + feat + ":" + feat + ":z"
	hasLine(t, units, "filial-feat-nvim.container", line)
	hasLine(t, units, "filial-feat-agent-probe.container", line)
	if slices.Contains(unitLines(t, units, "filial-feat-rails.container"), line) {
		t.Errorf("rails mounts the worktree at its host path")
	}
}

func TestAgentEnv(t *testing.T) {
	_, in := filial(t, nil)
	if e, _ := envVar(in, "agent-claude", "RAILSWITCH_STATUS_FILE"); e.Value != "/run/railswitch/status/claude.json" {
		t.Errorf("agent-claude RAILSWITCH_STATUS_FILE = %+v", e)
	}
	if e, _ := envVar(in, "agent-probe", "RAILSWITCH_AGENT"); e.Value != "probe" {
		t.Errorf("agent-probe RAILSWITCH_AGENT = %+v", e)
	}
	if e, _ := envVar(in, "agent-claude", "DISABLE_AUTOUPDATER"); e.Value != "1" {
		t.Errorf("agent-claude DISABLE_AUTOUPDATER (package [env]) = %+v", e)
	}
	for _, svc := range []string{"agent-claude", "agent-probe"} {
		if e, _ := envVar(in, svc, "BROWSER_CDP_URL"); e.Value != "http://browser:9223" || e.Layer != LayerOption {
			t.Errorf("%s BROWSER_CDP_URL = %+v", svc, e)
		}
		if _, ok := envVar(in, svc, "DATABASE_URL"); !ok {
			t.Errorf("%s has no DATABASE_URL", svc)
		}
	}
	for _, svc := range []string{"rails", "nvim", "deps"} {
		if e, ok := envVar(in, svc, "BROWSER_CDP_URL"); ok {
			t.Errorf("%s gets BROWSER_CDP_URL = %+v", svc, e)
		}
	}

	// [agents.<n>] env is layer project: it beats the package's [env].
	_, in = filial(t, func(p *config.Project) {
		a := p.Agents["claude"]
		a.Env = map[string]string{"DISABLE_AUTOUPDATER": "0"}
		p.Agents["claude"] = a
	})
	if e, _ := envVar(in, "agent-claude", "DISABLE_AUTOUPDATER"); e.Value != "0" || e.Layer != LayerProject {
		t.Errorf("agent-claude DISABLE_AUTOUPDATER with [agents.claude] env = %+v", e)
	}
}

func TestAgentSecretsScoped(t *testing.T) {
	_, in := filial(t, nil)
	if a := strings.Join(in.SecretArgs("agent-probe"), " "); !strings.Contains(a, "filial_probe_key") {
		t.Errorf("agent-probe secrets = %q", a)
	}
	if a := strings.Join(in.SecretArgs("agent-claude"), " "); strings.Contains(a, "filial_probe_key") {
		t.Errorf("agent-claude secrets = %q", a)
	}
}

func TestAgentNames(t *testing.T) {
	m, _ := filial(t, nil)
	n, err := m.NamesFor("feat")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(n.Units, "filial-feat-agent-probe.service") || slices.Contains(n.Units, "filial-feat-agent-claude.service") {
		t.Errorf("Units = %v", n.Units)
	}
	for _, c := range []string{"filial-feat-agent-claude", "filial-feat-agent-probe"} {
		if !slices.Contains(n.Containers, c) {
			t.Errorf("Containers lack %s: %v", c, n.Containers)
		}
	}
	for _, v := range n.Volumes {
		if strings.HasSuffix(v, "-home") {
			t.Errorf("Volumes has an agent home volume %s: %v", v, n.Volumes)
		}
	}
}

// An agent's home is a per-worktree bind dir, outside nvim's home (an
// agent's login must not be visible to nvim).
func TestPlanAgentHomes(t *testing.T) {
	p, _, _ := filialPlan(t)
	for _, want := range []string{".railswitch/home/feat", ".railswitch/agent-home/feat/claude", ".railswitch/agent-home/feat/probe", ".railswitch/agent-home/master/claude"} {
		if !slices.Contains(p.Homes, want) {
			t.Errorf("Homes = %v; want %s", p.Homes, want)
		}
	}
}

// The runtime creates a missing mount point's parents as container root,
// which appuser then can't write: the plan pre-creates every mount target
// under a bind-mounted home.
func TestPlanHomeSubdirs(t *testing.T) {
	p, _, _ := filialPlan(t)
	for _, want := range []string{
		".railswitch/agent-home/feat/claude/.claude/plugins/cache",
		".railswitch/agent-home/feat/claude/.claude/plugins/marketplaces",
		".railswitch/agent-home/feat/claude/.npm",
		".railswitch/home/feat/.config/nvim",
		".railswitch/home/feat/.local/share/nvim",
		".railswitch/home/feat/.npm-global",
		".railswitch/home/feat/.npm",
	} {
		if !slices.Contains(p.HomeDirs, want) {
			t.Errorf("HomeDirs lack %s:\n%s", want, strings.Join(p.HomeDirs, "\n"))
		}
	}
	for _, d := range p.HomeDirs {
		if strings.Contains(d, "node_modules") || strings.Contains(d, "bundle") || strings.HasSuffix(d, "/claude") || strings.HasSuffix(d, "/feat") {
			t.Errorf("HomeDirs has %s: not a mount point under a home", d)
		}
	}
}

func TestApplyCreatesHomeSubdirs(t *testing.T) {
	p, ws, qdir := filialPlan(t)
	mustApply(t, p, ws, qdir, false)
	for _, rel := range []string{".railswitch/agent-home/feat/claude", ".railswitch/home/feat"} {
		if fi, err := os.Stat(filepath.Join(ws, filepath.FromSlash(rel))); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v; want a 0700 dir", rel, fi, err)
		}
	}
	for _, rel := range []string{".railswitch/agent-home/feat/claude/.claude/plugins/cache", ".railswitch/home/feat/.local/share/nvim"} {
		if fi, err := os.Stat(filepath.Join(ws, filepath.FromSlash(rel))); err != nil || !fi.IsDir() {
			t.Errorf("%s: %v %v; want a dir", rel, fi, err)
		}
	}
	// A new agent home asks for the project's default (D135); nvim's doesn't.
	request := filepath.Join(ws, ".railswitch", "agent-home", "feat", "claude", pack.AgentDefaultRequest)
	if !fileExists(t, request) || fileExists(t, filepath.Join(ws, ".railswitch", "home", "feat", pack.AgentDefaultRequest)) {
		t.Errorf("default request: agent home %v", fileExists(t, request))
	}
	if err := os.Remove(request); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(ws, ".railswitch", "agent-home", "feat", "claude", ".claude", "settings.json")
	writeFile(t, kept, "{}\n")
	mustApply(t, p, ws, qdir, false)
	if !fileExists(t, kept) {
		t.Error("a second Apply removed a file in the agent home")
	}
	if fileExists(t, request) {
		t.Error("an existing home was asked to take the default again")
	}
}

func TestPlanStatusDirs(t *testing.T) {
	p, ws, qdir := filialPlan(t)
	want := []string{".railswitch/status/master", ".railswitch/notes-inbox/master", ".railswitch/attachments/master", ".railswitch/status/feat", ".railswitch/notes-inbox/feat", ".railswitch/attachments/feat", "notes", "git", ".railswitch/agent-default/claude", ".railswitch/agent-memory/probe",
		".railswitch/status/orchestrator", ".railswitch/notes-inbox/orchestrator", ".railswitch/attachments/orchestrator"}
	if !slices.Equal(p.StatusDirs, want) {
		t.Errorf("StatusDirs = %v; want %v", p.StatusDirs, want)
	}
	mustApply(t, p, ws, qdir, false)
	for _, rel := range want {
		fi, err := os.Stat(filepath.Join(ws, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v; want a 0700 dir", rel, fi.Mode())
		}
	}

	p, err := mustBuild(t, fixtureInputs(t, fixtureWS(t), noAgents)).Plan()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.StatusDirs, []string{"git"}) { // D164: the project's git config, for every stack
		t.Errorf("StatusDirs without agents = %v", p.StatusDirs)
	}
}

// D62: up never starts an agent, so no app unit wants one; a service
// agent's unit still exists for `railswitch agent` to start.
func TestServiceAgentNotWanted(t *testing.T) {
	_, units := renderUnits(t, fixtureDir, nil)
	for name := range units {
		for _, l := range unitLines(t, units, name) {
			if v, ok := strings.CutPrefix(l, "Wants="); ok && strings.Contains(v, "-agent-") {
				t.Errorf("%s Wants=%s", name, v)
			}
		}
	}
	if _, ok := units["filial-feat-agent-probe.container"]; !ok {
		t.Error("no filial-feat-agent-probe.container")
	}
}

// TestAgentDefaultMount: an agent with [config] paths sees the project's
// default for it read-only; one without doesn't.
func TestAgentDefaultMount(t *testing.T) {
	m := mustBuild(t, fixtureInputs(t, fixtureWS(t), nil))
	want := Mount{Source: "{agent.default}/claude", Target: pack.AgentDefaultMount, Options: "ro,z"}
	for _, s := range m.Services {
		has := slices.Contains(s.Mounts, want)
		if has != (s.ID == "agent-claude") {
			t.Errorf("%s mounts the default: %v", s.ID, has)
		}
	}
	in, err := m.Instance(m.Inputs.Worktrees[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := in.Values["agent.default"]; got != filepath.Join(m.Inputs.Workspace, ".railswitch", "agent-default") {
		t.Errorf("agent.default = %q", got)
	}
}

// TestAgentMemoryMount: every worktree's agent with a [memory] path mounts
// the project's one memory folder for it there, writable; other services
// don't (D136).
func TestAgentMemoryMount(t *testing.T) {
	m := mustBuild(t, fixtureInputs(t, fixtureWS(t), nil))
	want := Mount{Source: "{agent.memory}/probe", Target: "/home/appuser/.probe-memory", Options: "z"}
	for _, s := range m.Services {
		has := slices.Contains(s.Mounts, want)
		if has != (s.ID == "agent-probe") {
			t.Errorf("%s mounts the memory folder: %v", s.ID, has)
		}
	}
	for _, wt := range m.Inputs.Worktrees {
		in, err := m.Instance(wt)
		if err != nil {
			t.Fatal(err)
		}
		if got := in.Values["agent.memory"]; got != filepath.Join(m.Inputs.Workspace, ".railswitch", "agent-memory") {
			t.Errorf("%s: agent.memory = %q", wt.Slug, got)
		}
	}
}

// TestDNSFilterOwnHosts (D202): a filtered container on the proxy network
// names its /etc/hosts entries to the hook, so the filter answers them.
func TestDNSFilterOwnHosts(t *testing.T) {
	m, _ := filial(t, func(p *config.Project) { p.Firewall.Mode = "enforce" })
	m.Inputs.Host.DNSFilter = true
	units, err := Quadlet(m)
	if err != nil {
		t.Fatal(err)
	}
	rails := string(units["filial-feat-rails.container"])
	var hosts []string
	for _, l := range strings.Split(rails, "\n") {
		if h, ok := strings.CutPrefix(l, "AddHost="); ok {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 || !strings.Contains(strings.Join(hosts, ","), "feat.filial.localhost:") {
		t.Fatalf("AddHost lines = %q", hosts)
	}
	hasLine(t, units, "filial-feat-rails.container", "Annotation=filial.firewall.hosts="+strings.Join(hosts, ","))
	m.Inputs.Host.DNSFilter = false
	if units, err = Quadlet(m); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(units["filial-feat-rails.container"]), "firewall.hosts") {
		t.Error("no filter, but the unit names hosts for it")
	}
}

// TestDNSFilterUnits (D182): on a host with dnsmasq, an enforce-mode
// firewalled container resolves at 127.0.0.1 and asks the hook for the
// filter; a log-mode one doesn't; without dnsmasq, none does.
func TestDNSFilterUnits(t *testing.T) {
	m, _ := filial(t, func(p *config.Project) { p.Firewall.Mode = "log" })
	m.Inputs.Host.DNSFilter = true
	units, err := Quadlet(m)
	if err != nil {
		t.Fatal(err)
	}
	agent := "filial-feat-agent-probe.container" // agents are always enforce
	hasLine(t, units, agent, "Volume="+ResolvConfMount(m.Inputs.Workspace))
	hasLine(t, units, agent, "Annotation=filial.firewall.dns=filter")
	if rails := string(units["filial-feat-rails.container"]); strings.Contains(rails, "resolv.conf") || strings.Contains(rails, "firewall.dns") {
		t.Errorf("a log-mode app resolves through the filter:\n%s", rails)
	}
	m.Inputs.Host.DNSFilter = false
	if units, err = Quadlet(m); err != nil {
		t.Fatal(err)
	}
	if a := string(units[agent]); strings.Contains(a, "resolv.conf") || strings.Contains(a, "firewall.dns") {
		t.Errorf("no dnsmasq, yet the agent resolves through the filter:\n%s", a)
	}
}
