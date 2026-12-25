package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/jobs"
)

// The settings page (spec "Page"): staged edits of project.toml, judged
// by `settings preview` and applied all or none by a `settings apply`
// job; secrets and the raw file are jobs too. Every value that changes
// something travels on the job's stdin, never in argv.

// edit is one staged change, as `settings preview` and `settings apply`
// read it (docs/json.md). The page checks only that the list is one JSON
// array of known ops; the CLI checks which fields each op takes.
type edit struct {
	Op       string `json:"op"`
	Key      string `json:"key,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Name     string `json:"name,omitempty"`
	Value    string `json:"value,omitempty"`
	Label    string `json:"label,omitempty"`
	URL      string `json:"url,omitempty"`
	// Values: hooks.set's and agent.setup's whole list (D126, D133).
	Values []string `json:"values,omitempty"`
}

var editOps = []string{"pack", "firewall.mode", "firewall.allow.add", "firewall.allow.remove", "option", "env.set", "env.unset", "link.add", "link.remove", "link.hide", "link.show", "task.set", "task.unset", "task.fresh.add", "task.fresh.remove", "task.terminal.add", "task.terminal.remove", "hooks.set", "agent.setup", "agent.default", "nvim.set", "service.start"}

// maxEdits is the largest edit list or project.toml the page posts.
const maxEdits = 1 << 20

var hashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// parseEdits reads one JSON array of edits with known ops and returns it
// with its canonical bytes, the stdin the CLI gets.
func parseEdits(b []byte) ([]edit, []byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var edits []edit
	if err := dec.Decode(&edits); err != nil {
		return nil, nil, fmt.Errorf("edits: %w", err)
	}
	if edits == nil {
		return nil, nil, errors.New("edits: want a JSON array")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("edits: want one JSON array")
	}
	for i, e := range edits {
		if !slices.Contains(editOps, e.Op) {
			return nil, nil, fmt.Errorf("edit %d: unknown op %q", i, e.Op)
		}
	}
	out, err := json.Marshal(edits)
	return edits, out, err
}

// View models.

// foldView is one section's heading on the Settings page: its name and,
// in a few words, what it holds now. BadgeID names a count the script fills.
type foldView struct {
	Key, Label, Sum, BadgeID string
	Warn                     bool // something in it needs you
}

// Fold is the heading of the section key; fw-count is the blocked hosts'.
func (v settingsView) Fold(key string) foldView {
	f := foldView{Key: key}
	switch key {
	case "pack":
		n := 0
		for _, o := range v.Options {
			if !o.Unused {
				n++
			}
		}
		f.Label, f.Sum = "Pack", v.Project.Pack.Ref+" and "+count(n, "option", "options")
	case "firewall":
		mode := v.Firewall.Effective
		for _, m := range v.Firewall.Modes {
			if m.Value == mode {
				mode = m.Label
			}
		}
		f.Label, f.Sum, f.BadgeID = "Firewall", mode+", "+count(len(v.Firewall.Hosts), "allowed host", "allowed hosts"), "fw-count"
		f.Warn = v.Firewall.OptedOut
	case "commands":
		var has []string
		for _, l := range [][]hookListView{v.Hooks, v.AgentSetups} {
			for _, h := range l {
				if h.Text != "" {
					has = append(has, h.Name)
				}
			}
		}
		f.Label, f.Sum = "Commands", cmp.Or(strings.Join(has, ", "), "None")
	case "env":
		f.Label, f.Sum = "Environment", count(len(v.Project.Env), "variable", "variables")
	case "links":
		hidden := 0
		for _, l := range v.Links {
			if l.Hidden {
				hidden++
			}
		}
		f.Label, f.Sum = "Links", count(len(v.Links)-hidden, "link", "links")
		if hidden > 0 {
			f.Sum += fmt.Sprintf(", %d hidden", hidden)
		}
	case "tasks":
		var names []string
		for _, t := range v.Project.Tasks {
			if t.Source != "hidden" {
				names = append(names, t.Name)
			}
		}
		f.Label, f.Sum = "Tasks", cmp.Or(strings.Join(names, ", "), "None")
	case "secrets":
		unset := 0
		for _, s := range v.Secrets {
			if !s.Set {
				unset++
			}
		}
		f.Label = "Secrets"
		switch {
		case v.SecretsError != "":
			f.Sum, f.Warn = "Unavailable", true
		case unset > 0:
			f.Sum, f.Warn = fmt.Sprintf("%d of %d not set", unset, len(v.Secrets)), true
		case len(v.Secrets) == 0:
			f.Sum = "None"
		default:
			f.Sum = "All set"
		}
	case "nvim":
		f.Label, f.Sum = "nvim", "Not in this project"
		if n := v.Project.Nvim; n != nil {
			f.Sum = cmp.Or(n.ConfigRepo, "No config repo")
		}
	}
	return f
}

// count is n with its noun.
func count(n int, one, many string) string { return fmt.Sprintf("%d %s", n, plural(n, one, many)) }

type settingsView struct {
	Title, Prefix string
	Header        headerView
	Projects      projectsView
	Strip         stripView
	Banner        bannerView
	Jobs          jobsView

	Error        string // project show failed: the page has nothing to edit
	Project      projectShow
	Pack         *optionView // the stack's pack, when it has another choice
	Firewall     firewallView
	Hooks        []hookListView
	AgentSetups  []hookListView // one per agent: Name, its setup as text
	DefaultAgent string         // the default agent (D140); "": none
	Options      []optionView
	Links        []linkRowView
	NewTask      string // ?task=: the Tasks card's Add name, from the palette
	Secrets      []secretView
	SecretsError string
	Services     []string // for a new secret, and a variable's For
	Staged       stagedView
	Template     settingsTemplate

	PreviewURL, SecretURL, FileURL string
}

// firewallView is the Firewall card (D119).
type firewallView struct {
	Mode, Default, Effective string
	// OptedOut: the project has agents but its mode lets the app out.
	OptedOut   bool
	Modes      []fwModeView
	Profiles   []fwProfileView // the allow lists, for the add row's choice
	Hosts      []fwHostView    // every list's hosts, in one table
	BlockedURL string
}

// hookListView is one [hooks] list on the Hooks card (D126): its
// commands one per line, the way the box edits them.
type hookListView struct {
	Name, Note, Text string
}

// hookNotes say where and when each list runs.
var hookNotes = map[string]string{
	"deps":   "in deps, after the installs, on every app start: the one container that reaches the package registries",
	"start":  "in the app, before its server, on every app start",
	"create": "in the running app, once for each new worktree, after its first up",
}

func newHooksView(h hooksShow) []hookListView {
	var out []hookListView
	for _, l := range []struct {
		name string
		cmds []string
	}{{"deps", h.Deps}, {"start", h.Start}, {"create", h.Create}} {
		out = append(out, hookListView{Name: l.name, Note: hookNotes[l.name], Text: strings.Join(l.cmds, "\n")})
	}
	return out
}

type fwModeView struct {
	Value, Label string
	Current      bool
}

type fwProfileView struct {
	Name, Note string
}

// fwHostView is one allowed host and the list it is in.
type fwHostView struct {
	Host, Prof, Note string
}

// fwProfileNotes say whom each allow list lets out.
var fwProfileNotes = map[string]string{
	"app":   "the app and its workers",
	"deps":  "dependency installs, nvim",
	"agent": "every agent, nvim",
}

func newFirewallView(f firewallShow, blockedURL string) firewallView {
	v := firewallView{Mode: f.Mode, Default: f.Default, Effective: f.Effective, BlockedURL: blockedURL,
		OptedOut: f.Default == "enforce" && f.Effective != "enforce"}
	for _, m := range []struct{ value, label string }{{"", "Default (" + f.Default + ")"}, {"enforce", "Enforce"}, {"log", "Log only"}, {"off", "Off"}} {
		v.Modes = append(v.Modes, fwModeView{Value: m.value, Label: m.label, Current: m.value == f.Mode})
	}
	for _, prof := range []string{"app", "deps", "agent"} {
		v.Profiles = append(v.Profiles, fwProfileView{Name: prof, Note: fwProfileNotes[prof]})
		for _, h := range f.Allow[prof] {
			v.Hosts = append(v.Hosts, fwHostView{Host: h, Prof: prof, Note: fwProfileNotes[prof]})
		}
	}
	return v
}

type optionView struct {
	Key, Ref string
	Slot     bool
	Unused   bool // a slot at "none": shown dimmed, after the ones in use
	Choices  []choiceView
}

type choiceView struct {
	Ref     string
	Current bool
}

type linkRowView struct {
	Label, URL, From string
	Hidden, Own      bool // Own: a project link, which Remove removes
}

type secretView struct {
	Name, Services, Delivery, When string
	Env                            string // the env variable; "" for a file
	Set, Machine, Signing          bool
	Choices                        []secretChoice // the edit form's services
}

// secretChoice is one service in a secret's edit form.
type secretChoice struct {
	Name    string
	Checked bool
}

// stagedView is the staged-changes panel.
type stagedView struct {
	Cards      []cardView
	Count      int
	Title      string   // "2 staged changes"
	Worst      cardView // the strongest warning among the cards: its Label and Class
	Blocked    bool     // Apply is off
	Error      string
	Hash, Diff string
	Firewall   bool   // an edit changes what containers may reach
	Restart    string // "Restart the 2 affected running worktrees now"; "" for none
	RestartWho string
	ApplyText  string
	ApplyURL   string
	Install    *installView // the library packages the edits install; nil: none
}

type cardView struct {
	Index        int
	Title        string
	Label, Class string
	Reasons      []string
	Error        string
}

// impacts are the preview's labels (spec "settings preview").
var impacts = map[string]struct{ label, class string }{
	"none":    {"No data affected", "green"},
	"check":   {"Check before applying", "yellow"},
	"network": {"Opens network access", "yellow"},
	"data":    {"Data not carried over", "red"},
	"blocked": {"Blocked", "red"},
}

// impactOrder is the labels, the strongest warning last.
var impactOrder = []string{"none", "check", "network", "data", "blocked"}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// newStaged is the panel for edits as doc judged them; err is a preview
// that failed as a whole.
func newStaged(applyURL string, show projectShow, edits []edit, doc previewDoc, err error) stagedView {
	n := len(edits)
	v := stagedView{Count: n, Title: count(n, "staged change", "staged changes"), Hash: doc.Hash, Diff: doc.Diff, ApplyURL: applyURL,
		ApplyText: fmt.Sprintf("Apply %d %s", n, plural(n, "change", "changes"))}
	if err != nil {
		v.Error, v.Blocked = err.Error(), true
	} else {
		v.Install = newInstall(doc.Install)
	}
	judged, worst := map[int]editResult{}, -1
	for _, r := range doc.Edits {
		judged[r.Index] = r
	}
	for i, e := range edits {
		c := cardView{Index: i, Title: editTitle(show, e)}
		if r, ok := judged[i]; ok {
			im, known := impacts[r.Impact]
			if !known {
				im.label, im.class = r.Impact, "red"
			}
			c.Label, c.Class, c.Reasons, c.Error = im.label, im.class, r.Reasons, r.Error
			v.Blocked = v.Blocked || r.Impact == "blocked" || !known
			rank := slices.Index(impactOrder, r.Impact)
			if !known {
				rank = len(impactOrder)
			}
			if rank > worst {
				worst, v.Worst = rank, c
			}
		} else {
			v.Blocked = true
		}
		v.Cards = append(v.Cards, c)
		v.Firewall = v.Firewall || strings.HasPrefix(e.Op, "firewall.")
	}
	if k := len(doc.Restart); k > 0 && err == nil {
		v.Restart = fmt.Sprintf("Restart the %d affected running %s now", k, plural(k, "worktree", "worktrees"))
		v.RestartWho = strings.Join(doc.Restart, ", ")
	}
	return v
}

// editTitle is a card's title: what changes, with the old value from
// show where it has one.
func editTitle(show projectShow, e edit) string {
	switch e.Op {
	case "pack":
		return fmt.Sprintf("Pack: %s → %s", show.Pack.Ref, e.Ref)
	case "firewall.mode":
		to := e.Value
		if to == "" {
			to = "the default (" + show.Firewall.Default + ")"
		}
		from := show.Firewall.Mode
		if from == "" {
			from = "the default (" + show.Firewall.Default + ")"
		}
		return "Firewall mode: " + from + " → " + to
	case "firewall.allow.add":
		return "Firewall " + e.Key + ": allow " + e.Value
	case "firewall.allow.remove":
		return "Firewall " + e.Key + ": stop allowing " + e.Value
	case "option":
		old := "none"
		if i := slices.IndexFunc(show.Options, func(o optionRow) bool { return o.Key == e.Key }); i >= 0 {
			old = show.Options[i].Ref
		}
		return fmt.Sprintf("%s: %s → %s", e.Key, old, e.Ref)
	case "env.set", "env.unset":
		title := "Env " + e.Name
		if e.Key != "" {
			title += " for " + e.Key
		}
		old := show.Env
		if e.Worktree != "" {
			title += " in " + e.Worktree
			old = overrideOf(show, e.Worktree).Env
		}
		if e.Op == "env.unset" {
			return title + ": removed"
		}
		if i := slices.IndexFunc(old, func(r envRow) bool { return r.Service == e.Key && r.Name == e.Name }); i >= 0 {
			return fmt.Sprintf("%s: %q → %q", title, old[i].Value, e.Value)
		}
		return fmt.Sprintf("%s: added, %q", title, e.Value)
	case "link.add":
		return "Link " + e.Label + ": added, " + e.URL
	case "link.remove":
		return "Link " + e.Label + ": removed"
	case "link.hide":
		return "Link " + e.Label + ": hidden"
	case "link.show":
		return "Link " + e.Label + ": shown"
	case "task.set":
		i := slices.IndexFunc(show.Tasks, func(t task) bool { return t.Name == e.Name })
		switch {
		case e.Value == "":
			return "Task " + e.Name + ": hidden"
		case i >= 0 && show.Tasks[i].Command != "":
			return fmt.Sprintf("Task %s: %q → %q", e.Name, show.Tasks[i].Command, e.Value)
		}
		return fmt.Sprintf("Task %s: added, %q", e.Name, e.Value)
	case "task.fresh.add":
		return "Task " + e.Name + ": runs in a new container"
	case "task.fresh.remove":
		return "Task " + e.Name + ": runs in the running app"
	case "task.terminal.add":
		return "Task " + e.Name + ": opens in a terminal"
	case "task.terminal.remove":
		return "Task " + e.Name + ": runs as a job"
	case "task.unset":
		if i := slices.IndexFunc(show.Tasks, func(t task) bool { return t.Name == e.Name }); i >= 0 && show.Tasks[i].Pack != "" {
			return fmt.Sprintf("Task %s: back to the pack's %q", e.Name, show.Tasks[i].Pack)
		}
		return "Task " + e.Name + ": removed"
	case "agent.default":
		return "Default agent: " + e.Key
	case "service.start":
		if e.Value == "on-demand" {
			return e.Key + ": starts on demand, not with up"
		}
		return e.Key + ": starts with up"
	case "nvim.set":
		old := ""
		if n := show.Nvim; n != nil {
			old = map[string]string{"config_repo": n.ConfigRepo, "config_ref": n.ConfigRef}[e.Key]
		}
		label := map[string]string{"config_repo": "nvim config repo", "config_ref": "nvim config branch or tag"}[e.Key]
		switch {
		case e.Value == "":
			return label + ": removed"
		case old == "":
			return fmt.Sprintf("%s: %q", label, e.Value)
		}
		return fmt.Sprintf("%s: %q → %q", label, old, e.Value)
	case "agent.setup":
		switch n := len(e.Values); n {
		case 0:
			return "Agent " + e.Key + " setup: removed"
		case 1:
			return "Agent " + e.Key + " setup: 1 command"
		default:
			return fmt.Sprintf("Agent %s setup: %d commands", e.Key, n)
		}
	case "hooks.set":
		switch n := len(e.Values); n {
		case 0:
			return "Hooks " + e.Key + ": removed"
		case 1:
			return "Hooks " + e.Key + ": 1 command"
		default:
			return fmt.Sprintf("Hooks %s: %d commands", e.Key, n)
		}
	}
	return e.Op
}

func settingsURL(prefix string) string { return "/p/" + prefix + "/settings" }

// chrome fills the parts every page shares. s.mu is held.
func (s *Server) chrome(prefix string) (pageView, jobsView) {
	pv := s.pageData(prefix, "", sortKey{By: "name"}, usageDefault)
	rows, _ := s.rows(prefix, sortKey{By: "name"}, "")
	return pv, newJobs(s.c.Jobs.Jobs(prefix, ""), rows, "")
}

// Handlers.

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	base := settingsURL(p.Prefix)
	s.mu.Lock()
	pv, jv := s.chrome(p.Prefix)
	s.mu.Unlock()
	v := settingsView{
		Title: "Settings · " + p.Prefix, Prefix: p.Prefix,
		Header: pv.Header, Projects: pv.Projects, Strip: pv.Strip, Banner: pv.Banner, Jobs: jv,
		PreviewURL: base + "/preview", SecretURL: base + "/secret", FileURL: base + "/file",
		NewTask: r.URL.Query().Get("task"),
		Staged:  newStaged(base+"/apply", projectShow{}, nil, previewDoc{}, nil),
	}
	show, err := readProjectShow(r.Context(), s.c.CLI, p.Workspace)
	if err != nil {
		v.Error = err.Error()
		s.html(w, http.StatusOK, "settings", v)
		return
	}
	v.Project = show
	v.Firewall = newFirewallView(show.Firewall, base+"/blocked")
	v.Hooks = newHooksView(show.Hooks)
	for _, a := range show.Agents {
		v.AgentSetups = append(v.AgentSetups, hookListView{Name: a.Name, Text: strings.Join(a.Setup, "\n")})
		if a.Default {
			v.DefaultAgent = a.Name
		}
	}
	v.Template = s.settingsTemplate(r.Context(), p)
	if len(show.Pack.Choices) > 1 {
		pv := optionView{Key: "pack", Ref: show.Pack.Ref, Slot: true}
		for _, c := range show.Pack.Choices {
			pv.Choices = append(pv.Choices, choiceView{Ref: c, Current: c == show.Pack.Ref})
		}
		v.Pack = &pv
	}
	for _, o := range show.Options {
		ov := optionView{Key: o.Key, Ref: o.Ref, Slot: o.Slot, Unused: o.Ref == "none"}
		for _, c := range o.Choices {
			ov.Choices = append(ov.Choices, choiceView{Ref: c, Current: c == o.Ref})
		}
		v.Options = append(v.Options, ov)
	}
	for _, l := range show.Links {
		v.Links = append(v.Links, linkRowView{Label: l.Label, URL: l.URL, From: l.From, Hidden: l.Hidden, Own: l.From == "project"})
	}
	secrets, err := readSecrets(r.Context(), s.c.CLI, p.Workspace)
	if err != nil {
		v.SecretsError = err.Error()
	}
	if ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace); err == nil {
		for _, wt := range ov.Worktrees {
			for _, svc := range wt.Services {
				if !slices.Contains(v.Services, svc.Service) {
					v.Services = append(v.Services, svc.Service)
				}
			}
		}
	}
	for _, sec := range secrets {
		sv := secretView{Name: sec.Name, Services: strings.Join(sec.Services, ", "), Delivery: sec.Delivery, Set: sec.Set,
			Machine: sec.Scope == "machine", Signing: sec.Signing}
		if env, ok := strings.CutPrefix(sec.Delivery, "env "); ok {
			sv.Env = env
		}
		if sec.Created != nil {
			sv.When, _, _ = strings.Cut(*sec.Created, "T")
		}
		// Its own services first and ticked: the page's list, read from
		// the overview, can lack one (an on-demand agent), and the edit
		// replaces the list.
		for _, svc := range sec.Services {
			sv.Choices = append(sv.Choices, secretChoice{Name: svc, Checked: true})
		}
		for _, svc := range v.Services {
			if !slices.Contains(sec.Services, svc) {
				sv.Choices = append(sv.Choices, secretChoice{Name: svc})
			}
		}
		v.Secrets = append(v.Secrets, sv)
	}
	s.html(w, http.StatusOK, "settings", v)
}

// settingsPreview answers the staged-changes panel for the posted edit
// list, judged by `settings preview`; the previewed hash is also in
// X-Settings-Hash.
func (s *Server) settingsPreview(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEdits))
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	edits, in, err := parseEdits(b)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	applyURL := settingsURL(p.Prefix) + "/apply"
	if len(edits) == 0 {
		s.html(w, http.StatusOK, "staged", newStaged(applyURL, projectShow{}, nil, previewDoc{}, nil))
		return
	}
	show, _ := readProjectShow(r.Context(), s.c.CLI, p.Workspace) // only for the old values in the titles
	doc, err := readPreview(r.Context(), s.c.CLI, p.Workspace, in)
	w.Header().Set("X-Settings-Hash", doc.Hash)
	s.html(w, http.StatusOK, "staged", newStaged(applyURL, show, edits, doc, err))
}

// settingsApply runs `settings apply --if-hash <h> [--accept-install <r>]
// [--restart]` with the edit list on stdin, a project-level job. Edits
// that install a library package need the Install review's hash and,
// with flags, the tick.
func (s *Server) settingsApply(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxEdits)
	edits, in, err := parseEdits([]byte(r.PostFormValue("edits")))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if len(edits) == 0 {
		http.Error(w, "nothing staged", http.StatusUnprocessableEntity)
		return
	}
	hash := r.PostFormValue("hash")
	if !hashRe.MatchString(hash) {
		http.Error(w, "preview the changes first: no project.toml hash", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "settings", "apply", "--if-hash", hash}
	label := "settings apply"
	// Without --accept-install the CLI installs no library package, so
	// only a form that names an Install review needs the preview again.
	if posted := r.PostFormValue("accept_install"); posted != "" {
		doc, err := readPreview(r.Context(), s.c.CLI, p.Workspace, in)
		if err != nil {
			http.Error(w, "preview failed: "+err.Error(), http.StatusUnprocessableEntity)
			return
		}
		if err := checkInstall(doc.Install, posted, r.PostFormValue("ack")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		argv = append(argv, "--accept-install", doc.Install.Hash)
		label += " --accept-install"
	}
	if r.PostFormValue("restart") != "" {
		argv = append(argv, "--restart")
		label += " --restart"
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: label, Dir: p.Workspace, Argv: argv}, in, settingsURL(p.Prefix))
}

// settingsSecret runs `secret set <name>`, or with add `secret add <name>
// --service <id>… [--env VAR]`, with the value on stdin. The add form's
// delivery "file" leaves env out; "env" needs one.
func (s *Server) settingsSecret(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name, value := r.PostFormValue("name"), r.PostFormValue("value")
	if badName(name) {
		http.Error(w, "bad secret name", http.StatusUnprocessableEntity)
		return
	}
	if value == "" {
		http.Error(w, "a value is required", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "secret"}
	label := "secret set " + name
	if r.PostFormValue("add") == "" {
		argv = append(argv, "set", name)
	} else {
		label = "secret add " + name
		argv = append(argv, "add", name)
		services := r.PostForm["services"]
		if len(services) == 0 {
			http.Error(w, "pick at least one service", http.StatusUnprocessableEntity)
			return
		}
		for _, svc := range services {
			if badName(svc) {
				http.Error(w, "bad service name", http.StatusUnprocessableEntity)
				return
			}
			argv = append(argv, "--service", svc)
		}
		// delivery "file" ignores env; without delivery, env decides.
		if env := r.PostFormValue("env"); env != "" && r.PostFormValue("delivery") != "file" {
			if badName(env) {
				http.Error(w, "bad env variable name", http.StatusUnprocessableEntity)
				return
			}
			argv = append(argv, "--env", env)
		} else if r.PostFormValue("delivery") == "env" {
			http.Error(w, "name the env variable", http.StatusUnprocessableEntity)
			return
		}
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: label, Dir: p.Workspace, Argv: argv}, []byte(value), settingsURL(p.Prefix))
}

// settingsSecretEdit runs `secret edit <name> --file|--env VAR --service
// <id>…`: the delivery and the services, never the value (D241).
func (s *Server) settingsSecretEdit(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name := r.PostFormValue("name")
	if badName(name) {
		http.Error(w, "bad secret name", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "secret", "edit", name}
	switch r.PostFormValue("delivery") {
	case "file":
		argv = append(argv, "--file")
	case "env":
		env := r.PostFormValue("env")
		if badName(env) {
			http.Error(w, "name the env variable", http.StatusUnprocessableEntity)
			return
		}
		argv = append(argv, "--env", env)
	default:
		http.Error(w, "pick file or env", http.StatusUnprocessableEntity)
		return
	}
	services := r.PostForm["services"]
	if len(services) == 0 {
		http.Error(w, "pick at least one service", http.StatusUnprocessableEntity)
		return
	}
	for _, svc := range services {
		if badName(svc) {
			http.Error(w, "bad service name", http.StatusUnprocessableEntity)
			return
		}
		argv = append(argv, "--service", svc)
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: "secret edit " + name, Dir: p.Workspace, Argv: argv}, nil, settingsURL(p.Prefix))
}

// settingsSecretRm runs `secret rm <name>`: the declaration and the value.
func (s *Server) settingsSecretRm(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	name := r.PostFormValue("name")
	if badName(name) {
		http.Error(w, "bad secret name", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "secret", "rm", name}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Label: "secret rm " + name, Dir: p.Workspace, Argv: argv}, nil, settingsURL(p.Prefix))
}

type settingsFileView struct {
	Title, Prefix string
	Header        headerView
	Projects      projectsView
	Strip         stripView
	Banner        bannerView
	Jobs          jobsView

	Error            string
	Text, Hash       string
	URL, SettingsURL string
}

func (s *Server) settingsFilePage(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	pv, jv := s.chrome(p.Prefix)
	s.mu.Unlock()
	v := settingsFileView{
		Title: "project.toml · " + p.Prefix, Prefix: p.Prefix,
		Header: pv.Header, Projects: pv.Projects, Strip: pv.Strip, Banner: pv.Banner, Jobs: jv,
		URL: settingsURL(p.Prefix) + "/file", SettingsURL: settingsURL(p.Prefix),
	}
	if show, err := readProjectShow(r.Context(), s.c.CLI, p.Workspace); err != nil {
		v.Error = err.Error()
	} else {
		v.Text, v.Hash = show.File, show.Hash
	}
	s.html(w, http.StatusOK, "settingsfile", v)
}

// settingsFile runs `project write --if-hash <h>` with the text on stdin,
// a project-level job. A browser posts a textarea with CRLF line breaks;
// they become LF again.
func (s *Server) settingsFile(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4*maxEdits)
	hash, text := r.PostFormValue("hash"), strings.ReplaceAll(r.PostFormValue("text"), "\r\n", "\n")
	if !hashRe.MatchString(hash) {
		http.Error(w, "no project.toml hash: reload the page", http.StatusUnprocessableEntity)
		return
	}
	if strings.TrimSpace(text) == "" {
		http.Error(w, "project.toml can't be empty", http.StatusUnprocessableEntity)
		return
	}
	if len(text) > maxEdits {
		http.Error(w, "project.toml is larger than 1 MiB", http.StatusUnprocessableEntity)
		return
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Label: "project write", Dir: p.Workspace,
		Argv: []string{s.c.Exe, "-C", p.Workspace, "project", "write", "--if-hash", hash},
	}, []byte(text), settingsURL(p.Prefix)+"/file")
}
