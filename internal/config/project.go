// Package config reads and validates the workspace's project.toml.
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/placeholder"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// SchemaVersion is the project.toml schema this railswitch reads (D39).
const SchemaVersion = 1

// Slots are the option slots a project may fill in [options].
var Slots = []string{"database", "cache", "storage", "jobs", "mail", "browser"}

// ReservedTasks are the words `railswitch task` takes as its own
// subcommands: a [tasks] entry by that name could never run.
var ReservedTasks = []string{"ls", "set", "rm", "restore"}

// Project is project.toml: the choices and overrides only.
type Project struct {
	Schema        int                         `toml:"schema"` // must be 1 (D39)
	From          string                      `toml:"from"`
	Project       Meta                        `toml:"project"`
	Stack         StackRef                    `toml:"stack"`
	Options       map[string]string           `toml:"options"` // slot → ref, or "none"
	Versions      map[string]string           `toml:"versions"`
	Env           map[string]string           `toml:"env"`
	Share         Share                       `toml:"share"` // layer 7 (D46), while a worktree is shared on the tailnet
	Services      map[string]ServiceOverride  `toml:"services"`
	Worktrees     map[string]WorktreeOverride `toml:"worktrees"`
	Secrets       map[string]Secret           `toml:"secrets"` // key = secret name; values live in podman secrets (D33)
	Links         []Link                      `toml:"links"`
	HideLinks     []string                    `toml:"hide_links"`     // labels of stack links not shown
	Tasks         map[string]string           `toml:"tasks"`          // project tasks; "" removes a pack task
	TerminalTasks []string                    `toml:"terminal_tasks"` // tasks the dashboard runs in a terminal panel, not as a job (D175)
	FreshTasks    []string                    `toml:"fresh_tasks"`    // tasks run in a new container, never the running app (D171)
	Routes        []Route                     `toml:"routes"`         // extra Traefik routes to a service's port (D67)
	Tools         Tools                       `toml:"tools"`
	Firewall      Firewall                    `toml:"firewall"`
	Image         ImageConfig                 `toml:"image"`
	Agents        map[string]Agent            `toml:"agents"` // agent name → its package and settings
	Hooks         Hooks                       `toml:"hooks"`
	Template      *TemplateRef                `toml:"template"`
}

// Hooks is the [hooks] table (D126): shell commands railswitch runs at
// fixed points of a worktree's life, each in its own `sh -ec` inside a
// container, never on the host.
type Hooks struct {
	Deps   []string `toml:"deps"`   // in deps, after its installs: on every app start
	Start  []string `toml:"start"`  // in the app, before its server: on every app start
	Create []string `toml:"create"` // in the running app, once per new worktree, after its first up
}

// List is the hooks of list, one of HookLists.
func (h Hooks) List(list string) []string {
	switch list {
	case "deps":
		return h.Deps
	case "start":
		return h.Start
	case "create":
		return h.Create
	}
	return nil
}

// TemplateRef is the [template] table: the template project new started
// the project from and the content hash it was accepted at (D111).
// Nothing else reads it: a template is never applied again.
type TemplateRef struct {
	Ref    string `toml:"ref"`    // "<name>@N" (this machine's) or "<alias>:<name>@N"
	SHA256 string `toml:"sha256"` // its content hash (pack.ContentHash)
}

// ImageConfig is the workspace's base image chain (D31).
type ImageConfig struct {
	Base   string   `toml:"base"`   // required: "containerfiles/Containerfile.<name>"; railswitch project new ejects the pack's default here (D31)
	Addons []string `toml:"addons"` // "containerfiles/Containerfile.<name>", applied in this order on top of base
}

// Agent is one [agents.<name>] table.
type Agent struct {
	Use   string            `toml:"use"`   // "myagent@1" or "local:<name>@N"
	Run   string            `toml:"run"`   // "", "on-demand", "service"
	Env   map[string]string `toml:"env"`   // added to the agent's env
	Allow []string          `toml:"allow"` // extra firewall hosts for this agent
	// Setup are commands run once in the agent's home (per worktree) before
	// it first starts, and again when the list changes (D133): tools the
	// home keeps, like gh extensions and agent skills.
	Setup []string `toml:"setup"`
	// Default: the agent `railswitch agent` (and `agent update`) runs when
	// no name is given and the project has several (D140), over the
	// package's built-in default; at most one.
	Default bool `toml:"default"`
	// Orchestrator: this agent runs the project's orchestrator (D278),
	// when several could; at most one.
	Orchestrator bool `toml:"orchestrator"`
}

// Secret declares one user-provided secret (D33).
type Secret struct {
	Services []string `toml:"services"` // service ids that receive it ("agent" from Stage 4)
	Env      string   `toml:"env"`      // deliver as this env var; empty (default) = file /run/secrets/<name>
	Scope    string   `toml:"scope"`    // "project" (default): podman secret <prefix>_<name>; "machine": railswitch_<name>
	GitHost  string   `toml:"git_host"` // e.g. "github.com": receiving services use it for git over HTTPS (D33)
	GitUser  string   `toml:"git_user"` // default "x-access-token"
	// GitSigning: the value is an SSH signing key; receiving services sign
	// commits and tags with it (D61). File delivery only, never with GitHost.
	GitSigning bool `toml:"git_signing"`
}

// Meta is the [project] table.
type Meta struct {
	Name, Prefix, Repo string
	BaseBranch         string   `toml:"base_branch"`
	SeedFiles          []string `toml:"seed_files"`
}

// StackRef is the [stack] table: the pack ref and the app service id.
type StackRef struct{ Pack, App string }

// ServiceOverride is one [services.<id>] table.
type ServiceOverride struct {
	Env       map[string]string `toml:"env"`
	Memory    string            `toml:"memory"`     // e.g. "6g"; overrides the pack/option/role default (D34)
	PidsLimit int               `toml:"pids_limit"` // > 0; overrides the default (D34)
	Health    string            `toml:"health"`     // replaces the pack's app health command; "none" disables it (D34)
	Start     string            `toml:"start"`      // "up" (default) or "on-demand": up leaves it stopped (D248, role tool only)
}

// ServiceStarts are the values of [services.<id>] start (D248).
var ServiceStarts = []string{"up", "on-demand"}

// WorktreeOverride is one [worktrees.<slug>] table: what one worktree sets
// apart from the project (D328). Env wins over the project's [env] and
// [services.<id>.env], and Services' env over Env.
type WorktreeOverride struct {
	Versions map[string]string          `toml:"versions"`
	Env      map[string]string          `toml:"env"`
	Services map[string]WorktreeService `toml:"services"`
}

// WorktreeService is one [worktrees.<slug>.services.<id>] table.
type WorktreeService struct {
	Env map[string]string `toml:"env"`
}

// Link is one [[links]] entry (docs/packs.md "Links and tasks").
type Link struct{ Label, URL string }

// Route is one [[routes]]: the host <name>.<slug>.<prefix>.localhost routed
// to port of service, e.g. vite → the app's 3036 (D67).
type Route struct {
	Name    string `toml:"name"`
	Service string `toml:"service"`
	Port    int    `toml:"port"`
}

// Tools are the opt-in developer tools.
type Tools struct {
	Nvim *NvimTool `toml:"nvim"` // [tools.nvim]; nil = no nvim
}

// NvimTool is the [tools.nvim] table (D54): the git repo cloned into the
// empty <prefix>_nvim_config volume, and the branch or tag to check out.
type NvimTool struct {
	ConfigRepo string `toml:"config_repo"`
	ConfigRef  string `toml:"config_ref"`
}

// UnmarshalTOML decodes the [tools.nvim] table. The TOML decoder marks
// every key under a custom unmarshaler as decoded, so an unknown key is
// refused here; the old `[tools] nvim = <bool>` is refused naming the table
// (C1).
func (n *NvimTool) UnmarshalTOML(v any) error {
	m, ok := v.(map[string]any)
	if !ok {
		return errors.New("`[tools] nvim = <bool>` is now the table [tools.nvim] (D54); remove it or write [tools.nvim]")
	}
	for _, k := range sortedKeys(m) {
		var dst *string
		switch k {
		case "config_repo":
			dst = &n.ConfigRepo
		case "config_ref":
			dst = &n.ConfigRef
		default:
			return fmt.Errorf("tools.nvim.%s: unknown key (keys: config_repo, config_ref)", k)
		}
		s, ok := m[k].(string)
		if !ok {
			return fmt.Errorf("tools.nvim.%s: want a string, got %T", k, m[k])
		}
		*dst = s
	}
	return nil
}

// Share is the [share] table: Env overrides every layer of the services the
// project's [env] reaches, while a worktree is shared on the tailnet (D46).
type Share struct {
	Env map[string]string `toml:"env"`
}

// Firewall is the [firewall] table.
type Firewall struct {
	Mode  string              // "log" | "enforce" | "off"; "": enforce with agents, else log (D119)
	Allow map[string][]string // profile → extra hosts
}

var (
	refRe           = regexp.MustCompile(`^[a-z][a-z0-9-]*@[1-9][0-9]{0,8}$`) // same grammar as pack.ParseRef
	envNameRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	secretNameRe    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)
	memoryRe        = regexp.MustCompile(`^[0-9]+[kmg]$`)
	containerfileRe = regexp.MustCompile(`^containerfiles/Containerfile\.[a-z][a-z0-9-]*$`)
	bareKeyRe       = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	agentNameRe     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,24}$`) // agent-<name> fits naming's service id
	hostRe          = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	routeNameRe     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`) // a DNS label: <name>.<slug>.<prefix>.localhost
)

// LocalPrefix marks a workspace-local package ref, "local:<name>@N" (D43):
// [stack] pack, [options] and [agents.<n>] use take one.
const LocalPrefix = "local:"

// aliasRe is a library's alias on this machine (D103), the prefix of its
// refs: "<alias>:<name>@N" (D105).
var aliasRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)

// ValidAlias refuses a library alias outside the grammar, and "local",
// which LocalPrefix holds.
func ValidAlias(alias string) error {
	if !aliasRe.MatchString(alias) || alias+":" == LocalPrefix {
		return fmt.Errorf("library alias %q must match %s and not be \"local\"", alias, aliasRe)
	}
	return nil
}

// LibraryRef splits a library package ref "<alias>:<name>@N" into its
// alias and "<name>@N"; ok is false for any other string, a local: ref
// included. rest is not checked against the ref grammar.
func LibraryRef(s string) (alias, rest string, ok bool) {
	alias, rest, found := strings.Cut(s, ":")
	if !found || ValidAlias(alias) != nil {
		return "", "", false
	}
	return alias, rest, true
}

// reservedAgents are names an agent cannot take: they are subcommands or
// image names of `railswitch agent`.
var reservedAgents = []string{"ls", "stop", "add", "base", "default", "update", "screen", "send", "queue", "usage", "setup", "request", "orchestrator"}

// Load decodes path strictly: a key project.toml does not define is an error
// naming its dotted path. The schema is read first, on its own, so a file from
// a newer railswitch is refused as such even when it changes a known key's
// type. Load does not validate values; see Validate.
func Load(path string) (*Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decode(path, data)
}

// Parse is Load of a project.toml's contents.
func Parse(data []byte) (*Project, error) { return decode("project.toml", data) }

// decode is Load of path's contents data.
func decode(path string, data []byte) (*Project, error) {
	var p Project
	if err := tomlfile.Decode(data, SchemaVersion, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &p, nil
}

// Validate checks every field and returns all problems at once
// (errors.Join), each naming its dotted path.
func (p *Project) Validate() error {
	v := &validator{}

	switch {
	case p.Schema == 0:
		v.add("schema", "missing; add `schema = %d` at the top", SchemaVersion)
	case p.Schema > SchemaVersion:
		v.errs = append(v.errs, &tomlfile.NewerSchemaError{Schema: p.Schema, Max: SchemaVersion})
	case p.Schema != SchemaVersion:
		v.add("schema", "%d is not %d", p.Schema, SchemaVersion)
	}

	if p.From != "" {
		v.ref("from", p.From, false)
	}
	if err := naming.ValidPrefix(p.Project.Prefix); err != nil {
		v.add("project.prefix", "%v", err)
	}
	v.oneLine("project.name", p.Project.Name)
	v.oneLine("project.repo", p.Project.Repo)
	v.oneLine("project.base_branch", p.Project.BaseBranch)

	v.ref("stack.pack", p.Stack.Pack, true)
	if err := naming.ValidService(p.Stack.App); err != nil {
		v.add("stack.app", "%v", err)
	}

	// A slot's key, or any other key naming an extra service (its id).
	for _, k := range sortedKeys(p.Options) {
		path := "options." + key(k)
		if !slices.Contains(Slots, k) {
			if err := naming.ValidService(k); err != nil {
				v.add(path, "not a slot (%s) or a service name: %v", strings.Join(Slots, ", "), err)
				continue
			}
		}
		if ref := p.Options[k]; ref != "none" {
			v.ref(path, ref, true)
		}
	}

	v.oneLines("versions", p.Versions)
	if n := p.Tools.Nvim; n != nil {
		v.oneLine("tools.nvim.config_repo", n.ConfigRepo)
		v.oneLine("tools.nvim.config_ref", n.ConfigRef)
		// both reach git as arguments (the entrypoint's clone, nvim
		// update's fetch): no option, no remote helper (D246)
		for _, kv := range [][2]string{{"config_repo", n.ConfigRepo}, {"config_ref", n.ConfigRef}} {
			if kv[1] != "" {
				if err := sys.GitArg(kv[0], kv[1]); err != nil {
					v.add("tools.nvim."+kv[0], "%v", err)
				}
			}
		}
	}
	v.env("env", p.Env)
	v.env("share.env", p.Share.Env)

	for _, id := range sortedKeys(p.Services) {
		path := "services." + key(id)
		if err := naming.ValidService(id); err != nil {
			v.add(path, "%v", err)
		}
		s := p.Services[id]
		v.env(path+".env", s.Env)
		if s.Memory != "" && !memoryRe.MatchString(s.Memory) {
			v.add(path+".memory", "%q must match %s, e.g. \"6g\"", s.Memory, memoryRe)
		}
		if s.PidsLimit < 0 {
			v.add(path+".pids_limit", "%d must be > 0", s.PidsLimit)
		}
		v.oneLine(path+".health", s.Health)
		if s.Start != "" && !slices.Contains(ServiceStarts, s.Start) {
			v.add(path+".start", "%q must be \"up\" or \"on-demand\"", s.Start)
		}
	}

	for _, slug := range sortedKeys(p.Worktrees) {
		path := "worktrees." + key(slug)
		if s, err := naming.Sanitize(slug); err != nil || s != slug {
			v.add(path, "not a worktree slug (lowercase letters, digits and -, at most %d chars)", naming.SlugMaxLen)
		}
		if naming.ReservedSlug(slug) {
			v.add(path, "a reserved worktree name: the dashboard has a page of that name")
		}
		o := p.Worktrees[slug]
		v.oneLines(path+".versions", o.Versions)
		v.env(path+".env", o.Env)
		for _, id := range sortedKeys(o.Services) {
			if err := naming.ValidService(id); err != nil {
				v.add(path+".services."+key(id), "%v", err)
			}
			v.env(path+".services."+key(id)+".env", o.Services[id].Env)
		}
	}

	signer := map[string]string{} // service id → its git_signing secret
	for _, name := range sortedKeys(p.Secrets) {
		path := "secrets." + key(name)
		if !secretNameRe.MatchString(name) {
			v.add(path, "secret name must match %s", secretNameRe)
		}
		s := p.Secrets[name]
		if len(s.Services) == 0 {
			v.add(path+".services", "list at least one service that receives the secret")
		}
		for i, id := range s.Services {
			if err := naming.ValidService(id); err != nil {
				v.add(fmt.Sprintf("%s.services[%d]", path, i), "%v", err)
			}
		}
		if s.Env != "" && !envNameRe.MatchString(s.Env) {
			v.add(path+".env", "%q is not an env var name (%s)", s.Env, envNameRe)
		}
		if s.Scope != "" && s.Scope != "project" && s.Scope != "machine" {
			v.add(path+".scope", "%q must be \"project\" or \"machine\"", s.Scope)
		}
		v.oneLine(path+".git_host", s.GitHost)
		v.oneLine(path+".git_user", s.GitUser)
		if s.GitSigning && s.Env != "" {
			v.add(path+".git_signing", "a signing key is file-delivered (/run/secrets/%s); drop env", name)
		}
		if s.GitSigning && s.GitHost != "" {
			v.add(path+".git_signing", "a signing key cannot also be a git_host token; declare the token as its own secret")
		}
		for _, id := range s.Services {
			if !s.GitSigning {
				break
			}
			if other, ok := signer[id]; ok {
				v.add(path+".git_signing", "service %s already gets the signing key %s; one git_signing secret per service", id, other)
				continue
			}
			signer[id] = name
		}
	}

	for i, l := range p.Links {
		path := fmt.Sprintf("links[%d]", i)
		v.oneLine(path+".label", l.Label)
		v.oneLine(path+".url", l.URL)
		for _, n := range placeholder.Names(l.URL) {
			if !placeholder.LinkNames[n] {
				v.add(path+".url", "unknown placeholder {%s} (allowed: {worktree.host}, {worktree.slug}, {branch})", n)
			}
		}
	}

	for i, l := range p.HideLinks {
		path := fmt.Sprintf("hide_links[%d]", i)
		if l == "" {
			v.add(path, "is empty")
		}
		v.oneLine(path, l)
	}

	for _, l := range []struct {
		key   string
		names []string
	}{{"fresh_tasks", p.FreshTasks}, {"terminal_tasks", p.TerminalTasks}} {
		key, names := l.key, l.names
		for i, name := range names {
			path := fmt.Sprintf("%s[%d]", key, i)
			if name == "" {
				v.add(path, "is empty")
			}
			v.oneLine(path, name)
		}
	}

	for _, name := range sortedKeys(p.Tasks) {
		path := "tasks." + key(name)
		switch {
		case name == "":
			v.add(path, "a task name is required")
		case strings.ContainsAny(name, "\r\n"):
			v.add(path, "the task name contains a newline")
		case slices.Contains(ReservedTasks, name):
			v.add(path, "%q is a railswitch task subcommand, not a task name", name)
		}
		v.oneLine(path, p.Tasks[name])
	}

	for i, r := range p.Routes {
		path := fmt.Sprintf("routes[%d]", i)
		if !routeNameRe.MatchString(r.Name) {
			v.add(path+".name", "%q must match %s", r.Name, routeNameRe)
		} else if j := slices.IndexFunc(p.Routes[:i], func(q Route) bool { return q.Name == r.Name }); j >= 0 {
			v.add(path+".name", "%q is already routes[%d]", r.Name, j)
		}
		if r.Service == "" {
			v.add(path+".service", "is required")
		}
		if r.Port < 1 || r.Port > 65535 {
			v.add(path+".port", "%d is not a port", r.Port)
		}
	}

	for _, list := range HookLists {
		for i, c := range p.Hooks.List(list) {
			v.hook(fmt.Sprintf("hooks.%s[%d]", list, i), c)
		}
	}

	switch p.Firewall.Mode {
	case "", "log", "enforce", "off":
	default:
		v.add("firewall.mode", "%q must be \"log\", \"enforce\" or \"off\"", p.Firewall.Mode)
	}
	for _, prof := range sortedKeys(p.Firewall.Allow) {
		if !slices.Contains(FirewallProfiles, prof) {
			v.add("firewall.allow."+key(prof), "not a profile: allow lists are %s", strings.Join(FirewallProfiles, ", "))
		}
		for i, h := range p.Firewall.Allow[prof] {
			if err := CheckAllowHost(h); err != nil {
				v.add(fmt.Sprintf("firewall.allow.%s[%d]", key(prof), i), "%v", err)
			}
		}
	}

	if p.Image.Base == "" {
		v.add("image.base", "missing; run `railswitch containerfile eject base`")
	} else {
		v.containerfile("image.base", p.Image.Base)
	}
	for i, a := range p.Image.Addons {
		v.containerfile(fmt.Sprintf("image.addons[%d]", i), a)
	}

	var defaults, orchestrators []string
	for _, name := range sortedKeys(p.Agents) {
		path := "agents." + key(name)
		if p.Agents[name].Orchestrator {
			orchestrators = append(orchestrators, name)
		}
		if p.Agents[name].Default {
			defaults = append(defaults, name)
		}
		switch {
		case !agentNameRe.MatchString(name):
			v.add(path, "agent name must match %s", agentNameRe)
		case slices.Contains(reservedAgents, name):
			v.add(path, "%q is a reserved agent name", name)
		}
		a := p.Agents[name]
		v.ref(path+".use", a.Use, true)
		switch a.Run {
		case "", "on-demand", "service":
		default:
			v.add(path+".run", "%q must be \"on-demand\" or \"service\"", a.Run)
		}
		v.env(path+".env", a.Env)
		for i, h := range a.Allow {
			if !hostRe.MatchString(h) {
				v.add(fmt.Sprintf("%s.allow[%d]", path, i), "%q is not a host name", h)
			} else if err := CheckFloor(h); err != nil {
				v.add(fmt.Sprintf("%s.allow[%d]", path, i), "%v", err)
			}
		}
		for i, c := range a.Setup {
			v.hook(fmt.Sprintf("%s.setup[%d]", path, i), c)
		}
	}
	if len(defaults) > 1 {
		v.add("agents", "default = true on %s: one agent at most", strings.Join(defaults, " and "))
	}
	if len(orchestrators) > 1 {
		v.add("agents", "orchestrator = true on %s: one agent at most", strings.Join(orchestrators, " and "))
	}

	if t := p.Template; t != nil {
		v.ref("template.ref", t.Ref, false)
		if !sha256Re.MatchString(t.SHA256) {
			v.add("template.sha256", "%q is not 64 lowercase hex digits", t.SHA256)
		}
	}

	return errors.Join(v.errs...)
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

type validator struct{ errs []error }

func (v *validator) add(path, format string, args ...any) {
	v.errs = append(v.errs, fmt.Errorf("%s: %s", path, fmt.Sprintf(format, args...)))
}

// ref checks a package ref: "name@N" or a library's "<alias>:name@N"
// (D105); local allows "local:name@N" (D43).
func (v *validator) ref(path, ref string, local bool) {
	r, isLocal := strings.CutPrefix(ref, LocalPrefix)
	if _, rest, ok := LibraryRef(ref); ok {
		r = rest
	}
	switch {
	case isLocal && !local:
		v.add(path, "%q: local: refs are not allowed here", ref)
	case !refRe.MatchString(r) && local:
		v.add(path, "%q is not a ref name@N, local:name@N or <library>:name@N, e.g. \"postgres@1\"", ref)
	case !refRe.MatchString(r):
		v.add(path, "%q is not a ref name@N or <library>:name@N, e.g. \"postgres@1\"", ref)
	}
}

// hook checks one [hooks] command: one line, not empty, not an sh option.
func (v *validator) hook(path, c string) {
	if strings.TrimSpace(c) == "" {
		v.add(path, "is empty")
	} else if strings.HasPrefix(c, "-") || strings.HasPrefix(c, "+") {
		v.add(path, "starts with %c: sh would read it as an option", c[0])
	} else if strings.ContainsFunc(c, func(r rune) bool { return r != '\t' && r != '\r' && r != '\n' && (r < 0x20 || r == 0x7f) }) {
		v.add(path, "contains a control character")
	}
	v.oneLine(path, c)
}

func (v *validator) oneLine(path, s string) {
	if strings.ContainsAny(s, "\r\n") {
		v.add(path, "value contains a newline")
	}
}

func (v *validator) oneLines(path string, m map[string]string) {
	for _, k := range sortedKeys(m) {
		v.oneLine(path+"."+key(k), m[k])
	}
}

func (v *validator) env(path string, m map[string]string) {
	for _, k := range sortedKeys(m) {
		if !envNameRe.MatchString(k) {
			v.add(path+"."+key(k), "not an env var name (%s)", envNameRe)
		}
		v.oneLine(path+"."+key(k), m[k])
	}
}

func (v *validator) containerfile(path, f string) {
	if !containerfileRe.MatchString(f) {
		v.add(path, "%q must be containerfiles/Containerfile.<name>", f)
	}
}

// key renders a map key as a TOML dotted-path segment.
func key(k string) string {
	if bareKeyRe.MatchString(k) {
		return k
	}
	return fmt.Sprintf("%q", k)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
