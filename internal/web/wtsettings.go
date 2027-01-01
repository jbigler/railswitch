package web

import (
	"maps"
	"net/http"
	"slices"
)

// wtSettingsView is the worktree page's Settings tab (D328): what the
// worktree sets apart from the project.
type wtSettingsView struct {
	Slug, FileURL  string
	AgentConfigURL string       // the agent config, which loads on its own (D331)
	Env            []envRow     // its own
	Project        []projectEnv // the project's
	Services       []string     // For's choices
	Versions       []wtVersion
}

// projectEnv is a variable of the project's; Replaced: the worktree sets
// its own.
type projectEnv struct {
	envRow
	Replaced bool
}

// wtVersion is a version pinned for the project or this worktree; "": not
// there.
type wtVersion struct{ Name, Own, Project string }

// overrideOf is what worktree slug sets apart from the project.
func overrideOf(show projectShow, slug string) worktreeOverride {
	for _, o := range show.Worktrees {
		if o.Slug == slug {
			return o
		}
	}
	return worktreeOverride{}
}

func newWTSettings(prefix, slug, fileURL string, show projectShow, services []string) wtSettingsView {
	o := overrideOf(show, slug)
	v := wtSettingsView{Slug: slug, FileURL: fileURL, AgentConfigURL: newAgentDefault(prefix, slug).URL, Env: o.Env, Services: services}
	for _, e := range show.Env {
		v.Project = append(v.Project, projectEnv{e, slices.ContainsFunc(o.Env, func(w envRow) bool {
			// Its own for every service leaves only what deps gets.
			return w.Name == e.Name && (w.Service == e.Service || w.Service == "" && e.Service != "deps")
		})})
	}
	names := maps.Clone(show.Versions)
	if names == nil {
		names = map[string]string{}
	}
	maps.Copy(names, o.Versions)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		v.Versions = append(v.Versions, wtVersion{name, o.Versions[name], show.Versions[name]})
	}
	return v
}

// wtSettingsPanel is GET /p/{prefix}/{slug}/settings-panel: the Settings
// tab's content. Its edits are staged with the project's (settingsPreview).
func (s *Server) wtSettingsPanel(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	show, err := readProjectShow(r.Context(), s.c.CLI, p.Workspace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var services []string
	if ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace); err == nil {
		for _, o := range ov.Worktrees {
			if o.Slug == wt.Slug {
				for _, svc := range o.Services {
					services = append(services, svc.Service)
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.html(w, http.StatusOK, "wt-settings", newWTSettings(p.Prefix, wt.Slug, settingsURL(p.Prefix)+"/file", show, services))
}
