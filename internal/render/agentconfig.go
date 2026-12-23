package render

import (
	"os"
	"path/filepath"

	"github.com/jbigler/railswitch/internal/machine"
)

// OwnAgentConfigDir is the folder of workspace ws's own worktree agent
// config for agent, when it has one.
func OwnAgentConfigDir(ws, agent string) string {
	return filepath.Join(ws, filepath.FromSlash(AgentDefaultDir), agent)
}

// AgentConfigDir is the folder of the worktree agent config that agent, of
// package pkg, uses in workspace ws (D284): the project's own when it has
// one (own), instead of the one for all projects in railswitch's config dir
// config, never mixed with it. The own folder is always there: having one
// takes the record beside it, or a file in it.
func AgentConfigDir(ws, config, agent, pkg string) (dir string, own bool) {
	dir = OwnAgentConfigDir(ws, agent)
	if _, err := os.Lstat(dir + ".toml"); err == nil {
		return dir, true
	}
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return dir, true
	}
	return machine.AgentConfigDir(config, pkg), false
}
