package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/jbigler/railswitch/internal/agentconfig"
	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// AgentDefault is where a worktree agent config was last saved from (D135,
// D284): <its folder>.toml.
type AgentDefault struct {
	From     string    `json:"from" toml:"from"`         // the worktree promoted
	Promoted time.Time `json:"promoted" toml:"promoted"` // when
	// Project is that worktree's project, for the config for all projects;
	// "" for a project's own.
	Project string `json:"project" toml:"project,omitempty"`
}

// PromoteOptions says what PromoteAgentDefault saves.
type PromoteOptions struct {
	Items []string // the changes' IDs; nil: every one
	Hash  string   // of the changes as the user saw them; "": not checked
	All   bool     // every other worktree's home takes the config too
	// Shared saves to the config for all projects, else to the project's own.
	Shared bool
}

// PromoteResult is what PromoteAgentDefault did.
type PromoteResult struct {
	Agent     string
	Saved     []string // the items' IDs
	Kept      []string // saved items the worktree lacks, with no record that it had them: only Items removes one
	Skipped   []string // paths not copied: symlinks and special files
	Requested []string // worktrees whose homes take the default at their next start
	Used      bool     // this project uses the config saved to
}

// ConfigChanges is what a worktree's agent config has that the saved one
// lacks, or has otherwise (D286).
type ConfigChanges struct {
	Agent string `json:"agent"`
	// Shared: they are against the config for all projects, else the
	// project's own. Used: that is the one this project uses.
	Shared bool `json:"shared"`
	Used   bool `json:"used"`
	// Pending: the home takes the saved config at its agent's next start,
	// which replaces what it holds now; Changes is empty then.
	Pending bool `json:"pending"`
	// Recorded: what the agent started from is known. Otherwise every
	// difference is listed, what changed only in the saved config included.
	Recorded bool                 `json:"recorded"`
	Changes  []agentconfig.Change `json:"changes"`
	Hash     string               `json:"hash"` // what promote --hash takes
	Skipped  []string             `json:"skipped"`

	home, saved *agentconfig.Config
	base        map[string]string
}

// AgentConfigChanges lists what agent name's config in worktree slug
// changed against the saved config the project uses; with shared, against
// the one for all projects.
func (l *L) AgentConfigChanges(ctx context.Context, slug, name string, shared bool) (*ConfigChanges, error) {
	m, in, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	return configChanges(m, in, a, slug, shared, tmp)
}

// configChanges copies the home's config into the empty folder tmp and
// compares it.
func configChanges(m *render.Model, in *render.Instance, a *pack.ChosenAgent, slug string, shared bool, tmp string) (*ConfigChanges, error) {
	home := filepath.Join(in.Values["agent.home"], a.Name)
	if fi, err := os.Lstat(home); err != nil || !fi.IsDir() {
		return nil, &UsageError{Msg: fmt.Sprintf("agent %s has no home in %s yet: run it there first (railswitch agent %s)", a.Name, slug, a.Name)}
	}
	dir, own := configDir(m, a)
	c := &ConfigChanges{Agent: a.Name, Shared: !own || shared, Used: !own || !shared, Changes: []agentconfig.Change{}, Skipped: []string{}}
	if !c.Used {
		dir = machine.AgentConfigDir(m.Inputs.ConfigDir, a.Agent.Name)
	}
	var err error
	if c.saved, err = agentconfig.Read(dir, a.Agent.Config); err != nil {
		return nil, fmt.Errorf("the saved config of %s: %w", a.Name, err)
	}
	if c.Used { // the agent started from no other
		c.base = readAgentBase(m, slug, a.Name)
	}
	if c.Pending = defaultPending(home); !c.Pending {
		if c.home, err = agentconfig.Copy(home, tmp, a.Agent.Config); err != nil {
			return nil, fmt.Errorf("agent %s: %w", a.Name, err)
		}
	}
	return c, c.compare()
}

// compare lists what c.home changed.
func (c *ConfigChanges) compare() (err error) {
	c.Recorded = c.base != nil
	if !c.Pending {
		if c.Changes, err = agentconfig.Changes(c.home, c.saved, c.base); err != nil {
			return err
		}
		c.Skipped = append(c.Skipped, c.home.Skipped...)
	}
	c.Hash = agentconfig.Hash(c.Changes)
	return nil
}

// choose is what saving takes of the changes: items, or without them each
// that Pick marks, the others kept. hash, if any, must be the list's; what
// and list name the config and the command that lists it.
func (c *ConfigChanges) choose(items []string, hash, what, list string) (saved, kept []string, err error) {
	switch {
	case c.Pending:
		return nil, nil, fmt.Errorf("%s takes the saved one at its agent's next start, which replaces what it has now (kept in its home's backup): nothing to save until then", what)
	case hash != "" && hash != c.Hash:
		return nil, nil, fmt.Errorf("%s changed since it was listed: list it again (%s)", what, list)
	}
	for _, ch := range c.Changes {
		switch {
		case slices.Contains(items, ch.ID), items == nil && ch.Pick:
			saved = append(saved, ch.ID)
		case items == nil:
			kept = append(kept, ch.ID)
		}
	}
	for _, id := range items {
		if !slices.Contains(saved, id) {
			return nil, nil, &UsageError{Msg: fmt.Sprintf("%q is no change of %s (%s)", id, what, list)}
		}
	}
	return saved, kept, nil
}

// configDir is the folder of the saved config agent a uses in m's project,
// and whether it is the project's own.
func configDir(m *render.Model, a *pack.ChosenAgent) (dir string, own bool) {
	return render.AgentConfigDir(m.Inputs.Workspace, m.Inputs.ConfigDir, a.Name, a.Agent.Name)
}

// lockConfig takes the lock of the saved config in dir.
func lockConfig(dir string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, err
	}
	unlock, _, err = agentqueue.Lock(filepath.Join(filepath.Dir(dir), "."+filepath.Base(dir)+".lock"), false)
	return unlock, err
}

// PromoteAgentDefault saves what agent name's config in worktree slug
// changed (o.Items of it) into the project's own config for that agent, or
// with o.Shared the one for all projects, which keeps the rest. The first
// save to a project's own starts from the one the project used until then.
// With o.All, every other worktree's existing home takes it at its agent's
// next start (AgentDefaultRequest). New homes always do.
func (l *L) PromoteAgentDefault(ctx context.Context, slug, name string, o PromoteOptions) (*PromoteResult, error) {
	m, in, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return nil, err
	}
	dest, meta := render.OwnAgentConfigDir(m.Inputs.Workspace, a.Name), AgentDefault{From: slug}
	if o.Shared {
		dest, meta.Project = machine.AgentConfigDir(m.Inputs.ConfigDir, a.Agent.Name), m.Prefix
	}
	unlock, err := lockConfig(dest)
	if err != nil {
		return nil, err
	}
	defer unlock()
	used, hadOwn := configDir(m, a)
	if !o.Shared && !hadOwn { // the first own one starts from the shared one, read below
		unlock, err := lockConfig(used)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	if o.Shared && hadOwn && o.All {
		return nil, &UsageError{Msg: fmt.Sprintf("this project uses its own config for %s: no worktree here would take the one for all projects (railswitch agent default rm %s drops its own)", a.Name, a.Name)}
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".new-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	from, to := filepath.Join(tmp, "home"), filepath.Join(tmp, "saved")
	for _, d := range []string{from, to} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, err
		}
	}
	c, err := configChanges(m, in, a, slug, o.Shared, from)
	if err != nil {
		return nil, err
	}
	r := &PromoteResult{Agent: a.Name, Skipped: c.Skipped, Used: c.Used}
	if r.Saved, r.Kept, err = c.choose(o.Items, o.Hash, fmt.Sprintf("agent %s's config in %s", a.Name, slug), "railswitch agent default changes "+a.Name); err != nil {
		return nil, err
	}
	if len(r.Saved) > 0 {
		if err := agentconfig.Merge(c.home, c.saved, r.Saved, to, c.Shared); err != nil {
			return nil, err
		}
		if err := replaceDefault(to, dest, meta); err != nil {
			return nil, err
		}
	}
	if len(r.Saved) > 0 && c.Used {
		saved, err := agentconfig.Read(dest, a.Agent.Config)
		if err != nil {
			return nil, err
		}
		// What was saved here is what this agent has from now on.
		now := saved.Hashes()
		if base := c.base; base != nil || len(r.Saved) == len(c.Changes) {
			if base == nil {
				base = now
			}
			for _, id := range r.Saved {
				if base[id] = now[id]; now[id] == "" {
					delete(base, id)
				}
			}
			if err := writeAgentBase(m, slug, a.Name, base); err != nil {
				return nil, err
			}
		}
		if err := l.recordAgentBases(m, a, now); err != nil { // homes that take the config yet take this one
			return nil, err
		}
		if !o.Shared && !hadOwn { // the units mount another folder now
			if _, err := l.render(ctx); err != nil {
				return r, err
			}
		}
	}
	if o.All {
		if r.Requested, err = requestDefault(m, a, func(s string) bool { return s != slug }); err != nil {
			return r, err
		}
	}
	return r, nil
}

// RemoveAgentDefault drops the project's own config for agent name, so that
// it uses the one for all projects again. The folder is kept aside, one
// deep: its path is returned, and whether one for all projects is saved.
func (l *L) RemoveAgentDefault(ctx context.Context, slug, name string) (agent, kept string, shared bool, err error) {
	m, _, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return "", "", false, err
	}
	dir := render.OwnAgentConfigDir(m.Inputs.Workspace, a.Name)
	unlock, err := lockConfig(dir)
	if err != nil {
		return "", "", false, err
	}
	defer unlock()
	if _, own := configDir(m, a); !own {
		return a.Name, "", false, fmt.Errorf("this project has no config of its own for %s: it uses the one for all projects", a.Name)
	}
	kept = filepath.Join(filepath.Dir(dir), "."+a.Name+".removed")
	pruneConfigs(dir)
	if err := os.Rename(kept, oldConfig(dir)); err != nil && !errors.Is(err, fs.ErrNotExist) { // a container may mount it yet
		return a.Name, "", false, err
	}
	if err := os.Rename(dir, kept); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return a.Name, "", false, err
	}
	if err := os.Remove(dir + ".toml"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return a.Name, "", false, err
	}
	// What only the dropped config had must show as unsaved in the homes
	// that took it, so their records go.
	for _, wt := range m.Inputs.Worktrees {
		if err := os.Remove(agentBaseFile(m, wt.Slug, a.Name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return a.Name, kept, false, err
		}
	}
	if _, err := l.render(ctx); err != nil { // the units mount another folder now
		return a.Name, kept, false, err
	}
	return a.Name, kept, ReadAgentDefault(m, a) != nil, l.recordNewHomes(m)
}

// replaceDefault makes the folder from the saved config dest, with record d.
// The one it replaces stays, renamed: a running container mounts it, and
// would see an empty folder. The next save removes it once none does.
func replaceDefault(from, dest string, d AgentDefault) error {
	pruneConfigs(dest)
	old := oldConfig(dest)
	if err := os.Rename(dest, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(from, dest); err != nil {
		return errors.Join(err, os.Rename(old, dest))
	}
	d.Promoted = time.Now().UTC().Truncate(time.Second)
	var meta bytes.Buffer
	if err := toml.NewEncoder(&meta).Encode(d); err != nil {
		return err
	}
	return os.WriteFile(dest+".toml", meta.Bytes(), 0o600)
}

// oldConfig is a new name for a replaced version of the saved config dest.
func oldConfig(dest string) string {
	return filepath.Join(filepath.Dir(dest), fmt.Sprintf(".%s.old-%d", filepath.Base(dest), time.Now().UnixNano()))
}

// pruneConfigs removes the replaced versions of the saved config dest that
// no process mounts. One that can't be removed is tried again at the next
// save.
func pruneConfigs(dest string) {
	olds, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".old-*"))
	pids, err := os.ReadDir(procDir)
	if len(olds) == 0 || err != nil {
		return
	}
	used := map[string]bool{}
	for _, p := range pids {
		used[filepath.Base(configMount(p.Name()))] = true
	}
	for _, old := range olds {
		if !used[filepath.Base(old)] {
			os.RemoveAll(old)
		}
	}
}

// procDir is /proc; tests point it elsewhere.
var procDir = "/proc"

// configMount is the folder that process pid has at AgentDefaultMount, as
// its file system names it now, so a rename since shows; "" for none.
func configMount(pid string) string {
	data, err := os.ReadFile(filepath.Join(procDir, pid, "mountinfo"))
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) > 4 && f[4] == pack.AgentDefaultMount {
			return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[3])
		}
	}
	return ""
}

// configReplaced reports whether container ctr mounts a version of the
// saved config dir that a save has replaced since it started.
func (l *L) configReplaced(ctx context.Context, ctr, dir string) (bool, error) {
	pid, _, err := l.podman().PID(ctx, ctr)
	if err != nil {
		return false, err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	have := configMount(strconv.Itoa(pid))
	return have != "" && filepath.Base(have) != filepath.Base(dir), nil
}

// agentBase is the file with what a worktree's agent started from (D286):
// the hashes of the saved config's items when its home took them. It is
// the host's: the agent could write one in its home.
type agentBase struct {
	Schema int               `json:"schema"`
	Items  map[string]string `json:"items"`
}

func agentBaseFile(m *render.Model, slug, agent string) string {
	return filepath.Join(m.Inputs.Workspace, ".railswitch", "agent-base", slug, agent+".json")
}

// readAgentBase is nil when nothing readable is recorded: every difference
// shows then.
func readAgentBase(m *render.Model, slug, agent string) map[string]string {
	data, err := safefile.Read(agentBaseFile(m, slug, agent), 8<<20)
	if err != nil {
		return nil
	}
	var b agentBase
	if err := json.Unmarshal(data, &b); err != nil || b.Schema != 1 || b.Items == nil {
		return nil
	}
	return b.Items
}

func writeAgentBase(m *render.Model, slug, agent string, items map[string]string) error {
	data, err := json.Marshal(agentBase{1, items})
	if err != nil {
		return err
	}
	f := agentBaseFile(m, slug, agent)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	return tomlfile.WriteAtomic(f, data, 0o600)
}

// recordAgentBases records items, the saved config's, as what agent a
// starts from in each worktree whose home takes it at its next start.
func (l *L) recordAgentBases(m *render.Model, a *pack.ChosenAgent, items map[string]string) error {
	for _, wt := range m.Inputs.Worktrees {
		in, err := m.Instance(wt)
		if err != nil {
			return err
		}
		if !defaultPending(filepath.Join(in.Values["agent.home"], a.Name)) {
			continue
		}
		if err := writeAgentBase(m, wt.Slug, a.Name, items); err != nil {
			return err
		}
	}
	return nil
}

// recordNewHomes is recordAgentBases for every agent with a config: a home
// render just made takes the saved config at its first start.
func (l *L) recordNewHomes(m *render.Model) error {
	for _, a := range m.Inputs.Stack.Agents {
		if len(a.Agent.Config.Paths) == 0 {
			continue
		}
		dir, _ := configDir(m, a)
		saved, err := agentconfig.Read(dir, a.Agent.Config)
		if err != nil {
			return fmt.Errorf("the saved config of %s: %w", a.Name, err)
		}
		if err := l.recordAgentBases(m, a, saved.Hashes()); err != nil {
			return err
		}
	}
	return nil
}

// recordStarts brings what slug's agents started from up to date before
// their containers start: running names those that keep running.
func (l *L) recordStarts(m *render.Model, in *render.Instance, slug string, running []string) error {
	for _, a := range m.Inputs.Stack.Agents {
		home := filepath.Join(in.Values["agent.home"], a.Name)
		base := readAgentBase(m, slug, a.Name)
		if len(a.Agent.Config.Shared) == 0 || base == nil || slices.Contains(running, a.Name) || defaultPending(home) {
			continue // a pending home takes all of it: recordNewHomes
		}
		dir, _ := configDir(m, a)
		saved, err := agentconfig.Read(dir, a.Agent.Config)
		if err != nil {
			return fmt.Errorf("the saved config of %s: %w", a.Name, err)
		}
		tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
		if err != nil {
			return err
		}
		err = agentconfig.Start(home, tmp, saved, base)
		if err := errors.Join(err, os.RemoveAll(tmp)); err != nil {
			return err
		}
		if err := writeAgentBase(m, slug, a.Name, base); err != nil {
			return err
		}
	}
	return nil
}

// folderRecords are, for agent a's home in worktree in, the saved config
// and the folder whose records name what the agent will use: the saved one
// for a home that takes it at its next start.
func folderRecords(m *render.Model, in *render.Instance, a *pack.ChosenAgent) (home, saved, from string) {
	home = filepath.Join(in.Values["agent.home"], a.Name)
	saved, _ = configDir(m, a)
	if defaultPending(home) {
		return home, saved, saved
	}
	return home, saved, home
}

// LackedVolumes are the volumes that `up` may yet copy an agent's folders
// out of, for worktree in (D296).
func LackedVolumes(m *render.Model, in *render.Instance) []string {
	var out []string
	for _, a := range m.Inputs.Stack.Agents {
		home, saved, from := folderRecords(m, in, a)
		names, _ := agentconfig.Lacks(home, saved, from, a.Agent.Config)
		for _, n := range names {
			out = append(out, naming.Shared(m.Prefix, n))
		}
	}
	return out
}

// adoptFolders copies what the agents of worktree in use out of the
// project's volumes that held it. These stay; `gc` offers them once no
// worktree lacks anything.
func (l *L) adoptFolders(ctx context.Context, m *render.Model, in *render.Instance) error {
	var errs []error
	for _, a := range m.Inputs.Stack.Agents {
		home, saved, from := folderRecords(m, in, a)
		if err := agentconfig.Adopt(home, saved, from, a.Agent.Config, func(name string) (string, error) {
			return l.podman().VolumePath(ctx, naming.Shared(m.Prefix, name))
		}); err != nil {
			errs = append(errs, fmt.Errorf("agent %s: %w", a.Name, err))
		}
	}
	return errors.Join(errs...)
}

// ApplyAgentDefault has agent name's home in worktree slug (with all,
// every worktree's) take the project's default at the agent's next start:
// the worktrees whose homes will. A worktree whose agent never ran has no
// home yet; it starts from the default anyway.
func (l *L) ApplyAgentDefault(ctx context.Context, slug, name string, all bool) (string, []string, error) {
	m, _, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return "", nil, err
	}
	if ReadAgentDefault(m, a) == nil {
		return a.Name, nil, &UsageError{Msg: fmt.Sprintf("agent %s has no saved config yet: railswitch agent default promote %s, in the worktree whose config it should be", a.Name, a.Name)}
	}
	slugs, err := requestDefault(m, a, func(s string) bool { return all || s == slug })
	return a.Name, slugs, err
}

// ReadAgentDefault is where the saved config agent a uses came from, nil
// when there is none (or its record doesn't read).
func ReadAgentDefault(m *render.Model, a *pack.ChosenAgent) *AgentDefault {
	dir, _ := configDir(m, a)
	data, err := safefile.Read(dir+".toml", safefile.Limit)
	if err != nil {
		return nil
	}
	var d AgentDefault
	if _, err := toml.Decode(string(data), &d); err != nil || d.From == "" {
		return nil
	}
	return &d
}

// defaultAgent loads worktree slug and agent name (or the only agent),
// which must have [config] paths.
func (l *L) defaultAgent(ctx context.Context, slug, name string) (*render.Model, *render.Instance, *pack.ChosenAgent, error) {
	m, in, err := l.load(ctx, slug)
	if err != nil {
		return nil, nil, nil, err
	}
	if name, err = l.agentName(m, name); err != nil {
		return nil, nil, nil, &UsageError{Msg: err.Error()}
	}
	i := slices.IndexFunc(m.Inputs.Stack.Agents, func(a *pack.ChosenAgent) bool { return a.Name == name })
	a := m.Inputs.Stack.Agents[i]
	if len(a.Agent.Config.Paths) == 0 {
		return nil, nil, nil, &UsageError{Msg: fmt.Sprintf("agent %s's package %s has no [config] paths: it has no default", name, a.Ref)}
	}
	return m, in, a, nil
}

// requestDefault puts AgentDefaultRequest in agent a's existing home of
// every worktree pick accepts, and records what it starts from: those
// worktrees.
func requestDefault(m *render.Model, a *pack.ChosenAgent, pick func(slug string) bool) ([]string, error) {
	dir, _ := configDir(m, a)
	saved, err := agentconfig.Read(dir, a.Agent.Config)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, wt := range m.Inputs.Worktrees {
		if !pick(wt.Slug) {
			continue
		}
		in, err := m.Instance(wt)
		if err != nil {
			return slugs, err
		}
		home := filepath.Join(in.Values["agent.home"], a.Name)
		if fi, err := os.Lstat(home); err != nil || !fi.IsDir() {
			continue // no home yet: a new one asks by itself
		}
		if err := requestDefaultIn(home); err != nil {
			return slugs, fmt.Errorf("%s: %w", wt.Slug, err)
		}
		if err := writeAgentBase(m, wt.Slug, a.Name, saved.Hashes()); err != nil {
			return slugs, err
		}
		slugs = append(slugs, wt.Slug)
	}
	return slugs, nil
}

// requestDefaultIn puts AgentDefaultRequest in an agent's home. O_NONBLOCK:
// a FIFO the agent planted there fails at once instead of holding the open
// until something reads it.
func requestDefaultIn(home string) error {
	f, err := os.OpenFile(filepath.Join(home, pack.AgentDefaultRequest), os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// defaultPending reports whether home holds AgentDefaultRequest (a
// regular file: the agent writes this home, and a FIFO or link there is
// no request its entrypoint takes).
func defaultPending(home string) bool {
	fi, err := os.Lstat(filepath.Join(home, pack.AgentDefaultRequest))
	return err == nil && fi.Mode().IsRegular()
}
