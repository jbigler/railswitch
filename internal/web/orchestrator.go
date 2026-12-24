package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
)

// The Orchestrator page (D280): its agent's terminal, and a card per
// proposal (D275). The page reads its cards again when the header, which
// the event stream keeps current, says a proposal changed; the dashboard
// runs each approved proposal's steps as jobs (proposalsDue).

// orchestrator is the project's orchestrator in the overview.
type orchestrator struct {
	Agent   string `json:"agent"`
	Running bool   `json:"running"`
	Tools   bool   `json:"tools"` // its agent is connected to railswitch's tools
	// Its status, and the requests sent to it (D282).
	State      string        `json:"state"`
	Reply      bool          `json:"reply"`
	TS         int64         `json:"ts"`
	Requests   requestsState `json:"requests"`
	Processing []string      `json:"processing"`
}

// worktree is o as the worktree its requests are kept under: with
// -w orchestrator the commands for them work as a worktree's.
func (o *orchestrator) worktree() worktree {
	return worktree{Slug: naming.OrchestratorSlug, Requests: o.Requests, Processing: o.Processing,
		Agent: &agent{Name: o.Agent, Running: o.Running, State: o.State, Reply: o.Reply, TS: o.TS}}
}

// withRequests is ov's worktrees, and its orchestrator as one: all that have
// requests.
func (ov overview) withRequests() []worktree {
	if ov.Orchestrator == nil {
		return ov.Worktrees
	}
	return append(slices.Clone(ov.Worktrees), ov.Orchestrator.worktree())
}

// proposalStep is a proposal that hasn't ended, in the overview.
type proposalStep struct {
	ID       int    `json:"id"`
	State    string `json:"state"`
	Step     string `json:"step"`
	Worktree string `json:"worktree"`
	Approved int64  `json:"approved"`
	Started  int64  `json:"started"`
	Error    string `json:"error"`
}

// key names one try of p's step.
func (p proposalStep) key() string {
	return fmt.Sprint(p.ID, p.Step, p.Approved, p.Started)
}

// orchHeader is the header's link to the Orchestrator page. Key changes
// whenever the page's cards do.
type orchHeader struct {
	URL     string
	Waiting int // proposals that wait for the user, failed ones included
	Key     string
}

func orchestratorURL(prefix string) string {
	return "/p/" + prefix + "/" + naming.OrchestratorSlug
}

func newOrchHeader(prefix string, ov overview) *orchHeader {
	if ov.Orchestrator == nil {
		return nil
	}
	o := ov.Orchestrator
	h := &orchHeader{URL: orchestratorURL(prefix), Key: fmt.Sprint(o.Running, o.Tools, o.Processing, o.Requests.key())}
	for _, p := range ov.Proposals {
		if p.State == "waiting" || p.Error != "" {
			h.Waiting++
		}
		h.Key += fmt.Sprint(" ", p.ID, p.State, p.key(), len(p.Error))
	}
	for _, wt := range ov.Worktrees {
		if o := wt.Requests.Open; o != nil && o.asks() {
			h.Key += " " + wt.Slug + wt.Requests.key()
		}
	}
	return h
}

// proposal is one of `proposal ls` (docs/json.md).
type proposal struct {
	proposalStep
	Kind      string   `json:"kind"`
	FromIssue int      `json:"from_issue"`
	FromPR    int      `json:"from_pr"`
	Branch    string   `json:"branch"`
	Base      string   `json:"base"`
	Answers   string   `json:"answers"`
	Request   string   `json:"request"`
	FollowUp  bool     `json:"follow_up"`
	Title     string   `json:"title"`
	Text      string   `json:"text"`
	Warnings  []string `json:"warnings"`
	Ended     int64    `json:"ended"`
	Number    int      `json:"number"`
	URL       string   `json:"url"`
	Hash      string   `json:"hash"`
}

// Heading is what the card asks for.
func (p proposal) Heading() string {
	switch {
	case p.Kind == "issue":
		return "New issue"
	case p.Kind == "work" && p.Answers != "":
		return "Answer for " + p.Worktree
	case p.Kind == "work":
		return "Work for " + p.Worktree
	case p.FromPR != 0:
		return fmt.Sprintf("New worktree for PR #%d", p.FromPR)
	case p.FromIssue != 0:
		return fmt.Sprintf("New worktree for issue #%d", p.FromIssue)
	}
	return "New worktree"
}

// Go is the approve button's text.
func (p proposal) Go() string {
	switch {
	case p.State == "approved":
		return "Try again"
	case p.Kind == "issue":
		return "Open the issue"
	case p.Kind == "work":
		return "Send"
	}
	return "Start"
}

// Now is what an approved proposal is doing.
func (p proposal) Now() string {
	if p.Started == 0 {
		return "Waiting its turn"
	}
	switch p.Step {
	case "add":
		return "Adding the worktree"
	case "start":
		return "Starting " + p.Worktree + " and its agent"
	case "open":
		return "Opening the issue"
	}
	return "Giving it to the agent in " + p.Worktree
}

// What is what an ended proposal was, in a line.
func (p proposal) What() string {
	switch {
	case p.Kind == "issue" && p.Number != 0:
		return fmt.Sprintf("#%d %s", p.Number, p.Title)
	case p.Kind == "issue":
		return p.Title
	case p.Worktree != "":
		return p.Worktree
	}
	return p.Branch
}

// Did is what came of an ended proposal, and when.
func (p proposal) Did() string {
	did := p.State
	if p.State == "done" {
		did = map[string]string{"worktree": "started", "work": "sent", "issue": "opened"}[p.Kind]
	}
	return did + " " + time.Unix(p.Ended, 0).Format("Jan 2 15:04")
}

// Open reports whether p waits for the user: its card can be edited.
func (p proposal) Open() bool { return p.State == "waiting" || p.Error != "" }

// CanFollowUp reports whether p has the Follow up tick: an answer belongs to
// a request that has its own (D321).
func (p proposal) CanFollowUp() bool { return p.Kind != "issue" && p.Answers == "" }

// NewBranch reports whether the branch's name can still be changed.
func (p proposal) NewBranch() bool { return p.Kind == "worktree" && p.Base != "" && p.Worktree == "" }

// OnWorktree reports whether p's step runs as a job of its worktree, whose
// page lists it; the other steps' jobs are on the Orchestrator page.
func (p proposal) OnWorktree() bool { return p.Step == "start" || p.Step == "send" }

// Sig changes whenever p's card does.
func (p proposal) Sig() string { return fmt.Sprint(p.State, p.key(), p.Error, p.Hash) }

type orchestratorView struct {
	Title, Prefix string
	Header        headerView
	Projects      projectsView
	Strip         stripView
	Banner        bannerView
	Jobs          jobsView
	Cards         cardsView
	TTY, StopURL  string
	ConfigURL     string // the orchestrator config dialog (D297)
}

type cardsView struct {
	URL, Prefix  string
	Error        string
	Orchestrator orchestrator
	Asks         []askCard      // the worktrees' requests that need the user
	Open, Run    []proposalCard // those that wait for the user, and those approved
	Done         []proposal     // newest first
}

type proposalCard struct {
	P           proposal
	URL, Prefix string // the page's, and the project
}

// askCard is a worktree's request that needs the user or ended without a
// report (D307). ID names one turn of it: what the agent asks next is a card
// of its own, never this one changed under the pointer (D290).
type askCard struct {
	ID, Request   string
	Slug, WT, URL string // URL + "/<verb>" is what the buttons post to
	Line, Summary string
	Suggestions   []string
	NoReport      bool
}

func askCards(prefix string, wts []worktree) (cards []askCard) {
	for _, wt := range wts {
		o := wt.Requests.Open
		if o == nil || !o.asks() || !attachments.ValidID(o.ID) {
			continue
		}
		line, _, _ := strings.Cut(o.Text, "\n")
		cards = append(cards, askCard{ID: fmt.Sprint(wt.Slug, " ", o.ID, " ", o.Judged), Request: o.ID,
			Slug: wt.Slug, WT: "/p/" + prefix + "/" + wt.Slug, URL: orchestratorURL(prefix) + "/request/" + wt.Slug,
			Line: cutRunes(safefile.Printable(line), 80), Summary: safefile.Printable(o.Summary),
			Suggestions: o.Suggestions, NoReport: o.Status == requests.NoReport})
	}
	return cards
}

// orchestratorOf is the request's project and its overview, with its
// orchestrator; false when it answered already.
func (s *Server) orchestratorOf(w http.ResponseWriter, r *http.Request) (projectRow, overview, bool) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return p, overview{}, false
	}
	ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return p, ov, false
	}
	return p, ov, true
}

func (s *Server) orchestratorPage(w http.ResponseWriter, r *http.Request) {
	p, ov, ok := s.orchestratorOf(w, r)
	if !ok {
		return
	}
	if ov.Orchestrator == nil { // a worktree of that name keeps its page (D288)
		r.SetPathValue("slug", naming.OrchestratorSlug)
		s.page(w, r)
		return
	}
	s.mu.Lock()
	pv, jv := s.chrome(p.Prefix)
	s.mu.Unlock()
	s.html(w, http.StatusOK, "orchestrator", orchestratorView{Title: "Orchestrator · " + p.Prefix, Prefix: p.Prefix,
		Header: pv.Header, Projects: pv.Projects, Strip: pv.Strip, Banner: pv.Banner, Jobs: jv,
		Cards: s.cards(r.Context(), p, ov), TTY: "/p/" + p.Prefix + "/tty/" + naming.OrchestratorSlug + "/agent", StopURL: orchestratorURL(p.Prefix) + "/stop", ConfigURL: orchestratorURL(p.Prefix) + "/config"})
}

func (s *Server) orchestratorCards(w http.ResponseWriter, r *http.Request) {
	p, ov, ok := s.orchestratorOf(w, r)
	if !ok {
		return
	}
	if ov.Orchestrator == nil {
		http.Error(w, "this project has no orchestrator", http.StatusNotFound)
		return
	}
	v := s.cards(r.Context(), p, ov)
	if v.Error != "" { // not an empty list: the page would take every card for withdrawn
		http.Error(w, v.Error, http.StatusInternalServerError)
		return
	}
	s.html(w, http.StatusOK, "orch-fresh", v)
}

func (s *Server) cards(ctx context.Context, p projectRow, ov overview) cardsView {
	v := cardsView{URL: orchestratorURL(p.Prefix), Prefix: p.Prefix, Orchestrator: *ov.Orchestrator, Asks: askCards(p.Prefix, ov.Worktrees)}
	ls, err := readJSON[struct {
		Proposals []proposal `json:"proposals"`
	}](ctx, s.c.CLI, "-C", p.Workspace, "proposal", "ls")
	if err != nil {
		v.Error = err.Error()
	}
	for _, x := range ls.Proposals {
		switch card := (proposalCard{x, v.URL, p.Prefix}); {
		case x.Ended != 0:
			v.Done = append(v.Done, x)
		case x.Open():
			v.Open = append(v.Open, card)
		default:
			v.Run = append(v.Run, card)
		}
	}
	slices.SortStableFunc(v.Done, func(a, b proposal) int { return cmp.Compare(b.Ended, a.Ended) })
	return v
}

// proposalApprove approves a proposal as the card shows it, edits
// included; the overview read that follows starts its first step.
func (s *Server) proposalApprove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	edit := map[string]any{}
	for _, k := range []string{"branch", "title", "text"} {
		if r.PostForm.Has(k) { // an emptied one is refused, not left out
			edit[k] = r.PostForm.Get(k)
		}
	}
	if ticks := r.PostForm["follow_up"]; len(ticks) > 0 { // the card has the tick: "" is always sent, "1" with it
		edit["follow_up"] = slices.Contains(ticks, "1")
	}
	in, err := json.Marshal(edit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.proposalWrite(w, r, in, "approve", "--hash", r.PostFormValue("hash"), "--edit")
}

func (s *Server) proposalCancel(w http.ResponseWriter, r *http.Request) {
	s.proposalWrite(w, r, nil, "cancel")
}

// proposalWrite runs `proposal <verb> <id> <flags>`.
func (s *Server) proposalWrite(w http.ResponseWriter, r *http.Request, stdin []byte, verb string, flags ...string) {
	p, ok := s.cyberProject(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil || id <= 0 {
		http.Error(w, "not a proposal", http.StatusBadRequest)
		return
	}
	s.cardWrite(w, r, p, stdin, append([]string{"proposal", verb, strconv.Itoa(id)}, flags...)...)
}

// orchestratorRequest is a button of a request's card (D307): the Requests
// tab's, but run at once, as a proposal's are, so that a refusal shows on the
// card.
func (s *Server) orchestratorRequest(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	verb, id := r.PathValue("verb"), r.PostFormValue("id")
	if !slices.Contains([]string{"answer", "done", "cancel", "again"}, verb) {
		http.NotFound(w, r)
		return
	}
	if !attachments.ValidID(id) {
		http.Error(w, "no such request", http.StatusBadRequest)
		return
	}
	var stdin []byte
	if verb == "answer" {
		if stdin, ok = requestText(w, r); !ok {
			return
		}
	}
	s.cardWrite(w, r, p, stdin, "-w", wt.Slug, "agent", "request", verb, id)
}

// cardWrite runs a card's command in p and has the overview, which starts
// steps and tells the page, read again at once.
func (s *Server) cardWrite(w http.ResponseWriter, r *http.Request, p projectRow, stdin []byte, args ...string) {
	_, err := s.c.CLI.RunInput(r.Context(), stdin, append([]string{"-C", p.Workspace}, args...)...)
	s.mu.Lock()
	if st := s.state[p.Prefix]; st != nil {
		st.ovAt = time.Time{}
	}
	s.mu.Unlock()
	wake(s.wakeOV)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "application/json") { // clicked before app.js ran
		http.Redirect(w, r, orchestratorURL(p.Prefix), http.StatusSeeOther)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// orchestratorStop stops the orchestrator, beside the project's other jobs.
func (s *Server) orchestratorStop(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cyberProject(w, r)
	if !ok {
		return
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: "stop the orchestrator", Dir: p.Workspace, Side: true,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "orchestrator", "stop"}}, nil, orchestratorURL(p.Prefix))
}

// orchConfigView is the orchestrator config dialog.
type orchConfigView struct {
	agentDefaultRow
	URL string
}

// orchestratorChanges is what the project's orchestrator changed of its
// config (D297); false when it answered already.
func (s *Server) orchestratorChanges(w http.ResponseWriter, r *http.Request) (v orchConfigView, ok bool) {
	p, ov, ok := s.orchestratorOf(w, r)
	if !ok {
		return v, false
	}
	if ov.Orchestrator == nil {
		http.Error(w, "this project has no orchestrator", http.StatusNotFound)
		return v, false
	}
	c, err := readJSON[configChanges](r.Context(), s.c.CLI, "-C", p.Workspace, "orchestrator", "config", "changes")
	return orchConfigView{newAgentDefaultRow("", agentRow{Name: ov.Orchestrator.Agent, Running: ov.Orchestrator.Running}, c, err), orchestratorURL(p.Prefix) + "/config"}, true
}

func (s *Server) orchestratorConfig(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.orchestratorChanges(w, r); ok {
		s.html(w, http.StatusOK, "orchconfig", v)
	}
}

func (s *Server) orchestratorUnsaved(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.orchestratorChanges(w, r); ok {
		plain(w, len(v.Changes))
	}
}

// orchestratorConfigDo runs `orchestrator config save|discard`.
func (s *Server) orchestratorConfigDo(w http.ResponseWriter, r *http.Request) {
	p, ok := s.cyberProject(w, r)
	if !ok {
		return
	}
	verb := r.PathValue("verb")
	argv := []string{s.c.Exe, "-C", p.Workspace, "orchestrator", "config", verb}
	switch verb {
	case "save":
		ticked, ok := tickedItems(w, r)
		if !ok {
			return
		}
		argv = append(argv, ticked...)
	case "discard":
	default:
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: "orchestrator config " + verb, Dir: p.Workspace, Side: true, Argv: argv}, nil, orchestratorURL(p.Prefix))
}

// proposalLabel starts the label of a job running a proposal's step.
const proposalLabel = "proposal "

// proposalOf is the id of the proposal whose step spec runs; "" for another
// job.
func proposalOf(spec jobs.Spec) string {
	rest, ok := strings.CutPrefix(spec.Label, proposalLabel)
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, ":")
	return id
}

// stepTry is a job started for a proposal's step. A step that still shows
// as due after it (a job a stopped dashboard left runs it, or nothing could
// be recorded) is tried again after stepRetry, then twice as long each time.
type stepTry struct {
	key string // proposalStep.key
	at  time.Time
	n   int // tries before it
}

const stepRetry = time.Minute

// proposalsDue is the approved proposals of ov whose next step no job of
// this dashboard runs. Adding is one at a time in the order approved, as a
// project-level job that waits for no worktree's (D289); each new worktree
// then starts as a job of its own. s.mu is held.
func (s *Server) proposalsDue(p *projectState, ov overview) []jobs.Spec {
	due := slices.DeleteFunc(slices.Clone(ov.Proposals), func(x proposalStep) bool {
		if x.Error != "" { // Try again starts it at once, even in the same second
			delete(p.stepTried, strconv.Itoa(x.ID))
		}
		return x.State != "approved" || x.Error != ""
	})
	slices.SortStableFunc(due, func(a, b proposalStep) int { return cmp.Compare(a.Approved, b.Approved) })
	running := map[string]bool{}
	for _, j := range s.c.Jobs.Jobs(p.row.Prefix, "") {
		if j.State == jobs.StateRunning {
			running[proposalOf(j.Spec)] = true
		}
	}
	now := s.c.Now()
	adding := false
	var out []jobs.Spec
	for _, x := range due {
		id := strconv.Itoa(x.ID)
		add := x.Step == "add"
		if add && adding {
			continue // its turn comes
		}
		adding = adding || add
		if running[id] {
			continue
		}
		try := stepTry{key: x.key(), at: now}
		if last := p.stepTried[id]; last.key == try.key {
			if now.Sub(last.at) < stepRetry<<min(last.n, 6) {
				continue
			}
			try.n = last.n + 1
		}
		if p.stepTried == nil {
			p.stepTried = map[string]stepTry{}
		}
		p.stepTried[id] = try
		spec := jobs.Spec{Project: p.row.Prefix, Label: proposalLabel + id + ": ", Dir: p.row.Workspace,
			Argv: []string{s.c.Exe, "-C", p.row.Workspace, "proposal", "run", id}}
		switch x.Step {
		case "add":
			spec.Beside = true
			spec.Label += "add its worktree"
		case "open":
			spec.Side = true
			spec.Label += "open the issue"
		case "start":
			spec.Slug = x.Worktree
			spec.Label += "start " + x.Worktree
		default:
			spec.Slug = x.Worktree
			spec.Label += "work for " + x.Worktree
		}
		out = append(out, spec)
	}
	return out
}
