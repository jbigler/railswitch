package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jbigler/railswitch/internal/agentusage"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/podman"
	"github.com/jbigler/railswitch/internal/render"
)

// Remove tears down the worktree target names (see resolve) and removes
// it: its tailnet share is turned off (Unshare), its units are stopped, its
// containers, per-worktree volumes and dev network removed by exact name,
// its env and agent status dirs, database snapshots (D157), registry entry and checkout deleted, its agent usage renamed "<slug> (removed <day>)" (D187), and the project
// re-rendered (D28). The base worktree is refused, and so is a dirty one
// unless force. force also deletes the worktree's home dirs (homeDirs:
// nvim's and its agents'), which are kept otherwise: they hold logins.
// Nothing changes when a registered worktree's directory is missing.
func (m *Manager) Remove(ctx context.Context, target string, force bool) error {
	entries, err := m.registered()
	if err != nil {
		return err
	}
	if err := m.present(entries); err != nil {
		return err
	}
	base, err := m.baseDir()
	if err != nil {
		return err
	}
	wts, err := m.worktrees(ctx, base, entries)
	if err != nil {
		return err
	}
	w, err := resolve(wts, target)
	if err != nil {
		return err
	}
	if realPath(w.Dir) == realPath(base) {
		return fmt.Errorf("%s is the base worktree; it is never removed", w.Dir)
	}
	if w.Git {
		dirty, err := m.dirty(ctx, w.Dir)
		if err != nil {
			return err
		}
		if dirty && !force {
			return fmt.Errorf("worktree %s has uncommitted changes or untracked files; commit them, or pass --force to discard them", w.Slug)
		}
	}

	if w.ID != 0 {
		if err := m.Unshare(ctx, w.Slug); err != nil {
			return err
		}
		if err := m.teardown(ctx, w.Slug); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(m.Out, "worktree %s is not registered: no containers to remove\n", w.Slug)
	}
	for _, d := range slugDirs {
		if err := os.RemoveAll(filepath.Join(m.WS, ".railswitch", d, w.Slug)); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(m.WS, ".railswitch", "attachments", w.Slug+".lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(attachments.WorkDir(m.WS, w.Slug)); err != nil { // D266: uploads and processing
		return err
	}
	// After its status dir is gone, so that no poll counts its last
	// sessions again under the old name (D187).
	if err := agentusage.Retire(agentusage.Path(m.Data, m.Pfx), w.Slug, time.Now()); err != nil {
		fmt.Fprintf(m.Out, "warning: %s's agent usage keeps its name: %v\n", w.Slug, err)
	}
	for _, d := range homeDirs {
		home := filepath.Join(m.WS, ".railswitch", d, w.Slug)
		if force {
			if err := os.RemoveAll(home); err != nil {
				return err
			}
		} else if _, err := os.Lstat(home); err == nil {
			fmt.Fprintf(m.Out, "kept %s (--force deletes it)\n", home)
		}
	}
	if err := m.unregister(w.Slug); err != nil {
		return err
	}
	if w.Git {
		if _, err := m.gitT(ctx, gitLong, base, "worktree", "remove", "--force", w.Dir); err != nil {
			return fmt.Errorf("git worktree remove %s: %w", w.Dir, err)
		}
	} else {
		fmt.Fprintf(m.Out, "%s is not a git worktree; left in place\n", w.Dir)
	}
	if p, err := config.Load(filepath.Join(m.WS, "project.toml")); err == nil {
		if _, ok := p.Worktrees[w.Slug]; ok {
			fmt.Fprintf(m.Out, "kept [worktrees.%s] in project.toml: a new worktree of that name gets its settings again\n", w.Slug)
		}
	}
	if err := m.Render(ctx); err != nil {
		return err
	}
	return podman.Systemd{R: m.R}.DaemonReload(ctx)
}

// slugDirs are the .railswitch dirs whose <dir>/<slug> goes with the
// worktree. whiteboard: D151, snapshots: D157, tests: D158, queue: D159
// (before D300), requests: D300, attachments: D256.
var slugDirs = []string{"env", "status", "restore-pending", "create-pending", "whiteboard", "snapshots", "tests", "queue", "requests", "attachments", "agent-base"}

// homeDirs are the .railswitch dirs that hold a worktree's homes, each in
// <dir>/<slug> (render's homeDir and agentHomeDir).
var homeDirs = []string{"home", "agent-home"}

// teardown stops slug's units and removes its containers, dev network and
// per-worktree volumes, each by its exact name.
func (m *Manager) teardown(ctx context.Context, slug string) error {
	names, err := m.Names(slug)
	if err != nil {
		return err
	}
	if err := m.stop(ctx, names); err != nil {
		return err
	}
	for _, v := range names.Volumes {
		if err := (podman.Podman{R: m.R}).RemoveVolume(ctx, v); err != nil {
			return err
		}
	}
	return nil
}

// stop stops a worktree's units and removes its containers and dev network;
// its volumes stay. The units are reloaded first, so that every rendered
// unit is loaded and stop finds it.
func (m *Manager) stop(ctx context.Context, names render.Names) error {
	sd, pm := podman.Systemd{R: m.R}, podman.Podman{R: m.R}
	if len(names.Units) > 0 {
		if err := sd.DaemonReload(ctx); err != nil {
			return err
		}
		if err := sd.StopLoaded(ctx, names.Units...); err != nil {
			return err
		}
	}
	for _, c := range names.Containers {
		if err := pm.RemoveContainer(ctx, c); err != nil {
			return err
		}
	}
	for _, n := range names.Networks {
		if err := pm.RemoveNetwork(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

// unregister drops slug from the registry; an absent entry is fine.
func (m *Manager) unregister(slug string) error {
	reg, err := machine.Open(m.Data)
	if err != nil {
		return err
	}
	defer reg.Close()
	if err := reg.RemoveWorktree(m.Pfx, slug); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return reg.Save()
}
