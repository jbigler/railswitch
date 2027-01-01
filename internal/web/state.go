package web

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/requests"
)

// Poll cadence (spec "Live updates").
const (
	overviewOpen  = 2 * time.Second  // a project with a page open
	overviewIdle  = 10 * time.Second // every other project
	prIdle        = 5 * time.Minute  // PRs and stacks, with a page open (D235) or a PR to follow up (D326)
	prPending     = 60 * time.Second // the same while a shown PR's checks run, or after a failed read
	usageEvery    = 30 * time.Second // agent usage, only with a page open
	fetchEvery    = 5 * time.Minute  // git fetch --prune origin, only with a page open (D228)
	projectsEvery = 10 * time.Second // project ls
	noteMax       = 200              // characters of a notification's body
	subBuffer     = 256              // events queued per page before it is dropped
	// headGrace is how long after a switch made here an overview that
	// still shows another branch may be one read before it; after that
	// the overview is right (a checkout elsewhere undid the switch).
	headGrace = 10 * time.Second
	// pushSettle is how long after a worktree's pushed commit moved (a
	// push, or a fetch that brought someone else's) the PRs are read:
	// GitHub moves the PR's head and starts its checks in seconds. A
	// pushed commit that keeps moving puts the read off (D252).
	pushSettle = 5 * time.Second
	// pushWindow is how long after that the PRs are read every prPending
	// even with no checks running yet: a push's CI can take a minute to
	// register its checks.
	pushWindow = 3 * time.Minute
)

// projectState is what the pollers know of one project.
type projectState struct {
	row   projectRow
	ov    *overview // nil until the first overview
	ovAt  time.Time // last overview attempt; zero = due now
	ovErr string
	prs   map[string]*pr // by slug
	prAt  time.Time
	prErr string
	prNow bool // Refresh PRs: due at once
	// stacks are the worktrees' gh-stack stacks (by slug), read with the
	// PRs; a failed read leaves the last ones (gh stack is a nicety).
	stacks map[string]*ghStackRow
	// stackAvail: the last stack read found gh stack installed, so the
	// worktree page may offer Get its stack (D230).
	stackAvail bool
	// heads are the worktrees' branches as last known (by slug): from the
	// overview when a branch changes there, and from a stack switch that
	// ended ok, which the overview may not show yet. A stack read made at
	// another branch is stale and never replaces the stack shown (#256).
	heads  map[string]string
	headAt map[string]time.Time // when heads last moved (zero: from the overview)
	// pushed are the worktrees' pushed commits at the last overview (by
	// slug; nil before the first) and pushedAt when one last moved (D252).
	pushed   map[string]string
	pushedAt time.Time
	// stackNow are the worktrees whose stack to read at once, alone and
	// without GitHub's details, after their branch changed (#254).
	stackNow map[string]bool
	// usage is the agents' usage history (D162), read every usageEvery
	// on its own (D225); a failed read leaves the last one.
	usage    *usageDoc
	usageAt  time.Time
	usageNow bool // Refresh PRs: due at once
	// fetchAt is when origin was last fetched for the project from here
	// (D228), fetching is true while one runs, fetchErr is the last
	// fetch's failure ("" when it went well) and fetchErrAt its time.
	fetchAt    time.Time
	fetching   bool
	fetchErr   string
	fetchErrAt time.Time
	kinds      map[string]string // agentKind per slug at the last overview
	known      bool              // kinds holds a first overview (the baseline)
	// followNoted is the last follow-up whose proposals were notified of.
	followNoted string
	// nextTried is the agent status and requests (by slug) that agent
	// request next was last started on, so a hold isn't tried again.
	nextTried map[string]string
	// processTried is the recorded requests this dashboard started
	// processing (D266): each once, so one a run leaves `processing`
	// (killed) isn't run again and again; Process again runs it.
	processTried map[string]bool
	// stepTried is the last job started for each approved proposal, by id.
	stepTried map[string]stepTry
}

// event is one Server-Sent Event, as JSON.
type event struct {
	Type  string   `json:"type"` // html, job or notify
	ID    string   `json:"id,omitempty"`
	HTML  string   `json:"html,omitempty"`
	Title string   `json:"title,omitempty"`
	Body  string   `json:"body,omitempty"`
	URL   string   `json:"url,omitempty"`
	Tag   string   `json:"tag,omitempty"`
	Job   *jobInfo `json:"job,omitempty"`
}

type jobInfo struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Label string `json:"label"`
	State string `json:"state"`
}

// subscriber is one open page's event stream. Its fields past ch are
// guarded by Server.mu.
type subscriber struct {
	prefix, sel string
	sort        sortKey
	days        int // the usage views' range (D187)
	// view is "" for a project's page; "settings" (a settings page) or
	// "new" (the new page, prefix the project it creates) get only the
	// project-level jobs; "library" (the Library page) gets them and the
	// machine-level ones.
	view    string
	ch      chan event
	gone    chan struct{} // closed when the page fell behind
	dropped bool
	sent    map[string]string // fragment id → the HTML last sent
	listKey string            // selection and row order of the list last sent
}

// send queues ev; a page that doesn't keep up is dropped (it reconnects
// and gets the whole state again). Server.mu is held.
func (sub *subscriber) send(ev event) {
	if sub.dropped {
		return
	}
	select {
	case sub.ch <- ev:
	default:
		sub.dropped = true
		close(sub.gone)
	}
}

// diff queues fragment id when it differs from what the page has.
func (sub *subscriber) diff(typ, id, html string, job *jobInfo) {
	if sub.sent[id] == html {
		return
	}
	sub.sent[id] = html
	sub.send(event{Type: typ, ID: id, HTML: html, Job: job})
}

func (s *Server) subscribe(prefix, sel string, k sortKey, days int, view string) *subscriber {
	sub := &subscriber{prefix: prefix, sel: sel, sort: k, days: days, view: view, ch: make(chan event, subBuffer), gone: make(chan struct{}), sent: map[string]string{}}
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.push(sub)
	s.mu.Unlock()
	wake(s.wakeOV)
	wake(s.wakePR)
	return sub
}

func (s *Server) unsubscribe(sub *subscriber) {
	s.mu.Lock()
	delete(s.subs, sub)
	s.mu.Unlock()
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// watched reports whether a page of prefix is open. s.mu is held.
func (s *Server) watched(prefix string) bool {
	for sub := range s.subs {
		if sub.prefix == prefix {
			return true
		}
	}
	return false
}

// pollOnce runs both pollers once (tests).
func (s *Server) pollOnce(ctx context.Context) {
	s.pollOverviews(ctx)
	s.pollStacks(ctx)
	s.pollUsage(ctx)
	s.pollFetch(ctx)
	s.pollPRs(ctx)
}

// loop runs poll now, on every tick and on every wake until ctx ends; a
// nil wakeup means ticks only.
func (s *Server) loop(ctx context.Context, wakeup <-chan struct{}, poll func(context.Context)) {
	t := time.NewTicker(s.tick)
	defer t.Stop()
	for {
		poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-wakeup:
		}
	}
}

// Run polls the projects and forwards job events until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	s.ttyMu.Lock()
	s.ttyBase = ctx
	s.ttyMu.Unlock()
	evs, stop := s.c.Jobs.Subscribe()
	var wg sync.WaitGroup
	wg.Go(func() {
		for ev := range evs {
			s.jobEvent(ev)
		}
	})
	wg.Go(func() { s.loop(ctx, s.wakeOV, s.pollOverviews) })
	wg.Go(func() { s.loop(ctx, s.wakePR, s.pollPRs) })
	wg.Go(func() { s.loop(ctx, s.wakeST, s.pollStacks) })
	wg.Go(func() { s.loop(ctx, nil, s.pollUsage) })
	wg.Go(func() { s.loop(ctx, nil, s.pollFetch) })
	<-ctx.Done()
	stop()
	wg.Wait()
	return nil
}

// pollOverviews refreshes the project list when due, then each due
// project's overview.
func (s *Server) pollOverviews(ctx context.Context) {
	now := s.c.Now()
	s.mu.Lock()
	due := !s.projectsLoaded || now.Sub(s.projectsAt) >= projectsEvery
	s.mu.Unlock()
	if due {
		if err := s.loadProjects(ctx); err != nil {
			log.Printf("dashboard: %v", err)
		}
	}
	type job struct{ prefix, ws string }
	var todo []job
	s.mu.Lock()
	for _, row := range s.projects {
		p := s.state[row.Prefix]
		every := overviewIdle
		if s.watched(row.Prefix) {
			every = overviewOpen
		}
		if p.ovAt.IsZero() || now.Sub(p.ovAt) >= every {
			p.ovAt = now
			todo = append(todo, job{row.Prefix, row.Workspace})
		}
	}
	s.mu.Unlock()
	for _, j := range todo {
		ov, err := readOverview(ctx, s.c.CLI, j.ws)
		if ctx.Err() != nil {
			return
		}
		s.applyOverview(j.prefix, ov, err)
	}
}

// followsChecks reports whether an orchestrator that runs is to be told when a
// worktree's PR's checks fail: the PRs are then read with no page open (D326).
func (p *projectState) followsChecks() bool {
	return p.ov != nil && p.ov.Orchestrator != nil && p.ov.Orchestrator.Running &&
		slices.ContainsFunc(p.ov.Worktrees, func(wt worktree) bool { return wt.Requests.FollowUpChecks })
}

// pollPRs refreshes the PRs of each project with a page open or a PR to
// follow up, every prEvery or at once after Refresh PRs, a branch switch or a
// PR action.
func (s *Server) pollPRs(ctx context.Context) {
	now := s.c.Now()
	type job struct{ prefix, ws string }
	var todo []job
	s.mu.Lock()
	for _, row := range s.projects {
		p := s.state[row.Prefix]
		if p.prNow || (s.watched(row.Prefix) || p.followsChecks()) && (p.prAt.IsZero() || now.Sub(p.prAt) >= p.prEvery(now) || p.pushDue(now)) {
			p.prNow, p.prAt = false, now
			todo = append(todo, job{row.Prefix, row.Workspace})
		}
	}
	s.mu.Unlock()
	// Every project's PRs first, each shown as soon as it is read; then
	// the stacks, which take a gh stack view per stack.
	for _, j := range todo {
		rows, err := readPRs(ctx, s.c.CLI, j.ws)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		if p := s.state[j.prefix]; p != nil {
			if err != nil {
				p.prErr = err.Error()
			} else {
				p.prErr = ""
				was := p.prs
				p.prs = map[string]*pr{}
				for _, r := range rows {
					if h := p.heads[r.Slug]; h != "" && r.Branch != h {
						// Read before a switch it didn't see: keep what
						// is shown; the switch asked for a new read.
						p.prs[r.Slug] = was[r.Slug]
						continue
					}
					p.prs[r.Slug] = r.PR
				}
			}
			s.publish()
		}
		s.mu.Unlock()
	}
	for _, j := range todo {
		stacks, serr := readStacks(ctx, s.c.CLI, j.ws)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		if p := s.state[j.prefix]; p != nil {
			if serr == nil {
				p.stackAvail = stacks.Available
				was := p.stacks
				p.stacks = map[string]*ghStackRow{}
				for i := range stacks.Worktrees {
					r := &stacks.Worktrees[i]
					if !p.current(r) {
						// Read before a checkout this read didn't see: keep
						// what is shown; the checkout asked for a new read.
						if old := was[r.Slug]; old != nil {
							p.stacks[r.Slug] = old
						}
						continue
					}
					if stacks.Available && (r.Stack != nil || r.Error != "") {
						p.stacks[r.Slug] = r
					}
				}
			}
			s.publish()
		}
		s.mu.Unlock()
	}
}

// prEvery is how often the project's PRs and stacks are read (D235):
// prPending while a PR it shows, a worktree's or a stack branch's, has
// checks running (a push's CI reports within a minute), the last read
// failed or a pushed commit moved within pushWindow (D252), else prIdle:
// the user makes most changes, and those that end here (a branch switch,
// a merge, Refresh PRs) read at once, as does a push (pushDue).
func (p *projectState) prEvery(now time.Time) time.Duration {
	if p.prErr != "" || !p.pushedAt.IsZero() && now.Sub(p.pushedAt) < pushWindow {
		return prPending
	}
	for _, pr := range p.prs {
		if pr != nil && (pr.State == "open" || pr.State == "draft") && pr.Checks == "pending" {
			return prPending
		}
	}
	for _, r := range p.stacks {
		if r == nil || r.Stack == nil {
			continue
		}
		for _, b := range r.Stack.Branches {
			if b.PR != nil && b.PR.Checks == "pending" {
				return prPending
			}
		}
	}
	return prIdle
}

// pushDue reports whether a pushed commit moved since the PRs were last
// read, pushSettle ago or more (D252).
func (p *projectState) pushDue(now time.Time) bool {
	return !p.pushedAt.IsZero() && p.pushedAt.After(p.prAt) && now.Sub(p.pushedAt) >= pushSettle
}

// loadProjects reads project ls; projects whose workspace is missing are
// left out.
func (s *Server) loadProjects(ctx context.Context) error {
	rows, err := readProjects(ctx, s.c.CLI)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projectsAt = s.c.Now()
	if err != nil {
		return err
	}
	s.projectsLoaded = true
	s.projects = s.projects[:0]
	seen := map[string]bool{}
	for _, r := range rows {
		if r.WorkspaceMissing || seen[r.Prefix] {
			continue
		}
		seen[r.Prefix] = true
		s.projects = append(s.projects, r)
		if p := s.state[r.Prefix]; p != nil {
			p.row = r
		} else {
			s.state[r.Prefix] = &projectState{row: r}
		}
	}
	for prefix := range s.state {
		if !seen[prefix] {
			delete(s.state, prefix)
		}
	}
	s.publish()
	return nil
}

// applyOverview stores a project's overview, notifies of agents that
// started waiting, and updates the pages. The poll time was set when the
// read was scheduled, so a job ending during the read keeps it due.
func (s *Server) applyOverview(prefix string, ov overview, err error) {
	for _, spec := range s.storeOverview(prefix, ov, err) {
		if startHook != nil {
			startHook(spec)
		}
		if _, err := s.c.Jobs.Start(context.Background(), spec); err != nil {
			s.mu.Lock()
			if p := s.state[prefix]; p != nil { // try again at the next overview
				if id, ok := strings.CutPrefix(spec.Label, processLabel("")); ok {
					delete(p.processTried, id)
				} else if id := proposalOf(spec); id != "" {
					delete(p.stepTried, id) // busy
				} else {
					delete(p.nextTried, spec.Slug) // busy
				}
			}
			s.mu.Unlock()
		}
	}
}

// nextLabel is the label of a job that moves a worktree's requests on.
const nextLabel = "agent request next"

// requestsDue is a job for each worktree of ov whose requests can move on
// (lifecycle.RequestsDue), once per agent status and list: a hold isn't tried
// again. It marks them tried. s.mu is held.
func (s *Server) requestsDue(p *projectState, ov overview) []jobs.Spec {
	var out []jobs.Spec
	for _, wt := range ov.withRequests() {
		if !wt.Requests.Next {
			delete(p.nextTried, wt.Slug)
			continue
		}
		try := wt.Requests.key()
		if wt.Agent != nil {
			try += fmt.Sprint(" ", wt.Agent.TS, wt.Agent.Running)
		}
		if p.nextTried[wt.Slug] == try {
			continue
		}
		if p.nextTried == nil {
			p.nextTried = map[string]string{}
		}
		p.nextTried[wt.Slug] = try
		out = append(out, jobs.Spec{Project: p.row.Prefix, Slug: wt.Slug, Label: nextLabel, Dir: p.row.Workspace,
			Argv: []string{s.c.Exe, "-C", p.row.Workspace, "-w", wt.Slug, "agent", "request", "next"}})
	}
	return out
}

// storeOverview is applyOverview under s.mu; it returns the jobs
// to start.
func (s *Server) storeOverview(prefix string, ov overview, err error) []jobs.Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.state[prefix]
	if p == nil {
		return nil
	}
	if err != nil {
		p.ovErr = err.Error()
		s.publish()
		return nil
	}
	p.ovErr = ""
	kinds := map[string]string{}
	var notes []event
	for _, wt := range ov.Worktrees {
		k := wt.kind()
		if phrase, ok := notePhrases[k]; ok && p.known && p.kinds[wt.Slug] != k {
			notes = append(notes, event{
				Type:  "notify",
				Title: fmt.Sprintf("%s / %s %s", prefix, wt.Slug, phrase),
				Body:  cutRunes(wt.said(), noteMax),
				URL:   "/p/" + prefix + "/" + wt.Slug,
				Tag:   prefix + "/" + wt.Slug,
			})
		}
		kinds[wt.Slug] = k
	}
	// None goes while a proposal waits, so one that waits while the
	// orchestrator has a follow-up was made during it, maybe with nobody on its
	// page (D322): said once.
	if o := ov.Orchestrator; o != nil && o.Requests.Open != nil && o.Requests.Open.Kind == requests.KindFollowUp && p.followNoted != o.Requests.Open.ID &&
		slices.ContainsFunc(ov.Proposals, func(x proposalStep) bool { return x.State == "waiting" }) {
		if p.known {
			notes = append(notes, event{Type: "notify", Title: prefix + " / the orchestrator proposes what comes next",
				Body: "After work you marked Follow up. It waits for your click.", URL: orchestratorURL(prefix), Tag: prefix + "/" + naming.OrchestratorSlug})
		}
		p.followNoted = o.Requests.Open.ID
	}
	// A checkout made outside the dashboard (git switch in a terminal, #191):
	// the PR and stack shown are the branch before's until they are read
	// again. headMoved shows the stack at the new branch and reads it
	// again at once, as a switch made here does. An overview that still
	// shows the branch before a switch made here is one read before it,
	// for headGrace.
	was := map[string]string{}
	if p.ov != nil {
		for _, wt := range p.ov.Worktrees {
			was[wt.Slug] = wt.Branch
		}
	}
	if p.heads == nil {
		p.heads = map[string]string{}
	}
	now := s.c.Now()
	for _, wt := range ov.Worktrees {
		b, seen := was[wt.Slug]
		h, known := p.heads[wt.Slug]
		switch {
		case !known:
			p.heads[wt.Slug] = wt.Branch
		case wt.Branch == h:
		case seen && b != wt.Branch, now.Sub(p.headAt[wt.Slug]) >= headGrace:
			// A checkout this page didn't make, or one that undid a
			// switch made here before the overview ever showed it.
			s.headMoved(p, wt.Slug, wt.Branch)
		}
	}
	// A push made outside the dashboard (D252): its worktree's pushed
	// commit moves, or appears with a new branch's first push. The first
	// overview, and a worktree new since the last, set the baseline; a
	// branch switch moves it too, and reads at once already (headMoved);
	// the base worktree has no PR, and its origin branch moves with every
	// fetch of a busy repo.
	pushed := map[string]string{}
	for _, wt := range ov.Worktrees {
		if old, seen := p.pushed[wt.Slug]; seen && old != wt.Pushed && !wt.Base && was[wt.Slug] == wt.Branch {
			p.pushedAt = now
		}
		pushed[wt.Slug] = wt.Pushed
	}
	p.pushed = pushed
	p.kinds, p.known, p.ov = kinds, true, &ov
	for sub := range s.subs {
		for _, n := range notes {
			sub.send(n)
		}
	}
	s.publish()
	due := slices.Concat(s.requestsDue(p, ov), s.processDue(p, ov))
	// Zero: a job ended, or a proposal was approved, since this overview was
	// asked for. It may show the ended step as running; the next one is due.
	if !p.ovAt.IsZero() {
		due = append(due, s.proposalsDue(p, ov)...)
	}
	return due
}

// processLabel is the label of a job processing recorded request id.
func processLabel(id string) string { return "process recording " + id }

// processSpec is the side job processing recorded request id of worktree
// slug: it waits its turn on the machine itself (D266), so it holds up
// none of the worktree's jobs.
func (s *Server) processSpec(row projectRow, slug, id string) jobs.Spec {
	return jobs.Spec{Project: row.Prefix, Slug: slug, Label: processLabel(id), Dir: row.Workspace, Side: true,
		Argv: []string{s.c.Exe, "-C", row.Workspace, "-w", slug, "agent", "request", "process", id}}
}

// processDue is the recorded requests of ov still processing with no job
// of this dashboard on them: just sent, or left when a dashboard stopped.
// One a job already processes (Process again after a restart) is left to
// it. It marks them tried. s.mu is held (the jobs hub never takes it).
func (s *Server) processDue(p *projectState, ov overview) []jobs.Spec {
	var out []jobs.Spec
	for _, wt := range ov.withRequests() {
		for _, id := range wt.Processing {
			if !attachments.ValidID(id) || p.processTried[id] || s.processing(p.row.Prefix, wt.Slug, id) {
				continue
			}
			if p.processTried == nil {
				p.processTried = map[string]bool{}
			}
			p.processTried[id] = true
			out = append(out, s.processSpec(p.row, wt.Slug, id))
		}
	}
	return out
}

// cutRunes is s cut to n characters.
func cutRunes(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// jobEvent updates the jobs of the pages of the job's project; a job that
// ended makes its project's overview due.
func (s *Server) jobEvent(ev jobs.Event) {
	j := ev.Job
	s.mu.Lock()
	defer s.mu.Unlock()
	info := &jobInfo{ID: j.ID, Slug: j.Spec.Slug, Label: j.Spec.Label, State: string(j.State)}
	for sub := range s.subs {
		if sub.prefix != j.Spec.Project && (sub.view != "library" || j.Spec.Project != machineKey) {
			continue
		}
		if sub.view == "office" {
			s.pushCyber(sub)
			continue
		}
		html, err := render("jobs", s.subJobs(sub, s.pageJobs(sub.prefix, sub.view == "library")))
		if err != nil {
			log.Printf("dashboard: %v", err)
			continue
		}
		sub.diff("job", "jobs", html, info)
	}
	if strings.HasPrefix(j.Spec.Label, switchLabel) && j.State == jobs.StateRunning {
		s.publish() // the stack shows the branch switching, the others not to click
	}
	if p := s.state[j.Spec.Project]; p != nil && j.State != jobs.StateRunning {
		p.ovAt = time.Time{}
		wake(s.wakeOV)
		if branch, ok := strings.CutPrefix(j.Spec.Label, switchLabel); ok {
			if j.State == jobs.StateOK {
				s.headMoved(p, j.Spec.Slug, branch)
			} else {
				p.prNow = true
				wake(s.wakePR)
			}
			s.publish() // ended either way: the switching mark goes
		}
		if prChanged(j.Spec.Label) {
			p.prNow = true
			wake(s.wakePR)
		}
		if strings.HasPrefix(j.Spec.Label, checkoutLabel) {
			// The stack is tracked now, often on the same branch, which
			// moves no HEAD: read it at once, so Get its stack goes.
			if p.stackNow == nil {
				p.stackNow = map[string]bool{}
			}
			p.stackNow[j.Spec.Slug] = true
			p.prNow = true
			wake(s.wakeST)
			wake(s.wakePR)
		}
	}
}

// pollUsage reads the agents' usage history of each project with a page
// open, every usageEvery or at once after Refresh PRs. It is a local
// file the overview poll adds to, so it is read on its own, not behind
// the PR poll's GitHub queries (D225).
func (s *Server) pollUsage(ctx context.Context) {
	now := s.c.Now()
	type job struct{ prefix, ws string }
	var todo []job
	s.mu.Lock()
	for _, row := range s.projects {
		p := s.state[row.Prefix]
		if p.usageNow || s.watched(row.Prefix) && (p.usageAt.IsZero() || now.Sub(p.usageAt) >= usageEvery) {
			p.usageNow, p.usageAt = false, now
			todo = append(todo, job{row.Prefix, row.Workspace})
		}
	}
	s.mu.Unlock()
	for _, j := range todo {
		usage, err := readUsage(ctx, s.c.CLI, j.ws)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			continue
		}
		s.mu.Lock()
		if p := s.state[j.prefix]; p != nil {
			p.usage = &usage
			s.publish()
		}
		s.mu.Unlock()
	}
}

// pollFetch fetches origin (`branch fetch`: git fetch --prune) for each
// project with a page open, every fetchEvery (D228), so branch upstreams
// and gone marks stay fresh. It is not a job: a failure is kept and the
// Branches page shows it.
func (s *Server) pollFetch(ctx context.Context) {
	now := s.c.Now()
	type job struct{ prefix, ws string }
	var todo []job
	s.mu.Lock()
	for _, row := range s.projects {
		p := s.state[row.Prefix]
		if s.watched(row.Prefix) && !p.fetching && (p.fetchAt.IsZero() || now.Sub(p.fetchAt) >= fetchEvery) {
			todo = append(todo, job{row.Prefix, row.Workspace})
		}
	}
	s.mu.Unlock()
	for _, j := range todo {
		s.fetchOrigin(ctx, j.prefix, j.ws)
		if ctx.Err() != nil {
			return
		}
	}
}

// fetchDue reports whether prefix's origin was last fetched from here
// over fetchEvery ago (or never), with no fetch running.
func (s *Server) fetchDue(prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.state[prefix]
	return p != nil && !p.fetching && (p.fetchAt.IsZero() || s.c.Now().Sub(p.fetchAt) >= fetchEvery)
}

// fetchOrigin runs `branch fetch` for project prefix and records when and
// how it went; one runs at a time per project.
func (s *Server) fetchOrigin(ctx context.Context, prefix, ws string) {
	s.mu.Lock()
	p := s.state[prefix]
	if p == nil || p.fetching {
		s.mu.Unlock()
		return
	}
	p.fetching, p.fetchAt = true, s.c.Now()
	s.mu.Unlock()
	_, err := s.c.CLI.Run(ctx, "-C", ws, "branch", "fetch")
	s.mu.Lock()
	defer s.mu.Unlock()
	p.fetching = false
	if ctx.Err() != nil {
		return
	}
	p.fetchErr, p.fetchErrAt = "", time.Time{}
	if err != nil {
		p.fetchErr, p.fetchErrAt = strings.TrimSpace(err.Error()), s.c.Now()
	}
}

// headMoved records that worktree slug is now on branch: its stack marks
// branch HEAD at once, a quick read of that stack alone follows
// (pollStacks), and the PRs and every stack with GitHub's details are
// read again behind it, which takes longer. s.mu is held.
func (s *Server) headMoved(p *projectState, slug, branch string) {
	if p.heads == nil {
		p.heads = map[string]string{}
	}
	if p.headAt == nil {
		p.headAt = map[string]time.Time{}
	}
	if p.stackNow == nil {
		p.stackNow = map[string]bool{}
	}
	p.heads[slug], p.headAt[slug] = branch, s.c.Now()
	p.switched(slug, branch)
	// The PR shown is the branch before's until pr ls reads it again,
	// seconds: show the new branch's as its stack last had it, else none.
	if p.prs == nil {
		p.prs = map[string]*pr{}
	}
	p.prs[slug] = p.prFromStack(slug, branch)
	p.stackNow[slug] = true
	p.prNow = true
	wake(s.wakeST)
	wake(s.wakePR)
}

// current reports whether stack read r was made at its worktree's branch
// as last known; one made before a checkout is stale (#256). A read that
// doesn't say, or a worktree whose branch isn't known yet, counts as
// current.
// prFromStack is branch's PR as worktree slug's stack last had it, in pr
// ls's terms: no title or review app, its URL from another PR's; nil when
// the stack has no PR for it. s.mu is held.
func (p *projectState) prFromStack(slug, branch string) *pr {
	r := p.stacks[slug]
	if r == nil || r.Stack == nil {
		return nil
	}
	for _, b := range r.Stack.Branches {
		if b.Name != branch || b.PR == nil {
			continue
		}
		sp := b.PR
		out := &pr{Number: sp.Number, State: sp.State, Checks: sp.Checks, Review: sp.Review,
			Additions: sp.Additions, Deletions: sp.Deletions, Files: sp.Files}
		for _, o := range p.prs {
			if repo := prRepo(o); repo != "" {
				out.URL = repo + strconv.Itoa(sp.Number)
				break
			}
		}
		return out
	}
	return nil
}

func (p *projectState) current(r *ghStackRow) bool {
	want, read := p.heads[r.Slug], r.readBranch()
	return want == "" || read == "" || want == read
}

// pollStacks reads, alone and without GitHub's details, the stack of each
// worktree whose branch just changed (#254): a full stack ls reads every
// worktree and asks GitHub about every open branch, slow on a big stack.
// The details already known of the same PRs carry over until the PR poll
// reads them again.
func (s *Server) pollStacks(ctx context.Context) {
	type job struct{ prefix, ws, slug string }
	var todo []job
	s.mu.Lock()
	for _, row := range s.projects {
		p := s.state[row.Prefix]
		for _, slug := range slices.Sorted(maps.Keys(p.stackNow)) {
			todo = append(todo, job{row.Prefix, row.Workspace, slug})
		}
		p.stackNow = nil
	}
	s.mu.Unlock()
	for _, j := range todo {
		doc, err := readStackQuick(ctx, s.c.CLI, j.ws, j.slug)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			continue // the PR poll reads it again anyway
		}
		s.mu.Lock()
		if p := s.state[j.prefix]; p != nil {
			for i := range doc.Worktrees {
				if r := &doc.Worktrees[i]; r.Slug == j.slug {
					p.quickStack(r, doc.Available)
				}
			}
			s.publish()
		}
		s.mu.Unlock()
	}
}

// quickStack stores quick read r of one worktree's stack unless it is
// stale, with the draft, checks, review and line counts last read for the
// same PRs.
// s.mu is held.
func (p *projectState) quickStack(r *ghStackRow, available bool) {
	if !p.current(r) {
		return
	}
	if !available || r.Stack == nil && r.Error == "" {
		delete(p.stacks, r.Slug)
		return
	}
	if r.Stack != nil {
		known := map[int]*ghStackPR{}
		for _, old := range p.stacks {
			if old.Stack == nil {
				continue
			}
			for _, b := range old.Stack.Branches {
				if b.PR != nil {
					known[b.PR.Number] = b.PR
				}
			}
		}
		for i := range r.Stack.Branches {
			b := &r.Stack.Branches[i]
			if b.PR == nil || b.PR.State != "open" || known[b.PR.Number] == nil {
				continue
			}
			k, pr := known[b.PR.Number], *b.PR
			if k.State == "draft" {
				pr.State = "draft"
			}
			pr.Checks, pr.Review = k.Checks, k.Review
			pr.Additions, pr.Deletions, pr.Files = k.Additions, k.Deletions, k.Files
			b.PR = &pr
		}
	}
	if p.stacks == nil {
		p.stacks = map[string]*ghStackRow{}
	}
	p.stacks[r.Slug] = r
}

// switchLabel starts the label of a job checking out a stack branch.
const switchLabel = "stack switch "

// checkoutLabel starts the label of a job getting a PR's whole stack.
const checkoutLabel = "get the stack of #"

// switching is the branch a running stack switch of worktree slug checks
// out, "" for none. s.mu is held.
func (s *Server) switching(prefix, slug string) string {
	for _, j := range s.c.Jobs.Jobs(prefix, slug) {
		if b, ok := strings.CutPrefix(j.Spec.Label, switchLabel); ok && j.State == jobs.StateRunning {
			return b
		}
	}
	return ""
}

// stackBranch reports whether branch is an open branch of worktree
// slug's stack, other than the current one, as last read. s.mu is not held.
func (s *Server) stackBranch(prefix, slug, branch string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.state[prefix]
	if p == nil || p.stacks[slug] == nil || p.stacks[slug].Stack == nil {
		return false
	}
	return slices.ContainsFunc(p.stacks[slug].Stack.Branches, func(b ghStackBranch) bool { return b.Name == branch && !b.Merged && !b.Current })
}

// stackPR is worktree slug's open PR when Get its stack may run for it
// (D230): gh stack installed, the PR open or draft, its branch in no stack
// read; 0 otherwise.
func (s *Server) stackPR(prefix, slug string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.state[prefix]
	if p == nil || !p.stackAvail || p.stacks[slug] != nil {
		return 0
	}
	if pr := p.prs[slug]; pr != nil && (pr.State == "open" || pr.State == "draft") {
		return pr.Number
	}
	return 0
}

// switched marks branch current in worktree slug's stack, as a finished
// switch left it, until the stacks are read again. s.mu is held.
func (p *projectState) switched(slug, branch string) {
	r := p.stacks[slug]
	if r == nil || r.Stack == nil {
		return
	}
	st := *r.Stack
	st.Current = branch
	st.Branches = slices.Clone(st.Branches)
	for i := range st.Branches {
		st.Branches[i].Current = st.Branches[i].Name == branch
	}
	p.stacks[slug] = &ghStackRow{Slug: r.Slug, Stack: &st}
}

// publish brings every page up to date. s.mu is held.
func (s *Server) publish() {
	for sub := range s.subs {
		s.push(sub)
	}
}

// push sends sub the fragments that changed since it last got them: a
// row on its own while the list's order, groups and selection stay, else
// the whole list. s.mu is held.
func (s *Server) push(sub *subscriber) {
	if sub.view == "office" {
		s.pushCyber(sub)
		return
	}
	shown := sub.prefix
	if sub.view == "new" {
		shown = "" // the header and switcher of no project
	}
	pv := s.pageData(shown, sub.sel, sub.sort, sub.days)
	for _, f := range []struct {
		id   string
		data any
	}{{"header", pv.Header}, {"projects", pv.Projects}, {"strip", pv.Strip}, {"msgbar", pv.Banner}} {
		html, err := render(f.id, f.data)
		if err != nil {
			log.Printf("dashboard: %v", err)
			return
		}
		sub.diff("html", f.id, html, nil)
	}
	if sub.view != "" {
		html, err := render("jobs", s.subJobs(sub, s.pageJobs(sub.prefix, sub.view == "library")))
		if err != nil {
			log.Printf("dashboard: %v", err)
			return
		}
		sub.diff("html", "jobs", html, nil)
		return
	}
	rows := make([]string, len(pv.List.Rows))
	keys := []string{pv.Sel}
	for i, r := range pv.List.Rows {
		html, err := render("row", r)
		if err != nil {
			log.Printf("dashboard: %v", err)
			return
		}
		rows[i] = html
	}
	// A row that moves to another group (its state changed) moves too.
	for _, g := range pv.List.Groups {
		keys = append(keys, g.Name)
		for _, r := range g.Rows {
			keys = append(keys, r.Slug)
		}
	}
	if key := strings.Join(keys, "\x00"); key != sub.listKey {
		html, err := render("list", pv.List)
		if err != nil {
			log.Printf("dashboard: %v", err)
			return
		}
		sub.listKey = key
		for i, r := range pv.List.Rows {
			sub.sent[r.ID] = rows[i]
		}
		sub.diff("html", "list", html, nil)
	} else {
		for i, r := range pv.List.Rows {
			sub.diff("html", r.ID, rows[i], nil)
		}
	}
	for _, f := range []struct {
		id   string
		data any
	}{{"usage", pv.Usage}, {"detail", pv.Detail}, {"jobs", pv.Jobs}} {
		html, err := render(f.id, f.data)
		if err != nil {
			log.Printf("dashboard: %v", err)
			return
		}
		sub.diff("html", f.id, html, nil)
	}
}

// subJobs is the jobs fragment of sub's page: the selected worktree's
// with the project's, or on a settings or new page the project's alone.
// s.mu is held.
func (s *Server) subJobs(sub *subscriber, snaps []jobs.Snapshot) jobsView {
	rows, sel := s.rows(sub.prefix, sub.sort, sub.sel)
	if sub.view != "" {
		sel = ""
	}
	v := newJobs(snaps, rows, sel)
	v.Fold = sub.view == ""
	return v
}

// rows is prefix's worktrees with their PRs sorted by k, and the slug
// selected: sel when it exists, else the first row's. s.mu is held.
func (s *Server) rows(prefix string, k sortKey, sel string) ([]row, string) {
	p := s.state[prefix]
	if p == nil || p.ov == nil {
		return nil, ""
	}
	rows := make([]row, 0, len(p.ov.Worktrees))
	found := false
	colors := wtColorsOf(p.ov.Worktrees)
	for _, wt := range p.ov.Worktrees {
		rows = append(rows, row{WT: wt, Color: colors[wt.Slug], PR: p.prs[wt.Slug], Stacked: p.stacks[wt.Slug], StackAvail: p.stackAvail, Now: s.c.Now(), DefaultAgent: p.ov.DefaultAgent, NvimUpdate: p.ov.NvimUpdate})
		found = found || wt.Slug == sel
	}
	sortRows(rows, k)
	if !found {
		sel = ""
		if len(rows) > 0 {
			sel = rows[0].WT.Slug
		}
	}
	return rows, sel
}

// pageData is everything a page of prefix shows. s.mu is held.
func (s *Server) pageData(prefix, sel string, k sortKey, days int) pageView {
	rows, sel := s.rows(prefix, k, sel)
	need := 0
	repoURL := ""
	var orch *orchHeader
	if p := s.state[prefix]; p != nil && p.ov != nil {
		repoURL, orch = p.ov.RepoURL, newOrchHeader(prefix, *p.ov)
	}
	var strip stripView
	var projects projectsView
	var waiting, elsewhere []waitItem
	for i, pj := range s.projects {
		p := s.state[pj.Prefix]
		item := switchItem{Prefix: pj.Prefix, URL: "/p/" + pj.Prefix, Worktrees: pj.Worktrees, Current: pj.Prefix == prefix}
		if i < 9 {
			item.N = i + 1
		}
		if p.ov != nil {
			item.Worktrees = len(p.ov.Worktrees)
			item.Review = p.ov.ReviewPending
			for _, wt := range p.ov.Worktrees {
				kind := wt.kind()
				wv := switchWT{Slug: wt.Slug, URL: "/p/" + pj.Prefix + "/" + wt.Slug, Need: needsInput(kind)}
				item.WTs = append(item.WTs, wv)
				if wt.State == "up" || wt.State == "partial" {
					item.Running++
				}
				if !wv.Need {
					continue
				}
				item.Need++
				if pj.Prefix == prefix {
					waiting = append(waiting, newWait(prefix, wt, kind, false))
				} else {
					elsewhere = append(elsewhere, newWait(pj.Prefix, wt, kind, true))
					strip.Items = append(strip.Items, stripItem{Text: fmt.Sprintf("◆ %s / %s · %s", pj.Prefix, wt.Slug, notePhrases[kind]), URL: wv.URL})
				}
			}
		}
		need += item.Need
		projects.Items = append(projects.Items, item)
	}
	var banner bannerView
	if p := s.state[prefix]; p != nil {
		if p.ovErr != "" {
			banner.Lines = append(banner.Lines, "Status unavailable: "+p.ovErr)
		}
		if p.prErr != "" {
			banner.Lines = append(banner.Lines, "PRs unavailable: "+p.prErr)
		}
		if p.ov != nil {
			if p.ov.ReviewPending {
				banner.Review = reviewURL(prefix)
			}
			for _, sw := range p.ov.SignerWarnings {
				banner.Signers = append(banner.Signers, signerWarningText(sw))
			}
			for _, name := range p.ov.DefaultsChanged {
				banner.Defaults = append(banner.Defaults, bannerDefault{Name: name, URL: "/p/" + prefix + "/images/edit/" + name})
			}
			if p.ov.TemplateUpdate && p.ov.Template != nil {
				banner.Template = &bannerTemplate{Ref: p.ov.Template.Ref, URL: settingsURL(prefix) + "#template"}
			}
		}
	}
	pv := pageView{
		Title: title(need), Prefix: prefix, Sel: sel, Sort: k.String(), Days: days,
		Header: headerView{Prefix: prefix, Need: need, Waiting: append(waiting, elsewhere...), Terms: s.ttyOpen(), TermsMax: ttyMax, RepoURL: repoURL, Orch: orch}, Projects: projects, Strip: strip, Banner: banner,
		Detail: detailView{Empty: true},
		Jobs:   newJobs(s.c.Jobs.Jobs(prefix, ""), rows, sel),
	}
	pv.Jobs.Fold = true
	var usage *usageDoc
	if p := s.state[prefix]; p != nil {
		usage = p.usage
	}
	pv.List = newList(prefix, rows, sel, k, days, usage.tokens(days))
	wtURL := func(slug string) string { return "/p/" + prefix + "/" + slug + pageQuery(k, days) }
	colors := map[string]string{}
	for _, r := range rows {
		colors[r.WT.Slug] = r.Color
	}
	pv.Usage = newUsage(usage, days, usageLinks("/p/"+prefix+"/"+sel, k, days), wtURL, colors)
	for _, r := range rows {
		if r.WT.Slug == sel {
			pv.Detail = newDetail(prefix, r, projectPRRepo(rows))
			pv.Detail.UsageCard = newUsageCard(usage, sel, days, usageLinks("/p/"+prefix+"/"+sel, k, days))
			pv.Detail.Switching = s.switching(prefix, sel)
		}
	}
	return pv
}
