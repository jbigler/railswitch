package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/agentconfig"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/render"
)

// OrchestratorConfigChanges lists what the project's orchestrator changed
// against the orchestrator config, one for all projects (D279, D297).
func (l *L) OrchestratorConfigChanges(ctx context.Context) (*ConfigChanges, error) {
	m, in, _, err := l.orchestrator(ctx)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	c, _, _, err := orchestratorConfigs(m, in, tmp)
	if err != nil {
		return nil, err
	}
	return c, c.compare()
}

// OrchestratorConfigSave saves items of those changes, or all of them, for
// all projects: their orchestrators take them at their next start. hash, if
// any, must be the list's.
func (l *L) OrchestratorConfigSave(ctx context.Context, items []string, hash string) (saved []string, err error) {
	m, in, _, err := l.orchestrator(ctx)
	if err != nil {
		return nil, err
	}
	unlock, err := lockConfig(orchestratorConfigDir(m))
	if err != nil {
		return nil, err
	}
	defer unlock()
	tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	c, _, dir, err := orchestratorConfigs(m, in, tmp)
	if err != nil {
		return nil, err
	}
	if err := c.compare(); err != nil {
		return nil, err
	}
	const list = "railswitch orchestrator config changes"
	ids, _, err := c.choose(items, hash, "the orchestrator's config", list)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	for _, link := range c.saved.Skipped { // the user's own, by hand
		if slices.ContainsFunc(ids, func(id string) bool { return id == link || strings.HasPrefix(link, id+"/") }) {
			return nil, fmt.Errorf("%s is a link or no regular file: saving would replace it. Put a copy of what it leads to there first", filepath.Join(dir, filepath.FromSlash(link)))
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := agentconfig.Put(root, c.saved, c.home, ids); err != nil {
		return nil, err
	}
	has := c.home.Hashes()
	for _, id := range ids {
		if c.base[id] = has[id]; has[id] == "" {
			delete(c.base, id)
		}
	}
	return ids, writeAgentBase(m, naming.OrchestratorSlug, c.Agent, c.base)
}

// OrchestratorConfigDiscard has the project's orchestrator go back to the
// orchestrator config at its next start.
func (l *L) OrchestratorConfigDiscard(ctx context.Context) error {
	m, in, _, err := l.orchestrator(ctx)
	if err != nil {
		return err
	}
	return requestDefaultIn(filepath.Join(in.Values["agent.home"], m.Inputs.Stack.Agents[0].Name))
}

func orchestratorConfigDir(m *render.Model) string {
	return machine.OrchestratorConfigDir(m.Inputs.ConfigDir, m.Inputs.Stack.Agents[0].Agent.Name)
}

// orchestratorRules are a package's rules for its config, as the
// orchestrator's: it reads nothing in place, and has no plugins (D279).
func orchestratorRules(rules pack.AgentConfig) pack.AgentConfig {
	rules.Paths = slices.DeleteFunc(slices.Clone(rules.Paths), func(p string) bool {
		return slices.ContainsFunc(rules.Folders, func(r pack.ConfigFolder) bool { return r.File == p })
	})
	rules.Shared, rules.Folders = nil, nil
	return rules
}

// orchestratorConfigs copies the orchestrator's home and the saved config,
// which the user may have put together by hand, into the empty folder tmp.
// It returns their real folders too.
func orchestratorConfigs(m *render.Model, in *render.Instance, tmp string) (c *ConfigChanges, home, dir string, err error) {
	a := m.Inputs.Stack.Agents[0]
	rules := orchestratorRules(a.Agent.Config)
	if len(rules.Paths) == 0 {
		return nil, "", "", &UsageError{Msg: fmt.Sprintf("agent %s's package %s has no [config] paths: the orchestrator has no config to save", a.Name, a.Ref)}
	}
	home, dir = filepath.Join(in.Values["agent.home"], a.Name), orchestratorConfigDir(m)
	cp := func(from, name string) (*agentconfig.Config, error) {
		to := filepath.Join(tmp, name)
		if err := os.Mkdir(to, 0o700); err != nil {
			return nil, err
		}
		if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) { // nothing saved, or never started
			return agentconfig.Read(to, rules)
		}
		cfg, err := agentconfig.Copy(from, to, rules)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", from, err)
		}
		return cfg, nil
	}
	c = &ConfigChanges{Agent: a.Name, Shared: true, Used: true, Changes: []agentconfig.Change{}, Skipped: []string{}}
	c.base = readAgentBase(m, naming.OrchestratorSlug, a.Name)
	if c.saved, err = cp(dir, "saved"); err != nil {
		return nil, "", "", err
	}
	if c.home, err = cp(home, "home"); err != nil {
		return nil, "", "", err
	}
	c.Pending = defaultPending(home) || c.base == nil && len(c.home.Hashes()) == 0
	if c.base == nil { // what it lacks, it takes at its next start
		c.base = map[string]string{}
	}
	return c, home, dir, nil
}

// takeOrchestratorConfig brings the orchestrator's home up to date with the
// orchestrator config, before it starts: item by item, so that what was
// changed inside stays until it is saved or discarded (D297). A new home,
// and one whose changes are discarded, takes all of it.
func (l *L) takeOrchestratorConfig(m *render.Model, in *render.Instance) error {
	a := m.Inputs.Stack.Agents[0]
	if len(a.Agent.Config.Paths) == 0 {
		return nil
	}
	if err := os.MkdirAll(orchestratorConfigDir(m), 0o700); err != nil { // for the user to find
		return err
	}
	unlock, err := lockConfig(orchestratorConfigDir(m))
	if err != nil {
		return err
	}
	defer unlock()
	tmp, err := os.MkdirTemp("", "railswitch-agent-config-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	c, home, dir, err := orchestratorConfigs(m, in, tmp)
	if err != nil {
		return err
	}
	l.warnUntaken(dir, orchestratorRules(a.Agent.Config).Paths)
	base := c.base
	if c.Pending { // nothing in it counts as changed
		base = c.home.Hashes()
	}
	ids := agentconfig.Due(c.home, c.saved, base)
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if c.Pending && len(ids) > 0 && len(c.home.Hashes()) > 0 {
		if err := backUp(root, c.home, ids); err != nil {
			return err
		}
	}
	if err := agentconfig.Put(root, c.home, c.saved, ids); err != nil {
		return err
	}
	if err := writeAgentBase(m, naming.OrchestratorSlug, a.Name, base); err != nil {
		return err
	}
	return root.RemoveAll(pack.AgentDefaultRequest)
}

// backUp puts items ids of an agent's home where its package's own script
// keeps what a config replaced.
func backUp(home *os.Root, c *agentconfig.Config, ids []string) error {
	const name = ".railswitch-default-backup"
	if err := home.RemoveAll(name); err != nil {
		return err
	}
	if err := home.Mkdir(name, 0o755); err != nil {
		return err
	}
	dir, err := home.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return agentconfig.Put(dir, c, c, ids)
}

// warnUntaken names what the user put beside the config in dir that no
// orchestrator gets: a link, which leads nowhere in its container, and what
// the package doesn't list as config (paths).
func (l *L) warnUntaken(dir string, paths []string) {
	filepath.WalkDir(dir, func(f string, d fs.DirEntry, err error) error {
		rel, rerr := filepath.Rel(dir, f)
		if err != nil || rerr != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		in := func(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
		listed := slices.ContainsFunc(paths, func(p string) bool { return in(rel, p) })
		switch {
		case !d.IsDir() && !d.Type().IsRegular() && listed:
			fmt.Fprintf(l.Err, "warning: %s is not a regular file, and a link names nothing in the container: copy the file there\n", f)
		case listed, slices.ContainsFunc(paths, func(p string) bool { return in(p, rel) }):
		case !strings.Contains(rel, "/"): // a README, a .git: not meant for the agent
			if d.IsDir() {
				return fs.SkipDir
			}
		default:
			fmt.Fprintf(l.Err, "warning: %s is no part of the config that the orchestrator's package lists, so it isn't taken\n", f)
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
}
