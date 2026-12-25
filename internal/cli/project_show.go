package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/workspace"
)

// projectDoc is `project show --json`: what the settings page needs in one
// read (docs/json.md).
type projectDoc struct {
	Prefix     string      `json:"prefix"`
	Name       string      `json:"name"`
	Repo       string      `json:"repo"`
	BaseBranch string      `json:"base_branch"`
	Hash       string      `json:"hash"`
	File       string      `json:"file"` // the raw editor's text
	Pack       packRow     `json:"pack"`
	Firewall   firewallRow `json:"firewall"`
	Hooks      hooksRow    `json:"hooks"`
	Agents     []agentRow  `json:"agents"` // by name, never null
	Options    []optionRow `json:"options"`
	AddChoices []string    `json:"add_choices"` // the options a new extra key (D81) can take
	Used       []string    `json:"used"`        // the stack's pack, option and agent refs
	Env        []envPair   `json:"env"`
	// Versions is [versions], and Worktrees each [worktrees.<slug>], by
	// slug, removed worktrees' too (D328).
	Versions  map[string]string `json:"versions"`
	Worktrees []worktreeRow     `json:"worktrees"`
	Links     []linkRow         `json:"links"`
	Tasks     []render.Task     `json:"tasks"` // render.MergeTasks, hidden pack tasks too (D156)
	// Nvim is [tools.nvim] (D54, D246); nil: the project has no nvim.
	Nvim *nvimRow `json:"nvim"`
	// Tools are the tool services, each with when it starts (D248).
	Tools []toolRow `json:"tools"`
}

// toolRow is a tool service and its [services.<id>] start: "up" (also
// when unset) or "on-demand".
type toolRow struct {
	Service string `json:"service"`
	Start   string `json:"start"`
}

// nvimRow is [tools.nvim]: the config repo and ref ("" for none).
type nvimRow struct {
	ConfigRepo string `json:"config_repo"`
	ConfigRef  string `json:"config_ref"`
}

// firewallRow is [firewall] (D119): the mode set ("" for the default),
// the mode the project's services get, and each editable allow list.
type firewallRow struct {
	Mode      string              `json:"mode"`
	Default   string              `json:"default"` // the mode without [firewall] mode: enforce with agents, else log
	Effective string              `json:"effective"`
	Allow     map[string][]string `json:"allow"` // config.FirewallProfiles, never null
}

// agentRow is one [agents.<name>]: its setup commands in order (D133),
// never null.
type agentRow struct {
	Name  string   `json:"name"`
	Setup []string `json:"setup"`
	// Default: it is the default agent (D140): marked default = true, or
	// the only one whose package is the built-in default.
	Default bool `json:"default"`
}

// hooksRow is [hooks] (D126): each list's commands in order, never null.
type hooksRow struct {
	Deps   []string `json:"deps"`
	Start  []string `json:"start"`
	Create []string `json:"create"`
}

// packRow is the stack's pack and the packs Settings offers instead: each
// with the same app service, so [stack] app stays valid.
type packRow struct {
	Ref     string   `json:"ref"`
	Choices []string `json:"choices"`
}

type optionRow struct {
	Key     string   `json:"key"`
	Slot    bool     `json:"slot"`
	Ref     string   `json:"ref"`
	Choices []string `json:"choices"`
}

// envPair is a variable of [env], or of [services.<service>.env] when
// Service isn't "" (D327).
type envPair struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

// worktreeRow is what one worktree sets apart from the project.
type worktreeRow struct {
	Slug     string            `json:"slug"`
	Versions map[string]string `json:"versions"`
	Env      []envPair         `json:"env"`
}

// envPairs are every service's variables, then each service's own.
func envPairs(all map[string]string, own map[string]map[string]string) []envPair {
	out := []envPair{}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		out = append(out, envPair{"", name, all[name]})
	}
	for _, id := range slices.Sorted(maps.Keys(own)) {
		for _, name := range slices.Sorted(maps.Keys(own[id])) {
			out = append(out, envPair{id, name, own[id][name]})
		}
	}
	return out
}

type linkRow struct {
	Label  string `json:"label"`
	URL    string `json:"url"`
	From   string `json:"from"`
	Hidden bool   `json:"hidden"`
}

// optionRef is a package option a key can choose, with its slot.
type optionRef struct {
	ref  pack.Ref
	slot string
}

// optionRefs are the options a workspace offers: each built-in name at its
// newest version, then each workspace-local one (options/<name>/) at the
// version its option.toml declares, sorted by name, then each library
// option that resolves on this machine.
func optionRefs(cat *pack.Catalog, root string) []optionRef {
	var out []optionRef
	for _, r := range newestBuiltins(cat.Options) {
		out = append(out, optionRef{r, cat.Options[r].Slot})
	}
	for _, m := range localManifests(root, "options", "option.toml") {
		out = append(out, optionRef{m.ref, m.Slot})
	}
	libs, _ := libraryPackages(cat) // a broken libraries.toml offers none
	for _, lp := range libs {
		if lp.kind == pack.KindOption {
			out = append(out, optionRef{lp.ref, lp.option.Slot})
		}
	}
	return out
}

// newestBuiltins is each built-in name of m at its newest version, sorted
// by name.
func newestBuiltins[V any](m map[pack.Ref]V) []pack.Ref {
	best := map[string]pack.Ref{}
	for r := range m {
		// A loaded catalog also holds the project's local and library
		// packages: never a built-in.
		if b, ok := best[r.Name]; !r.Local && r.Library == "" && (!ok || r.Version > b.Version) {
			best[r.Name] = r
		}
	}
	out := []pack.Ref{}
	for _, name := range slices.Sorted(maps.Keys(best)) {
		out = append(out, best[name])
	}
	return out
}

// packChoices are the packs whose app service is st's and that p's other
// lines resolve with (an option's works_with, among others): the newest
// built-in of each name, the workspace's local packs and the libraries'
// (those that load), sorted, with st's own always among them.
func packChoices(cat *pack.Catalog, root string, p *config.Project, st *pack.Stack) []string {
	refs := newestBuiltins(cat.Packs)
	for _, m := range localManifests(root, "packs", "pack.toml") {
		refs = append(refs, m.ref)
	}
	libs, _ := libraryPackages(cat) // a broken libraries.toml offers none
	for _, lp := range libs {
		if lp.kind == pack.KindPack {
			refs = append(refs, lp.ref)
		}
	}
	out := []string{st.PackRef.String()}
	for _, r := range refs {
		if slices.Contains(out, r.String()) {
			continue
		}
		if pk, err := cat.Pack(r); err != nil || pk == nil || pk.App.Service != st.Pack.App.Service {
			continue
		}
		q := *p
		q.Stack.Pack = r.String()
		if _, err := cat.Resolve(&q); err == nil {
			out = append(out, r.String())
		}
	}
	slices.Sort(out)
	return out
}

// localManifest is what a listing reads of a workspace-local package.
type localManifest struct {
	ref       pack.Ref
	Version   int
	Slot      string
	WorksWith []string `toml:"works_with"`
}

// localManifests reads root/<top>/<name>/<file> for each package dir,
// sorted by name. Decoding is lenient so that a package that doesn't load
// yet is still offered (choosing it shows its error); one with no usable
// version is skipped.
func localManifests(root, top, file string) []localManifest {
	var out []localManifest
	ents, _ := os.ReadDir(filepath.Join(root, top))
	for _, ent := range ents {
		if !ent.IsDir() || !packNameRe.MatchString(ent.Name()) {
			continue
		}
		var m localManifest
		if _, err := toml.DecodeFile(filepath.Join(root, top, ent.Name(), file), &m); err != nil || m.Version < 1 {
			continue
		}
		m.ref = pack.Ref{Name: ent.Name(), Version: m.Version, Local: true}
		out = append(out, m)
	}
	return out
}

// choices are the refs key can take: a slot's options of that slot, any
// other key's every option, then "none"; the current ref is always one.
func choices(opts []optionRef, key string, slot bool, cur string) []string {
	out := []string{}
	for _, o := range opts {
		if !slot || o.slot == key {
			out = append(out, o.ref.String())
		}
	}
	if cur != "none" && !slices.Contains(out, cur) {
		out = append(out, cur)
	}
	return append(out, "none")
}

func buildProjectDoc(w *workspace.Workspace, data []byte) projectDoc {
	p, st := w.Project, w.Stack
	d := projectDoc{
		Prefix: p.Project.Prefix, Name: p.Project.Name, Repo: p.Project.Repo, BaseBranch: p.Project.BaseBranch,
		Hash: workspace.Hash(data), File: string(data), Options: []optionRow{}, Links: []linkRow{},
	}
	unset := *p
	unset.Firewall.Mode = ""
	d.Firewall = firewallRow{Mode: p.Firewall.Mode, Default: render.FirewallMode(&unset, st), Effective: render.FirewallMode(p, st), Allow: map[string][]string{}}
	for _, prof := range config.FirewallProfiles {
		d.Firewall.Allow[prof] = append([]string{}, p.Firewall.Allow[prof]...)
	}
	d.Tasks = render.MergeTasks(st.Pack.Tasks, p.Tasks, p.FreshTasks, p.TerminalTasks)
	if n := p.Tools.Nvim; n != nil {
		d.Nvim = &nvimRow{ConfigRepo: n.ConfigRepo, ConfigRef: n.ConfigRef}
	}
	d.Tools = []toolRow{}
	for _, id := range render.ToolServices(st) {
		start := p.Services[id].Start
		if start == "" {
			start = "up"
		}
		d.Tools = append(d.Tools, toolRow{Service: id, Start: start})
	}
	d.Hooks = hooksRow{Deps: append([]string{}, p.Hooks.Deps...), Start: append([]string{}, p.Hooks.Start...), Create: append([]string{}, p.Hooks.Create...)}
	d.Agents = []agentRow{}
	def, _ := st.DefaultAgent(p)
	for _, n := range slices.Sorted(maps.Keys(p.Agents)) {
		d.Agents = append(d.Agents, agentRow{Name: n, Setup: append([]string{}, p.Agents[n].Setup...), Default: n == def})
	}
	d.Pack = packRow{Ref: p.Stack.Pack, Choices: packChoices(w.Catalog, w.Root, p, st)}
	opts := optionRefs(w.Catalog, w.Root)
	d.AddChoices = []string{}
	for _, o := range opts {
		d.AddChoices = append(d.AddChoices, o.ref.String())
	}
	for _, key := range pack.OptionKeys(p.Options) {
		slot := slices.Contains(config.Slots, key)
		ref, ok := p.Options[key]
		if !ok {
			if !slot {
				continue
			}
			ref = "none"
		}
		d.Options = append(d.Options, optionRow{Key: key, Slot: slot, Ref: ref, Choices: choices(opts, key, slot, ref)})
	}
	own := map[string]map[string]string{}
	for id, s := range p.Services {
		own[id] = s.Env
	}
	d.Env = envPairs(p.Env, own)
	d.Versions, d.Worktrees = map[string]string{}, []worktreeRow{}
	maps.Copy(d.Versions, p.Versions)
	for _, slug := range slices.Sorted(maps.Keys(p.Worktrees)) {
		o, own := p.Worktrees[slug], map[string]map[string]string{}
		for id, s := range o.Services {
			own[id] = s.Env
		}
		r := worktreeRow{Slug: slug, Versions: map[string]string{}, Env: envPairs(o.Env, own)}
		maps.Copy(r.Versions, o.Versions)
		d.Worktrees = append(d.Worktrees, r)
	}
	for _, l := range p.Links {
		d.Links = append(d.Links, linkRow{Label: l.Label, URL: l.URL, From: "project"})
	}
	add := func(from string, links []pack.Link) {
		for _, l := range links {
			d.Links = append(d.Links, linkRow{l.Label, l.URL, from, slices.Contains(p.HideLinks, l.Label)})
		}
	}
	d.Used = []string{st.PackRef.String()}
	for _, ch := range st.Options {
		d.Used = append(d.Used, ch.Ref.String())
	}
	for _, a := range st.Agents {
		if r := a.Ref.String(); !slices.Contains(d.Used, r) {
			d.Used = append(d.Used, r)
		}
	}
	add("pack "+st.PackRef.String(), st.Pack.Links)
	for _, ch := range st.Options {
		add("option "+ch.Ref.String(), ch.Option.Links)
	}
	for _, t := range st.Tools {
		add("tool "+t.Name, t.Links)
	}
	return d
}

// railswitch project show: the project's choices, env and links for the
// settings page.
func projectShow(ctx context.Context, e *env, args []string) int {
	fs := e.flags("project show")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("project show takes no arguments")
	}
	w, err := workspace.Load(ctx, e.dir, "")
	if err != nil {
		return e.fail(err)
	}
	data, err := projectBytes(w.Root)
	if err != nil {
		return e.fail(err)
	}
	d := buildProjectDoc(w, data)
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(d); err != nil {
			return e.fail(err)
		}
		return 0
	}
	fmt.Fprintf(e.stdout, "%s (%s)  %s  base %s\n", d.Name, d.Prefix, d.Repo, d.BaseBranch)
	for _, o := range d.Options {
		fmt.Fprintf(e.stdout, "%s = %s  (%s)\n", o.Key, o.Ref, strings.Join(o.Choices, ", "))
	}
	for _, v := range d.Env {
		who := ""
		if v.Service != "" {
			who = "  [" + v.Service + "]"
		}
		fmt.Fprintf(e.stdout, "env %s=%s%s\n", v.Name, v.Value, who)
	}
	for _, l := range d.Links {
		hidden := ""
		if l.Hidden {
			hidden = " (hidden)"
		}
		fmt.Fprintf(e.stdout, "link %s  %s  [%s]%s\n", l.Label, l.URL, l.From, hidden)
	}
	return 0
}

// railswitch project write --if-hash <h>: replace project.toml with stdin
// when it parses, validates and resolves; then lock and render.
func projectWrite(ctx context.Context, e *env, args []string) int {
	fs := e.flags("project write")
	hash := fs.String("if-hash", "", "the project.toml hash the page read (required)")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 || *hash == "" {
		return e.usageErr("usage: railswitch project write --if-hash <hash>  (the whole file on stdin)")
	}
	next, err := e.readStdin()
	if err != nil {
		return e.fail(err)
	}
	root, err := workspace.Root(e.dir)
	if err != nil {
		return e.fail(err)
	}
	old, err := projectBytes(root)
	if err != nil {
		return e.fail(err)
	}
	if workspace.Hash(old) != *hash {
		return e.fail(errChanged)
	}
	p, err := config.Parse(next)
	if err != nil {
		return e.fail(err)
	}
	if err := p.Validate(); err != nil {
		return e.fail(fmt.Errorf("project.toml: %w", err))
	}
	cat, err := workspace.LoadCatalog(root)
	if err != nil {
		return e.fail(err)
	}
	if _, err := cat.Resolve(p); err != nil {
		return e.fail(err)
	}
	if err := e.commitProject(ctx, root, next, &workspace.Accept{}); err != nil {
		return e.fail(err)
	}
	return 0
}
