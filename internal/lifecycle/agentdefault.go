package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/jbigler/railswitch/internal/agentconfig"
	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// AgentDefault is where an agent's project default came from (D135):
// <workspace>/.railswitch/agent-default/<agent>.toml.
type AgentDefault struct {
	From     string    `json:"from" toml:"from"`         // the worktree promoted
	Promoted time.Time `json:"promoted" toml:"promoted"` // when
}

// PromoteOptions says what PromoteAgentDefault saves.
type PromoteOptions struct {
	Items []string // the changes' IDs; nil: every one
	Hash  string   // of the changes as the user saw them; "": not checked
	All   bool     // every other worktree's home takes the config too
}

// PromoteResult is what PromoteAgentDefault did.
type PromoteResult struct {
	Agent     string
	Saved     []string // the items' IDs
	Skipped   []string // paths not copied: symlinks and special files
	Requested []string // worktrees whose homes take the default at their next start
}

// ConfigChanges is what a worktree's agent config has that the saved one
// lacks, or has otherwise (D286).
type ConfigChanges struct {
	Agent string `json:"agent"`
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
// changed.
func (l *L) AgentConfigChanges(ctx context.Context, slug, name string) (*ConfigChanges, error) {
	m, in, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	return configChanges(m, in, a, slug, tmp)
}

// configChanges copies the home's config into the empty folder tmp and
// compares it.
func configChanges(m *render.Model, in *render.Instance, a *pack.ChosenAgent, slug, tmp string) (*ConfigChanges, error) {
	home := filepath.Join(in.Values["agent.home"], a.Name)
	if fi, err := os.Lstat(home); err != nil || !fi.IsDir() {
		return nil, &UsageError{Msg: fmt.Sprintf("agent %s has no home in %s yet: run it there first (railswitch agent %s)", a.Name, slug, a.Name)}
	}
	c := &ConfigChanges{Agent: a.Name, Changes: []agentconfig.Change{}, Skipped: []string{}}
	var err error
	if c.saved, err = agentconfig.Read(agentDefaultDir(m, a.Name), a.Agent.Config); err != nil {
		return nil, fmt.Errorf("the saved config of %s: %w", a.Name, err)
	}
	c.base = readAgentBase(m, slug, a.Name)
	c.Recorded = c.base != nil
	if c.Pending = defaultPending(home); !c.Pending {
		if c.home, err = agentconfig.Copy(home, tmp, a.Agent.Config); err != nil {
			return nil, fmt.Errorf("agent %s: %w", a.Name, err)
		}
		if c.Changes, err = agentconfig.Changes(c.home, c.saved, c.base); err != nil {
			return nil, err
		}
		c.Skipped = append(c.Skipped, c.home.Skipped...)
	}
	c.Hash = agentconfig.Hash(c.Changes)
	return c, nil
}

func agentDefaultDir(m *render.Model, agent string) string {
	return filepath.Join(m.Inputs.Workspace, filepath.FromSlash(render.AgentDefaultDir), agent)
}

// PromoteAgentDefault saves what agent name's config in worktree slug
// changed (o.Items of it) into the project's default for that agent, which
// keeps the rest; with o.All, every other worktree's existing home takes
// it at its agent's next start (AgentDefaultRequest). New homes always do.
func (l *L) PromoteAgentDefault(ctx context.Context, slug, name string, o PromoteOptions) (*PromoteResult, error) {
	m, in, a, err := l.defaultAgent(ctx, slug, name)
	if err != nil {
		return nil, err
	}
	dest := agentDefaultDir(m, a.Name)
	root := filepath.Dir(dest)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	unlock, _, err := agentqueue.Lock(filepath.Join(root, "."+a.Name+".lock"), false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	tmp, err := os.MkdirTemp(root, "."+a.Name+".new-")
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
	c, err := configChanges(m, in, a, slug, from)
	if err != nil {
		return nil, err
	}
	switch {
	case c.Pending:
		return nil, fmt.Errorf("agent %s in %s takes the saved config at its next start, which replaces what it has now (kept in its home's backup): nothing to save until then", a.Name, slug)
	case o.Hash != "" && o.Hash != c.Hash:
		return nil, fmt.Errorf("agent %s's config in %s changed since it was listed: list it again (railswitch agent default changes %s)", a.Name, slug, a.Name)
	}
	r := &PromoteResult{Agent: a.Name, Skipped: c.Skipped}
	for _, ch := range c.Changes {
		if o.Items == nil || slices.Contains(o.Items, ch.ID) {
			r.Saved = append(r.Saved, ch.ID)
		}
	}
	for _, id := range o.Items {
		if !slices.Contains(r.Saved, id) {
			return nil, &UsageError{Msg: fmt.Sprintf("%q is no change of agent %s's config in %s (railswitch agent default changes %s)", id, a.Name, slug, a.Name)}
		}
	}
	if len(r.Saved) > 0 {
		if err := agentconfig.Merge(c.home, c.saved, r.Saved, to); err != nil {
			return nil, err
		}
		if err := replaceDefault(to, dest, slug); err != nil {
			return nil, err
		}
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
	}
	if o.All {
		if r.Requested, err = requestDefault(m, a, func(s string) bool { return s != slug }); err != nil {
			return r, err
		}
	}
	return r, nil
}

// replaceDefault makes the folder from the saved config dest, taken from
// worktree slug.
func replaceDefault(from, dest, slug string) error {
	root, name := filepath.Dir(dest), filepath.Base(dest)
	old := filepath.Join(root, "."+name+".old")
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(dest, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(from, dest); err != nil {
		return errors.Join(err, os.Rename(old, dest))
	}
	os.RemoveAll(old)
	var meta bytes.Buffer
	if err := toml.NewEncoder(&meta).Encode(AgentDefault{From: slug, Promoted: time.Now().UTC().Truncate(time.Second)}); err != nil {
		return err
	}
	return os.WriteFile(dest+".toml", meta.Bytes(), 0o600)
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
		saved, err := agentconfig.Read(agentDefaultDir(m, a.Name), a.Agent.Config)
		if err != nil {
			return fmt.Errorf("the saved config of %s: %w", a.Name, err)
		}
		if err := l.recordAgentBases(m, a, saved.Hashes()); err != nil {
			return err
		}
	}
	return nil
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
	if ReadAgentDefault(m, a.Name) == nil {
		return a.Name, nil, &UsageError{Msg: fmt.Sprintf("agent %s has no default yet: railswitch agent default promote %s, in the worktree whose config it should be", a.Name, a.Name)}
	}
	slugs, err := requestDefault(m, a, func(s string) bool { return all || s == slug })
	return a.Name, slugs, err
}

// ReadAgentDefault is where agent's default came from, nil when it has
// none (or its record doesn't read).
func ReadAgentDefault(m *render.Model, agent string) *AgentDefault {
	data, err := safefile.Read(filepath.Join(m.Inputs.Workspace, filepath.FromSlash(path.Join(render.AgentDefaultDir, agent+".toml"))), safefile.Limit)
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
	saved, err := agentconfig.Read(agentDefaultDir(m, a.Name), a.Agent.Config)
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
