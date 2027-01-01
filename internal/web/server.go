// Package web is the dashboard (`railswitch dashboard serve`): one page per
// project with its worktrees, PRs, agents and links, live over
// Server-Sent Events. It reads only through `railswitch … --json` and acts
// only through `railswitch` jobs.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jbigler/railswitch/internal/dashconf"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/sys"
)

//go:embed static
var staticFiles embed.FS

// StaticFS is the dashboard's static files (/static/...): the CLI reads the
// office's piece list and built-in sets from it (D153).
func StaticFS() fs.FS {
	s, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	return s
}

// Config is what the dashboard runs with.
type Config struct {
	Token   string
	CLI     CLI
	Jobs    *jobs.Hub
	Exe     string // for job argv[0]
	Home    string // the user's home: a new project's default folder, its create job's dir
	Data    string // the machine data dir: installed office sets' files (D153)
	Version string
	Now     func() time.Time
	// Run and Env start terminals (D149): the runner, and the environment
	// jobs get (nil = the dashboard's own).
	Run sys.Runner
	Env func(context.Context) []string
}

// Server is the dashboard: its handlers and its pollers.
type Server struct {
	c   Config
	mux *http.ServeMux

	tick time.Duration // how often the pollers look whether a poll is due
	ping time.Duration // SSE keep-alive

	ttyN             atomic.Int32    // terminals running
	ttyPing, ttyPong time.Duration   // a terminal's ping interval and its pong deadline
	ttyBase          context.Context // terminals' programs end with it (Run sets the dashboard's)
	ttyMu            sync.Mutex
	ttys             map[string]*ttySession // by command; ended ones stay until shown (D205)
	ttySeq           int                    // the last terminal's id

	wakeOV, wakePR, wakeST chan struct{}

	mu             sync.Mutex
	projects       []projectRow // project ls, in registry order
	projectsAt     time.Time
	projectsLoaded bool
	state          map[string]*projectState // by prefix
	subs           map[*subscriber]struct{}
}

// New returns a Server; Run starts its pollers.
func New(c Config) *Server {
	if c.Now == nil {
		c.Now = time.Now
	}
	s := &Server{
		c: c, tick: time.Second, ping: 15 * time.Second, ttyPing: ttyPingDef, ttyPong: ttyPongDef,
		wakeOV: make(chan struct{}, 1), wakePR: make(chan struct{}, 1), wakeST: make(chan struct{}, 1), ttyBase: context.Background(),
		state: map[string]*projectState{}, subs: map[*subscriber]struct{}{},
	}
	static := StaticFS()
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", s.healthz)
	m.HandleFunc("GET /{$}", s.root)
	m.HandleFunc("GET /p/{prefix}", s.page)
	m.HandleFunc("GET /p/{prefix}/{slug}", s.page)
	m.HandleFunc("GET /p/{prefix}/virtual-office", s.officeDefault)
	m.HandleFunc("GET /p/{prefix}/virtual-office/cyberpunk", s.officeDefault) // D150's link
	m.HandleFunc("GET /p/{prefix}/virtual-office/{set}/{$}", s.cyberPage)
	m.HandleFunc("GET /office/set.json", s.officeSetJSON)
	m.HandleFunc("GET /office/tv.json", s.officeTVJSON)
	m.HandleFunc("GET /office/sets/{name}/{path...}", s.officeSetFile)
	m.HandleFunc("GET /p/{prefix}/virtual-office/issues", s.cyberIssues)
	m.HandleFunc("GET /p/{prefix}/virtual-office/prs", s.cyberPRs)
	m.HandleFunc("POST /p/{prefix}/virtual-office/issues/{n}/start", s.cyberIssueStart)
	m.HandleFunc("GET /p/{prefix}/virtual-office/notes", s.cyberNotes)
	m.HandleFunc("GET /p/{prefix}/virtual-office/notes/{name}", s.cyberNote)
	m.HandleFunc("POST /p/{prefix}/virtual-office/notes/{name}", s.cyberNoteWrite)
	m.HandleFunc("GET /p/{prefix}/virtual-office/whiteboard/{slug}", s.cyberBoard)
	m.HandleFunc("POST /p/{prefix}/virtual-office/whiteboard/{slug}", s.cyberBoardWrite)
	m.HandleFunc("GET /p/{prefix}/tty/{slug}/{kind}", s.tty)
	m.HandleFunc("GET /p/{prefix}/ttys", s.ttyList)
	m.HandleFunc("GET /ttys", s.ttysDialog)
	m.HandleFunc("POST /ttys/{id}/end", s.ttyEnd)
	m.HandleFunc("GET /events", s.events)
	m.HandleFunc("GET /p/{prefix}/{slug}/remove", s.removeDialog)
	m.HandleFunc("GET /p/{prefix}/{slug}/rename", s.renameDialog)
	m.HandleFunc("GET /p/{prefix}/{slug}/down", s.downDialog)
	m.HandleFunc("GET /p/{prefix}/{slug}/tasks", s.tasksDialog)
	m.HandleFunc("GET /p/{prefix}/palette", s.tasksDialog) // no worktree: pages and worktrees only
	m.HandleFunc("GET /p/{prefix}/orchestrator", s.orchestratorPage)
	m.HandleFunc("GET /p/{prefix}/orchestrator/cards", s.orchestratorCards)
	m.HandleFunc("POST /p/{prefix}/orchestrator/approve", s.proposalApprove)
	m.HandleFunc("POST /p/{prefix}/orchestrator/cancel", s.proposalCancel)
	m.HandleFunc("POST /p/{prefix}/orchestrator/request/{slug}/{verb}", s.orchestratorRequest)
	m.HandleFunc("POST /p/{prefix}/orchestrator/stop", s.orchestratorStop)
	m.HandleFunc("GET /p/{prefix}/orchestrator/config", s.orchestratorConfig)
	m.HandleFunc("GET /p/{prefix}/orchestrator/config-unsaved", s.orchestratorUnsaved)
	m.HandleFunc("POST /p/{prefix}/orchestrator/config/{verb}", s.orchestratorConfigDo)
	m.HandleFunc("GET /p/{prefix}/notes", s.notesPage)
	m.HandleFunc("POST /p/{prefix}/notes/write/{name}", s.cyberNoteWrite)
	m.HandleFunc("POST /p/{prefix}/notes/inbox/{slug}/{name}", s.notesInboxPost)
	m.HandleFunc("GET /p/{prefix}/{slug}/stats", s.stats)
	m.HandleFunc("GET /p/{prefix}/{slug}/pr", s.prPage)
	m.HandleFunc("POST /p/{prefix}/{slug}/pr/{action}", s.prAction)
	m.HandleFunc("GET /p/{prefix}/{slug}/agent-default", s.agentDefaultPanel)
	m.HandleFunc("GET /p/{prefix}/{slug}/agent-default-unsaved", s.agentDefaultUnsaved)
	m.HandleFunc("GET /p/{prefix}/{slug}/whiteboard", s.boardEdit)
	m.HandleFunc("GET /p/{prefix}/{slug}/whiteboard-panel", s.boardPanelPage)
	m.HandleFunc("GET /p/{prefix}/{slug}/whiteboard-file", s.boardFile)
	m.HandleFunc("GET /p/{prefix}/{slug}/snapshots", s.snapshotsDialog)
	m.HandleFunc("GET /p/{prefix}/{slug}/database-panel", s.databasePanel)
	m.HandleFunc("GET /p/{prefix}/{slug}/settings-panel", s.wtSettingsPanel)
	m.HandleFunc("GET /p/{prefix}/{slug}/new-request", s.newRequestDialog)
	m.HandleFunc("GET /p/{prefix}/{slug}/requests-panel", s.requestsPanel)
	m.HandleFunc("GET /p/{prefix}/{slug}/request-file", s.requestFile) // ?id=&file=
	m.HandleFunc("POST /p/{prefix}/{slug}/requests/rm", s.requestsRemove)
	m.HandleFunc("GET /p/{prefix}/{slug}/request-video", s.requestVideo)        // ?id=
	m.HandleFunc("GET /p/{prefix}/{slug}/request-timeline", s.requestTimeline)  // ?id=
	m.HandleFunc("POST /p/{prefix}/{slug}/requests/process", s.requestsProcess) // Process again
	m.HandleFunc("GET /machine/extension-token", s.machineExtToken)
	m.HandleFunc("POST /machine/extension-token/new", s.machineExtTokenNew)
	m.HandleFunc("POST /machine/recordings/prepare", s.recordingsPrepare)
	m.HandleFunc("GET /issue", s.issue)
	m.HandleFunc("GET /colors", s.colorsDialog)
	m.HandleFunc("GET /theme.css", s.theme)
	m.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	m.HandleFunc("POST /p/{prefix}/{slug}/act/{action}", s.act)
	m.HandleFunc("POST /p/{prefix}/{slug}/agent-stop", s.agentStop)
	m.HandleFunc("POST /p/{prefix}/{slug}/agent-setup", s.agentSetup)
	m.HandleFunc("POST /p/{prefix}/{slug}/agent-update", s.agentUpdate)
	m.HandleFunc("POST /p/{prefix}/{slug}/remove", s.remove)
	m.HandleFunc("POST /p/{prefix}/{slug}/rename", s.rename)
	m.HandleFunc("POST /p/{prefix}/{slug}/down", s.down)
	m.HandleFunc("POST /p/{prefix}/{slug}/stack/switch", s.stackSwitch)
	m.HandleFunc("POST /p/{prefix}/{slug}/stack/checkout", s.stackCheckout)
	m.HandleFunc("POST /p/{prefix}/{slug}/restart/{service}", s.restartService)
	m.HandleFunc("POST /p/{prefix}/{slug}/start/{service}", s.serviceAlone("start"))
	m.HandleFunc("POST /p/{prefix}/{slug}/stop/{service}", s.serviceAlone("stop"))
	m.HandleFunc("POST /p/{prefix}/{slug}/logs/{service}", s.serviceLogs)
	m.HandleFunc("POST /p/{prefix}/{slug}/nvim-update", s.nvimUpdate)
	m.HandleFunc("POST /p/{prefix}/{slug}/fw-allow/{service}", s.fwAllowLive)
	m.HandleFunc("POST /p/{prefix}/{slug}/agent-default/{verb}", s.agentDefault)
	m.HandleFunc("POST /p/{prefix}/{slug}/snapshots/{verb}", s.snapshotAction)
	m.HandleFunc("POST /p/{prefix}/{slug}/requests/{verb}", s.requestsAction)
	m.HandleFunc("POST /p/{prefix}/worktrees", s.addWorktree)
	m.HandleFunc("POST /p/{prefix}/{slug}/task", s.runTask)
	m.HandleFunc("POST /p/{prefix}/prs/refresh", s.refreshPRs)
	m.HandleFunc("POST /jobs/{id}/cancel", s.cancelJob)
	m.HandleFunc("POST /colors", s.setColors)
	m.HandleFunc("GET /p/{prefix}/settings", s.settingsPage)
	m.HandleFunc("GET /p/{prefix}/settings/blocked", s.settingsBlocked)
	m.HandleFunc("GET /p/{prefix}/settings/file", s.settingsFilePage)
	m.HandleFunc("POST /p/{prefix}/settings/preview", s.settingsPreview)
	m.HandleFunc("POST /p/{prefix}/settings/apply", s.settingsApply)
	m.HandleFunc("POST /p/{prefix}/settings/secret", s.settingsSecret)
	m.HandleFunc("POST /p/{prefix}/settings/secret/edit", s.settingsSecretEdit)
	m.HandleFunc("POST /p/{prefix}/settings/secret/rm", s.settingsSecretRm)
	m.HandleFunc("POST /p/{prefix}/settings/file", s.settingsFile)
	m.HandleFunc("POST /p/{prefix}/settings/template/export", s.templateExport)
	m.HandleFunc("POST /p/{prefix}/settings/template/accept", s.templateAccept)
	m.HandleFunc("GET /p/{prefix}/branches", s.branchesPage)
	m.HandleFunc("GET /p/{prefix}/branches/items", s.branchesItems)
	m.HandleFunc("POST /p/{prefix}/branches/fetch", s.branchesFetch)
	m.HandleFunc("POST /p/{prefix}/branches/rm", s.branchesRemove)
	m.HandleFunc("POST /p/{prefix}/branches/pull", s.branchesPull)
	m.HandleFunc("GET /p/{prefix}/tidy", s.tidyPage)
	m.HandleFunc("GET /p/{prefix}/tidy/items", s.tidyItems)
	m.HandleFunc("POST /p/{prefix}/tidy", s.tidyRemove)
	m.HandleFunc("GET /p/{prefix}/images", s.imagesPage)
	m.HandleFunc("GET /p/{prefix}/images/edit/{name}", s.imagesEditor)
	m.HandleFunc("POST /p/{prefix}/images/check/{name}", s.imagesCheck)
	m.HandleFunc("POST /p/{prefix}/images/save/{name}", s.imagesSave)
	m.HandleFunc("POST /p/{prefix}/images/reset/{name}", s.imagesReset)
	m.HandleFunc("POST /p/{prefix}/images/new", s.imagesNew)
	m.HandleFunc("GET /p/{prefix}/library", s.libraryPage)
	m.HandleFunc("GET /p/{prefix}/library/{ref}/{path...}", s.libraryEditor)
	m.HandleFunc("POST /p/{prefix}/library/check/{ref}/{path...}", s.libraryCheck)
	m.HandleFunc("POST /p/{prefix}/library/save/{ref}/{path...}", s.librarySave)
	m.HandleFunc("POST /p/{prefix}/library/rm/{ref}/{path...}", s.libraryRm)
	m.HandleFunc("POST /p/{prefix}/library/new", s.libraryNew)
	m.HandleFunc("GET /p/{prefix}/library/import", s.packImportPage)
	m.HandleFunc("POST /p/{prefix}/library/import", s.packImport)
	m.HandleFunc("POST /p/{prefix}/library/export", s.packExport)
	m.HandleFunc("GET /p/{prefix}/review", s.reviewPage)
	m.HandleFunc("POST /p/{prefix}/review/accept", s.reviewAccept)
	m.HandleFunc("GET /machine", s.machinePage)
	m.HandleFunc("GET /machine/checks", s.checks)
	m.HandleFunc("GET /machine/templates/import", s.templateImportPage)
	m.HandleFunc("POST /machine/templates/import", s.templateImport)
	m.HandleFunc("POST /machine/office/use", s.officeUse)
	m.HandleFunc("POST /machine/signers/add", s.signerAdd)
	m.HandleFunc("POST /machine/signers/rm", s.signerRm)
	m.HandleFunc("POST /machine/signers/revoke", s.signerRevoke)
	m.HandleFunc("POST /machine/libraries/add", s.libraryAdd)
	m.HandleFunc("POST /machine/libraries/fetch", s.libraryFetch)
	m.HandleFunc("POST /machine/libraries/trust", s.libraryTrust)
	m.HandleFunc("GET /new", s.newPage)
	m.HandleFunc("POST /new/detect", s.newDetect)
	m.HandleFunc("POST /new/template", s.newTemplate)
	m.HandleFunc("POST /new/review", s.newReview)
	m.HandleFunc("POST /new/create", s.newCreate)
	m.HandleFunc("GET /new/registered", s.newRegistered)
	s.mux = m
	return s
}

// Handler is the dashboard's HTTP handler, every route behind the guard.
func (s *Server) Handler() http.Handler { return s.guard(s.mux) }

// Lookups: a prefix and a slug from a request are used only when the
// latest project ls and overview have them.

// unknownReloadEvery is how old the project list must be before a request
// for a prefix it lacks reads it again: a page for a prefix that doesn't
// exist must not run project ls on every request.
const unknownReloadEvery = 5 * time.Second

// project is prefix's project ls row, reading project ls when it never
// has been, or when it lacks prefix (a project just created) and was read
// unknownReloadEvery or longer ago.
func (s *Server) project(ctx context.Context, prefix string) (projectRow, bool, error) {
	lookup := func() (projectRow, bool, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if p := s.state[prefix]; p != nil {
			return p.row, true, s.projectsLoaded
		}
		fresh := s.projectsLoaded && (prefix == "" || s.c.Now().Sub(s.projectsAt) < unknownReloadEvery)
		return projectRow{}, false, fresh
	}
	row, ok, fresh := lookup()
	if ok || fresh {
		return row, ok, nil
	}
	if err := s.loadProjects(ctx); err != nil {
		return projectRow{}, false, err
	}
	row, ok, _ = lookup()
	return row, ok, nil
}

// overviewOf is prefix's latest overview, read now when there is none.
func (s *Server) overviewOf(ctx context.Context, prefix, ws string) (overview, error) {
	s.mu.Lock()
	p := s.state[prefix]
	if p != nil && p.ov != nil {
		ov := *p.ov
		s.mu.Unlock()
		return ov, nil
	}
	if p != nil {
		p.ovAt = s.c.Now()
	}
	s.mu.Unlock()
	ov, err := readOverview(ctx, s.c.CLI, ws)
	s.applyOverview(prefix, ov, err)
	return ov, err
}

// lookup resolves the request's {prefix} and {slug} (when the route has
// one), answering 404 or 500 itself when it can't.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (projectRow, worktree, bool) {
	p, ok, err := s.project(r.Context(), r.PathValue("prefix"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return p, worktree{}, false
	}
	if !ok {
		http.Error(w, "unknown project", http.StatusNotFound)
		return p, worktree{}, false
	}
	ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return p, worktree{}, false
	}
	slug := r.PathValue("slug")
	if slug == "" {
		return p, worktree{}, true
	}
	for _, wt := range ov.Worktrees {
		if wt.Slug == slug {
			return p, wt, true
		}
	}
	http.Error(w, "unknown worktree", http.StatusNotFound)
	return p, worktree{}, false
}

// Pages and fragments.

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// A probe's nonce gets the token's proof: `railswitch dashboard` and
	// doctor tell their user's dashboard from anything else on the port
	// (machine.ProbeDashboard).
	if n := r.URL.Query().Get("nonce"); machine.NonceOK(n) {
		fmt.Fprintf(w, "ok %s %s\n", s.c.Version, machine.ProbeProof(s.c.Token, n))
		return
	}
	fmt.Fprintf(w, "ok %s\n", s.c.Version)
}

// root redirects to the first project; the page's script swaps it for
// the one last open. With none it is the welcome page (D223).
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	if _, _, err := s.project(r.Context(), ""); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.mu.Lock()
	first := ""
	if len(s.projects) > 0 {
		first = s.projects[0].Prefix
	}
	s.mu.Unlock()
	if first == "" {
		s.welcome(w, r)
		return
	}
	http.Redirect(w, r, "/p/"+first, http.StatusSeeOther)
}

// secretsWait bounds the project page's secret ls.
const secretsWait = 5 * time.Second

// page is a project's page; a worktree that no longer exists (removed,
// say, while its URL was open) redirects to the project's.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	k := parseSort(r.URL.Query().Get("sort"))
	if slug := r.PathValue("slug"); slug != "" {
		p, ok, err := s.project(r.Context(), r.PathValue("prefix"))
		if err == nil && ok {
			ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
			if err == nil && !slices.ContainsFunc(ov.Worktrees, func(wt worktree) bool { return wt.Slug == slug }) {
				http.Redirect(w, r, "/p/"+p.Prefix+k.query(), http.StatusSeeOther)
				return
			}
		}
	}
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	days := parseDays(r.URL.Query().Get("days"))
	pv := s.pageData(p.Prefix, wt.Slug, k, days)
	s.mu.Unlock()
	pv.Pane, pv.ListURL = "list", "/p/"+p.Prefix+pageQuery(k, days)
	if r.PathValue("slug") != "" {
		pv.Pane = "detail"
	}
	// Read once per page, briefly: secrets that can't be read in time
	// show no card.
	ctx, cancel := context.WithTimeout(r.Context(), secretsWait)
	defer cancel()
	if secrets, err := readSecrets(ctx, s.c.CLI, p.Workspace); err == nil {
		pv.Secrets = newSecretsCard(p.Prefix, pv.List.Rows, secrets)
	}
	s.html(w, http.StatusOK, "page", pv)
}

// events is the page's Server-Sent Events stream: the current fragments
// at once, then the changes, notifications and job updates.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	view := q.Get("view")
	if view != "settings" && view != "new" && view != "library" && view != "office" {
		view = ""
	}
	prefix := q.Get("p")
	if view == "new" && prefix == machineKey {
		// The machine page follows its machine-level jobs.
	} else if view == "new" {
		// The new page follows the create job of a project not registered yet.
		if err := naming.ValidPrefix(prefix); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	} else {
		p, ok, err := s.project(r.Context(), prefix)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !ok {
			http.Error(w, "unknown project", http.StatusNotFound)
			return
		}
		_, _ = s.overviewOf(r.Context(), p.Prefix, p.Workspace) // its error is the banner
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	write := func(b []byte) bool {
		_, err := w.Write(b)
		return err == nil && rc.Flush() == nil
	}
	if !write([]byte("retry: 2000\n\n")) {
		return
	}
	sub := s.subscribe(prefix, q.Get("w"), parseSort(q.Get("sort")), parseDays(q.Get("days")), view)
	defer s.unsubscribe(sub)
	ping := time.NewTicker(s.ping)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.gone:
			return
		case <-ping.C:
			if !write([]byte(": ping\n\n")) {
				return
			}
		case ev := <-sub.ch:
			b, err := json.Marshal(ev)
			if err != nil || !write(append(append([]byte("data: "), b...), "\n\n"...)) {
				return
			}
		}
	}
}

func (s *Server) removeDialog(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if wt.Base {
		http.Error(w, "the base worktree can't be removed", http.StatusUnprocessableEntity)
		return
	}
	rows, err := readWorktrees(r.Context(), s.c.CLI, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	i := slices.IndexFunc(rows, func(x wtRow) bool { return x.Slug == wt.Slug })
	if i < 0 {
		http.Error(w, "unknown worktree", http.StatusNotFound)
		return
	}
	// A board that can't be read is no reason to hold up the dialog.
	board, _ := readBoard(r.Context(), s.c.CLI, p.Workspace, wt.Slug)
	s.html(w, http.StatusOK, "remove", removeView{Slug: wt.Slug, Dir: rows[i].Dir, Dirty: rows[i].Dirty, Board: board.Hash != "", URL: "/p/" + p.Prefix + "/" + wt.Slug + "/remove"})
}

// renameDialog asks for a worktree's new name and says what the rename does.
func (s *Server) renameDialog(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if wt.Base {
		http.Error(w, "the base worktree can't be renamed", http.StatusUnprocessableEntity)
		return
	}
	s.html(w, http.StatusOK, "rename", renameView{
		Slug: wt.Slug, Prefix: p.Prefix, URL: worktreePath(p, wt.Slug) + "/rename", Running: wt.State != "stopped", MaxLen: naming.SlugMaxLen,
	})
}

// downDialog confirms down: what it deletes, and a snapshot first when the
// worktree has a database.
func (s *Server) downDialog(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	v := downView{Slug: wt.Slug, URL: worktreePath(p, wt.Slug) + "/down"}
	if slices.ContainsFunc(wt.Services, func(s service) bool { return s.Role == "data" }) {
		v.SnapshotsURL = worktreePath(p, wt.Slug) + "/snapshots"
	}
	s.html(w, http.StatusOK, "down", v)
}

// tasksDialog is the : palette: worktree {slug}'s tasks and the actions
// its detail shows, then the project's worktrees and pages.
func (s *Server) tasksDialog(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	base := "/p/" + p.Prefix
	v := tasksView{Slug: wt.Slug, Pages: []actionView{
		{"worktrees", base}, {"images", imagesURL(p.Prefix)}, {"library", base + "/library"},
		{"settings", settingsURL(p.Prefix)}, {"notes", base + "/notes"}, {"branches", branchesURL(p.Prefix)}, {"tidy", base + "/tidy"}, {"office", base + "/virtual-office"},
		{"machine settings", "/machine"},
	}}
	if wt.Slug != "" {
		tasks, err := readTasks(r.Context(), s.c.CLI, p.Workspace, wt.Slug)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		v.URL, v.Tasks, v.TTY = base+"/"+wt.Slug+"/task", tasks, base+"/tty/"+wt.Slug+"/"
		d := newDetail(p.Prefix, row{WT: wt}, "")
		v.Opens = newOpens(d)
		v.Actions = append(d.Actions, actionView{Label: "terminal window", URL: d.TermWindowURL}) // the detail shows it in its Terminal row
	}
	ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, x := range ov.Worktrees {
		v.Worktrees = append(v.Worktrees, actionView{Label: x.Slug, URL: base + "/" + x.Slug})
	}
	if ov.Orchestrator != nil {
		v.Pages = slices.Insert(v.Pages, 1, actionView{"orchestrator", orchestratorURL(p.Prefix)})
	}
	v.SettingsURL = settingsURL(p.Prefix)
	s.html(w, http.StatusOK, "tasks", v)
}

// agentConfigs are the worktree's agents that have a config, each with what
// isn't saved of it; shared names the one to compare with the config for all
// projects though the project has its own.
func (s *Server) agentConfigs(w http.ResponseWriter, r *http.Request, shared string) (v agentDefaultView, ok bool) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return v, false
	}
	rows, err := readAgents(r.Context(), s.c.CLI, p.Workspace, wt.Slug)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return v, false
	}
	v = newAgentDefault(p.Prefix, wt.Slug)
	for _, a := range rows {
		if !a.Config {
			continue
		}
		c, err := readConfigChanges(r.Context(), s.c.CLI, p.Workspace, wt.Slug, a.Name, a.Name == shared)
		v.Agents = append(v.Agents, newAgentDefaultRow(v.URL, a, c, err))
	}
	return v, true
}

// agentDefaultPanel is the agent config on the worktree's Settings tab (D331).
func (s *Server) agentDefaultPanel(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.agentConfigs(w, r, r.URL.Query().Get("shared")); ok {
		w.Header().Set("Cache-Control", "no-store")
		s.html(w, http.StatusOK, "agent-config", v)
	}
}

// agentDefaultUnsaved is how many config changes the worktree's agents have
// that aren't saved: the Agent card asks when it is shown, since reading
// them takes longer than the rest of the page.
func (s *Server) agentDefaultUnsaved(w http.ResponseWriter, r *http.Request) {
	v, ok := s.agentConfigs(w, r, "")
	if !ok {
		return
	}
	n := 0
	for _, a := range v.Agents {
		n += len(a.Changes)
	}
	plain(w, n)
}

// plain answers with v alone.
func plain(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, v)
}

// tickedItems are the --hash and --item arguments for what was ticked in a
// list of config changes; false when it answered already.
func tickedItems(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	hash := r.PostFormValue("hash")
	items := r.PostForm["item"]
	if len(items) == 0 || hash == "" {
		http.Error(w, "Tick what to save.", http.StatusUnprocessableEntity)
		return nil, false
	}
	argv := []string{"--hash=" + hash}
	for _, id := range items {
		argv = append(argv, "--item="+id)
	}
	return argv, true
}

// agentDefault runs `agent default promote|apply|rm <name>` (D284, D286).
func (s *Server) agentDefault(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name, verb := r.PostFormValue("name"), r.PathValue("verb")
	if badName(name) {
		http.Error(w, "bad agent name", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "agent", "default", verb, name}
	all, label := r.PostFormValue("all") != "", "" // label: what the toast and Jobs say
	switch verb {
	case "promote":
		ticked, ok := tickedItems(w, r)
		if !ok {
			return
		}
		argv = append(argv, ticked...)
		if r.PostFormValue("shared") != "" {
			argv = append(argv, "--shared")
		}
		if label = "save " + name + "'s config"; all {
			argv, label = append(argv, "--all"), label+" and update the other worktrees"
		}
	case "apply":
		if label = "replace " + name + "'s config at its next start"; all {
			argv, label = append(argv, "--all"), label+", in every worktree"
		}
	case "rm":
		label = "use the config for all projects for " + name
	default:
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: label, Dir: p.Workspace, Argv: argv}, nil, worktreePath(p, wt.Slug))
}

func (s *Server) colorsDialog(w http.ResponseWriter, r *http.Request) {
	d, err := readColors(r.Context(), s.c.CLI)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	v, err := newColors(d)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.html(w, http.StatusOK, "colors", v)
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// theme is the colors as CSS variables: light, and dark when the system
// prefers it (a route, not a <style> block: the CSP allows no inline
// style).
func (s *Server) theme(w http.ResponseWriter, r *http.Request) {
	d, err := readColors(r.Context(), s.c.CLI)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The Appearance dialog's choice, not saved yet (D334).
	if q := r.URL.Query(); q.Has("mode") {
		dark, f, over := q.Get("mode") == "dark", &dashconf.File{}, map[string]string{}
		for _, tok := range dashconf.Tokens {
			if v := q.Get(tok); v != "" {
				over[tok] = v
			}
		}
		if err := f.Set(dark, q.Get("base"), over); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		m := colorsMode{Colors: f.Colors(dark), Worktrees: f.Worktrees(dark)}
		if dark {
			d.Dark = m
		} else {
			d.Light = m
		}
	}
	css := func(m colorsMode) string {
		var b strings.Builder
		b.WriteString(":root{")
		for _, tok := range append(slices.Clone(dashconf.Tokens), dashconf.Fixed...) {
			if v := m.Colors[tok]; hexColor.MatchString(v) {
				fmt.Fprintf(&b, "--%s:%s;", tok, v)
			}
		}
		b.WriteString("}")
		for i, c := range m.Worktrees {
			if i > wtColors || !hexColor.MatchString(c.Fill) || !hexColor.MatchString(c.Ink) || !hexColor.MatchString(c.Soft) || !hexColor.MatchString(c.SoftInk) {
				continue
			}
			fmt.Fprintf(&b, ".w%d{--w:%s;--w-ink:%s;--w-soft:%s;--w-soft-ink:%s", i, c.Fill, c.Ink, c.Soft, c.SoftInk)
			if dashconf.Contrast(c.Ink, "#FFFFFF") >= 4.5 { // dark text, so a pale color: its head's buttons are dark
				fmt.Fprintf(&b, ";--w-on:%s;--w-on-ink:%s", c.Ink, dashconf.Ink(c.Ink, m.Colors))
			}
			b.WriteString("}")
			if i == 3 { // the yellow one: what needs you, wherever it shows
				fmt.Fprintf(&b, ":root{--signal:%s;--signal-ink:%s}", c.Fill, c.Ink)
			}
		}
		return b.String()
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	fmt.Fprintf(w, "@media (prefers-color-scheme: light){%s}\n@media (prefers-color-scheme: dark){%s}\n", css(d.Light), css(d.Dark))
}

// Actions.

// startHook, when set, sees every job the dashboard starts. Only the
// contract test sets it (D197).
var startHook func(jobs.Spec)

// start runs spec as a job with stdin (nil: none): 202 with its id, 409
// while busy.
func (s *Server) start(w http.ResponseWriter, r *http.Request, spec jobs.Spec, stdin []byte, back string) {
	if startHook != nil {
		startHook(spec)
	}
	snap, err := s.c.Jobs.StartInput(r.Context(), spec, stdin)
	if errors.Is(err, jobs.ErrBusy) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.accepted(w, r, snap.ID, spec.Label, back)
}

// accepted answers 202: JSON for the page's script, a page with a way
// back for a form posted without it.
func (s *Server) accepted(w http.ResponseWriter, r *http.Request, id, label, back string) {
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		}{id, label})
		return
	}
	s.simple(w, http.StatusAccepted, back, "Started: "+label+".")
}

func worktreePath(p projectRow, slug string) string { return "/p/" + p.Prefix + "/" + slug }

// worktreeActions are a worktree's buttons: the action in the URL, the
// railswitch arguments it runs.
var worktreeActions = map[string]struct {
	label  string
	args   []string
	window bool // opens a terminal window (jobs.Spec.Window)
}{
	"up":      {"start", []string{"up"}, false},
	"stop":    {"stop", []string{"stop"}, false},
	"restart": {"restart", []string{"restart"}, false},
	"term":    {"terminal", []string{"term"}, true},
	"nvim":    {"nvim", []string{"nvim", "--new-term"}, true},
	"agent":   {"agent", []string{"agent", "--new-term"}, true},
}

func (s *Server) act(w http.ResponseWriter, r *http.Request) {
	a, ok := worktreeActions[r.PathValue("action")]
	if !ok {
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: a.label, Dir: p.Workspace,
		Argv: append([]string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug}, a.args...), Window: a.window,
	}, nil, worktreePath(p, wt.Slug))
}

// agentStop stops one of the worktree's agents (D176): `agent stop
// <name>`, the name checked against its agent ls.
func (s *Server) agentStop(w http.ResponseWriter, r *http.Request) {
	s.agentJob(w, r, "stop agent ", "stop")
}

// agentSetup has the agent's setup commands run again at its next start
// (`agent setup --again <name>`, D188).
func (s *Server) agentSetup(w http.ResponseWriter, r *http.Request) {
	s.agentJob(w, r, "setup again ", "setup", "--again")
}

// agentUpdate rebuilds the agent's image so it downloads the agent's
// latest release again (`agent update <name>`, D138, D250). The image is the project's: every worktree takes it.
func (s *Server) agentUpdate(w http.ResponseWriter, r *http.Request) {
	s.agentJob(w, r, "update agent ", "update")
}

// agentJob runs `agent <verb...> <name>` as a job for the form's agent,
// one of the worktree's `agent ls`.
func (s *Server) agentJob(w http.ResponseWriter, r *http.Request, label string, verb ...string) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name := r.PostFormValue("agent")
	if !agentName.MatchString(name) {
		http.Error(w, "unknown agent", http.StatusNotFound)
		return
	}
	agents, err := readAgents(r.Context(), s.c.CLI, p.Workspace, wt.Slug)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !slices.ContainsFunc(agents, func(a agentRow) bool { return a.Name == name }) {
		http.Error(w, "unknown agent", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: label + name, Dir: p.Workspace,
		Argv: append(append([]string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "agent"}, verb...), name),
	}, nil, worktreePath(p, wt.Slug))
}

// restartService restarts one running service of the worktree alone; the
// CLI refuses one that isn't running or has no unit.
func (s *Server) restartService(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	svc := r.PathValue("service")
	if !slices.ContainsFunc(wt.Services, func(x service) bool { return x.Service == svc && x.Restartable }) {
		http.Error(w, "unknown service", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: "restart " + svc, Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "restart", svc},
	}, nil, worktreePath(p, wt.Slug))
}

// serviceAlone starts or stops one tool service of the worktree alone
// (`start`/`stop <service>`, D248); the CLI says when there is nothing to do.
func (s *Server) serviceAlone(verb string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, wt, ok := s.lookup(w, r)
		if !ok {
			return
		}
		svc := r.PathValue("service")
		if !slices.ContainsFunc(wt.Services, func(x service) bool { return x.Service == svc && x.Startable }) {
			http.Error(w, "unknown service", http.StatusNotFound)
			return
		}
		s.start(w, r, jobs.Spec{
			Project: p.Prefix, Slug: wt.Slug, Label: verb + " " + svc, Dir: p.Workspace,
			Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, verb, svc},
		}, nil, worktreePath(p, wt.Slug))
	}
}

// nvimUpdate pulls the project's nvim config and restarts the worktree's
// nvim when it changed (`nvim update --restart`, D245): only for a
// project that sets config_repo and a worktree whose nvim runs.
func (s *Server) nvimUpdate(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !ov.NvimUpdate || !slices.ContainsFunc(wt.Services, func(x service) bool { return x.Service == "nvim" && x.Restartable }) {
		http.Error(w, "no nvim config to update", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: "update nvim config", Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "nvim", "update", "--restart"},
	}, nil, worktreePath(p, wt.Slug))
}

// serviceLogs prints a service's unit journal as a job: a oneshot's (deps,
// D186), whose output Dozzle never shows, or a stopped service's, whose
// container is gone from Dozzle while its journal stays (D248). A running
// one's logs are Dozzle's.
func (s *Server) serviceLogs(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	svc := r.PathValue("service")
	if !slices.ContainsFunc(wt.Services, func(x service) bool {
		return x.Service == svc && (x.Role == "deps" || x.Restartable && !serviceUp(x.State))
	}) {
		http.Error(w, "unknown service", http.StatusNotFound)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: "logs " + svc, Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "logs", svc},
	}, nil, worktreePath(p, wt.Slug))
}

// stackSwitch checks out another open branch of the worktree's gh stack,
// as the page last read it.
func (s *Server) stackSwitch(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	branch := r.PostFormValue("branch")
	if badName(branch) {
		http.Error(w, "bad branch name", http.StatusUnprocessableEntity)
		return
	}
	if !s.stackBranch(p.Prefix, wt.Slug, branch) {
		http.Error(w, branch+" is not another open branch of "+wt.Slug+"'s stack", http.StatusUnprocessableEntity)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: switchLabel + branch, Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "stack", "switch", branch},
	}, nil, worktreePath(p, wt.Slug))
}

// stackCheckout runs `stack checkout <pr>` for the worktree's open PR, as
// the dashboard last read it (never a number the form names): its whole gh
// stack, fetched from GitHub (D230).
func (s *Server) stackCheckout(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	n := s.stackPR(p.Prefix, wt.Slug)
	if n == 0 {
		http.Error(w, wt.Slug+" has no open PR outside a stack, or gh stack is missing", http.StatusUnprocessableEntity)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: checkoutLabel + strconv.Itoa(n), Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "stack", "checkout", strconv.Itoa(n)},
	}, nil, worktreePath(p, wt.Slug))
}

// remove runs wt rm; --force only with the worktree's name typed.
func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if wt.Base {
		http.Error(w, "the base worktree can't be removed", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "wt", "rm"}
	if r.PostFormValue("force") != "" {
		if r.PostFormValue("confirm") != wt.Slug {
			http.Error(w, "type the worktree's name to confirm", http.StatusUnprocessableEntity)
			return
		}
		argv = append(argv, "--force")
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: "remove", Dir: p.Workspace, Argv: append(argv, wt.Slug)}, nil, "/p/"+p.Prefix)
}

// rename runs wt rename (D336); a worktree that is not stopped starts again
// under its new name.
func (s *Server) rename(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if wt.Base {
		http.Error(w, "the base worktree can't be renamed", http.StatusUnprocessableEntity)
		return
	}
	name := r.PostFormValue("name")
	if badName(name) {
		http.Error(w, "bad worktree name", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "wt", "rename"}
	if wt.State != "stopped" {
		argv = append(argv, "--up")
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: "rename to " + name, Dir: p.Workspace, Argv: append(argv, wt.Slug, name)}, nil, "/p/"+p.Prefix)
}

// down runs down --yes: the dialog was the confirmation.
func (s *Server) down(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: "down", Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "down", "--yes"},
	}, nil, worktreePath(p, wt.Slug))
}

// badName: empty, a flag, or holding a blank or control character.
func badName(s string) bool {
	return s == "" || strings.HasPrefix(s, "-") || strings.ContainsFunc(s, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) })
}

// addWorktree runs wt add, a project-level job.
func (s *Server) addWorktree(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	branch, name := r.PostFormValue("branch"), r.PostFormValue("name")
	if branch == "" {
		http.Error(w, "a branch is required", http.StatusUnprocessableEntity)
		return
	}
	if badName(branch) {
		http.Error(w, "bad branch name", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "wt", "add"}
	if name != "" {
		if badName(name) {
			http.Error(w, "bad worktree name", http.StatusUnprocessableEntity)
			return
		}
		argv = append(argv, "--name", name)
	}
	if r.PostFormValue("up") != "" {
		argv = append(argv, "--up")
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: "wt add " + branch, Dir: p.Workspace, Argv: append(argv, branch)}, nil, "/p/"+p.Prefix)
}

// runTask runs one of the worktree's tasks, with shell-split args; term
// opens it in a new terminal.
func (s *Server) runTask(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	args, err := SplitArgs(r.PostFormValue("args"))
	if err != nil {
		http.Error(w, "args: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	tasks, err := readTasks(r.Context(), s.c.CLI, p.Workspace, wt.Slug)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := r.PostFormValue("task")
	if !slices.ContainsFunc(tasks, func(t task) bool { return t.Name == name }) {
		http.Error(w, "unknown task", http.StatusNotFound)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "task"}
	if r.PostFormValue("term") != "" {
		argv = append(argv, "--new-term")
	}
	argv = append(append(argv, name), args...)
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: "task " + name, Dir: p.Workspace, Argv: argv, Window: r.PostFormValue("term") != ""}, nil, worktreePath(p, wt.Slug))
}

func (s *Server) refreshPRs(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	if st := s.state[p.Prefix]; st != nil {
		st.prNow, st.usageNow = true, true
	}
	s.mu.Unlock()
	wake(s.wakePR)
	s.accepted(w, r, "", "refresh PRs", "/p/"+p.Prefix)
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.c.Jobs.Cancel(id); errors.Is(err, jobs.ErrNotFound) {
		http.Error(w, "unknown job", http.StatusNotFound)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.accepted(w, r, id, "cancel", "/")
}

// colorsModeArgs is the form's mode as a flag: none for light, --dark.
func colorsModeArgs(mode string) ([]string, bool) {
	switch mode {
	case "light":
		return nil, true
	case "dark":
		return []string{"--dark"}, true
	}
	return nil, false
}

// setColors runs `dashboard colors set` with the form's preset and
// tokens, then answers the editor again.
func (s *Server) setColors(w http.ResponseWriter, r *http.Request) {
	mode, ok := colorsModeArgs(r.PostFormValue("mode"))
	if !ok {
		http.Error(w, "mode is light or dark", http.StatusUnprocessableEntity)
		return
	}
	args := append([]string{"dashboard", "colors", "set"}, mode...)
	if base := r.PostFormValue("base"); base != "" {
		if !slices.Contains(dashconf.PresetNames, base) {
			http.Error(w, "unknown preset", http.StatusUnprocessableEntity)
			return
		}
		args = append(args, "--base", base)
	}
	for _, tok := range dashconf.Tokens {
		v := r.PostFormValue(tok)
		if v == "" {
			continue
		}
		if !hexColor.MatchString(v) {
			http.Error(w, tok+": not a #rrggbb color", http.StatusUnprocessableEntity)
			return
		}
		args = append(args, tok+"="+v)
	}
	if len(args) == 3+len(mode) {
		http.Error(w, "nothing to change", http.StatusUnprocessableEntity)
		return
	}
	s.colorsCommand(w, r, args)
}

// colorsCommand runs a colors command synchronously (it only writes
// dashboard.toml) and answers the editor with the new state.
func (s *Server) colorsCommand(w http.ResponseWriter, r *http.Request, args []string) {
	if _, err := s.c.CLI.Run(r.Context(), args...); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	s.colorsDialog(w, r)
}

// Responses.

func (s *Server) html(w http.ResponseWriter, code int, name string, data any) {
	html, err := render(name, data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(html))
}

// simple answers a small page without CSS: refusals, the no-project page,
// a form posted without the page's script.
func (s *Server) simple(w http.ResponseWriter, code int, back string, lines ...string) {
	s.html(w, code, "simple", simpleView{Lines: lines, Back: back})
}

type simpleView struct {
	Lines          []string
	Back           string
	Next, NextText string // a link onward
}
