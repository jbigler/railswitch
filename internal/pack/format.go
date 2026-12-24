package pack

import (
	"fmt"
	"io/fs"
	"regexp"
)

// The Go mirrors of pack.toml, option.toml and tool.toml (D12). Decoding is
// strict: a key not defined here is a Load error.
//
// String values are templates: "{name}" placeholders (internal/placeholder
// grammar) are expanded per worktree by render. Everything else in a value is
// literal; escaping for unit files (% and $) is the unit writer's job, so no
// value here is pre-escaped.
//
// A relative file path (an entrypoint, a Containerfile, a [[mounts]] source)
// names a file in the package's own directory, which Load checks exists.

// Pack is one stack pack: pack.toml plus its directory.
type Pack struct {
	Name    string `toml:"name"`
	Version int    `toml:"version"`

	App   App       `toml:"app"`
	Deps  Deps      `toml:"deps"`
	Image PackImage `toml:"image"` // the base image (D31): app, deps and worker run it

	// Runtimes are the version chains whose results are build args and
	// image tag parts, keyed by runtime name ("ruby", "node", "playwright").
	Runtimes map[string]Chain `toml:"runtimes"`
	DBName   Chain            `toml:"db_name"` // the database name chain; its result is {db}
	// DBTestName is the test database's name chain, {db_test}; without a
	// fallback its default is {db} with _development (or _dev) replaced by
	// _test.
	DBTestName Chain `toml:"db_test_name"`
	// DBURLName false: database URLs leave the name out ({db_path} is
	// ""), for a framework that takes it per environment from its own
	// config (Rails' database.yml: test must never get development's).
	DBURLName *bool `toml:"db_url_name"`
	// DumpSkip are name patterns (path.Match, placeholders expanded, one
	// that can't be is dropped) of databases db dump leaves out and restores
	// ignore: ones the framework makes and remakes itself ({db_test} and
	// its parallel workers' copies).
	DumpSkip []string `toml:"dump_skip"`

	Env      map[string]string `toml:"env"`       // layer 1 (docs/packs.md "Environment layers"): only what the framework itself reads (D42)
	DBScheme map[string]string `toml:"db_scheme"` // database option name → URL scheme, the {scheme} placeholder
	// Share is the pack's [share] table: env layer 7, used only while a
	// worktree is shared on the tailnet (D46).
	Share PackShare `toml:"share"`

	Caches          []Volume `toml:"caches"`           // shared across worktrees: <prefix>_<name>
	WorktreeVolumes []Volume `toml:"worktree_volumes"` // per worktree: <prefix>-<slug>-<name>
	Ports           []Port   `toml:"ports"`            // published by the app service

	Defaults map[string]string `toml:"defaults"` // slot → option ref or "none", for railswitch project new
	Tasks    map[string]string `toml:"tasks"`    // task name → command run in the app image
	Links    []Link            `toml:"links"`    // suggested worktree links (docs/packs.md "Links and tasks")
	Unit     Unit              `toml:"unit"`     // extras for the app unit
	Detect   PackDetect        `toml:"detect"`   // D87: how project detect recognises a repository

	Files  fs.FS          `toml:"-"` // the pack's directory
	Origin *LibraryOrigin `toml:"-"` // the library it was loaded from; nil for a built-in or local pack
}

// PackDetect is a pack's [detect] table: the pack fits a repository that
// has every one of Files. A pack with no Files is never detected.
type PackDetect struct {
	Files []string `toml:"files"`
}

// OptionDetect is one of an option's [[detect]] rules: the option fits a
// repository where some line of File matches Match (RE2). Any rule
// matching is enough.
type OptionDetect struct {
	File     string `toml:"file"`
	Match    string `toml:"match"`
	Evidence string `toml:"evidence"` // what the page shows; default "<file>: <match>"

	re *regexp.Regexp
}

// Regexp is Match compiled; Load compiled it, so it never fails for a
// loaded rule.
func (d OptionDetect) Regexp() *regexp.Regexp {
	if d.re == nil {
		return regexp.MustCompile(d.Match)
	}
	return d.re
}

// EvidenceText is Evidence, else "<file>: <match>".
func (d OptionDetect) EvidenceText() string {
	if d.Evidence != "" {
		return d.Evidence
	}
	return d.File + ": " + d.Match
}

// App is the pack's [app] table: the app service.
type App struct {
	Service           string `toml:"service"` // default app service id; project.toml [stack] app overrides it
	Server            string `toml:"server"`  // the app's command
	Port              int    `toml:"port"`    // the port Traefik routes {worktree.host} to
	Install           string `toml:"install"` // the deps service's command (Exec=, split into words like server), run through deps_entrypoint; lockfile-frozen (D35)
	Health            string `toml:"health"`  // app health command (D34); empty = none
	HealthStartPeriod string `toml:"health_start_period"`
	Entrypoint        string `toml:"entrypoint"`      // package file mounted as the app's entrypoint
	DepsEntrypoint    string `toml:"deps_entrypoint"` // package file mounted as the deps service's entrypoint; it execs install, if any, after its setup
}

// Deps is the pack's [deps] table.
type Deps struct {
	// FrozenEnv is set on the deps service only; `railswitch deps` leaves it
	// out so a lockfile change is possible on request (D35).
	FrozenEnv map[string]string `toml:"frozen_env"`
}

// PackImage is the pack's default base image (D31). File is ejected to
// containerfiles/ by railswitch project new; railswitch never builds it directly.
type PackImage struct {
	File string            `toml:"file"` // e.g. "Containerfile.base"
	Tag  string            `toml:"tag"`  // tag version part, e.g. "ruby{ruby}-node{node}" (D9)
	OS   string            `toml:"os"`   // OS family; an option addon's os must match it (D31)
	Args map[string]string `toml:"args"` // build args
}

// Chain is a version or value chain: the first source that yields a value
// wins, else Fallback. Source syntax is read by internal/version.
type Chain struct {
	From     []string `toml:"from"`
	Fallback string   `toml:"fallback"`
	// DropSuffix (runtimes only) is a regexp: the end of the value that
	// matches it is dropped, e.g. "-otp-[0-9]+" for a version manager that
	// writes 1.18.4-otp-28 where an image tag wants 1.18.4 (D178).
	DropSuffix string `toml:"drop_suffix"`
}

// Value is v without the end DropSuffix matches; v when it has none (Load
// refuses a DropSuffix that doesn't compile).
func (c Chain) Value(v string) string {
	if c.DropSuffix == "" {
		return v
	}
	re, err := regexp.Compile("(?:" + c.DropSuffix + ")$")
	if err != nil {
		return v
	}
	return re.ReplaceAllString(v, "")
}

// Volume.Data values; "" means DataPersistent.
const (
	DataPersistent = "persistent"
	DataCache      = "cache"
)

// Volume is a named volume mounted at Mount.
type Volume struct {
	Name  string `toml:"name"`  // name suffix; may hold placeholders ("gems_ruby{ruby}")
	Mount string `toml:"mount"` // container path
	Chown bool   `toml:"chown"` // mount with :U (a volume under a bind mount has no image content to copy up)
	Seed  string `toml:"seed"`  // option volumes only: file under <workspace>/db-dumps/ imported when the volume is created (D18)
	Data  string `toml:"data"`  // "persistent" (default) or "cache": a cache volume holds only rebuildable content
}

// Port is a published port: host port Base + worktree ID, container port
// Container, its host port given to services as env Env. With SamePort the
// container port is the host port too (Container is unset), for a server
// that reads its port from Env inside the container. Share serves it on the
// tailnet HTTPS port of the same number while the worktree is shared (D46).
type Port struct {
	Name      string `toml:"name"`
	Env       string `toml:"env"`
	Base      int    `toml:"base"`
	Container int    `toml:"container"`
	SamePort  bool   `toml:"same_port"`
	Share     bool   `toml:"share"`
}

// PackShare is a pack's [share] table. Env overrides the pack's [env] for
// the same services but deps (D11) while shared; it may use {share.host}
// and {share.url.<port name>}.
type PackShare struct {
	Env map[string]string `toml:"env"`
}

// OptionShare is an option's [share] table. Gives overrides the option's
// [gives] for the same services while shared.
type OptionShare struct {
	Gives map[string]string `toml:"gives"`
}

// Link is a suggested worktree link (docs/packs.md "Links and tasks").
type Link struct {
	Label string `toml:"label"`
	URL   string `toml:"url"`
}

// Mount is a bind mount. A relative Source is a package file (render writes
// it under .railswitch/assets/<package>/); anything else is a template that
// expands to an absolute host path, e.g. "{dumps}".
type Mount struct {
	Source  string `toml:"source"`
	Target  string `toml:"target"`
	Options string `toml:"options"` // e.g. "ro,z"
}

// Route is a Traefik route to the service.
type Route struct {
	Name string `toml:"name"` // router suffix: <prefix>-<slug>-<name>
	Host string `toml:"host"` // e.g. "s3.{worktree.host}"
	Port int    `toml:"port"` // container port
	// RootRedirect, when set, redirects a request for the host's bare root
	// to this path (a Traefik redirectregex middleware).
	RootRedirect string `toml:"root_redirect"`
}

// Health is a container health check.
type Health struct {
	Cmd         string `toml:"cmd"`
	Interval    string `toml:"interval"`
	Timeout     string `toml:"timeout"`
	Retries     int    `toml:"retries"`
	StartPeriod string `toml:"start_period"`
}

// Unit holds per-service unit settings.
type Unit struct {
	Exec              []string `toml:"exec"`           // the container's command and arguments
	ShmSize           string   `toml:"shm_size"`       // e.g. "256mb"
	AddCapability     []string `toml:"add_capability"` // only the browser (D34)
	RunInit           bool     `toml:"run_init"`
	SuccessExitStatus int      `toml:"success_exit_status"` // an extra exit status that counts as a clean stop
	TTY               bool     `toml:"tty"`                 // run with --tty --interactive
	Interactive       bool     `toml:"interactive"`         // run with --interactive: stdin stays open, no tty
	Memory            string   `toml:"memory"`              // D34 default for this service, e.g. "2g"
	PidsLimit         int      `toml:"pids_limit"`          // D34 default for this service
}

// Profiles is a firewall setting: one profile name or a list of them. The
// profile "self" means the container runs its own firewall and gets no hook.
type Profiles []string

// UnmarshalTOML accepts `firewall = "self"` and `firewall = ["agent", "deps"]`.
func (p *Profiles) UnmarshalTOML(v any) error {
	switch v := v.(type) {
	case string:
		*p = Profiles{v}
	case []any:
		out := make(Profiles, len(v))
		for i, e := range v {
			s, ok := e.(string)
			if !ok {
				return fmt.Errorf("firewall: entry %d is not a string", i)
			}
			out[i] = s
		}
		*p = out
	default:
		return fmt.Errorf("firewall: want a profile name or a list of them, got %T", v)
	}
	return nil
}

// Option is one choice for a slot: option.toml plus its directory.
type Option struct {
	Name    string `toml:"name"`
	Version int    `toml:"version"`

	Slot      string   `toml:"slot"`       // one of config.Slots
	Service   string   `toml:"service"`    // the service id it runs as
	WorksWith []string `toml:"works_with"` // pack names, or "*"
	Needs     []string `toml:"needs"`      // slots that must be filled (sidekiq needs cache)
	Generated []string `toml:"generated"`  // D17 values it uses as {generated.X}

	Pin      *Pin        `toml:"pin"` // the image version pin: [versions] <name>, default Default
	Image    OptionImage `toml:"image"`
	AppAddon *Addon      `toml:"app_addon"` // D31: default addon for the app's base chain
	Health   *Health     `toml:"health"`

	Entrypoint string   `toml:"entrypoint"` // package file mounted as the entrypoint
	Command    string   `toml:"command"`    // the service's command (an option running the app image)
	Firewall   Profiles `toml:"firewall"`   // empty = the role's default profile

	Gives   map[string]string `toml:"gives"`    // layer 2, to app, worker and tools; never to its own service
	DepsEnv map[string]string `toml:"deps_env"` // to the deps service (D44): what its installs need
	// AgentGives goes to every agent only (C6), at layer option, with
	// {service} the giver's, e.g. the browser's CDP endpoint (D59).
	AgentGives map[string]string `toml:"agent_gives"`
	Env        map[string]string `toml:"env"`   // its own service's env
	Share      OptionShare       `toml:"share"` // layer 7 (D46): [share] gives, while shared
	Dump       *Dump             `toml:"dump"`  // C3: how railswitch db dump dumps it; nil = it cannot
	Volumes    []Volume          `toml:"volumes"`
	Mounts     []Mount           `toml:"mounts"`
	Ports      []Port            `toml:"ports"`
	Routes     []Route           `toml:"routes"`
	Links      []Link            `toml:"links"`
	Unit       Unit              `toml:"unit"`
	Detect     []OptionDetect    `toml:"detect"` // D87

	Files  fs.FS          `toml:"-"` // the option's directory
	Origin *LibraryOrigin `toml:"-"` // as Pack.Origin
}

// Dump is an option's [dump] table (C3): Command runs in its container
// through podman exec and writes the dump to stdout, which railswitch db
// dump stores as <workspace>/db-dumps/<File>. Both expand {db} and {service}.
// With List, a command printing one database name per line, Command and
// File run once per name, which they read as {dump.db}.
type Dump struct {
	List    []string `toml:"list"`
	Command []string `toml:"command"`
	File    string   `toml:"file"` // a bare file name
	// Prepare and Restore are how railswitch db restore puts a dump back
	// (D121): Prepare (optional) makes the database empty, Restore reads
	// the file on its stdin; both run in the database's container, once per
	// file, with {dump.db} the name the file is for.
	Prepare []string `toml:"prepare"`
	Restore []string `toml:"restore"`
}

// DumpDB is the placeholder a [dump] with a list reads each name from.
const DumpDB = "dump.db"

// Pin is an option's version pin.
type Pin struct {
	Name    string `toml:"name"`    // the [versions] key and placeholder name, e.g. "postgres"
	Default string `toml:"default"` // used when [versions] does not set it
}

// OptionImage is what an option runs: exactly one of Pull, Use or Build.
type OptionImage struct {
	Pull string `toml:"pull"` // registry ref template, e.g. "docker.io/library/postgres:{postgres}"
	Use  string `toml:"use"`  // "app": run the app's base image
	// Build is a standalone Containerfile (D31): not on the base chain, gets
	// no BASE_IMAGE, ejected to containerfiles/<Build> and found by filename.
	Build string            `toml:"build"`
	Tag   string            `toml:"tag"`  // Build only: tag version part
	Args  map[string]string `toml:"args"` // Build only: build args
}

// Addon is an option's default addon for the app's base chain (D31).
type Addon struct {
	File string `toml:"file"` // e.g. "Containerfile.pg-client"
	OS   string `toml:"os"`   // must match the pack's [image] os
}

// Tool is a developer tool built on the base image (D23): tool.toml plus its directory.
type Tool struct {
	Name    string    `toml:"name"`
	Service string    `toml:"service"` // service id; defaults to Name
	Image   ToolImage `toml:"image"`

	Entrypoint string   `toml:"entrypoint"`
	Firewall   Profiles `toml:"firewall"`
	// Allow are hosts the tool reaches beyond its profiles' lists (an
	// editor's plugin and language-server sources, D119).
	Allow []string `toml:"allow"`

	// Worktree mounts the worktree at /app, the base worktree's .git, and the
	// pack's [[worktree_volumes]] (they live under /app), as the app has them.
	Worktree bool `toml:"worktree"`
	// Home mounts a per-worktree home directory at /home/appuser.
	Home bool `toml:"home"`
	// Caches mounts the pack's [[caches]] at their mount points.
	Caches bool     `toml:"caches"`
	Shared []Volume `toml:"shared"` // the tool's own volumes shared by every worktree: <prefix>_<name>

	Env   map[string]string `toml:"env"`
	Ports []Port            `toml:"ports"`
	Links []Link            `toml:"links"`
	Unit  Unit              `toml:"unit"`

	Files fs.FS `toml:"-"` // the tool's directory
}

// ToolImage is a tool's default Containerfile, built on the base chain (D31).
type ToolImage struct {
	File string `toml:"file"` // e.g. "Containerfile.nvim"
}

// Agent is an agent package (D54): agent.toml plus its directory. Built-in
// ones live under agents/ in railswitch; a workspace's own under
// <workspace>/agents/<name>/, referred to as "local:<name>@N".
type Agent struct {
	Name    string `toml:"name"`
	Version int    `toml:"version"`
	Run     string `toml:"run"` // default run mode: "on-demand" (or "") or "service"
	// Default marks the agent railswitch project new adds unless --agent is
	// given; at most one built-in sets it.
	Default bool `toml:"default"`

	Image      AgentImage        `toml:"image"`
	Entrypoint string            `toml:"entrypoint"` // package file mounted as the entrypoint
	Allow      []string          `toml:"allow"`      // firewall hosts the agent needs
	Shared     []Volume          `toml:"shared"`     // volumes shared by every worktree: <prefix>_<name>
	Mounts     []Mount           `toml:"mounts"`
	Env        map[string]string `toml:"env"`
	Secrets    []AgentSecret     `toml:"secrets"`
	Unit       Unit              `toml:"unit"`
	Config     AgentConfig       `toml:"config"`
	Memory     AgentMemory       `toml:"memory"`
	Session    AgentSession      `toml:"session"`
	// Orchestrator: the agent can run a project's orchestrator (D278).
	Orchestrator *AgentOrchestrator `toml:"orchestrator"`

	Files  fs.FS          `toml:"-"` // the package's directory
	Origin *LibraryOrigin `toml:"-"` // as Pack.Origin
}

// AgentConfig is the agent's own configuration in its home (D135): the
// paths, relative to the home, that `agent default promote` copies into
// the project's default for the agent. The package's entrypoint applies
// that default (mounted at AgentDefaultMount) to a home holding
// AgentDefaultRequest.
type AgentConfig struct {
	Paths []string `toml:"paths"`
	// Keys are the keys of a JSON file of Paths that count as config, by
	// path: "<key>", "<key>.*" for each key inside it apart, "*" for every
	// other one. A file not listed counts whole, key by key.
	Keys map[string][]string `toml:"keys"`
	// Shared are what every home gets from the saved config at each start,
	// unless it has its own (D285): a directory of Paths, whose entries the
	// entrypoint links to the saved ones at AgentDefaultMount, or the keys
	// of a JSON file ("<path>" or "<path>#<key>"), which it adds.
	Shared []string `toml:"shared"`
	// Folders are what goes with an item of a JSON file that names it.
	Folders []ConfigFolder `toml:"folders"`
	// Times are keys of JSON items that hold a time: when it was written is
	// no change.
	Times []string `toml:"times"`
	// Runs are what runs commands: paths, or "<path>#<key>[/<key>]".
	Runs []string `toml:"runs"`
	// Own is what the package's entrypoint writes there itself, never the
	// user's change: a line, a string in a JSON file, or an item's ID.
	Own []string `toml:"own"`
}

// ConfigFolder: the items of the JSON file File name folders of the home by
// path, in Key, which belong to the item (D296).
type ConfigFolder struct {
	File  string `toml:"file"`
	Key   string `toml:"key"`
	Under string `toml:"under"` // where they are, relative to the home; a path elsewhere is only text
	// Saved is where the saved config has them. Not at Under: a version of
	// the package that knows no folders would put them in a home.
	Saved string `toml:"saved"`
	// Only is the one entry of such a folder that is saved. A home has the
	// folder from the saved config when it holds a file AgentFolderSaved;
	// without Only it is a link then.
	Only string `toml:"only"`
	// State are the names in such a folder that the agent keeps for itself:
	// no part of the item.
	State []string `toml:"state"`
	// Was is the project's volume, <prefix>_<Was>, that was mounted at Under
	// before D296: what a home lacks is copied from it.
	Was string `toml:"was"`
}

// AgentOrchestrator is what an agent package needs as the orchestrator: the
// firewall hosts its container gets then, instead of Allow. Its entrypoint
// sees RAILSWITCH_ORCHESTRATOR=1 and limits the agent.
type AgentOrchestrator struct {
	Allow []string `toml:"allow"`
}

// AgentSession is the keys that Cancel presses in the agent's session (D305),
// named as Escape or C-c. Without Interrupt a working agent can't be cancelled.
type AgentSession struct {
	// Interrupt stops the agent's turn. The agent's screen must change every
	// second or so while it works: a still one is how railswitch sees that it
	// stopped, since a hook may not run.
	Interrupt string `toml:"interrupt"`
	// Clear empties its input box, "" when an interrupt leaves nothing there.
	Clear string `toml:"clear"`
	// Stash puts a half-typed text aside, and the agent brings it back after
	// the next input; "" when it has no such key (D324).
	Stash string `toml:"stash"`
}

// AgentMemory is where the agent keeps its own memory files in its home
// (D136): render mounts the project's one folder for the agent there in
// every worktree, so what one worktree's agent saves the others read, and
// it outlives the worktree.
type AgentMemory struct {
	Path string `toml:"path"`
}

const (
	// AgentFolderSaved marks a folder that the package's entrypoint put in
	// a home from the saved config (ConfigFolder.Only).
	AgentFolderSaved = ".railswitch-saved"

	// AgentHome is an agent's home in its container.
	AgentHome = "/home/appuser"

	// AgentDefaultMount is where an agent with [config] paths finds the
	// project's default for it, read-only.
	AgentDefaultMount = "/opt/railswitch/agent-default"
	// AgentDefaultRequest, a file in an agent's home, asks its entrypoint
	// to apply the default at the next start (and remove the file): a new
	// home has it, `agent default apply` adds it.
	AgentDefaultRequest = ".railswitch-apply-default"
)

// AgentImage is an agent package's Containerfile, built on the agent base image.
type AgentImage struct {
	File string `toml:"file"` // e.g. "Containerfile.<pkg>"
}

// AgentSecret is a secret the agent needs; railswitch project new declares
// it as [secrets.<agent>_<name>].
type AgentSecret struct {
	Name string `toml:"name"`
	Env  string `toml:"env"`
}
