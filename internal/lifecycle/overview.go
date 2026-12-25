package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jbigler/railswitch/internal/agentusage"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/diffstat"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/signing"
	"github.com/jbigler/railswitch/internal/template"
	"github.com/jbigler/railswitch/internal/unithash"
	"github.com/jbigler/railswitch/internal/workspace"
)

// OverviewService is one service of a worktree in `railswitch overview`:
// a status row without health (docs/json.md).
type OverviewService struct {
	Service   string `json:"service"`
	Role      string `json:"role"`
	State     string `json:"state"`     // as StatusRow.State
	Container string `json:"container"` // its container's name, as podman and Dozzle show it
	// Restartable: a long-lived unit (a service agent too, not an on-demand
	// service or agent or a oneshot) that `restart <service>` restarts alone.
	Restartable bool `json:"restartable"`
	// Startable: `start <service>` and `stop <service>` take it alone
	// (D248): a tool, the app, a worker or a data service.
	Startable bool `json:"startable"`
	// Start: for a tool, "up" when up starts it or "on-demand" when it
	// waits for `start` (D248); "" for the others.
	Start string `json:"start"`
	// RequiredBy: the services whose units Require= it, which stop with
	// it (the app and workers, for deps and a data service); [] for none.
	RequiredBy []string `json:"required_by"`
}

// OverviewWorktree is one worktree of `railswitch overview`.
type OverviewWorktree struct {
	Slug     string            `json:"slug"`
	ID       int               `json:"id"`
	Branch   string            `json:"branch"` // read from its git files; "" when detached, unreadable or gone
	Base     bool              `json:"base"`
	State    string            `json:"state"` // WorktreeState of Services
	Services []OverviewService `json:"services"`
	Agent    *AgentRow         `json:"agent"` // the running agent, else the first not off; nil: none
	Links    []render.Link     `json:"links"`
	Stale    bool              `json:"stale"` // a running container was created from an older unit (D85)
	Tests    *TestStatus       `json:"tests"` // its test task's last run (D158); nil: the project has no test task
	Requests OverviewRequests  `json:"requests"`
	// Processing is its recorded requests waiting to be processed (D266),
	// oldest first: the dashboard runs agent request process for each one
	// with no job running. Never nil.
	Processing []string `json:"processing"`
	// Diff is its branch's committed changes against its base, counted
	// with the local git (D237); nil when there is none to count.
	Diff *diffstat.Stat `json:"diff"`
	// Pushed is the commit refs/remotes/origin/<branch> names, read from
	// git files a container can write (D252): what a push or a fetch last
	// saw on origin. The dashboard reads the PRs when it moves; "" for
	// none.
	Pushed string `json:"pushed"`
}

// Overview is one project's every worktree, as the dashboard polls it
// (`railswitch overview --json`, docs/json.md).
type Overview struct {
	Prefix    string             `json:"prefix"`
	Workspace string             `json:"workspace"`
	Worktrees []OverviewWorktree `json:"worktrees"` // registry order (ID)
	// DefaultAgent is the agent run when none is named (D140); "" for none.
	DefaultAgent string `json:"default_agent"`
	// ReviewPending: a package update waits for review (lock --review), D97.
	ReviewPending bool `json:"review_pending"`
	// SignerWarnings: locked library packages whose signer is distrusted
	// or revoked for their library (D102); never nil.
	SignerWarnings []workspace.SignerWarning `json:"signer_warnings"`
	// Template is the template the project started from, as [template]
	// records it; nil for none. TemplateUpdate: it resolves to other
	// content now (template check shows the diff, D111).
	Template       *OverviewTemplate `json:"template"`
	TemplateUpdate bool              `json:"template_update"`
	// DefaultsChanged are the project's Containerfiles (by <name>) ejected
	// from a default that changed since; never nil. The caller fills it.
	DefaultsChanged []string `json:"defaults_changed"`
	// RepoURL is the project's repository's page on GitHub
	// (https://github.com/<owner>/<name>, from project.toml's repo); ""
	// when the repo is not on GitHub (#253).
	RepoURL string `json:"repo_url"`
	// NvimUpdate: project.toml sets [tools.nvim] config_repo, so
	// `nvim update` has a config to pull (D245).
	NvimUpdate bool `json:"nvim_update"`
	// Orchestrator is the project's orchestrator (D273); nil: it has none.
	Orchestrator *OverviewOrchestrator `json:"orchestrator"`
	// Proposals are what it proposed that hasn't ended, oldest first;
	// never nil. `proposal ls` has their texts.
	Proposals []OverviewProposal `json:"proposals"`
}

// OverviewOrchestrator is the project's orchestrator in an Overview.
type OverviewOrchestrator struct {
	Agent   string `json:"agent"`
	Running bool   `json:"running"`
	// Tools: something in its container holds a connection to its tools.
	Tools bool `json:"tools"`
	// State, Reply and TS are its status, Requests and Processing the requests
	// sent to it (D282), all as a worktree's.
	State      string           `json:"state"`
	Reply      bool             `json:"reply"`
	TS         int64            `json:"ts"`
	Requests   OverviewRequests `json:"requests"`
	Processing []string         `json:"processing"`
}

// OverviewProposal is a proposal in an Overview, as in `proposal ls`.
type OverviewProposal struct {
	ID       int    `json:"id"`
	State    string `json:"state"`
	Step     string `json:"step"`
	Worktree string `json:"worktree"`
	Approved int64  `json:"approved"`
	Started  int64  `json:"started"`
	Error    string `json:"error"`
}

// OverviewTemplate is a project's [template].
type OverviewTemplate struct {
	Ref    string `json:"ref"`
	SHA256 string `json:"sha256"`
}

// trust is the machine's signers.toml; nil, which trusts no signer, when it
// can't be read, so a broken trust store warns rather than hides.
func (l *L) trust() *signing.Trust {
	t, err := signing.LoadTrust(filepath.Join(l.WS.Dirs.Config, signing.TrustFile))
	if err != nil {
		return nil
	}
	return t
}

// stateRoles are the roles of the long-running services whose states make
// the worktree's state.
var stateRoles = []string{render.RoleApp, render.RoleWorker, render.RoleData}

// WorktreeState sums up the long-running services (roles app, worker,
// data) of services: failed if any unit is failed, up if all are active,
// stopped if none is active or activating (none at all too), else partial.
func WorktreeState(services []OverviewService) string {
	var n, active, live int
	for _, s := range services {
		if !slices.Contains(stateRoles, s.Role) {
			continue
		}
		n++
		switch st, _, _ := strings.Cut(s.State, "/"); st {
		case "failed":
			return "failed"
		case "active":
			active++
			live++
		case "activating":
			live++
		}
	}
	switch {
	case n == 0 || live == 0:
		return "stopped"
	case active == n:
		return "up"
	}
	return "partial"
}

// Overview reports every registered worktree of the project: its state and
// its services' states from one batched `systemctl --user show`, on-demand
// services, agents and stale containers (D85) from one `podman ps -a`, its
// agent and links. It runs no git (the model is built without the host
// git identity, which nothing here needs) and no health check: the
// dashboard calls it every 2 s.
func (l *L) Overview(ctx context.Context) (Overview, error) {
	m, err := l.modelFor(workspace.LocalHost())
	if err != nil {
		return Overview{}, err
	}
	wts := m.Inputs.Worktrees
	var units []string
	for _, w := range wts {
		for _, s := range m.Services {
			if !s.OnDemand {
				units = append(units, unitOf(m, w.Slug, s.ID))
			}
		}
	}
	socket := naming.OrchestratorSocketUnit(m.Prefix)
	if m.Orchestrator != nil {
		units = append(units, socket)
	}
	props, err := l.systemd().ShowMany(ctx, units, "ActiveState", "SubState", "NConnections")
	if err != nil {
		return Overview{}, err
	}
	key := unithash.Key(m.Prefix)
	hashes, err := l.podman().Labels(ctx, key) // running containers only
	if err != nil {
		return Overview{}, err
	}
	base, err := naming.Sanitize(m.Inputs.Project.Project.BaseBranch)
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Prefix: m.Prefix, Workspace: m.Inputs.Workspace, Worktrees: []OverviewWorktree{}, ReviewPending: l.WS.ReviewPending(), SignerWarnings: l.WS.SignerWarnings(l.trust()), DefaultsChanged: []string{}}
	ov.DefaultAgent, _ = defaultAgent(m)
	if n := m.Inputs.Project.Tools.Nvim; n != nil && n.ConfigRepo != "" {
		ov.NvimUpdate = true
	}
	if repo, err := prs.Repo(m.Inputs.Project.Project.Repo); err == nil {
		ov.RepoURL = "https://github.com/" + repo
	}
	if rec := l.WS.Project.Template; rec != nil {
		ov.Template = &OverviewTemplate{Ref: rec.Ref, SHA256: rec.SHA256}
		ov.TemplateUpdate = template.Check(rec, l.WS.Dirs, l.WS.Catalog.Libraries).Changed()
	}
	var orch *AgentRow
	if o := m.Orchestrator; o != nil {
		s := &o.Services[0]
		_, run := hashes[containerOf(o, naming.OrchestratorSlug, s.ID)]
		n := props[socket]["NConnections"]
		in, err := o.Instance(o.Inputs.Worktrees[0])
		if err != nil {
			return Overview{}, err
		}
		a := agentRows(o, in, nil)[0]
		a.Running = run
		ov.Orchestrator = &OverviewOrchestrator{Agent: a.Name, Running: run, Tools: n != "" && n != "0", State: a.State, Reply: a.Reply, TS: a.TS}
		orch = &a
	}
	ov.Proposals = []OverviewProposal{}
	if f, err := proposals.Read(l.WS.Root); err == nil { // a broken file: proposal ls says why
		for _, p := range f.Proposals {
			if p.Ended == 0 {
				ov.Proposals = append(ov.Proposals, OverviewProposal{p.ID, p.State, p.Step, p.Worktree, p.Approved, p.Started, p.Error})
			}
		}
	}
	hasTests := slices.ContainsFunc(m.Tasks(), func(t render.Task) bool { return t.Name == TestTask })
	var samples []agentusage.Sample
	var diffs map[string]*diffstat.Stat
	gitDir := ""
	if len(wts) > 0 {
		if in, err := m.Instance(wts[0]); err == nil {
			gitDir = in.Values["base.git"]
			diffs = l.worktreeDiffs(ctx, m.Prefix, gitDir, m.Inputs.Project.Project.BaseBranch, wts)
		}
	}
	var told []change
	for _, w := range wts {
		in, err := m.Instance(w)
		if err != nil {
			return Overview{}, err
		}
		links, err := m.Links(in)
		if err != nil {
			return Overview{}, err
		}
		ow := OverviewWorktree{Slug: w.Slug, ID: w.ID, Branch: w.Branch, Base: w.Slug == base, Services: []OverviewService{}, Links: links, Diff: diffs[w.Slug]}
		if gitDir != "" && w.Branch != "" {
			ow.Pushed = workspace.RefCommit(gitDir, "refs/remotes/"+diffstat.Remote+"/"+w.Branch)
		}
		if hasTests {
			ow.Tests = testStatus(l.WS.Root, w.Slug, w.Dir)
		}
		for _, s := range m.Services {
			st := unitState(props[unitOf(m, w.Slug, s.ID)])
			ctr := containerOf(m, w.Slug, s.ID)
			have, run := hashes[ctr]
			switch {
			case s.OnDemand:
				st = onDemandState(run)
			case run:
				want, err := l.renderedHash(ctr+".container", key)
				switch {
				case errors.Is(err, fs.ErrNotExist): // not rendered: nothing to compare
				case err != nil:
					return Overview{}, err
				default:
					ow.Stale = ow.Stale || have != want
				}
			}
			row := OverviewService{Service: s.ID, Role: s.Role, State: st, Container: ctr,
				Restartable: !s.OnDemand && !s.Oneshot, Startable: Startable(&s), RequiredBy: RequiredBy(m, s.ID)}
			if row.RequiredBy == nil {
				row.RequiredBy = []string{}
			}
			if s.Role == render.RoleTool {
				row.Start = "up"
				if s.StartOnDemand {
					row.Start = "on-demand"
				}
			}
			ow.Services = append(ow.Services, row)
		}
		ow.State = WorktreeState(ow.Services)
		names, err := m.NamesFor(w.Slug)
		if err != nil {
			return Overview{}, err
		}
		var agents []string // running in this worktree, by exact name (D62)
		for _, a := range m.Inputs.Stack.Agents {
			ctr := containerOf(m, w.Slug, "agent-"+a.Name)
			if _, run := hashes[ctr]; run && slices.Contains(names.Containers, ctr) {
				agents = append(agents, a.Name)
			}
		}
		rows := agentRows(m, in, agents)
		samples = usageSamples(samples, w.Slug, rows)
		ow.Agent = chooseAgent(rows)
		var def *AgentRow // the one that gets the requests
		if i := slices.IndexFunc(rows, func(r AgentRow) bool { return r.Name == ov.DefaultAgent }); i >= 0 {
			def = &rows[i]
		}
		var ch []change
		ow.Requests, ow.Processing, ch = l.agentWaiting(w.Slug, def)
		told = append(told, ch...)
		ov.Worktrees = append(ov.Worktrees, ow)
	}
	if o := ov.Orchestrator; o != nil {
		o.Requests, o.Processing, _ = l.agentWaiting(naming.OrchestratorSlug, orch)
		if len(told) > 0 {
			o.Requests.FollowUp = l.overviewFollowUp(ctx, orch, told)
			o.Requests.Next = o.Requests.Next || o.Requests.FollowUp.Hold == ""
		}
	}
	// The dashboard's poll is the usage history's sampler (D162); a sample
	// that can't be recorded is lost, never the overview's error.
	_ = agentusage.Record(l.usagePath(m.Prefix), samples, time.Now())
	return ov, nil
}

// OverviewRequests is a worktree's list of requests (D300) in an Overview.
type OverviewRequests struct {
	Waiting int               `json:"waiting"`
	Open    *requests.Request `json:"open"` // the one its agent has; nil: none
	Paused  bool              `json:"paused"`
	Next    bool              `json:"next"` // agent request next would move them on now
	// FollowUpChecks: the orchestrator is told when checks fail on the
	// worktree's pull request, or one of its stack (D326).
	FollowUpChecks bool `json:"follow_up_checks"`
	// FollowUp is the orchestrator's follow-up that waits; nil: none.
	FollowUp *OverviewFollowUp `json:"follow_up,omitempty"`
}

// OverviewFollowUp is a follow-up not written yet: how many requests and pull
// requests with failed checks it is on so far, and what it waits for ("": it
// goes now).
type OverviewFollowUp struct {
	Requests int    `json:"requests"`
	Checks   int    `json:"checks"`
	Hold     string `json:"hold"`
}

// overviewFollowUp is the follow-up on told for the orchestrator's agent a.
func (l *L) overviewFollowUp(ctx context.Context, a *AgentRow, told []change) *OverviewFollowUp {
	list, err := requests.Read(l.WS.Root, naming.OrchestratorSlug)
	hold := ""
	if err == nil {
		hold, err = l.followUpHold(ctx, list, a, told, time.Now())
	}
	if err != nil {
		hold = safefile.Printable(err.Error())
	}
	n := failedChecks(told)
	return &OverviewFollowUp{Requests: len(told) - n, Checks: n, Hold: hold}
}

// agentWaiting is worktree slug's requests, and its recorded ones waiting to
// be processed, oldest first (never nil), and what it has to tell the
// orchestrator.
func (l *L) agentWaiting(slug string, a *AgentRow) (OverviewRequests, []string, []change) {
	var or OverviewRequests
	var told []change
	processing := []string{}
	if list, err := requests.Read(l.WS.Root, slug); err == nil { // a broken one: agent request ls says why
		or = OverviewRequests{Waiting: len(list.Waiting()), Open: list.Open(), Paused: list.Paused, Next: RequestsDue(list, a, time.Now()), FollowUpChecks: list.FollowChecks}
		told = toTell(slug, list, a)
		if or.Open != nil {
			*or.Open = RequestShown(*or.Open, a)
		}
	}
	if recs, err := attachments.List(l.WS.Root, slug); err == nil { // a broken one: agent request ls says why
		for i := len(recs) - 1; i >= 0; i-- { // List is newest first
			if recs[i].Status == attachments.Processing {
				processing = append(processing, recs[i].ID)
			}
		}
	}
	return or, processing, told
}

// chooseAgent is a worktree's agent for the overview: the running one,
// else the first whose status is not off, else nil.
func chooseAgent(rows []AgentRow) *AgentRow {
	if i := slices.IndexFunc(rows, func(r AgentRow) bool { return r.Running }); i >= 0 {
		return &rows[i]
	}
	if i := slices.IndexFunc(rows, func(r AgentRow) bool { return r.State != "off" }); i >= 0 {
		return &rows[i]
	}
	return nil
}

// PrintOverview prints Overview: with asJSON one JSON document, else a
// table WORKTREE BRANCH STATE AGENT TESTS with each worktree's links indented
// under its row.
func (l *L) PrintOverview(ctx context.Context, asJSON bool) error {
	ov, err := l.Overview(ctx)
	if err != nil {
		return err
	}
	return l.WriteOverview(ov, asJSON)
}

// WriteOverview prints ov as PrintOverview does.
func (l *L) WriteOverview(ov Overview, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(l.Out).Encode(ov)
	}
	var table bytes.Buffer
	tw := tabwriter.NewWriter(&table, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKTREE\tBRANCH\tSTATE\tAGENT\tTESTS")
	now := time.Now()
	for _, w := range ov.Worktrees {
		slug, branch := w.Slug, safefile.Printable(w.Branch) // a container can write the branch
		if w.Base {
			slug += " (base)"
		}
		if branch == "" {
			branch = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", slug, branch, w.State, agentCell(w.Agent), testsCell(w.Tests, now))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	lines := strings.SplitAfter(table.String(), "\n")
	if _, err := fmt.Fprint(l.Out, lines[0]); err != nil {
		return err
	}
	for i, w := range ov.Worktrees {
		if _, err := fmt.Fprint(l.Out, lines[i+1]); err != nil {
			return err
		}
		lw := tabwriter.NewWriter(l.Out, 0, 4, 2, ' ', 0)
		for _, k := range w.Links {
			fmt.Fprintf(lw, "  %s\t%s\n", k.Label, safefile.Printable(k.URL)) // {branch} expands into it
		}
		if err := lw.Flush(); err != nil {
			return err
		}
	}
	for _, name := range ov.DefaultsChanged {
		if _, err := fmt.Fprintf(l.Out, "note: Containerfile.%s: its default changed since it was ejected (railswitch containerfile show %s)\n", name, name); err != nil {
			return err
		}
	}
	return nil
}

// testsCell is a worktree's TESTS column: "passed 5m ago", "failed (exit
// 1) 2h ago", "(stale)" after either when HEAD moved since; "never", or
// "-" without a test task.
func testsCell(t *TestStatus, now time.Time) string {
	switch {
	case t == nil:
		return "-"
	case t.Last == nil:
		return t.State
	}
	s := t.State
	if t.Last.ExitCode != 0 {
		s += " (exit " + strconv.Itoa(t.Last.ExitCode) + ")"
	}
	s += " " + ago(now.Sub(t.Last.EndedAt))
	if t.Stale {
		s += " (stale)"
	}
	return s
}

// ago is d in its largest whole unit: "just now", "5m ago", "3h ago",
// "2d ago".
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m ago"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h ago"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d ago"
}

// agentCell is an agent's AGENT column: "<name>: <state>", marked
// "(running)" while its container runs; "-" without one.
func agentCell(a *AgentRow) string {
	if a == nil {
		return "-"
	}
	switch {
	case a.Running && a.State == "off":
		return a.Name + ": running"
	case a.Running:
		return a.Name + ": " + a.State + " (running)"
	}
	return a.Name + ": " + a.State
}
