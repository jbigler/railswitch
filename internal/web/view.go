package web

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jbigler/railswitch/internal/dashconf"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
)

//go:embed templates/*.tmpl
var templateFiles embed.FS

var tmpl = template.Must(template.New("").Funcs(template.FuncMap{"cap": capFirst, "noteTitle": noteTitle, "when": shortTime, "icon": icon}).ParseFS(templateFiles, "templates/*.tmpl"))

// capFirst is s with its first letter upper case: a button's label from a
// word that is also a command or job label ("start", "shell").
func capFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// render executes the named template (a page or a fragment).
func render(name string, data any) (string, error) {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// logsURL is Dozzle, the machine's log viewer.
const logsURL = "http://logs.localhost/"

// viewLines is how many of a job's kept lines the page shows.
const viewLines = 500

// row is a worktree with its branch's PR (nil: none, or not known yet).
type row struct {
	WT      worktree
	Color   string // its color's class among the project's worktrees (wtColorsOf)
	PR      *pr
	Stacked *ghStackRow // nil: its branch is in no gh stack (or gh stack is missing)
	// StackAvail: gh stack is installed (the last stack read said so).
	StackAvail bool
	Now        time.Time // the clock the tests' "5m ago" counts from
	// DefaultAgent is the project's default agent (the overview's), which
	// the Agent card marks; "": none.
	DefaultAgent string
	// NvimUpdate: the project sets nvim's config_repo (the overview's), so
	// nvim's service row offers Update config (D245).
	NvimUpdate bool
}

// Sorting.

// sortKey is the list's order: By one of sortBys, Rev reversed. Its text
// form, the ?sort= value, is the key with a leading "-" when reversed.
type sortKey struct {
	By  string
	Rev bool
}

// Not "running": the list groups worktrees by state (listGroups), so each
// group is sorted by one of these.
// They head the list's first columns, in this order.
var sortBys = []string{"name", "agent", "pr"}

var sortLabels = map[string]string{"name": "Worktree", "pr": "Pull request", "agent": "Agent"}

func parseSort(s string) sortKey {
	k := sortKey{}
	s, k.Rev = strings.CutPrefix(s, "-")
	if !slices.Contains(sortBys, s) {
		return sortKey{By: "name"}
	}
	k.By = s
	return k
}

func (k sortKey) String() string {
	if k.Rev {
		return "-" + k.By
	}
	return k.By
}

// query is the ?sort= suffix of a page URL; none for the default.
func (k sortKey) query() string {
	if k == (sortKey{By: "name"}) {
		return ""
	}
	return "?sort=" + url.QueryEscape(k.String())
}

var stateOrder = map[string]int{"failed": 0, "up": 1, "partial": 2, "stopped": 3}

var agentOrder = map[string]int{"permission": 0, "question": 1, "needs": 2, "noreport": 2, "reply": 2, "turn": 3, "working": 4, "idle": 5, "off": 6}

func order(m map[string]int, k string) int {
	if v, ok := m[k]; ok {
		return v
	}
	return len(m)
}

// byName: the base worktree first, then by slug.
func byName(a, b row) int {
	if a.WT.Base != b.WT.Base {
		if a.WT.Base {
			return -1
		}
		return 1
	}
	return strings.Compare(a.WT.Slug, b.WT.Slug)
}

// sortRows orders rows by k, ties by name; reversed, the whole order
// flips.
func sortRows(rows []row, k sortKey) {
	primary := func(a, b row) int { return 0 }
	switch k.By {
	case "running":
		primary = func(a, b row) int { return order(stateOrder, a.WT.State) - order(stateOrder, b.WT.State) }
	case "pr":
		primary = func(a, b row) int {
			switch {
			case a.PR == nil && b.PR == nil:
				return 0
			case a.PR == nil:
				return 1
			case b.PR == nil:
				return -1
			}
			return b.PR.Number - a.PR.Number
		}
	case "agent":
		primary = func(a, b row) int {
			return order(agentOrder, a.WT.kind()) - order(agentOrder, b.WT.kind())
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		c := primary(a, b)
		if c == 0 {
			c = byName(a, b)
		}
		if k.Rev {
			c = -c
		}
		return c
	})
}

// Agents.

// agentKind is what the page shows of an agent: its state, with done
// split into reply (waiting for a reply) and turn (your turn); no agent,
// or one whose container doesn't run (its status file outlives it), is
// off.
func agentKind(a *agent) string {
	if a == nil || !a.Running {
		return "off"
	}
	switch a.State {
	case "done":
		if a.Reply {
			return "reply"
		}
		return "turn"
	case "permission", "question", "working", "idle":
		return a.State
	}
	return "off"
}

// kind is agentKind for wt's row: a request that needs the user says more
// than its agent, which only ended its turn (D301). While one is in progress
// that turn's end isn't the user's yet: the request is judged first.
func (wt worktree) kind() string {
	k, open := agentKind(wt.Agent), wt.Requests.Open
	switch {
	case open == nil:
	case open.Status == requests.NeedsYou:
		return "needs"
	case open.Status == requests.NoReport:
		return "noreport"
	case open.Reports && (k == "turn" || k == "reply"):
		return "working"
	}
	return k
}

// said is what goes with wt's kind: its request's summary, or its agent's
// message.
func (wt worktree) said() string {
	if k := wt.kind(); k == "needs" || k == "noreport" {
		return wt.Requests.Open.Summary
	}
	return wt.Agent.Message
}

var agentLabels = map[string]string{"permission": "needs permission", "question": "has a question", "reply": "waiting for reply", "turn": "your turn", "needs": "needs you", "noreport": "no report"}

func agentLabel(kind string) string {
	if l, ok := agentLabels[kind]; ok {
		return l
	}
	return kind
}

var agentGlyphs = map[string]string{"permission": "◆", "question": "◆", "reply": "◆", "needs": "◆", "noreport": "◆", "turn": "·", "working": "●"}

func agentGlyph(kind string) string {
	if g, ok := agentGlyphs[kind]; ok {
		return g
	}
	return "○"
}

// agentClass per the spec's color table: need is the accent, bold.
func agentClass(kind string) string {
	switch kind {
	case "permission", "question", "reply", "needs", "noreport":
		return "need"
	case "working":
		return "blue"
	case "turn":
		return "yellow"
	}
	return "muted"
}

// needsInput: the kinds counted in the header and the tab title.
func needsInput(kind string) bool {
	return agentClass(kind) == "need"
}

// notePhrases are the kinds that notify, as the notification says them.
var notePhrases = map[string]string{
	"permission": "needs permission",
	"question":   "has a question",
	"reply":      "is waiting for your reply",
	"needs":      "needs you",
	"noreport":   "ended a turn without a report",
	"turn":       "your turn",
}

// The worktree's state and its services.

func stateClass(state string) string {
	switch state {
	case "up":
		return "green"
	case "partial":
		return "yellow"
	case "failed":
		return "red"
	}
	return "muted"
}

var stateGlyphs = map[string]string{"up": "●", "partial": "◐", "failed": "✗"}

func stateGlyph(state string) string {
	if g, ok := stateGlyphs[state]; ok {
		return g
	}
	return "○"
}

// stateText is the worktree's state in words; partial says how many of its
// services (app, worker, data) are active.
func stateText(wt worktree) string {
	if wt.State == "up" {
		return "running"
	}
	if wt.State != "partial" {
		return wt.State
	}
	n, active := 0, 0
	for _, s := range wt.Services {
		if s.Role == "app" || s.Role == "worker" || s.Role == "data" {
			n++
			if strings.HasPrefix(s.State, "active/") {
				active++
			}
		}
	}
	return fmt.Sprintf("%d/%d running", active, n)
}

// serviceUp reports whether a service state is running or starting: its
// container exists, and Dozzle shows its logs.
func serviceUp(state string) bool {
	_, _, word := serviceLook(state)
	return word == "running" || word == "starting"
}

// serviceLook is a service state's glyph, color class and plain word
// (the systemd state itself is the row's title).
func serviceLook(state string) (glyph, class, word string) {
	switch {
	case strings.HasPrefix(state, "active/"), state == "running":
		return "●", "green", "running"
	case strings.HasPrefix(state, "activating/"):
		return "◐", "yellow", "starting"
	case strings.HasPrefix(state, "deactivating/"):
		return "◐", "yellow", "stopping"
	case strings.HasPrefix(state, "reloading/"):
		return "◐", "yellow", "reloading"
	case strings.HasPrefix(state, "failed/"):
		return "✗", "red", "failed"
	case state == "on-demand":
		return "○", "muted", "on demand"
	case strings.HasPrefix(state, "inactive/"):
		return "○", "muted", "stopped"
	case strings.HasPrefix(state, "maintenance/"), strings.HasPrefix(state, "refreshing/"):
		return "◐", "yellow", "busy"
	}
	return "○", "muted", "unknown"
}

// Tests.

// testsView is a worktree's last test run (D158): "✓ passed 5m ago", "✗
// failed 2h ago", "— never"; Title its exit code, times and commit.
type testsView struct {
	Glyph, Text, Class, Title string
	Stale                     bool // HEAD moved since the run
}

// newTests is t's view at now; nil when the project has no test task.
func newTests(t *tests, now time.Time) *testsView {
	switch {
	case t == nil:
		return nil
	case t.Last == nil:
		return &testsView{Glyph: "—", Text: "never", Class: "muted", Title: "The test task hasn't run here"}
	}
	v := &testsView{Glyph: "✓", Text: "passed", Class: "green", Stale: t.Stale}
	if t.State != "passed" {
		v.Glyph, v.Text, v.Class = "✗", "failed", "red"
	}
	v.Text += " " + ago(now.Sub(t.Last.EndedAt))
	v.Title = fmt.Sprintf("exit %d · %s · took %s", t.Last.ExitCode, t.Last.EndedAt.Local().Format("2006-01-02 15:04"), t.Last.EndedAt.Sub(t.Last.StartedAt).Round(time.Second))
	if c := t.Last.Commit; len(c) >= 12 {
		v.Title += " · at " + c[:12]
	}
	if t.Stale {
		v.Title += " · HEAD has moved since"
	}
	return v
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

// PRs.

var prStates = map[string]struct{ word, class string }{
	"draft":  {"draft", "muted"},
	"open":   {"ready", "green"},
	"merged": {"merged", "purple"},
	"closed": {"closed", "red"},
	"queued": {"queued", "blue"}, // in a merge queue (gh stack)
}

func prStateClass(state string) string { return prStates[state].class }

var reviews = map[string]struct{ word, class string }{
	"pending":           {"pending", "yellow"},
	"approved":          {"approved", "blue"},
	"changes_requested": {"changes requested", "red"},
}

func reviewClass(review string) string { return reviews[review].class }

var checks = map[string]struct{ glyph, class string }{
	"pass":    {"✓", "green"},
	"pending": {"◌", "yellow"},
	"fail":    {"✗", "red"},
}

func checksClass(c string) string { return checks[c].class }

// prView is a PR at a glance.
type prView struct {
	Number              int
	URL, Title          string
	Glyph, ChecksClass  string // "" without checks
	State, StateClass   string
	Review, ReviewClass string // "" when none, or the PR is closed
	Text, Line          string // the row's and the detail's wording
	// Size is how big the PR is, GitHub's counts; nil when all are 0.
	Size *countsView
}

func newPR(p *pr) *prView {
	if p == nil {
		return nil
	}
	st, ok := prStates[p.State]
	if !ok {
		st.word, st.class = p.State, "muted"
	}
	v := &prView{Number: p.Number, URL: p.URL, Title: p.Title, State: st.word, StateClass: st.class,
		Glyph: checks[p.Checks].glyph, ChecksClass: checks[p.Checks].class}
	if p.State == "open" || p.State == "draft" {
		v.Review, v.ReviewClass = reviews[p.Review].word, reviews[p.Review].class
	}
	text := []string{fmt.Sprintf("#%d", p.Number)}
	line := []string{fmt.Sprintf("PR #%d %s", p.Number, v.State)}
	if v.Glyph != "" {
		text = append(text, v.Glyph)
		line = append(line, "checks "+v.Glyph)
	}
	v.Text = strings.Join(append(text, v.State), " ")
	if v.Review != "" {
		v.Text += " · " + v.Review
		line = append(line, v.Review)
	}
	v.Line = strings.Join(line, " · ")
	v.Size = newCounts(p.Files, p.Additions, p.Deletions, "the PR on GitHub")
	return v
}

// countsView is a change's size as the "counts" template shows it,
// "7/+39/−5": files, lines added, lines removed; Title in words.
type countsView struct{ Files, Added, Removed, Title string }

// newCounts is files, added and removed as counted for what (the title's
// end: "the PR on GitHub", "committed, against jb/a"); nil when all are 0.
func newCounts(files, added, removed int, what string) *countsView {
	if files == 0 && added == 0 && removed == 0 {
		return nil
	}
	return &countsView{Files: strconv.Itoa(files), Added: fmt.Sprintf("+%d", added), Removed: fmt.Sprintf("−%d", removed),
		Title: fmt.Sprintf("%d %s changed, %d %s added, %d removed: %s", files, plural(files, "file", "files"), added, plural(added, "line", "lines"), removed, what)}
}

// localCounts is d as the "counts" template shows it: committed changes
// against its base, local git (D237); nil for none.
func localCounts(d *diffStat) *countsView {
	if d == nil {
		return nil
	}
	if d.Stacked {
		return newCounts(d.Files, d.Additions, d.Deletions, "committed, against "+d.Base+" as this branch was stacked on it; "+d.Base+" was rewritten since: needs restack (local git)")
	}
	return newCounts(d.Files, d.Additions, d.Deletions, "committed, against "+d.Base+" (local git)")
}

// prLabel is the row's PR text, "—" without one.
func prLabel(p *pr) string {
	if p == nil {
		return "—"
	}
	return newPR(p).Text
}

// View models of the templates.

type pageView struct {
	Title, Prefix, Sel, Sort string
	Days                     int // the usage views' range (D187)
	// Pane is the one a narrow window shows: list, or detail when the URL
	// names a worktree (docs/dashboard.md Narrow windows). ListURL is the
	// detail's way back.
	Pane, ListURL string
	Header        headerView
	Projects      projectsView
	Strip         stripView
	Banner        bannerView
	List          listView
	Detail        detailView
	Usage         *usageView // nil: no agent usage in the chart's days (D187)
	Jobs          jobsView
	Secrets       *secretsCard // nil: every secret is set
}

// secretsCard asks for the project's unset secrets while up refuses one
// of them, then starts the base worktree. Later are unset secrets up
// doesn't need (an on-demand agent's): shown, but Start doesn't wait.
type secretsCard struct {
	Base, SecretURL, StartURL string
	Unset, Later              []secretView
}

// newSecretsCard is the card for secrets, nil while up needs none of the
// unset ones.
func newSecretsCard(prefix string, rows []rowView, secrets []secretRow) *secretsCard {
	c := &secretsCard{SecretURL: settingsURL(prefix) + "/secret"}
	for _, sec := range secrets {
		v := secretView{Name: sec.Name, Services: strings.Join(sec.Services, ", "), Delivery: sec.Delivery}
		switch {
		case sec.Set:
		case sec.Up:
			c.Unset = append(c.Unset, v)
		default:
			c.Later = append(c.Later, v)
		}
	}
	if len(c.Unset) == 0 {
		return nil
	}
	for _, r := range rows {
		if r.Base {
			c.Base, c.StartURL = r.Slug, "/p/"+prefix+"/"+r.Slug+"/act/up"
		}
	}
	return c
}

// title is the tab title: the count of agents needing input.
func title(need int) string {
	if need == 0 {
		return "RailSwitch"
	}
	return fmt.Sprintf("(%d) RailSwitch", need)
}

type headerView struct {
	Prefix          string
	Need            int
	Waiting         []waitItem  // the Need worktrees, the page's project's first
	Terms, TermsMax int         // terminals running across the dashboard, and the most there can be (D205)
	RepoURL         string      // the project's repository on GitHub (#253); "": none
	Orch            *orchHeader // the Orchestrator page's link; nil: the project has none
}

type projectsView struct{ Items []switchItem }

type switchItem struct {
	N                        int // 1–9 jump; 0 past nine
	Prefix, URL              string
	Worktrees, Running, Need int
	Current                  bool
	Review                   bool // a package update waits for review
	WTs                      []switchWT
}

type switchWT struct {
	Slug, URL string
	Need      bool
}

type stripView struct{ Items []stripItem }

type stripItem struct{ Text, URL string }

// waitItem is a worktree that needs input, in the header's chip (D317): Tab
// is where the answer goes; Slug is set for one of the page's own project,
// which the worktree page shows without loading again.
type waitItem struct{ Text, URL, Slug, Tab string }

// newWait is wt's, which is of kind; other names the project of one that
// isn't the page's.
func newWait(prefix string, wt worktree, kind string, other bool) waitItem {
	v := waitItem{Text: wt.Slug + " " + notePhrases[kind], Slug: wt.Slug, Tab: "agent"}
	if wt.Requests.Asks() {
		v.Tab = "requests"
	}
	v.URL = "/p/" + prefix + "/" + wt.Slug + "#" + v.Tab
	if other {
		v.Text, v.Slug = prefix+" / "+v.Text, ""
	}
	return v
}

// bannerView is the project's banner: Review links the review page while
// a package update waits; Signers are its signer warnings.
type bannerView struct {
	Lines    []string
	Review   string
	Signers  []string
	Template *bannerTemplate
	Defaults []bannerDefault // ejected Containerfiles whose default changed
}

// bannerDefault is one ejected Containerfile whose default changed: the
// Images editor compares and resets it.
type bannerDefault struct{ Name, URL string }

// bannerTemplate is the notice of a changed template: Settings has its
// Accept.
type bannerTemplate struct{ Ref, URL string }

func signerWarningText(sw signerWarning) string {
	return "The signer of " + sw.Ref + " (" + sw.Library + ") is no longer trusted. The project keeps running what it has; replace it or re-check the library."
}

type listView struct {
	Sorts      []sortLink
	Rows       []rowView
	Days       int         // the range Tokens counts
	Groups     []listGroup // Rows by state, each in Rows' order; no empty group
	AddURL     string
	RefreshURL string
}

// listGroup is one heading of the list: the worktrees whose agent waits on
// you (the header counts the same ones, D317), the failed, the running, the
// rest.
type listGroup struct {
	Name string
	Rows []rowView
}

var groupNames = []string{"Needs you", "Failed", "Running", "Stopped"}

// listGroups puts rows under groupNames, keeping their order.
func listGroups(rows []rowView) []listGroup {
	by := make([][]rowView, len(groupNames))
	for _, r := range rows {
		i := 3
		switch {
		case r.Need != "":
			i = 0
		case r.state == "failed":
			i = 1
		case r.state == "up" || r.state == "partial":
			i = 2
		}
		by[i] = append(by[i], r)
	}
	var out []listGroup
	for i, rs := range by {
		if len(rs) > 0 {
			out = append(out, listGroup{Name: groupNames[i], Rows: rs})
		}
	}
	return out
}

type sortLink struct {
	Label, URL string
	On, Rev    bool
}

// newList is the list of rows (sorted) with sel selected.
// tokens is each worktree's usage in the page's range (usageDoc.tokens).
func newList(prefix string, rows []row, sel string, k sortKey, days int, tokens map[string]string) listView {
	base := "/p/" + prefix
	if sel != "" {
		base += "/" + sel
	}
	v := listView{Days: days, AddURL: "/p/" + prefix + "/worktrees", RefreshURL: "/p/" + prefix + "/prs/refresh"}
	for _, by := range sortBys {
		next := sortKey{By: by}
		on := k.By == by
		if on {
			next.Rev = !k.Rev
		}
		v.Sorts = append(v.Sorts, sortLink{Label: sortLabels[by], URL: base + "?sort=" + next.String(), On: on, Rev: on && k.Rev})
	}
	for _, r := range rows {
		rv := newRow(prefix, r, sel, k)
		rv.Tokens = tokens[r.WT.Slug]
		v.Rows = append(v.Rows, rv)
	}
	v.Groups = listGroups(v.Rows)
	return v
}

// stackedView is a worktree branch's gh stack for the detail, in gh stack
// view's words: "Stack #10350", "Base: master", "22 branches (8 merged)";
// then Open top (newest) to bottom, the merged ones apart, the trunk.
type stackedView struct {
	Number    int
	NumberURL string // the stack on GitHub; "" without a number or repo
	Trunk     string
	Count     string          // "22 branches (8 merged)"
	Restack   bool            // a branch needs a rebase
	Open      []stackedBranch // top first (gh stack view's order)
	Merged    []stackedBranch // top first, like Open
	Error     string          // gh stack couldn't say
}

type stackedBranch struct {
	Name                         string
	PR                           *prView     // nil without a PR
	PRURL                        string      // the PR, linked through the project's PR URL
	Local                        *countsView // committed changes against the branch under it, local git (D237)
	Current, NeedsRebase, Queued bool
}

// newStacked is r's stack, nil when it has none; repo is the PR URL
// prefix ("https://github.com/o/n/pull/") the PR numbers link to, "" for
// no links.
func newStacked(r row, repo string) *stackedView {
	st := r.Stacked
	if st == nil {
		return nil
	}
	if st.Stack == nil {
		return &stackedView{Error: st.Error}
	}
	v := &stackedView{Trunk: st.Stack.Trunk, Number: st.Stack.Number}
	if v.Number > 0 && repo != "" {
		v.NumberURL = strings.TrimSuffix(repo, "pull/") + "stack/" + strconv.Itoa(v.Number)
	}
	queued := 0
	for _, b := range st.Stack.Branches {
		sb := stackedBranch{Name: b.Name, Current: b.Current, NeedsRebase: b.NeedsRebase, Queued: b.Queued, Local: localCounts(b.Local)}
		if p := b.PR; p != nil {
			sb.PR = newPR(&pr{Number: p.Number, State: p.State, Checks: p.Checks, Review: p.Review, Additions: p.Additions, Deletions: p.Deletions, Files: p.Files})
			if repo != "" {
				sb.PRURL = repo + strconv.Itoa(p.Number)
			}
		}
		v.Restack = v.Restack || b.NeedsRebase
		if b.Queued {
			queued++
		}
		if b.Merged && !b.Current {
			v.Merged = append([]stackedBranch{sb}, v.Merged...) // top first, as the open ones
			continue
		}
		v.Open = append([]stackedBranch{sb}, v.Open...) // top first
	}
	n := len(st.Stack.Branches)
	v.Count = fmt.Sprintf("%d branches", n)
	if n == 1 {
		v.Count = "1 branch"
	}
	var notes []string
	if len(v.Merged) > 0 {
		notes = append(notes, fmt.Sprintf("%d merged", len(v.Merged)))
	}
	if queued > 0 {
		notes = append(notes, fmt.Sprintf("%d queued", queued))
	}
	if len(notes) > 0 {
		v.Count += " (" + strings.Join(notes, ", ") + ")"
	}
	return v
}

// stackedRow is the list's short form: the current branch's place among
// all of the stack's branches, bottom first ("15/22"); "" without a stack.
func stackedRow(r row) string {
	if r.Stacked == nil || r.Stacked.Stack == nil {
		return ""
	}
	bs := r.Stacked.Stack.Branches
	i := slices.IndexFunc(bs, func(b ghStackBranch) bool { return b.Current })
	return fmt.Sprintf("%d/%d", i+1, len(bs))
}

// projectPRRepo is the PR URL prefix any row's PR has ("…/pull/"): every
// worktree of a project is on one repository, so a stack's PRs link even
// when the selected worktree's own branch has none yet.
func projectPRRepo(rows []row) string {
	for _, r := range rows {
		if p := prRepo(r.PR); p != "" {
			return p
		}
	}
	return ""
}

// prRepo is the PR URL prefix of p's URL ("…/pull/"), "" without one.
func prRepo(p *pr) string {
	if p == nil {
		return ""
	}
	i := strings.LastIndex(p.URL, "/pull/")
	if i < 0 {
		return ""
	}
	return p.URL[:i+len("/pull/")]
}

type rowView struct {
	ID, Slug, URL, Branch             string
	Stacked                           string // "2/3" in a gh stack, else ""
	Base, Sel                         bool
	PR                                *prView
	StateGlyph, StateText, StateClass string
	AgentGlyph, AgentText, AgentClass string
	AgentTitle                        string
	Need                              string     // the agent waits on you: its label ("permission"), shown by the name
	Stale                             bool       // runs an older unit: "restart to apply"
	Tests                             *testsView // nil: no test task
	state                             string     // the worktree's state, for listGroups
	Color                             string     // its color's class (wtColorsOf)
	Tokens                            string     // its new tokens and output in the page's range; "": none
	D                                 detailView // what its buttons open and run
}

// wtColors is how many worktree colors a preset has beside the base's.
const wtColors = 12

// wtColorsOf is each worktree's color class by slug (D310, D335): w0 for the
// base worktree, else the one its ID picks. Of those that pick the same one
// the lowest ID has it, and the others borrow the next free one; with none
// free they share.
func wtColorsOf(wts []worktree) map[string]string {
	out, taken := map[string]string{}, map[int]bool{}
	var borrow []worktree
	wts = slices.SortedFunc(slices.Values(wts), func(a, b worktree) int { return cmp.Compare(a.ID, b.ID) })
	own := func(wt worktree) int { return max(wt.ID, 0) % wtColors }
	for _, wt := range wts {
		switch n := own(wt); {
		case wt.Base:
			out[wt.Slug] = "w0"
		case taken[n]:
			borrow = append(borrow, wt)
		default:
			taken[n] = true
			out[wt.Slug] = fmt.Sprintf("w%d", 1+n)
		}
	}
	for _, wt := range borrow {
		n := own(wt)
		for len(taken) < wtColors && taken[n] {
			n = (n + 1) % wtColors
		}
		taken[n] = true
		out[wt.Slug] = fmt.Sprintf("w%d", 1+n)
	}
	return out
}

func newRow(prefix string, r row, sel string, k sortKey) rowView {
	kind := r.WT.kind()
	v := rowView{
		ID: "row-" + r.WT.Slug, Slug: r.WT.Slug, URL: "/p/" + prefix + "/" + r.WT.Slug + k.query(),
		Branch: r.WT.Branch, Base: r.WT.Base, Sel: r.WT.Slug == sel, PR: newPR(r.PR),
		StateGlyph: stateGlyph(r.WT.State), StateText: stateText(r.WT), StateClass: stateClass(r.WT.State),
		AgentGlyph: agentGlyph(kind), AgentText: agentLabel(kind), AgentClass: agentClass(kind),
		Stale: r.WT.Stale, Stacked: stackedRow(r), Tests: newTests(r.WT.Tests, r.Now),
		state: r.WT.State, Color: r.Color, D: newDetail(prefix, r, ""),
	}
	switch {
	case kind == "needs" || kind == "noreport":
		v.AgentTitle = "request: " + r.WT.said()
	case kind != "off": // an agent that isn't running says nothing
		v.AgentTitle = r.WT.Agent.Name + ": " + r.WT.said()
	}
	if needsInput(kind) {
		v.Need = agentLabel(kind)
	}
	return v
}

type detailView struct {
	Empty                             bool
	Stopped                           bool // the worktree is stopped: no Links card, the services folded
	Slug, Branch                      string
	Color                             string      // the worktree's color class (wtColorsOf)
	Need                              string      // the agent waits on you: its label, on the Agent tab; "" when it doesn't
	Local                             *countsView // the branch's committed changes, local git (D237)
	PR                                *prView
	StateGlyph, StateText, StateClass string
	Links                             []linkView
	AppURL                            string // the first app link: the header's Open app; "" for none
	Services                          []serviceView
	ServicesUp                        string // "2/9": services running of all, in the Services card's heading
	Agent                             *agentView
	Actions                           []actionView
	Terms                             []actionView // terminal panels: URL is the WebSocket path (D149)
	AgentTerms                        []agentTerm  // an agent terminal per configured agent
	TermWindowURL                     string       // the term action: a window on the desktop
	AgentStopURL                      string       // POST agent=<name>: railswitch agent stop <name> (D176)
	AgentSetupURL                     string       // POST agent=<name>: railswitch agent setup --again <name> (D188)
	AgentUpdateURL                    string       // POST agent=<name>: railswitch agent update <name> (D138)
	NvimUpdateURL                     string       // railswitch nvim update --restart (D245); "": no config_repo, or nvim isn't running
	RunningAgent                      *agentTerm   // the agent running in this worktree (one at most, D62); nil: none
	StopConfirm                       string       // what stopping the worktree asks first; "" nothing
	RemoveURL, RenameURL, TasksURL    string       // RemoveURL and RenameURL "" for the base worktree
	DownURL                           string
	PRPageURL                         string        // the worktree's PR page (D152)
	AgentDefaultURL                   string        // the worktree agent config dialog (D284)
	Requests                          requestsState // its list (D300), for the tab, the Agent tab's line and the open one's card
	AnswerURL                         string        // POST id=, text=: answers the open request
	SnapshotsURL                      string        // the database snapshots dialog (D157); "" without a data service
	Stacked                           *stackedView
	SwitchURL                         string // with Stacked: posts a branch to check out
	GetStackURL                       string // its open PR, in no stack read: stack checkout <pr> (D230)
	Switching                         string // the branch a running stack switch checks out; "" for none
	Merged, Stale                     bool
	Tests                             *testsView // nil: no test task
	TaskURL                           string     // posts a task to run as a job
	UsageCard                         *usageCard // its agents' usage (D162, D187); nil before it is read
}

type linkView struct{ Label, URL, Class string }

// tabsView is a page's tab bar (the "tabs" template): Stab for a page
// whose script is showStab (Settings, Library), else the worktree's tabs.
type tabsView struct {
	Label string
	Stab  bool
	Tabs  []tabView
}

// Line is the Agent tab's words for r.
func (r requestsState) Line() string {
	words := "none waiting"
	if r.Waiting > 0 {
		words = fmt.Sprintf("%d waiting", r.Waiting)
	}
	if r.Paused {
		words += ", paused"
	}
	switch {
	case r.Open == nil:
	case r.Open.Status == requests.InProgress:
		words = "one in progress, " + words
	default:
		words = "one needs you, " + words
	}
	return words
}

// Key is key, for the template.
func (r requestsState) Key() string { return r.key() }

// Also is the links besides the app's own, which has a button, the PR's,
// which the head names, and Logs, which heads the services.
func (v detailView) Also() []linkView {
	app := v.AppURL
	return slices.DeleteFunc(slices.Clone(v.Links), func(l linkView) bool {
		if l.URL == app && app != "" {
			app = "" // only the first: another link may share its URL
			return true
		}
		return l.Label == "PR" || l.URL == logsURL
	})
}

// AgentTerm is the terminal the Agent button opens: the running agent's,
// else the default's, else the first.
func (v detailView) AgentTerm() *agentTerm {
	if v.RunningAgent != nil {
		return v.RunningAgent
	}
	for i := range v.AgentTerms {
		if v.AgentTerms[i].Default {
			return &v.AgentTerms[i]
		}
	}
	if len(v.AgentTerms) == 0 {
		return nil
	}
	return &v.AgentTerms[0]
}

// LogsURL is Dozzle: every container's logs.
func (v detailView) LogsURL() string { return logsURL }

// Act is the URL of the action called label ("start", "restart", "stop");
// "" when the worktree's state doesn't offer it.
func (v detailView) Act(label string) string {
	for _, a := range v.Actions {
		if a.Label == label {
			return a.URL
		}
	}
	return ""
}

// Term is the terminal called label ("shell", "nvim"); nil without it.
func (v detailView) Term(label string) *actionView {
	for i := range v.Terms {
		if v.Terms[i].Label == label {
			return &v.Terms[i]
		}
	}
	return nil
}

// tabView is one tab.
type tabView struct{ Key, Label string }

// Tabs is the worktree's tab bar: Tests and Database when it has them.
func (v detailView) Tabs() tabsView {
	agentTab := "Agent"
	if v.Need != "" {
		agentTab = "Agent · " + v.Need
	}
	t := []tabView{{Key: "overview", Label: "Overview"}, {Key: "agent", Label: agentTab}}
	if v.Tests != nil {
		t = append(t, tabView{Key: "tests", Label: "Tests"})
	}
	if v.SnapshotsURL != "" {
		t = append(t, tabView{Key: "database", Label: "Database"})
	}
	if len(v.AgentTerms) > 0 { // D260: the project has agents
		label := "Requests"
		if o := v.Requests.Open; o != nil && o.Status != requests.InProgress {
			label = "Requests · needs you"
		} else if v.Requests.Waiting > 0 {
			label = fmt.Sprintf("Requests · %d waiting", v.Requests.Waiting)
		}
		t = append(t, tabView{Key: "requests", Label: label})
	}
	return tabsView{Label: "Worktree sections", Tabs: append(t, tabView{Key: "whiteboard", Label: "Whiteboard"}, tabView{Key: "terminals", Label: "Terminals"}, tabView{Key: "jobs", Label: "Jobs"}, tabView{Key: "settings", Label: "Settings"})}
}

// serviceView is a service row: LogsURL (Dozzle, by container name) while
// its container runs, RestartURL while a restartable one runs. A oneshot
// (deps) logs to its unit's journal, which Dozzle never sees: LogsPost, in
// any state, starts a job that prints it (D186). A startable service
// (D248: a tool, the app, a worker, a data service) has StopURL while it
// runs and StartURL while it doesn't; StopConfirm asks first when the
// stop loses work (nvim's buffers) or takes other services down (a data
// service: the app and workers Require= it). A running agent's row stops
// it as the Agent card does: StopAgent is its name for AgentStopURL.
type serviceView struct {
	Name, State, Word, Glyph, Class, LogsURL, LogsPost, RestartURL, Confirm string
	StartURL, StopURL, StopConfirm, StopAgent                               string
}

type agentView struct{ Name, Glyph, Label, Class, Message string }

type actionView struct{ Label, URL string }

// agentTerm opens one agent's terminal panel; Running while its container
// runs.
type agentTerm struct {
	Name, URL string
	Running   bool
	Default   bool // the project's default agent, marked when there are several
}

// newDetail is row r's detail; repo is the project's PR URL prefix
// (projectPRRepo), which the stack's PR numbers link through. Links: App
// (the main button), the project's, the stack's, all greyed while the
// worktree is stopped; then PR, Review app and Logs, quieter.
func newDetail(prefix string, r row, repo string) detailView {
	wt := r.WT
	path := "/p/" + prefix + "/" + wt.Slug
	v := detailView{
		Slug: wt.Slug, Branch: wt.Branch, Color: r.Color, Local: localCounts(wt.Diff), PR: newPR(r.PR),
		StateGlyph: stateGlyph(wt.State), StateText: stateText(wt), StateClass: stateClass(wt.State),
		TasksURL: path + "/tasks", PRPageURL: path + "/pr", AgentDefaultURL: path + "/agent-default", Stale: wt.Stale,
		Stacked: newStacked(r, repo), Tests: newTests(wt.Tests, r.Now), TaskURL: path + "/task",
		AnswerURL: path + "/requests/answer",
	}
	v.Stopped = wt.State == "stopped"
	if k := wt.kind(); needsInput(k) {
		v.Need = agentLabel(k)
	}
	for _, group := range []string{"app", "project", "pack"} {
		for _, l := range wt.Links {
			if l.Group != group {
				continue
			}
			if group == "app" && v.AppURL == "" {
				v.AppURL = l.URL
			}
			v.Links = append(v.Links, linkView{Label: l.Label, URL: l.URL, Class: "ln"})
		}
	}
	if v.PR != nil && v.PR.URL != "" {
		v.Links = append(v.Links, linkView{Label: "PR", URL: v.PR.URL, Class: "ln"})
	}
	if r.PR != nil && r.PR.ReviewApp != "" {
		v.Links = append(v.Links, linkView{Label: "Review app", URL: r.PR.ReviewApp, Class: "ln"})
	}
	v.Links = append(v.Links, linkView{Label: "Logs", URL: logsURL, Class: "ln"})
	if v.Stopped { // only what a stopped worktree can still open; with neither, no card (D208)
		v.Links = slices.DeleteFunc(v.Links, func(l linkView) bool { return l.Label != "PR" && l.Label != "Review app" })
	}
	up := 0
	for _, s := range wt.Services {
		g, c, word := serviceLook(s.State)
		sv := serviceView{Name: s.Service, State: s.State, Word: word, Glyph: g, Class: c}
		if s.Startable {
			switch word {
			case "running", "starting":
				sv.StopURL = path + "/stop/" + s.Service
				switch {
				case s.Service == "nvim":
					sv.StopConfirm = "Stop nvim? Unsaved changes in its buffers are lost."
				case len(s.RequiredBy) > 0:
					sv.StopConfirm = "Stop " + s.Service + "? " + strings.Join(s.RequiredBy, ", ") + " need it and stop with it."
				}
			case "stopped", "failed", "unknown":
				sv.StartURL = path + "/start/" + s.Service
				if word == "stopped" && s.Start == "on-demand" { // waiting for Start, not down (D248)
					sv.Word = "on demand"
				}
			}
		}
		if name, ok := strings.CutPrefix(s.Service, "agent-"); ok && s.Role == "agent" && (word == "running" || word == "starting") {
			sv.StopAgent = name
			sv.StopConfirm = "Stop " + name + "? Its session ends; what it changed in the worktree stays."
		}
		if s.Role == "deps" || s.Restartable && word != "running" && word != "starting" { // the unit's journal: its container is gone (D248)
			sv.LogsPost = path + "/logs/" + s.Service
		} else if (word == "running" || word == "starting") && s.Container != "" {
			sv.LogsURL = logsURL + "show?name=" + url.QueryEscape(s.Container)
			if s.Restartable {
				sv.RestartURL = path + "/restart/" + s.Service
				if s.Role == "agent" { // its session goes with it
					sv.Confirm = "Restart " + s.Service + "? Its session ends: what the agent is doing stops, and it starts fresh."
				}
				if s.Service == "nvim" && r.NvimUpdate { // pulls, then restarts it (D245)
					v.NvimUpdateURL = path + "/nvim-update"
				}
			}
		}
		v.Services = append(v.Services, sv)
		if word == "running" {
			up++
		}
	}
	v.ServicesUp = fmt.Sprintf("%d/%d", up, len(v.Services))
	if a := wt.Agent; a != nil {
		kind := agentKind(a)
		v.Agent = &agentView{Name: a.Name, Glyph: agentGlyph(kind), Label: agentLabel(kind), Class: agentClass(kind)}
		if kind != "off" { // a stopped agent's message is its status file's last
			v.Agent.Message = a.Message
		}
	}
	v.Requests = wt.Requests
	// What the worktree's state allows: a stopped one starts, a running one
	// restarts or stops, a partial or failed one any of the three.
	acts := []string{"restart", "stop"}
	switch wt.State {
	case "stopped":
		acts = []string{"up"}
	case "partial", "failed":
		acts = []string{"up", "restart", "stop"}
	}
	for _, act := range acts {
		v.Actions = append(v.Actions, actionView{Label: worktreeActions[act].label, URL: path + "/act/" + act})
	}
	if wt.kind() == "working" {
		v.StopConfirm = "Stop " + wt.Slug + "? Its agent is working: its session ends; what it changed in the worktree stays."
	}
	v.TermWindowURL = path + "/act/term"
	v.AgentStopURL = path + "/agent-stop"
	v.AgentSetupURL = path + "/agent-setup"
	v.AgentUpdateURL = path + "/agent-update"
	tty := "/p/" + prefix + "/tty/" + wt.Slug + "/"
	// One per configured agent: each is a service agent-<name> (on demand
	// or not), so the page can open any of them.
	for _, s := range wt.Services {
		if name, ok := strings.CutPrefix(s.Service, "agent-"); ok && s.Role == "agent" {
			_, _, word := serviceLook(s.State)
			v.AgentTerms = append(v.AgentTerms, agentTerm{Name: name, URL: tty + "agent?agent=" + url.QueryEscape(name), Running: word == "running"})
		}
	}
	if len(v.AgentTerms) == 0 { // none listed: the default agent, or the one the overview names
		a := agentTerm{Name: "agent", URL: tty + "agent"}
		if wt.Agent != nil {
			a.Name, a.URL, a.Running = wt.Agent.Name, a.URL+"?agent="+url.QueryEscape(wt.Agent.Name), wt.Agent.Running
		}
		v.AgentTerms = []agentTerm{a}
	}
	for i := range v.AgentTerms {
		v.AgentTerms[i].Default = len(v.AgentTerms) > 1 && v.AgentTerms[i].Name == r.DefaultAgent
		if v.AgentTerms[i].Running && v.RunningAgent == nil {
			v.RunningAgent = &v.AgentTerms[i]
		}
	}
	if slices.ContainsFunc(wt.Services, func(s service) bool { return s.Service == "nvim" }) {
		v.Terms = append(v.Terms, actionView{Label: "nvim", URL: tty + "nvim"})
	}
	v.Terms = append(v.Terms, actionView{Label: "shell", URL: tty + "shell"})
	if v.Stacked != nil && v.Stacked.Error == "" {
		v.SwitchURL = path + "/stack/switch"
	}
	if r.StackAvail && r.Stacked == nil && r.PR != nil && (r.PR.State == "open" || r.PR.State == "draft") {
		v.GetStackURL = path + "/stack/checkout"
	}
	if slices.ContainsFunc(wt.Services, func(s service) bool { return s.Role == "data" }) {
		v.SnapshotsURL = path + "/snapshots"
	}
	v.DownURL = path + "/down"
	if !wt.Base {
		v.RemoveURL, v.RenameURL = path+"/remove", path+"/rename"
		v.Merged = r.PR != nil && r.PR.State == "merged"
	}
	return v
}

// jobsView is the jobs section; Fold (the worktree page) folds away the
// output of a job that ended well, which other pages show as their result.
type jobsView struct {
	Jobs []jobView
	Fold bool
}

type jobView struct {
	ID, Label, State, Class, Started, CancelURL string
	Exit                                        int
	Running                                     bool
	Earlier                                     int // kept lines not shown
	Dropped                                     bool
	Conflict                                    bool // refused: the file changed since it was read
	Process                                     bool // processes a recording: the Requests tab reloads when it ends
	Test                                        bool // runs the test task: the Tests tab shows it too
	Lines                                       []string
}

// conflictRe is how settings apply, project write, containerfile write
// and pack file write refuse a stale --if-hash.
var conflictRe = regexp.MustCompile(`changed (on disk )?since`)

var jobClasses = map[jobs.State]string{jobs.StateRunning: "blue", jobs.StateOK: "green", jobs.StateFailed: "red", jobs.StateCancelled: "muted"}

// newJobs is the jobs of worktree slug (on a page of the project, "": those
// started from one, OnProject), the project's own and those of a
// worktree no longer in rows (a removed one's `wt rm` stays visible),
// newest first, each with its last viewLines lines.
func newJobs(snaps []jobs.Snapshot, rows []row, slug string) jobsView {
	var v jobsView
	for _, j := range snaps {
		other := j.Spec.Slug != slug && j.Spec.Slug != "" && !(slug == "" && j.Spec.OnProject)
		if other && slices.ContainsFunc(rows, func(r row) bool { return r.WT.Slug == j.Spec.Slug }) {
			continue
		}
		jv := jobView{
			ID: "job-" + j.ID, Label: j.Spec.Label, State: string(j.State), Class: jobClasses[j.State],
			Started: j.Started.Local().Format("15:04:05"), Exit: j.Exit,
			Running: j.State == jobs.StateRunning, CancelURL: "/jobs/" + j.ID + "/cancel",
			Dropped: j.Dropped, Lines: j.Lines, Process: strings.HasPrefix(j.Spec.Label, processLabel("")), Test: j.Spec.Label == "task test",
			Conflict: j.State == jobs.StateFailed && slices.ContainsFunc(j.Lines, func(l string) bool { return conflictRe.MatchString(l) }),
		}
		if n := len(j.Lines); n > viewLines {
			jv.Earlier, jv.Lines = n-viewLines, j.Lines[n-viewLines:]
		}
		v.Jobs = append(v.Jobs, jv)
	}
	return v
}

// Dialog fragments.

type downView struct{ Slug, URL, SnapshotsURL string }

type renameView struct {
	Slug, Prefix, URL string
	Running           bool // it starts again under its new name
	MaxLen            int
}

type removeView struct {
	Slug, Dir, URL string
	Dirty          bool
	Board          bool // it has a whiteboard drawing, which goes too (D218)
}

type agentDefaultView struct {
	Slug, URL, StopURL string
	Agents             []agentDefaultRow
}

type agentDefaultRow struct {
	agentRow
	Promoted string // the saved config's date, as the page shows it
	Own      bool   // the project has its own
	Err      string // why the changes don't read
	NeverRan bool   // it has no home here yet, which Err says in the command's words
	Picked   int    // how many of Changes are ticked
	configChanges
	Changes    []configChangeView
	CompareURL string // the dialog against the other saved config; "" with no own one
}

type configChangeView struct {
	ID                       string // as the command takes it
	Name, Change             string // Name is ID with what nobody would see spelled out
	Runs, Newer, Pick, Empty bool
	Lines                    []diffLine
}

func newAgentDefault(prefix, slug string) agentDefaultView {
	base := "/p/" + prefix + "/" + slug
	return agentDefaultView{Slug: slug, URL: base + "/agent-default", StopURL: base + "/agent-stop"}
}

func newAgentDefaultRow(url string, r agentRow, c configChanges, err error) agentDefaultRow {
	ar := agentDefaultRow{agentRow: r, configChanges: c}
	if r.Default != nil {
		ar.Promoted, ar.Own = r.Default.Promoted.Local().Format("Jan 2 15:04"), r.Default.Project == ""
	}
	if err != nil {
		ar.Err = err.Error()
		ar.NeverRan = strings.Contains(ar.Err, " has no home in ") // lifecycle's configChanges
	}
	if ar.Own {
		ar.CompareURL = url
		if !c.Shared {
			ar.CompareURL += "?shared=" + r.Name
		}
	}
	for _, x := range c.Changes {
		lines, _ := diffLines(x.Diff, nil)
		if x.Pick {
			ar.Picked++
		}
		ar.Changes = append(ar.Changes, configChangeView{ID: x.ID, Name: safefile.Printable(safefile.Spelled(x.ID)), Change: x.Change, Runs: x.Runs, Newer: x.Newer, Pick: x.Pick, Empty: x.Diff == "", Lines: lines})
	}
	return ar
}

type tasksView struct {
	Slug, URL                 string // "" without a worktree: no tasks or actions
	TTY                       string // the worktree's terminal path, for a terminal task (D175)
	SettingsURL               string // the palette's "new task" goes to its Tasks card
	Tasks                     []task
	Actions, Worktrees, Pages []actionView
	Opens                     []openView
}

// openView is a palette line that opens a part of the worktree (D317): a
// terminal (Term, its label Name, on Tab), a tab (Tab alone) or a page (URL).
type openView struct {
	Label, URL, Term, Name, Tab string
	Agent                       bool
}

// newOpens is what d's buttons open, in their order.
func newOpens(d detailView) []openView {
	var out []openView
	if !d.Stopped && d.AppURL != "" {
		out = append(out, openView{Label: "app", URL: d.AppURL})
	}
	if t := d.Term("shell"); t != nil {
		out = append(out, openView{Label: "shell", Term: t.URL, Name: "shell", Tab: "terminals"})
	}
	if d.Requests.Asks() {
		out = append(out, openView{Label: "reply to its request", Tab: "requests"})
	}
	if a := d.AgentTerm(); a != nil {
		out = append(out, openView{Label: "agent " + a.Name, Term: a.URL, Name: a.Name, Tab: "agent", Agent: true})
	}
	if t := d.Term("nvim"); t != nil {
		out = append(out, openView{Label: "nvim", Term: t.URL, Name: "nvim", Tab: "terminals"})
	}
	for _, l := range d.Also() {
		out = append(out, openView{Label: l.Label, URL: l.URL})
	}
	return out
}

// colorPresets are the presets by their names in the Appearance dialog.
var colorPresets = map[string]string{"wall": "Climbing wall", "flexoki": "Flexoki", "catppuccin": "Catppuccin", "gruvbox": "Gruvbox", "kanagawa": "Kanagawa",
	"rosepine": "Rosé Pine", "tokyonight": "Tokyo Night", "github": "GitHub", "paper": "Paper", "solar": "Solarized", "contrast": "High contrast"}

// colorNames are the editable tokens' names there, if not the token's own.
var colorNames = map[string]string{"bg": "Page", "bg2": "Panels", "muted": "Quiet text"}

type colorsView struct{ Modes []colorsModeView }

type colorsModeView struct {
	Mode    string
	Presets []presetView
	Fields  []colorField
}

// presetView is one preset to pick: its colors as JSON, for the fields, and
// its worktree colors on its ground, drawn.
type presetView struct {
	Key, Name, Colors, Ground string
	On                        bool
	Fills                     []presetFill
}

type presetFill struct {
	X     int
	Color string
}

type colorField struct{ Token, Name, Value string }

func newColors(d colorsDoc) (colorsView, error) {
	var v colorsView
	for _, m := range []struct {
		name string
		dark bool
		mode colorsMode
	}{{"light", false, d.Light}, {"dark", true, d.Dark}} {
		mv := colorsModeView{Mode: m.name}
		for _, name := range dashconf.PresetNames {
			f := &dashconf.File{Light: dashconf.Mode{Base: name}, Dark: dashconf.Mode{Base: name}}
			c := f.Colors(m.dark)
			b, err := json.Marshal(c)
			if err != nil {
				return v, err
			}
			pv := presetView{Key: name, Name: colorPresets[name], Colors: string(b), Ground: c["bg"], On: name == m.mode.Base}
			for i, w := range f.Worktrees(m.dark)[1:] {
				pv.Fills = append(pv.Fills, presetFill{X: 4 + 10*i, Color: w.Fill})
			}
			mv.Presets = append(mv.Presets, pv)
		}
		for _, tok := range dashconf.Tokens {
			mv.Fields = append(mv.Fields, colorField{Token: tok, Name: cmp.Or(colorNames[tok], capFirst(tok)), Value: m.mode.Colors[tok]})
		}
		v.Modes = append(v.Modes, mv)
	}
	return v, nil
}
