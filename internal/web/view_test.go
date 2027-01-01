package web

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/jobs"
)

func slugs(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.WT.Slug)
	}
	return out
}

func wtAgent(state string, reply bool) *agent {
	return &agent{Name: "bot", State: state, Reply: reply, Running: true}
}

// TestSort: each key, its ties by name, and reverse.
func TestSort(t *testing.T) {
	fixture := func() []row {
		return []row{
			{WT: worktree{Slug: "zeta", State: "stopped", Agent: wtAgent("idle", false)}, PR: &pr{Number: 7}},
			{WT: worktree{Slug: "main", Base: true, State: "up", Agent: wtAgent("working", false)}},
			{WT: worktree{Slug: "beta", State: "partial", Agent: wtAgent("done", false)}, PR: &pr{Number: 2150}},
			{WT: worktree{Slug: "alpha", State: "failed", Agent: wtAgent("permission", false)}, PR: &pr{Number: 2141}},
			{WT: worktree{Slug: "gamma", State: "up", Agent: wtAgent("done", true)}},
			{WT: worktree{Slug: "delta", State: "stopped", Agent: nil}},
			{WT: worktree{Slug: "eps", State: "up", Agent: wtAgent("question", false)}, PR: &pr{Number: 9000}},
		}
	}
	for _, c := range []struct {
		key  string
		want []string
	}{
		{"name", []string{"main", "alpha", "beta", "delta", "eps", "gamma", "zeta"}},
		{"", []string{"main", "alpha", "beta", "delta", "eps", "gamma", "zeta"}},
		{"bogus", []string{"main", "alpha", "beta", "delta", "eps", "gamma", "zeta"}},
		{"pr", []string{"eps", "beta", "alpha", "zeta", "main", "delta", "gamma"}},
		{"agent", []string{"alpha", "eps", "gamma", "beta", "main", "zeta", "delta"}},
	} {
		rows := fixture()
		sortRows(rows, parseSort(c.key))
		if got := slugs(rows); !slices.Equal(got, c.want) {
			t.Errorf("sort %q: %q, want %q", c.key, got, c.want)
		}
		if c.key == "" || c.key == "bogus" {
			continue
		}
		rows = fixture()
		sortRows(rows, parseSort("-"+c.key))
		want := slices.Clone(c.want)
		slices.Reverse(want)
		if got := slugs(rows); !slices.Equal(got, want) {
			t.Errorf("sort -%s: %q, want %q", c.key, got, want)
		}
	}
	if k := parseSort("-pr"); k.By != "pr" || !k.Rev || k.String() != "-pr" {
		t.Errorf("parseSort(-pr) = %+v %q", k, k.String())
	}
	if k := parseSort("nope"); k.By != "name" || k.Rev || k.String() != "name" {
		t.Errorf("parseSort(nope) = %+v", k)
	}
}

// TestLabels: agent and PR wording, and the CSS class of each state per
// the spec's color table.
func TestLabels(t *testing.T) {
	for _, c := range []struct {
		a           *agent
		kind, label string
		class       string
	}{
		{wtAgent("permission", false), "permission", "needs permission", "need"},
		{wtAgent("question", false), "question", "has a question", "need"},
		{wtAgent("done", true), "reply", "waiting for reply", "need"},
		{wtAgent("done", false), "turn", "your turn", "yellow"},
		{wtAgent("working", false), "working", "working", "blue"},
		{wtAgent("idle", false), "idle", "idle", "muted"},
		{wtAgent("off", false), "off", "off", "muted"},
		{nil, "off", "off", "muted"},
	} {
		k := agentKind(c.a)
		if k != c.kind || agentLabel(k) != c.label || agentClass(k) != c.class {
			t.Errorf("agent %+v: kind %q label %q class %q; want %q %q %q", c.a, k, agentLabel(k), agentClass(k), c.kind, c.label, c.class)
		}
	}
	for _, c := range []struct {
		p    *pr
		want string
	}{
		{&pr{Number: 2141, State: "open", Checks: "pass", Review: "approved"}, "#2141 ✓ ready · approved"},
		{&pr{Number: 2150, State: "draft", Checks: "fail", Review: "none"}, "#2150 ✗ draft"},
		{&pr{Number: 2133, State: "open", Checks: "pending", Review: "pending"}, "#2133 ◌ ready · pending"},
		{&pr{Number: 5, State: "open", Checks: "none", Review: "changes_requested"}, "#5 ready · changes requested"},
		{&pr{Number: 2098, State: "merged", Checks: "pass", Review: "approved"}, "#2098 ✓ merged"},
		{&pr{Number: 7, State: "closed", Checks: "none", Review: "none"}, "#7 closed"},
		{nil, "—"},
	} {
		if got := prLabel(c.p); got != c.want {
			t.Errorf("prLabel(%+v) = %q, want %q", c.p, got, c.want)
		}
	}
	for state, want := range map[string]string{"up": "green", "partial": "yellow", "stopped": "muted", "failed": "red"} {
		if got := stateClass(state); got != want {
			t.Errorf("stateClass(%s) = %q, want %q", state, got, want)
		}
	}
	for state, want := range map[string]string{"draft": "muted", "open": "green", "merged": "purple", "closed": "red"} {
		if got := prStateClass(state); got != want {
			t.Errorf("prStateClass(%s) = %q, want %q", state, got, want)
		}
	}
	for review, want := range map[string]string{"pending": "yellow", "approved": "blue", "changes_requested": "red"} {
		if got := reviewClass(review); got != want {
			t.Errorf("reviewClass(%s) = %q, want %q", review, got, want)
		}
	}
	for checks, want := range map[string]string{"pass": "green", "pending": "yellow", "fail": "red"} {
		if got := checksClass(checks); got != want {
			t.Errorf("checksClass(%s) = %q, want %q", checks, got, want)
		}
	}
}

func fixtureRow(stack string, base bool, p *pr) row {
	return row{
		Color: "w1",
		WT: worktree{
			Slug: "feat-login", Branch: "jb/feat-login", Base: base, State: stack,
			Services: []service{{Service: "web", Role: "app", State: "active/running"}},
			Agent:    &agent{Name: "bot", State: "permission", Message: "Bash: <script>rm</script>", Running: true},
			Links: []link{
				{Label: "App", URL: "http://feat-login.ftest.localhost/", Group: "app"},
				{Label: "Flipper", URL: "http://feat-login.ftest.localhost/flipper", Group: "project"},
				{Label: "Evil", URL: "javascript:alert(1)", Group: "project"},
				{Label: "Browser (VNC)", URL: "http://vnc.feat-login.ftest.localhost", Group: "pack"},
			},
		},
		PR: p,
	}
}

// TestDetailPRSize: the header shows the PR's GitHub counts inside its PR
// pill and the branch's local counts after the branch (D237), and nothing
// for either when it has none.
func TestDetailPRSize(t *testing.T) {
	sized := &pr{Number: 2141, URL: "https://github.com/o/r/pull/2141", State: "open", Checks: "pass", Review: "approved", Additions: 120, Deletions: 34, Files: 7}
	r := fixtureRow("up", false, sized)
	r.WT.Diff = &diffStat{Files: 3, Additions: 200, Deletions: 54, Base: "jb/a"}
	html, err := render("detail", newDetail("ftest", r, ""))
	if err != nil {
		t.Fatal(err)
	}
	pill := `PR #2141 ready · checks ✓ · approved <span class="counts mono" title="7 files changed, 120 lines added, 34 removed: the PR on GitHub">(<span class="muted">7</span>/<span class="green">&#43;120</span>/<span class="red">−34</span>)</span></a>`
	if !strings.Contains(html, pill) {
		t.Errorf("no GitHub counts in the PR pill:\n%s", html)
	}
	branch := `⎇ jb/feat-login <span class="counts mono" title="3 files changed, 200 lines added, 54 removed: committed, against jb/a (local git)">(<span class="muted">3</span>/<span class="green">&#43;200</span>/<span class="red">−54</span>)</span></span>`
	if !strings.Contains(html, branch) {
		t.Errorf("no local counts after the branch:\n%s", html)
	}
	sized.Additions, sized.Deletions, sized.Files = 0, 0, 0
	r.WT.Diff = nil
	if html, err = render("detail", newDetail("ftest", r, "")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, `class="counts`) {
		t.Errorf("counts without any:\n%s", html)
	}
}

// TestDetailFragment: the app has a button and the other links a line; a
// stopped stack has neither; remove only for non-base worktrees; a
// merged PR says so on its one remove button; hostile text is escaped.
func TestDetailFragment(t *testing.T) {
	open := &pr{Number: 2141, Title: "x", URL: "https://github.com/o/r/pull/2141", State: "open", Checks: "pass", Review: "approved"}
	html, err := render("detail", newDetail("ftest", fixtureRow("up", false, open), ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<a class="pill pr-line green" href="https://github.com/o/r/pull/2141"`) {
		t.Errorf("the header's PR line is no link:\n%s", html)
	}
	// The app has its button; the rest are the head's Also open line, which
	// leaves out the PR and Logs: the head and the services have those.
	if !strings.Contains(html, `title="The app (a)" aria-keyshortcuts="a"><svg class="i i-open"`) {
		t.Errorf("no App button:\n%s", html)
	}
	ai := strings.Index(html, `<nav class="also"`)
	if ai < 0 {
		t.Fatalf("no Also open line:\n%s", html)
	}
	var labels []string
	for _, l := range regexp.MustCompile(`<a [^>]*>([^<]*)</a>`).FindAllStringSubmatch(html[ai:ai+strings.Index(html[ai:], "</nav>")], -1) {
		labels = append(labels, l[1])
	}
	if want := []string{"Flipper", "Evil", "Browser (VNC)"}; !slices.Equal(labels, want) {
		t.Errorf("links %q, want %q", labels, want)
	}
	if !strings.Contains(html, `href="http://logs.localhost/"`) {
		t.Errorf("no All logs link:\n%s", html)
	}
	for _, want := range []string{"PR #2141 ready · checks ✓ · approved", `target="_blank"`, `rel="noopener"`, "Remove…", "&lt;script&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %q:\n%s", want, html)
		}
	}
	for _, bad := range []string{"<script>", "javascript:", "PR merged"} {
		if strings.Contains(html, bad) {
			t.Errorf("detail has %q", bad)
		}
	}

	html, _ = render("detail", newDetail("ftest", fixtureRow("stopped", false, nil), ""))
	// D208: a stopped stack has nothing to open, and its services fold.
	if strings.Contains(html, `class="also"`) || !strings.Contains(html, `<details class="svc-fold" data-keep="services"><summary>`) {
		t.Errorf("stopped stack: links, or the services not folded:\n%s", html)
	}

	html, _ = render("detail", newDetail("ftest", fixtureRow("up", true, nil), ""))
	if strings.Contains(html, "remove…") || strings.Contains(html, "/remove") {
		t.Errorf("base worktree offers remove:\n%s", html)
	}

	merged := &pr{Number: 2098, State: "merged", Checks: "pass", Review: "approved", URL: "https://github.com/o/r/pull/2098"}
	html, _ = render("detail", newDetail("ftest", fixtureRow("up", false, merged), ""))
	if !strings.Contains(html, ">PR merged: remove…</a>") || strings.Count(html, `data-dialog="remove"`) != 1 {
		t.Errorf("merged PR: want one remove button saying so:\n%s", html)
	}
}

// TestRowFragment: a row carries its id, the PR at a glance and the
// state classes.
func TestRowFragment(t *testing.T) {
	open := &pr{Number: 2141, Title: "Login <b>", URL: "https://github.com/o/r/pull/2141", State: "open", Checks: "pass", Review: "approved"}
	rv := newRow("ftest", fixtureRow("up", false, open), "feat-login", parseSort("pr"))
	html, err := render("row", rv)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="row-feat-login"`, `class="w1 sel"`, "#2141", "✓", "ready", "approved", `class="green"`, `class="need"`, "permission", `href="/p/ftest/feat-login?sort=pr"`, "Login &lt;b&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("row lacks %q:\n%s", want, html)
		}
	}
}

// TestJobsOfRemovedWorktree: a job of a worktree the overview no longer
// has (its `wt rm`) stays in the list; another live worktree's does not.
func TestJobsOfRemovedWorktree(t *testing.T) {
	rows := []row{{WT: worktree{Slug: "main", Base: true}}, {WT: worktree{Slug: "b"}}}
	snaps := []jobs.Snapshot{
		{ID: "1", Spec: jobs.Spec{Slug: "gone", Label: "remove"}, State: jobs.StateOK},
		{ID: "2", Spec: jobs.Spec{Slug: "b", Label: "up"}, State: jobs.StateOK},
		{ID: "3", Spec: jobs.Spec{Slug: "main", Label: "stop"}, State: jobs.StateOK},
		{ID: "4", Spec: jobs.Spec{Label: "wt add x"}, State: jobs.StateOK},
	}
	var got []string
	for _, j := range newJobs(snaps, rows, "main").Jobs {
		got = append(got, j.Label)
	}
	if want := []string{"remove", "stop", "wt add x"}; !slices.Equal(got, want) {
		t.Errorf("jobs %q, want %q", got, want)
	}
	html, err := render("jobs", newJobs(snaps, rows, "main"))
	if err != nil || !strings.Contains(html, `id="job-1"`) {
		t.Errorf("removed worktree's job not rendered (%v):\n%s", err, html)
	}
}

// TestServiceLook: each systemd state reads as one plain word, colored
// like its glyph.
func TestServiceLook(t *testing.T) {
	for state, want := range map[string][3]string{
		"active/running":    {"●", "green", "running"},
		"active/exited":     {"●", "green", "running"},
		"activating/start":  {"◐", "yellow", "starting"},
		"deactivating/stop": {"◐", "yellow", "stopping"},
		"failed/failed":     {"✗", "red", "failed"},
		"inactive/dead":     {"○", "muted", "stopped"},
		"on-demand":         {"○", "muted", "on demand"},
		"reloading/reload":  {"◐", "yellow", "reloading"},
		"maintenance/clean": {"◐", "yellow", "busy"},
		"/":                 {"○", "muted", "unknown"},
	} {
		g, c, w := serviceLook(state)
		if got := [3]string{g, c, w}; got != want {
			t.Errorf("%s: %q; want %q", state, got, want)
		}
	}
}

// TestStackedView: PR numbers link through the project's PR URL (any
// row's), a queued PR is colored, and a hostile branch name is text.
func TestStackedView(t *testing.T) {
	rows := []row{{WT: worktree{Slug: "main"}}, {WT: worktree{Slug: "b"}, PR: &pr{URL: "https://github.com/o/r/pull/7"}}}
	repo := projectPRRepo(rows)
	if repo != "https://github.com/o/r/pull/" {
		t.Fatalf("projectPRRepo = %q", repo)
	}
	st := &ghStackRow{Slug: "c", Stack: &ghStack{Trunk: "main", Current: "<b>x", Branches: []ghStackBranch{
		{Name: "jb/q", Queued: true},
		{Name: "<b>x", Current: true},
	}}}
	st.Stack.Branches[0].PR = &ghStackPR{Number: 9, State: "queued"}
	d := newDetail("ftest", row{WT: worktree{Slug: "c", Branch: "<b>x"}, Stacked: st}, repo)
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="https://github.com/o/r/pull/9"`, `class="pr blue"`, "&lt;b&gt;x", ">queued</span>",
		// another branch is a switch form; the stack's actions follow
		`action="/p/ftest/c/stack/switch"`, `name="branch" value="jb/q"`,
		`action="/p/ftest/c/act/term"`} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<b>x") {
		t.Error("a branch name reached the page as HTML")
	}
	for _, act := range []string{"restack", "stack-push", "stack-up", "stack-down"} {
		if strings.Contains(html, "/act/"+act) {
			t.Errorf("a %s button", act)
		}
	}
	if strings.Contains(html, `value="&lt;b&gt;x"`) {
		t.Error("the current branch is offered as a switch")
	}
	// No stack, no stack actions.
	html, _ = render("detail", newDetail("ftest", row{WT: worktree{Slug: "c"}}, repo))
	if strings.Contains(html, "stack/switch") {
		t.Errorf("stack actions without a stack:\n%s", html)
	}
}

// TestStackSwitching: while a switch runs, its branch says so and no
// branch is a switch form, so a second click can't race the first.
func TestStackSwitching(t *testing.T) {
	st := &ghStackRow{Slug: "c", Stack: &ghStack{Trunk: "main", Current: "jb/a", Branches: []ghStackBranch{
		{Name: "jb/a", Current: true}, {Name: "jb/q"}, {Name: "jb/r"},
	}}}
	d := newDetail("ftest", row{WT: worktree{Slug: "c", Branch: "jb/a"}, Stacked: st}, "")
	d.Switching = "jb/q"
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<span class="mono">jb/q</span> <span class="blue switching">◐ switching…</span>`) {
		t.Errorf("jb/q not marked switching:\n%s", html)
	}
	if strings.Contains(html, "stack-switch") {
		t.Errorf("a switch form while switching:\n%s", html)
	}
}

// TestDetailAgentTerms: each configured agent (a service agent-<name>,
// on demand or not) gets a terminal, marked while it runs; the Terminal
// menu and the Agent card both offer them.
func TestDetailAgentTerms(t *testing.T) {
	r := fixtureRow("up", false, nil)
	r.WT.Services = append(r.WT.Services,
		service{Service: "agent-claude", Role: "agent", State: "active/running"},
		service{Service: "agent-omp", Role: "agent", State: "on-demand"})
	d := newDetail("ftest", r, "")
	if len(d.AgentTerms) != 2 || d.AgentTerms[0] != (agentTerm{Name: "claude", URL: "/p/ftest/tty/feat-login/agent?agent=claude", Running: true}) ||
		d.AgentTerms[1] != (agentTerm{Name: "omp", URL: "/p/ftest/tty/feat-login/agent?agent=omp"}) {
		t.Fatalf("agent terms %+v", d.AgentTerms)
	}
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	// D176, D309: claude runs, so the Agent button and its row of the card
	// open its terminal; omp's row switches to it.
	for url, want := range map[string]int{"agent?agent=claude": 2, "agent?agent=omp": 0} {
		if n := strings.Count(html, `data-term="/p/ftest/tty/feat-login/`+url+`"`); n != want {
			t.Errorf("%s: %d terminal buttons, want %d", url, n, want)
		}
	}
	for _, want := range []string{
		`<tr class="on"><td class="ag-name"><span class="agent-dot" aria-hidden="true"></span><b class="mono">claude</b></td><td class="ag-state">running`,
		`<tr><td class="ag-name"><span class="agent-dot" aria-hidden="true"></span><b class="mono">omp</b></td><td class="ag-state"><span class="muted">stopped</span>`,
		`>Open terminal</button>`,
		`<button type="button" class="ln" data-switch-url="/p/ftest/feat-login/agent-stop" data-switch-from="claude" data-switch-term="/p/ftest/tty/feat-login/agent?agent=omp" data-switch-to="omp" title="Stop claude and start omp">Switch</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("card lacks %q:\n%s", want, html)
		}
	}
	// None running: no row is on, a Start per agent, the first the main one.
	r.WT.Services[len(r.WT.Services)-2].State = "inactive/dead"
	idle, err := render("detail", newDetail("ftest", r, ""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(idle, `<tr class="on">`) || !strings.Contains(idle, `class="ln main" data-term="/p/ftest/tty/feat-login/agent?agent=claude"`) ||
		!strings.Contains(idle, `title="Start omp">Start</button>`) || strings.Contains(idle, "Stop claude") || strings.Contains(idle, ">Switch<") {
		t.Errorf("idle card wrong:\n%s", idle)
	}
	// D176: the running agent has a Stop; the stopped one doesn't.
	if !strings.Contains(html, `<form method="post" action="/p/ftest/feat-login/agent-stop" data-post data-confirm="Stop claude?`) ||
		!strings.Contains(html, `<input type="hidden" name="agent" value="claude"><button class="ln danger" title="Stop claude">Stop</button>`) || strings.Contains(html, "Stop omp") {
		t.Errorf("Stop buttons wrong:\n%s", html)
	}
	// D188: every agent can have its setup run again, after a confirm.
	for _, n := range []string{"claude", "omp"} {
		if !strings.Contains(html, `<form method="post" action="/p/ftest/feat-login/agent-setup" data-post data-confirm="Run `+n+`'s setup commands again?`) {
			t.Errorf("no setup form for %s:\n%s", n, html)
		}
	}
}

// TestDetailActions: the actions follow the stack's state; a running
// service links its logs in Dozzle by container name and, when it has a
// unit of its own, restarts alone.
func TestDetailActions(t *testing.T) {
	acts := func(stack string) []string {
		var out []string
		for _, a := range newDetail("ftest", fixtureRow(stack, false, nil), "").Actions {
			out = append(out, a.Label)
		}
		return out
	}
	for stack, want := range map[string][]string{
		"stopped": {"start"},
		"up":      {"restart", "stop"},
		"partial": {"start", "restart", "stop"},
		"failed":  {"start", "restart", "stop"},
	} {
		if got := acts(stack); !slices.Equal(got, want) {
			t.Errorf("%s: actions %v; want %v", stack, got, want)
		}
	}

	r := fixtureRow("partial", false, nil)
	r.WT.Services = []service{
		{Service: "web", Role: "app", State: "active/running", Container: "ftest-feat-login-web", Restartable: true},
		{Service: "db", Role: "data", State: "inactive/dead", Container: "ftest-feat-login-db", Restartable: true},
		{Service: "agent-bot", Role: "agent", State: "active/running", Container: "ftest-feat-login-agent-bot"},
		{Service: "agent-svc", Role: "agent", State: "active/running", Container: "ftest-feat-login-agent-svc", Restartable: true},
		{Service: "deps", Role: "deps", State: "inactive/dead", Container: "ftest-feat-login-deps"},
	}
	d := newDetail("ftest", r, "")
	web, db, bot, svc, deps := d.Services[0], d.Services[1], d.Services[2], d.Services[3], d.Services[4]
	// a oneshot's log is its journal, not Dozzle's: a job prints it, even once it has exited (D186)
	if deps.LogsURL != "" || deps.LogsPost != "/p/ftest/feat-login/logs/deps" || web.LogsPost != "" {
		t.Errorf("deps: %+v; web: %+v", deps, web)
	}
	if web.LogsURL != "http://logs.localhost/show?name=ftest-feat-login-web" || web.RestartURL != "/p/ftest/feat-login/restart/web" {
		t.Errorf("web: %+v", web)
	}
	if db.LogsURL != "" || db.RestartURL != "" {
		t.Errorf("stopped db: %+v", db)
	}
	if bot.LogsURL == "" || bot.RestartURL != "" {
		t.Errorf("on-demand agent: %+v", bot)
	}
	// a service agent restarts (D148), after a confirm: its session ends
	if svc.RestartURL != "/p/ftest/feat-login/restart/agent-svc" || !strings.Contains(svc.Confirm, "Its session ends") || web.Confirm != "" {
		t.Errorf("service agent: %+v", svc)
	}
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a class="ico" href="http://logs.localhost/show?name=ftest-feat-login-web" target="_blank" rel="noopener"`, `<form method="post" action="/p/ftest/feat-login/restart/web" data-post>`, `action="/p/ftest/feat-login/restart/agent-svc" data-post data-confirm="Restart agent-svc? Its session ends`, `<form method="post" action="/p/ftest/feat-login/logs/deps" data-post data-show-job><button class="ico" title="Print the journal of deps in Jobs" aria-label="Logs of deps"><svg`} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %q", want)
		}
	}
	if strings.Contains(html, "nvim-update") {
		t.Errorf("Update config without nvim")
	}

	// the Terminal menu has Update nvim config only when the project sets config_repo
	// and nvim runs (D245)
	nvim := service{Service: "nvim", Role: "tool", State: "active/running", Container: "ftest-feat-login-nvim", Restartable: true}
	for _, c := range []struct {
		update  bool
		state   string
		wantURL string
	}{
		{true, "active/running", "/p/ftest/feat-login/nvim-update"},
		{false, "active/running", ""},
		{true, "inactive/dead", ""},
	} {
		r.NvimUpdate, nvim.State = c.update, c.state
		r.WT.Services = []service{nvim}
		d := newDetail("ftest", r, "")
		if got := d.NvimUpdateURL; got != c.wantURL {
			t.Errorf("nvim_update %v, %s: UpdateURL %q; want %q", c.update, c.state, got, c.wantURL)
		}
		html, err := render("detail", d)
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(html, `action="/p/ftest/feat-login/nvim-update" data-post data-show-job data-confirm="Pull the nvim config`); has != (c.wantURL != "") {
			t.Errorf("nvim_update %v, %s: form shown %v", c.update, c.state, has)
		}
	}
}

// TestReviewAppLink: a PR with a review app links it next to PR, on a
// stopped stack too (the PR's CI deployed it, not this stack).
func TestReviewAppLink(t *testing.T) {
	p := &pr{Number: 7, URL: "https://github.com/o/r/pull/7", State: "open", ReviewApp: "https://app-pr-7.example.dev"}
	d := newDetail("ftest", fixtureRow("stopped", false, p), "")
	i := slices.IndexFunc(d.Links, func(l linkView) bool { return l.Label == "Review app" })
	if i < 0 || d.Links[i].URL != "https://app-pr-7.example.dev" || strings.Contains(d.Links[i].Class, "dim") || d.Links[i-1].Label != "PR" {
		t.Errorf("links %+v", d.Links)
	}
	if d := newDetail("ftest", fixtureRow("up", false, &pr{Number: 8, URL: "https://github.com/o/r/pull/8", State: "open"}), ""); slices.ContainsFunc(d.Links, func(l linkView) bool { return l.Label == "Review app" }) {
		t.Error("a Review app link without one")
	}
}

// TestRowNeedMarker: a worktree whose agent waits on you says so under its
// name, where the row never scrolls out of view; the branch is cut short
// with its full name as the tooltip.
func TestRowNeedMarker(t *testing.T) {
	r := fixtureRow("up", false, nil) // its agent asks for permission
	html, err := render("row", newRow("ftest", r, "", sortKey{By: "name"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<div class="need" title="bot: Bash: &lt;script&gt;rm&lt;/script&gt;"><svg`, `</svg>Needs permission</div>`, `<span class="trunc" title="jb/feat-login">jb/feat-login</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("row lacks %q:\n%s", want, html)
		}
	}
	r.WT.Agent.State = "working"
	if html, _ := render("row", newRow("ftest", r, "", sortKey{By: "name"})); strings.Contains(html, `class="need"`) {
		t.Errorf("a working agent marked as needing input:\n%s", html)
	}
}

// TestDetailTerminals: the Terminal menu opens the agent (named when the
// overview names one), nvim when the worktree runs it, and a shell; the
// dock for the panels sits outside the detail, which SSE replaces.
func TestDetailTerminals(t *testing.T) {
	r := fixtureRow("up", false, nil)
	html, err := render("detail", newDetail("ftest", r, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-term="/p/ftest/tty/feat-login/agent?agent=bot"`, `data-term="/p/ftest/tty/feat-login/shell"`,
		// the desktop window sits in the Terminal menu, after the panels
		`title="The project's tasks (:)">Run a task…</button><hr><form method="post" action="/p/ftest/feat-login/act/term"`,
		`<span class="mono br" title="branch">⎇ jb/feat-login</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %s", want)
		}
	}
	if strings.Contains(html, "/tty/feat-login/nvim") {
		t.Error("an nvim button without an nvim service")
	}
	// The Agent card opens the same terminal as the menu's agent item.
	if n := strings.Count(html, `data-term="/p/ftest/tty/feat-login/agent?agent=bot"`); n != 2 {
		t.Errorf("agent terminal buttons: %d, want 2 (the Agent button, the Agent card)", n)
	}
	r.WT.Services = append(r.WT.Services, service{Service: "nvim", Role: "tool", State: "active/running"})
	r.WT.Agent = nil
	html, _ = render("detail", newDetail("ftest", r, ""))
	for _, want := range []string{`data-term="/p/ftest/tty/feat-login/nvim"`, `data-term="/p/ftest/tty/feat-login/agent"`} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %s", want)
		}
	}
	if strings.Contains(html, `id="terms"`) {
		t.Error("the dock is inside the detail")
	}
	// a branch named as the slug isn't repeated under it
	r.WT.Branch = r.WT.Slug
	if html, _ = render("detail", newDetail("ftest", r, "")); strings.Contains(html, "⎇") {
		t.Errorf("the branch repeats the slug:\n%s", html)
	}
	// the dock comes after the jobs, which stay in view
	f := newFixture(t)
	page := f.do(req("GET", "/p/ftest/b", nil)).Body.String()
	if !strings.Contains(page, `<div id="terms" class="terms"></div>`) || strings.Index(page, `id="jobs"`) > strings.Index(page, `id="terms"`) {
		t.Error("the page has no terminal dock under the jobs")
	}
}

// TestListGroups (D170, D317): Needs you holds an agent waiting on you (even
// in a stopped stack), Failed a failed stack, Running an up or partial one,
// Stopped the rest; each group keeps the rows' order, an empty one goes.
func TestListGroups(t *testing.T) {
	rows := []row{
		{WT: worktree{Slug: "a-up", State: "up"}},
		{WT: worktree{Slug: "b-stopped", State: "stopped"}},
		{WT: worktree{Slug: "c-partial", State: "partial"}},
		{WT: worktree{Slug: "d-failed", State: "failed"}},
		{WT: worktree{Slug: "e-waits", State: "stopped", Agent: wtAgent("done", true)}},
		{WT: worktree{Slug: "f-up-asks", State: "up", Agent: wtAgent("question", false)}},
	}
	var got []string
	for _, g := range newList("ftest", rows, "", sortKey{By: "name"}, 14, nil).Groups {
		got = append(got, g.Name+":")
		for _, r := range g.Rows {
			got = append(got, r.Slug)
		}
	}
	want := []string{"Needs you:", "e-waits", "f-up-asks", "Failed:", "d-failed", "Running:", "a-up", "c-partial", "Stopped:", "b-stopped"}
	if !slices.Equal(got, want) {
		t.Errorf("groups %q, want %q", got, want)
	}
	if g := newList("ftest", rows[:1], "", sortKey{By: "name"}, 14, nil).Groups; len(g) != 1 || g[0].Name != "Running" {
		t.Errorf("one up worktree: groups %+v, want Running alone", g)
	}
}

// TestStoppedAgentSaysNothing: an agent whose container doesn't run is
// off, whatever its status file last said: no "waiting for reply" in the
// row, the detail or the Needs you group.
func TestStoppedAgentSaysNothing(t *testing.T) {
	r := row{WT: worktree{Slug: "w", State: "stopped", Agent: &agent{Name: "bot", State: "done", Reply: true, Message: "Ship it?"}}}
	if k := agentKind(r.WT.Agent); k != "off" {
		t.Errorf("stopped agent's kind %q, want off", k)
	}
	html, _ := render("row", newRow("ftest", r, "", sortKey{By: "name"}))
	if strings.Contains(html, "waiting for reply") || strings.Contains(html, "Ship it?") {
		t.Errorf("row of a stopped agent:\n%s", html)
	}
	d := newDetail("ftest", r, "")
	if d.Agent == nil || d.Agent.Label != "off" || d.Agent.Message != "" {
		t.Errorf("detail agent %+v, want off without its message", d.Agent)
	}
	if g := newList("ftest", []row{r}, "", sortKey{By: "name"}, 14, nil).Groups; len(g) != 1 || g[0].Name != "Stopped" {
		t.Errorf("groups %+v, want Stopped", g)
	}
}

// TestStackedSize: a stack branch's row shows its local counts in their
// own column, before its name (D237), submitted or not; one without them shows none.
func TestStackedSize(t *testing.T) {
	st := &ghStackRow{Slug: "b", Stack: &ghStack{Trunk: "main", Current: "jb/b", Branches: []ghStackBranch{
		{Name: "jb/a", PR: &ghStackPR{Number: 1, State: "open", Checks: "pass", Review: "none"}},
		{Name: "jb/b", Current: true, PR: &ghStackPR{Number: 2, State: "open", Additions: 9, Deletions: 9, Files: 9}, Local: &diffStat{Files: 1, Additions: 120, Deletions: 34, Base: "jb/a"}},
		{Name: "jb/c", Local: &diffStat{Files: 2, Additions: 5, Base: "jb/b"}},
	}}}
	r := fixtureRow("up", false, nil)
	r.Stacked = st
	html, err := render("detail", newDetail("ftest", r, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<td class="sz"><span class="counts mono" title="1 file changed, 120 lines added, 34 removed: committed, against jb/a (local git)">(<span class="muted">1</span>/<span class="green">&#43;120</span>/<span class="red">−34</span>)</span></td><td class="bn"><strong class="mono">jb/b</strong>`) {
		t.Errorf("no local counts on jb/b's row:\n%s", html)
	}
	if !strings.Contains(html, `<td class="sz"><span class="counts mono" title="2 files changed, 5 lines added, 0 removed: committed, against jb/b (local git)">(<span class="muted">2</span>/<span class="green">&#43;5</span>/<span class="red">−0</span>)</span></td><td class="bn">`) {
		t.Errorf("no local counts on jb/c's row (no PR):\n%s", html)
	}
	if c := localCounts(&diffStat{Files: 5, Additions: 14, Deletions: 5, Base: "jb/a", Stacked: true}); c == nil || !strings.Contains(c.Title, "needs restack") {
		t.Errorf("counts against a rewritten branch's old tip don't say so: %+v", c)
	}
	if n := strings.Count(html, `class="counts mono"`); n != 2 {
		t.Errorf("%d counts; want 2 (jb/a has none; the PR's GitHub counts are not on rows):\n%s", n, html)
	}
}

// The merged branches unfold in gh stack view's order, top first, like
// the open ones (bottom first was upside down).
func TestStackedMergedOrder(t *testing.T) {
	st := &ghStackRow{Slug: "b", Stack: &ghStack{Trunk: "main", Current: "jb/d", Branches: []ghStackBranch{
		{Name: "jb/a", Merged: true}, {Name: "jb/b", Merged: true}, {Name: "jb/c"}, {Name: "jb/d", Current: true},
	}}}
	v := newStacked(row{Stacked: st}, "")
	var open, merged []string
	for _, b := range v.Open {
		open = append(open, b.Name)
	}
	for _, b := range v.Merged {
		merged = append(merged, b.Name)
	}
	if !slices.Equal(open, []string{"jb/d", "jb/c"}) || !slices.Equal(merged, []string{"jb/b", "jb/a"}) {
		t.Errorf("open %v, merged %v; want top first in both", open, merged)
	}
}

// TestDetailToolStartStop (D248): a running tool has Stop (nvim's asks
// first), a stopped one Start; one stopped on demand reads "on demand";
// the app, data and agents have neither.
func TestDetailToolStartStop(t *testing.T) {
	r := fixtureRow("up", false, nil)
	r.WT.Services = []service{
		{Service: "web", Role: "app", State: "active/running", Container: "ftest-feat-login-web", Restartable: true},
		{Service: "db", Role: "data", State: "inactive/dead", Container: "ftest-feat-login-db", Restartable: true},
		{Service: "browser", Role: "tool", State: "inactive/dead", Container: "ftest-feat-login-browser", Restartable: true, Startable: true, Start: "on-demand"},
		{Service: "mail", Role: "tool", State: "inactive/dead", Container: "ftest-feat-login-mail", Restartable: true, Startable: true, Start: "up"},
		{Service: "nvim", Role: "tool", State: "active/running", Container: "ftest-feat-login-nvim", Restartable: true, Startable: true, Start: "up"},
	}
	d := newDetail("ftest", r, "")
	by := map[string]serviceView{}
	for _, s := range d.Services {
		by[s.Name] = s
	}
	if b := by["browser"]; b.StartURL != "/p/ftest/feat-login/start/browser" || b.StopURL != "" || b.Word != "on demand" || b.LogsPost != "/p/ftest/feat-login/logs/browser" || b.LogsURL != "" {
		t.Errorf("browser on demand: %+v", b)
	}
	if m := by["mail"]; m.StartURL != "/p/ftest/feat-login/start/mail" || m.Word != "stopped" {
		t.Errorf("mail stopped: %+v", m)
	}
	if n := by["nvim"]; n.StopURL != "/p/ftest/feat-login/stop/nvim" || n.StartURL != "" || !strings.Contains(n.StopConfirm, "Unsaved changes") || n.LogsURL == "" || n.LogsPost != "" {
		t.Errorf("nvim running: %+v", n)
	}
	for _, name := range []string{"web", "db"} { // not startable in this overview
		if s := by[name]; s.StartURL != "" || s.StopURL != "" {
			t.Errorf("%s starts or stops alone: %+v", name, s)
		}
	}
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<form method="post" action="/p/ftest/feat-login/start/browser" data-post><button class="ico" title="Start browser" aria-label="Start browser">`,
		`action="/p/ftest/feat-login/stop/nvim" data-post data-confirm="Stop nvim? Unsaved changes in its buffers are lost."><button class="ico"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("detail lacks %q", want)
		}
	}
}

// TestDetailStackStop (D248): a running data service's Stop names what
// stops with it; the app's asks nothing; a running agent's row stops it
// through agent stop, after a confirm; deps has neither.
func TestDetailStackStop(t *testing.T) {
	r := fixtureRow("up", false, nil)
	r.WT.Services = []service{
		{Service: "web", Role: "app", State: "active/running", Container: "c-web", Restartable: true, Startable: true, RequiredBy: []string{}},
		{Service: "deps", Role: "deps", State: "inactive/dead", Container: "c-deps", RequiredBy: []string{"web", "worker"}},
		{Service: "db", Role: "data", State: "active/running", Container: "c-db", Restartable: true, Startable: true, RequiredBy: []string{"web", "worker"}},
		{Service: "agent-claude", Role: "agent", State: "active/running", Container: "c-agent", Restartable: true},
	}
	d := newDetail("ftest", r, "")
	by := map[string]serviceView{}
	for _, s := range d.Services {
		by[s.Name] = s
	}
	if db := by["db"]; db.StopURL != "/p/ftest/feat-login/stop/db" || db.StopConfirm != "Stop db? web, worker need it and stop with it." {
		t.Errorf("db: %+v", db)
	}
	if w := by["web"]; w.StopURL != "/p/ftest/feat-login/stop/web" || w.StopConfirm != "" {
		t.Errorf("web: %+v", w)
	}
	if dep := by["deps"]; dep.StopURL != "" || dep.StartURL != "" || dep.LogsPost != "/p/ftest/feat-login/logs/deps" {
		t.Errorf("deps: %+v", dep)
	}
	if a := by["agent-claude"]; a.StopAgent != "claude" || a.StopURL != "" || !strings.Contains(a.StopConfirm, "Its session ends") {
		t.Errorf("agent: %+v", a)
	}
	html, err := render("detail", d)
	if err != nil {
		t.Fatal(err)
	}
	want := `<form method="post" action="/p/ftest/feat-login/agent-stop" data-post data-confirm="Stop claude? Its session ends; what it changed in the worktree stays."><input type="hidden" name="agent" value="claude"><button class="ico" title="Stop claude" aria-label="Stop claude">`
	if !strings.Contains(html, want) {
		t.Errorf("detail lacks %q", want)
	}
}

// TestWorktreeColors (D310, D335): the base is w0, a worktree has its ID's
// color, and one whose color is taken borrows a free one while there is one.
func TestWorktreeColors(t *testing.T) {
	wts := []worktree{{Slug: "base", ID: 1, Base: true}, {Slug: "late", ID: 16}, {Slug: "b", ID: 4}, {Slug: "c", ID: 5}}
	got := wtColorsOf(wts)
	if want := map[string]string{"base": "w0", "b": "w5", "c": "w6", "late": "w7"}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// A new one doesn't move those that have their own color.
	got = wtColorsOf(append(wts, worktree{Slug: "new", ID: 6}))
	if got["b"] != "w5" || got["c"] != "w6" || got["new"] != "w7" || got["late"] != "w8" {
		t.Errorf("with a new one: %v", got)
	}
	// Twelve differ however their IDs fall; the next ones share.
	wts = nil
	for i := range 14 {
		wts = append(wts, worktree{Slug: fmt.Sprint(i), ID: 2 + 6*i})
	}
	for n, want := range map[int]int{12: 12, 14: 12} {
		seen := map[string]bool{}
		for _, c := range wtColorsOf(wts[:n]) {
			seen[c] = true
		}
		if len(seen) != want || seen["w0"] {
			t.Errorf("%d worktrees have %d colors %v, want %d", n, len(seen), seen, want)
		}
	}
}

// TestRowActions (D309): a running worktree's row opens its app, a shell and
// its agent and holds the rest in a menu; a stopped one starts.
func TestRowActions(t *testing.T) {
	html, err := render("row", newRow("ftest", fixtureRow("up", false, nil), "", parseSort("name")))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, "running", html, `title="Open feat-login's app"><svg class="i i-open"`, "● Running</div>", `data-term="/p/ftest/tty/feat-login/shell"`, `class="ln main" data-key="g" data-term="/p/ftest/tty/feat-login/agent?agent=bot"`, "</svg>Reply</button>",
		`action="/p/ftest/feat-login/act/restart"`, `action="/p/ftest/feat-login/act/stop"`, `href="/p/ftest/feat-login/down" data-dialog="down"`)
	html, _ = render("row", newRow("ftest", fixtureRow("stopped", false, nil), "", parseSort("name")))
	contains(t, "stopped", html, ` off"`, `action="/p/ftest/feat-login/act/up" data-post><button class="ln sq" title="Start feat-login" aria-label="Start feat-login"><svg`, "○ Stopped</div>")
	if strings.Contains(html, "i-open") || strings.Contains(html, "act/stop") {
		t.Errorf("a stopped worktree's row opens its app or stops it:\n%s", html)
	}
	// Stop is a button, not in the menu, and asks only while the agent works.
	for state, asks := range map[string]bool{"working": true, "idle": false} {
		r := fixtureRow("up", false, nil)
		r.WT.Agent = &agent{Name: "bot", Running: true, State: state}
		row, _ := render("row", newRow("ftest", r, "", parseSort("name")))
		detail, _ := render("detail", newDetail("ftest", r, ""))
		for name, html := range map[string]string{"row": row, "detail": detail} {
			before, menu, _ := strings.Cut(html, `data-keep="more`)
			if !strings.Contains(before, "act/stop") || strings.Contains(menu, "act/stop") {
				t.Errorf("%s, %s: Stop is not a button before the menu", name, state)
			}
			if got := strings.Contains(before, `data-confirm="Stop feat-login? Its agent is working`); got != asks {
				t.Errorf("%s, %s: asks = %v; want %v", name, state, got, asks)
			}
		}
	}
}

// An agent that never ran in a worktree is no error there: the section says so.
func TestAgentConfigNeverRan(t *testing.T) {
	r := newAgentDefaultRow("/u", agentRow{Name: "claude"}, configChanges{}, errors.New("railswitch: agent claude has no home in b yet: run it there first (railswitch agent claude)"))
	if !r.NeverRan {
		t.Error("an agent without a home isn't said to have never run")
	}
	if r := newAgentDefaultRow("/u", agentRow{Name: "claude"}, configChanges{}, errors.New("railswitch: x")); r.NeverRan {
		t.Error("another error reads as an agent that never ran")
	}
}
