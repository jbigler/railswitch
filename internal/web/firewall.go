package web

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/naming"
)

// The Settings page's blocked list (D119, D316): `fw show --json` for the
// project, loaded after the page (it inspects every container and resolves
// each address). A blocked host can be staged into the allow list of the
// containers it was seen in, or opened in the ones under enforce until they
// restart (D184).

// fwDoc is `fw show --json`.
type fwDoc struct {
	Containers []struct {
		Name     string   `json:"name"`
		Firewall string   `json:"firewall"`
		Profiles []string `json:"profiles"`
		Mode     string   `json:"mode"`
		Rejected []struct {
			Addr  string `json:"addr"`
			Proto string `json:"proto"`
			Port  string `json:"port"`
			Host  string `json:"host"`
			Open  bool   `json:"open"`
		} `json:"rejected"`
		Refused []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
			Open  bool   `json:"open"`
		} `json:"refused"`
		LAN []struct {
			Addr string `json:"addr"`
			Port string `json:"port"`
			Host string `json:"host"`
		} `json:"lan"`
	} `json:"containers"`
}

type fwBlockedView struct {
	URL   string // reads this list again
	Error string
	Title string          // "Blocked", or what it would be under enforce
	Count int             // the hosts to decide on
	Lists []fwBlockedList // one per allow list with rows
	Rest  []*fwBlockedRow // what no allow list is for
	None  []string        // containers with no hook (fw show's "NO FIREWALL")
	LAN   []string        // "<container>: <addr> tcp/<port> (<host>)", config.toml [[lan]] (D196)
}

// Look is how much the Firewall heading says to look at: the hosts to
// decide on, and each container without a firewall.
func (v fwBlockedView) Look() int { return v.Count + len(v.None) }

// fwBlockedList is the rows whose host would go in one allow list, the most
// tried first.
type fwBlockedList struct {
	Prof, Note string
	Rows       []*fwBlockedRow
}

// fwBlockedRow is one host (or an address with no name) that containers of
// one allow list were blocked from.
type fwBlockedRow struct {
	Host, Addr string
	Prof       string // the list it can go in; "": none
	Why        string // why there is nothing to allow; "": there is
	Listed     bool   // in the project's list already: a container needs a restart to have it
	Reasons    []string
	Count      int // a refused name's lookups; 0 for an address
	Seen       []fwSeen
}

// fwSeen is a container the row was seen in.
type fwSeen struct {
	Name string // "<worktree> · <service>", else the container's name
	Mode string
	Open bool   // it reaches the host by now
	Live string // the route that opens it until a restart; "": none (e.g. exec's, or not under enforce)
}

// lookupRefused is the reason of a name the DNS filter refused (D195).
const lookupRefused = "DNS lookup refused"

// Reason says what was blocked: the refused lookup and how often it was
// tried, the connections.
func (r *fwBlockedRow) Reason() string {
	out := slices.Clone(r.Reasons)
	if i := slices.Index(out, lookupRefused); i >= 0 {
		out[i] += " (" + count(r.Count, "try", "tries") + ")"
	}
	return strings.Join(out, ", ")
}

// In names the containers the row was seen in.
func (r *fwBlockedRow) In() string {
	return r.names(func(fwSeen) bool { return true })
}

// Open names the containers that reach the host by now; Shut the others.
func (r *fwBlockedRow) Open() string { return r.names(func(s fwSeen) bool { return s.Open }) }
func (r *fwBlockedRow) Shut() string { return r.names(func(s fwSeen) bool { return !s.Open }) }

func (r *fwBlockedRow) names(is func(fwSeen) bool) string {
	var out []string
	for _, s := range r.Seen {
		if is(s) {
			out = append(out, s.Name)
		}
	}
	return strings.Join(out, ", ")
}

// Live is the routes that open the host where it is still shut.
func (r *fwBlockedRow) Live() string {
	var out []string
	for _, s := range r.Seen {
		if !s.Open && s.Live != "" {
			out = append(out, s.Live)
		}
	}
	return strings.Join(out, " ")
}

// CanList reports whether the host can still go into an allow list.
func (r *fwBlockedRow) CanList() bool { return r.Why == "" && !r.Listed }

// liveFor is a live allow's choices: the form value, and fw allow's --for
// ("": until the container restarts).
var liveFor = map[string]string{"10m": "10m", "1h": "1h", "restart": ""}

// fwAllowLive allows host in the running container of a worktree's
// service now: fw allow, for a while or until it restarts. The allow list
// in project.toml is the lasting way (the other button).
func (s *Server) fwAllowLive(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	svc := r.PathValue("service")
	if !slices.ContainsFunc(wt.Services, func(x service) bool { return x.Service == svc }) {
		http.Error(w, "unknown service", http.StatusNotFound)
		return
	}
	host := r.PostFormValue("host")
	// fw allow --for takes addresses and host names, never ranges or meta:
	if strings.ContainsAny(host, "/:") || config.CheckAllowHost(host) != nil {
		http.Error(w, "not a host name: "+host, http.StatusUnprocessableEntity)
		return
	}
	d, ok := liveFor[r.PostFormValue("for")]
	if !ok {
		http.Error(w, "for: 10m, 1h or restart", http.StatusUnprocessableEntity)
		return
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "fw", "allow"}
	label := "allow " + host + " in " + svc + " until it restarts"
	if d != "" {
		argv = append(argv, "--for", d)
		label = "allow " + host + " in " + svc + " for " + d
	}
	s.start(w, r, jobs.Spec{
		Project: p.Prefix, Slug: wt.Slug, Label: label, Dir: p.Workspace,
		Argv: append(argv, svc, host), OnProject: true,
	}, nil, worktreePath(p, wt.Slug))
}

// allowProfile is the editable allow list of a container with profiles; ""
// for none: a data container's, and the orchestrator's, whose hosts are its
// package's alone.
func allowProfile(profiles []string) string {
	switch {
	case slices.Contains(profiles, "agent-"+naming.OrchestratorSlug):
		return ""
	case slices.Contains(profiles, "app"):
		return "app"
	case slices.Contains(profiles, "deps"):
		return "deps"
	case slices.ContainsFunc(profiles, func(p string) bool { return p == "agent" || strings.HasPrefix(p, "agent-") }):
		return "agent"
	}
	return ""
}

func (s *Server) settingsBlocked(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.lookup(w, r)
	if !ok {
		return
	}
	v := fwBlockedView{URL: settingsURL(p.Prefix) + "/blocked"}
	doc, err := readJSON[fwDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "fw", "show")
	if err != nil {
		v.Error = err.Error()
	}
	// A container's worktree and service, by its exact name: its name on the
	// page, and the live allow. Without the overview the rows still offer
	// the list.
	owner := map[string][2]string{}
	if ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace); err == nil {
		for _, wt := range ov.Worktrees {
			for _, x := range wt.Services {
				if x.Container != "" {
					owner[x.Container] = [2]string{wt.Slug, x.Service}
				}
			}
		}
	}
	name := func(container string) string {
		if o, ok := owner[container]; ok {
			return o[0] + " · " + o[1]
		}
		return container
	}
	// Without the project's lists a host in one is offered again; the
	// preview then refuses it.
	show, _ := readProjectShow(r.Context(), s.c.CLI, p.Workspace)
	own := "." + p.Prefix + ".localhost"
	enforce, other := false, false
	rows, order := map[[2]string]*fwBlockedRow{}, []*fwBlockedRow{}
	for _, c := range doc.Containers {
		if c.Firewall == "none" {
			v.None = append(v.None, name(c.Name))
		}
		for _, l := range c.LAN {
			v.LAN = append(v.LAN, fmt.Sprintf("%s: %s tcp/%s (%s)", c.Name, l.Addr, l.Port, l.Host))
		}
		prof := allowProfile(c.Profiles)
		add := func(host, addr, reason string, tries int, open bool) {
			key := [2]string{prof, cmp.Or(host, addr)}
			row := rows[key]
			if row == nil {
				row = &fwBlockedRow{Host: host, Addr: addr, Prof: prof, Listed: host != "" && slices.Contains(show.Firewall.Allow[prof], host)}
				switch {
				case strings.HasSuffix("."+host, own):
					row.Prof, row.Why = "", "this project's own service"
				case slices.Contains(c.Profiles, "agent-"+naming.OrchestratorSlug):
					row.Why = "the orchestrator's hosts come from its agent's package"
				case prof == "":
					row.Why = "a data container"
				case host == "":
					row.Why = "no host name: add the host by hand"
				}
				rows[key], order = row, append(order, row)
			}
			if !slices.Contains(row.Reasons, reason) {
				row.Reasons = append(row.Reasons, reason)
			}
			row.Count += tries
			seen := fwSeen{Name: name(c.Name), Mode: c.Mode, Open: open}
			if o, ok := owner[c.Name]; ok && c.Mode == "enforce" {
				seen.Live = "/p/" + p.Prefix + "/" + o[0] + "/fw-allow/" + o[1]
			}
			// A host refused by name and at an address is open once both are.
			if i := slices.IndexFunc(row.Seen, func(x fwSeen) bool { return x.Name == seen.Name }); i >= 0 {
				row.Seen[i].Open = row.Seen[i].Open && open
			} else {
				row.Seen = append(row.Seen, seen)
			}
			enforce, other = enforce || c.Mode == "enforce", other || c.Mode != "enforce"
		}
		// A name its DNS filter refused (D195): no address, but a host to
		// allow like any other.
		for _, x := range c.Refused {
			add(x.Name, "", lookupRefused, x.Count, x.Open)
		}
		for _, x := range c.Rejected {
			add(x.Host, x.Addr, "connection to "+strings.TrimSpace(x.Addr+" "+x.Proto+"/"+x.Port), 0, x.Open)
		}
	}
	slices.SortStableFunc(order, func(a, b *fwBlockedRow) int { return b.Count - a.Count })
	for _, prof := range config.FirewallProfiles {
		l := fwBlockedList{Prof: prof, Note: fwProfileNotes[prof]}
		for _, row := range order {
			if row.Prof != prof || row.Listed && row.Shut() == "" {
				continue // listed and open everywhere: settled
			}
			l.Rows = append(l.Rows, row)
			if row.CanList() && row.Shut() != "" {
				v.Count++
			}
		}
		if len(l.Rows) > 0 {
			v.Lists = append(v.Lists, l)
		}
	}
	for _, row := range order {
		if row.Prof == "" {
			v.Rest = append(v.Rest, row)
		}
	}
	switch {
	case enforce && other:
		v.Title = "Blocked, or would be under enforce"
	case other:
		v.Title = "Would be blocked under enforce"
	default:
		v.Title = "Blocked"
	}
	s.html(w, http.StatusOK, "fw-blocked", v)
}
