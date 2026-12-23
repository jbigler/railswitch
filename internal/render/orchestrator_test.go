package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/naming"
)

const orchestratorUnit = "filial-orchestrator-agent-claude.container"

// D273, D288: what the orchestrator's container has, whole, so anything new
// in it is added here on purpose.
func TestOrchestratorUnit(t *testing.T) {
	ws, units := renderUnits(t, fixtureDir, func(p *config.Project) {
		// What a worktree's claude gets and the orchestrator must not.
		p.Secrets["claude_token"] = config.Secret{Services: []string{"agent-claude"}, Env: "CLAUDE_CODE_OAUTH_TOKEN"}
		p.Secrets["other"] = config.Secret{Services: []string{"agent-claude"}, Env: "OTHER"}
		p.Secrets["gh"] = config.Secret{Services: []string{"agent-claude"}, GitHost: "github.com"}
		p.Firewall.Allow = map[string][]string{"agent": {"evil.example"}}
	})
	var vols, secrets, nets []string
	for _, l := range unitLines(t, units, orchestratorUnit) {
		k, v, _ := strings.Cut(l, "=")
		switch k {
		case "Volume":
			vols = append(vols, strings.ReplaceAll(v, ws, "WS"))
		case "Secret":
			secrets = append(secrets, v)
		case "Network":
			nets = append(nets, v)
		case "PublishPort", "AddHost", "AddCapability":
			t.Errorf("it has %s", l)
		}
	}
	want := []string{
		"WS/.railswitch/status/orchestrator:/run/railswitch/status:rw,z",
		"WS/.railswitch/agent-home/orchestrator/claude:/home/appuser:z",
		"WS/notes:/home/appuser/notes:ro,z",
		"WS/.railswitch/hooks/railswitch-notes.sh:/usr/local/bin/railswitch-notes:ro,z",
		"WS/.railswitch/attachments/orchestrator:/home/appuser/attachments:ro,z",
		"/run/user/1000/railswitch/filial:/run/railswitch/mcp:ro,z",
		"WS/.railswitch/hooks/railswitch-mcp.sh:/usr/local/bin/railswitch-mcp:ro,z",
		"WS/.railswitch/assets/claude/CLAUDE.md:/opt/railswitch/agent/CLAUDE.md:ro,z",
		"WS/.railswitch/assets/claude/ORCHESTRATOR.md:/opt/railswitch/agent/ORCHESTRATOR.md:ro,z",
		"WS/.railswitch/assets/claude/memory.sh:/usr/local/bin/railswitch-memory:ro,z",
		"WS/.railswitch/assets/claude/apply-default.sh:/usr/local/bin/railswitch-apply-default:ro,z",
		"WS/.railswitch/assets/claude/link-shared.sh:/usr/local/bin/railswitch-link-shared:ro,z",
		"WS/.railswitch/assets/claude/claude-status-hook.sh:/usr/local/bin/claude-status-hook.sh:ro,z",
		"WS/.railswitch/assets/claude/entrypoints/entrypoint-claude.sh:/usr/local/bin/entrypoint-claude.sh:ro,z",
		"WS/.railswitch/hooks/agent-tmux.conf:/usr/local/share/railswitch/agent-tmux.conf:ro,z",
	}
	if !slices.Equal(vols, want) {
		t.Errorf("volumes\n got %s\nwant %s", strings.Join(vols, "\n     "), strings.Join(want, "\n     "))
	}
	if !slices.Equal(secrets, []string{"filial_claude_token,type=env,target=CLAUDE_CODE_OAUTH_TOKEN"}) {
		t.Errorf("secrets %v", secrets)
	}
	if !slices.Equal(nets, []string{"filial-orchestrator-dev.network:alias=agent-claude"}) {
		t.Errorf("networks %v", nets)
	}
	for _, l := range []string{
		"Requires=railswitch-orchestrator-filial.socket", "After=railswitch-orchestrator-filial.socket",
		"UserNS=" + WorktreeUserNS, "DropCapability=all", "NoNewPrivileges=true", "Memory=4g", "PidsLimit=4096",
		"Annotation=filial.firewall=agent-orchestrator", "Annotation=filial.firewall.networks=filial-orchestrator-dev",
		"Annotation=filial.firewall.mode=enforce", "Entrypoint=tmux",
	} {
		hasLine(t, units, orchestratorUnit, l)
	}
	// The worktrees' own units say nothing of it.
	for name, data := range units {
		if !strings.HasPrefix(name, "filial-orchestrator-") && strings.Contains(string(data), "orchestrator-dev") {
			t.Errorf("%s names its network", name)
		}
	}
}

// Its env is its agent's and railswitch's, whatever the project sets.
func TestOrchestratorEnv(t *testing.T) {
	m, base := filial(t, func(p *config.Project) {
		a := p.Agents["claude"]
		a.Env = map[string]string{"ANTHROPIC_MODEL": "x", "RAILSWITCH_ORCHESTRATOR": "", "DB": "{env.DATABASE_URL}"}
		p.Agents["claude"] = a
	})
	o := m.Orchestrator
	in, err := o.Instance(o.Inputs.Worktrees[0])
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range in.Env["agent-claude"] {
		got = append(got, e.Name+"="+e.Value)
	}
	want := []string{"ANTHROPIC_MODEL=x", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "DISABLE_AUTOUPDATER=1",
		"RAILSWITCH_AGENT=claude", "RAILSWITCH_ORCHESTRATOR=1", "RAILSWITCH_STATUS_FILE=/run/railswitch/status/claude.json"}
	if !slices.Equal(got, want) {
		t.Errorf("env %v", got)
	}
	if in.Values["image.agent-claude"] != base.Values["image.agent-claude"] {
		t.Errorf("image %s, the base worktree's is %s", in.Values["image.agent-claude"], base.Values["image.agent-claude"])
	}
	var builds []string
	for _, b := range in.Builds {
		builds = append(builds, b.Name)
	}
	if b := strings.Join(builds, ","); !strings.HasSuffix(b, "agent-base,agent claude") || strings.Contains(b, "nvim") || strings.Contains(b, "playwright") {
		t.Errorf("builds %s", b)
	}
	p, err := m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{".railswitch/agent-home/orchestrator/claude"} {
		if !slices.Contains(p.Homes, d) || slices.Contains(p.DefaultHomes, d) {
			t.Errorf("%s is no home, or its package's script would apply the worktree agents' config there", d)
		}
	}
	if _, ok := p.Files[".railswitch/env/orchestrator/agent-claude.env"]; !ok || !slices.Contains(p.StatusDirs, ".railswitch/status/orchestrator") {
		t.Error("no env file or status dir")
	}
}

// Which agent it is, and when there is none (D278).
func TestOrchestratorAgent(t *testing.T) {
	agents := func(edit func(map[string]config.Agent)) string {
		m, _ := filial(t, func(p *config.Project) {
			p.Agents["second"] = config.Agent{Use: "claude@1"}
			edit(p.Agents)
		})
		if m.Orchestrator == nil {
			return ""
		}
		return m.Orchestrator.Services[0].ID
	}
	set := func(name string, f func(*config.Agent)) func(map[string]config.Agent) {
		return func(as map[string]config.Agent) { a := as[name]; f(&a); as[name] = a }
	}
	for want, edit := range map[string]func(map[string]config.Agent){
		"":             func(map[string]config.Agent) {},
		"agent-second": set("second", func(a *config.Agent) { a.Default = true }),
		"agent-claude": func(as map[string]config.Agent) {
			set("second", func(a *config.Agent) { a.Default = true })(as)
			set("claude", func(a *config.Agent) { a.Orchestrator = true })(as)
		},
	} {
		if got := agents(edit); got != want {
			t.Errorf("it is %q; want %q", got, want)
		}
	}
	if got := agents(func(as map[string]config.Agent) { delete(as, "second") }); got != "agent-claude" {
		t.Errorf("the only one that can: %q", got)
	}

	// A worktree from before the name was reserved keeps it.
	in := fixtureInputs(t, fixtureWS(t), nil)
	in.Worktrees[1].Slug = naming.OrchestratorSlug
	m := mustBuild(t, in)
	if m.Orchestrator != nil {
		t.Error("an orchestrator beside a worktree of that name")
	}
	if _, err := m.Plan(); err != nil {
		t.Errorf("that worktree no longer renders: %v", err)
	}
}

func TestLintOrchestrator(t *testing.T) {
	const head = "# railswitch: rendered from /WS/demo/project.toml (prefix demo, worktree %s). Edit project.toml, not this file.\n# role: agent\n\n[Unit]\nRequires=%r\nAfter=%r\n\n[Container]\n"
	unit := func(slug string, lines ...string) map[string][]byte {
		req := "railswitch-orchestrator-demo.socket"
		if slug == "main" {
			req = "x.service"
		}
		return map[string][]byte{"x.container": []byte(strings.NewReplacer("%s", slug, "%r", req).Replace(head) + strings.Join(lines, "\n") + "\n")}
	}
	own := "Network=demo-orchestrator-dev.network:alias=a"
	if fs := Lint(unit("orchestrator", own, "Volume=/WS/demo/notes:/n:ro", "Secret=s,type=env,target=TOKEN")); len(fs) != 0 {
		t.Errorf("a good one: %v", fs)
	}
	for _, bad := range []string{
		"Network=demo-proxy.network",
		"PublishPort=127.0.0.1:1:1",
		"Volume=/WS/demo/worktrees/main/.git:/g",
		"Volume=demo_claude_plugins_cache:/c",
		"Secret=s,type=env,target=GH_TOKEN",
		"Secret=s,type=mount,target=/run/secrets/s",
	} {
		wantOnly(t, Lint(unit("orchestrator", own, bad)), "orchestrator-alone")
	}
	wantOnly(t, Lint(unit("main", own)), "orchestrator-alone")
	wantOnly(t, Lint(unit("main", "Network=demo-main-dev.network", "Volume=/run/user/1000/railswitch/demo:/run/railswitch/mcp:ro")), "orchestrator-alone")
}
