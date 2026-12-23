package machine

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// OrchestratorSocket is the socket's name in OrchestratorSocketDir.
const OrchestratorSocket = "mcp.sock"

// OrchestratorSocketDir is the folder of project prefix's orchestrator
// socket (D274), mounted in its orchestrator's container alone. runtime is
// the user's runtime dir.
func OrchestratorSocketDir(runtime, prefix string) string {
	return filepath.Join(runtime, "railswitch", prefix)
}

// OrchestratorConfigDir is the orchestrator config of agent package pkg, one
// for all projects (D279); config is Dirs.Config.
func OrchestratorConfigDir(config, pkg string) string {
	return filepath.Join(config, "orchestrator", pkg)
}

// OrchestratorConfig is what the user has in an OrchestratorConfigDir.
type OrchestratorConfig struct {
	Package string   `json:"package"`
	Path    string   `json:"path"`
	Skills  []string `json:"skills"` // the folders with a SKILL.md, by name
	Files   []string `json:"files"`  // the other files, relative to Path
}

// OrchestratorConfigs lists every agent package's; config is Dirs.Config.
func OrchestratorConfigs(config string) ([]OrchestratorConfig, error) {
	out := []OrchestratorConfig{}
	root := OrchestratorConfigDir(config, "")
	pkgs, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		dir := filepath.Join(root, p.Name())
		if strings.HasPrefix(p.Name(), ".") {
			continue // a lock
		}
		real, err := filepath.EvalSymlinks(dir) // WalkDir enters no link
		if err != nil {
			return nil, err
		}
		c := OrchestratorConfig{Package: p.Name(), Path: dir, Skills: []string{}, Files: []string{}}
		err = filepath.WalkDir(real, func(f string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case !d.IsDir():
				rel, err := filepath.Rel(real, f)
				c.Files = append(c.Files, filepath.ToSlash(rel))
				return err
			case d.Name() == ".git":
				return fs.SkipDir
			}
			if _, err := os.Stat(filepath.Join(f, "SKILL.md")); err == nil {
				c.Skills = append(c.Skills, d.Name())
				return fs.SkipDir
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// AgentConfigDir is the worktree agent config of agent package pkg for all
// projects (D284); config is Dirs.Config.
func AgentConfigDir(config, pkg string) string {
	return filepath.Join(config, "agent-config", pkg)
}

// OrchestratorUnits are the plain user units behind the socket, by file
// name: systemd listens, and runs exe's `orchestrator mcp` for workspace ws
// on each connection. The socket goes when container, the unit that
// Requires= it, stops. Neither is enabled.
func OrchestratorUnits(prefix, ws, exe, runtime, container string) map[string][]byte {
	return map[string][]byte{
		naming.OrchestratorSocketUnit(prefix): []byte(dashboardMarker + "\n" +
			"[Unit]\n" +
			"Description=RailSwitch tools for the orchestrator of " + prefix + "\n" +
			"PartOf=" + container + "\n" +
			"\n" +
			"[Socket]\n" +
			"ListenStream=" + specifiers.Replace(filepath.Join(OrchestratorSocketDir(runtime, prefix), OrchestratorSocket)) + "\n" +
			"SocketMode=0600\n" +
			"DirectoryMode=0700\n" +
			"RemoveOnStop=true\n" +
			"Accept=true\n" +
			"MaxConnections=8\n"),
		naming.OrchestratorServiceUnit(prefix): []byte(dashboardMarker + "\n" +
			"[Unit]\n" +
			"Description=RailSwitch tools for the orchestrator of " + prefix + "\n" +
			"CollectMode=inactive-or-failed\n" +
			"\n" +
			"[Service]\n" +
			"ExecStart=" + execPath(exe) + " -C " + execPath(ws) + " orchestrator mcp\n" +
			"StandardInput=socket\n" +
			"StandardOutput=socket\n" +
			"StandardError=journal\n"), // never the socket: it carries JSON only
	}
}

// WriteUserUnits writes units to d.SystemdUser (0644, atomically) where they
// differ from what is there; changed says one did.
func WriteUserUnits(d Dirs, units map[string][]byte) (changed bool, err error) {
	for name, data := range units {
		path := filepath.Join(d.SystemdUser, name)
		old, err := os.ReadFile(path)
		if err == nil && bytes.Equal(old, data) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return changed, err
		}
		if err := os.MkdirAll(d.SystemdUser, 0o755); err != nil {
			return changed, err
		}
		if err := tomlfile.WriteAtomic(path, data, 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// RemoveOrchestratorUnits deletes prefix's OrchestratorUnits files.
func RemoveOrchestratorUnits(d Dirs, prefix string) error {
	for _, name := range []string{naming.OrchestratorSocketUnit(prefix), naming.OrchestratorServiceUnit(prefix)} {
		if err := os.Remove(filepath.Join(d.SystemdUser, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
