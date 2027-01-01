package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/agentusage"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/podman"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// Rename gives the worktree target names (see resolve) the name name, and
// returns the old and the new one (D336): its checkout, .railswitch folders,
// volumes, registry entry (so it keeps its ID and ports), [worktrees.<slug>]
// settings and agent usage. Its branch keeps its name. Its tailnet share is
// turned off and it is left stopped.
//
// Podman can't rename a volume, so each is copied, and the old ones are
// removed only once all else is done: a failure before that puts everything
// back under the old name.
func (m *Manager) Rename(ctx context.Context, target, name string) (_, _ string, err error) {
	entries, err := m.registered()
	if err != nil {
		return "", "", err
	}
	if err := m.present(entries); err != nil {
		return "", "", err
	}
	base, err := m.baseDir()
	if err != nil {
		return "", "", err
	}
	wts, err := m.worktrees(ctx, base, entries)
	if err != nil {
		return "", "", err
	}
	w, err := resolve(wts, target)
	if err != nil {
		return "", "", err
	}
	switch {
	case realPath(w.Dir) == realPath(base):
		return "", "", fmt.Errorf("%s is the base worktree: it is named after project.base_branch", w.Dir)
	case w.ID == 0 || !w.Git:
		return "", "", fmt.Errorf("worktree %s is not a registered git worktree", w.Slug)
	}
	to, err := naming.Sanitize(name) // not a named result: the steps back read it after a return
	if err != nil {
		return "", "", fmt.Errorf("worktree name %q: %w", name, err)
	}
	if to == w.Slug {
		return "", "", fmt.Errorf("the worktree is named %s already", to)
	}
	if err := m.checkName(to, entries); err != nil {
		return "", "", err
	}

	// All that can be refused is, before anything changes.
	type move struct{ from, to string }
	var moves []move
	add := func(from, to string) error {
		// An empty folder, left by wt rm, is replaced by the move.
		if left, err := os.ReadDir(to); err == nil && len(left) == 0 {
			// free
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s exists, from an earlier worktree of that name: move or delete it, or pick another name", to)
		}
		if _, err := os.Lstat(from); err == nil {
			moves = append(moves, move{from, to})
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	for _, d := range slices.Concat(slugDirs, homeDirs, []string{"notes-inbox"}) {
		dir := filepath.Join(m.WS, ".railswitch", d)
		if err := add(filepath.Join(dir, w.Slug), filepath.Join(dir, to)); err != nil {
			return "", "", err
		}
	}
	if err := add(attachments.WorkDir(m.WS, w.Slug), attachments.WorkDir(m.WS, to)); err != nil {
		return "", "", err
	}
	toml := filepath.Join(m.WS, "project.toml")
	before, after, err := renamedSettings(toml, w.Slug, to)
	if err != nil {
		return "", "", err
	}
	names, err := m.Names(w.Slug)
	if err != nil {
		return "", "", err
	}
	pm := podman.Podman{R: m.R}
	var vols []move
	for _, v := range names.Volumes {
		rest, ok := strings.CutPrefix(v, naming.WorktreeVolume(m.Pfx, w.Slug, ""))
		if !ok {
			return "", "", fmt.Errorf("volume %s is not named after worktree %s", v, w.Slug)
		}
		n := naming.WorktreeVolume(m.Pfx, to, rest)
		if have, err := pm.VolumeExists(ctx, n); err != nil {
			return "", "", err
		} else if have {
			return "", "", fmt.Errorf("volume %s exists already: remove it, or pick another name", n)
		}
		if have, err := pm.VolumeExists(ctx, v); err != nil {
			return "", "", err
		} else if have { // one that never started has none
			vols = append(vols, move{v, n})
		}
	}

	rendered := false
	undo := []func(context.Context) error{func(ctx context.Context) error { // the last to run: all is back by then
		if !rendered {
			return nil
		}
		if err := m.Render(ctx); err != nil {
			return err
		}
		return podman.Systemd{R: m.R}.DaemonReload(ctx)
	}}
	defer func() {
		if err == nil {
			return
		}
		ctx := context.WithoutCancel(ctx) // an interrupted rename still goes back
		errs := []error{err}
		for _, u := range slices.Backward(undo) {
			if uerr := u(ctx); uerr != nil {
				errs = append(errs, fmt.Errorf("putting %s back: %w", w.Slug, uerr))
			}
		}
		err = errors.Join(append(errs, fmt.Errorf("worktree %s keeps its name and is stopped: railswitch -w %s up starts it", w.Slug, w.Slug))...)
	}()

	if err := m.Unshare(ctx, w.Slug); err != nil {
		return "", "", err
	}
	if err := m.stop(ctx, names); err != nil {
		return "", "", err
	}
	for _, v := range vols {
		fmt.Fprintf(m.Out, "copying volume %s to %s\n", v.from, v.to)
		undo = append(undo, func(ctx context.Context) error { return pm.RemoveVolume(ctx, v.to) })
		if err := pm.VolumeCopy(ctx, v.from, v.to); err != nil {
			return "", "", fmt.Errorf("copy volume %s: %w", v.from, err)
		}
	}
	dir := naming.WorktreeDir(m.WS, to)
	if _, err := m.gitT(ctx, gitLong, base, "worktree", "move", w.Dir, dir); err != nil {
		return "", "", fmt.Errorf("git worktree move %s: %w", w.Dir, err)
	}
	undo = append(undo, func(ctx context.Context) error {
		_, err := m.gitT(ctx, gitLong, base, "worktree", "move", dir, w.Dir)
		return err
	})
	for _, mv := range moves {
		if err := os.Rename(mv.from, mv.to); err != nil {
			return "", "", err
		}
		undo = append(undo, func(context.Context) error { return os.Rename(mv.to, mv.from) })
	}
	if err := m.reregister(w.Slug, to); err != nil {
		return "", "", err
	}
	undo = append(undo, func(context.Context) error { return m.reregister(to, w.Slug) })
	if after != before {
		if err := writeSettings(toml, after); err != nil {
			return "", "", err
		}
		undo = append(undo, func(context.Context) error { return writeSettings(toml, before) })
	}
	rendered = true
	if err := m.Render(ctx); err != nil {
		return "", "", err
	}
	if err := (podman.Systemd{R: m.R}).DaemonReload(ctx); err != nil {
		return "", "", err
	}

	// The worktree has its new name; what is left must not undo that.
	if err := agentusage.Rename(agentusage.Path(m.Data, m.Pfx), w.Slug, to); err != nil {
		fmt.Fprintf(m.Out, "warning: its agent usage stays under %s: %v\n", w.Slug, err)
	}
	if err := os.Remove(filepath.Join(m.WS, ".railswitch", "attachments", w.Slug+".lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(m.Out, "warning: %v\n", err)
	}
	for _, v := range vols {
		if err := pm.RemoveVolume(ctx, v.from); err != nil {
			fmt.Fprintf(m.Out, "warning: the old volume %s is still there (podman volume rm %s): %v\n", v.from, v.from, err)
		}
	}
	return w.Slug, to, nil
}

// renamedSettings is the project.toml at path, and it with the settings of
// worktree from given to worktree to.
func renamedSettings(path, from, to string) (before, after string, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", nil
	} else if err != nil {
		return "", "", err
	}
	after, err = config.RenameWorktreeText(path, string(data), from, to)
	return string(data), after, err
}

func writeSettings(path, data string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	return tomlfile.WriteAtomic(path, []byte(data), fi.Mode().Perm())
}

// reregister renames a registry entry; its ID and the rest stay.
func (m *Manager) reregister(from, to string) error {
	reg, err := machine.Open(m.Data)
	if err != nil {
		return err
	}
	defer reg.Close()
	if err := reg.RenameWorktree(m.Pfx, from, to); err != nil {
		return err
	}
	return reg.Save()
}
