package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jbigler/railswitch/internal/diffstat"
	"github.com/jbigler/railswitch/internal/gitshadow"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/tomlfile"
	"github.com/jbigler/railswitch/internal/workspace"
)

// diffEntry is a worktree's last local count (D237), by the commits it was
// counted for; Stat nil when the count failed (not tried again until one
// of them moves).
type diffEntry struct {
	Branch string         `json:"branch"`
	Head   string         `json:"head"`
	Base   string         `json:"base"` // the base's commit
	Stat   *diffstat.Stat `json:"stat"`
}

// diffCachePath is <data>/diffstat/<prefix>.json, host-side: the
// overview's local counts by worktree.
func (l *L) diffCachePath(prefix string) string {
	return filepath.Join(l.WS.Dirs.Data, "diffstat", prefix+".json")
}

// worktreeDiffs is each worktree's committed changes against its base
// (diffstat.Base), by slug; a worktree without one is left out (the
// base worktree, a detached or unreadable HEAD, no base to count
// against, a failed count). The overview runs every 2 s with a page open:
// git runs only for a worktree whose head or base commit moved since its
// last count (both read from git's files), through one gitshadow, and
// nothing here fails the overview.
func (l *L) worktreeDiffs(ctx context.Context, prefix, gitDir, projectBase string, wts []render.Worktree) map[string]*diffstat.Stat {
	path := l.diffCachePath(prefix)
	was := map[string]diffEntry{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &was) // a broken cache counts again
	}
	now := map[string]diffEntry{}
	out := map[string]*diffstat.Stat{}
	var env []string
	shadowTried := false
	changed := false
	for _, w := range wts {
		name, base, ok := diffstat.Base(gitDir, w.Branch, projectBase)
		head := workspace.HeadCommit(w.Dir)
		if !ok || head == "" {
			continue
		}
		e, hit := was[w.Slug]
		if !hit || e.Branch != w.Branch || e.Head != head || e.Base != base || (e.Stat != nil && e.Stat.Base != name) {
			changed = true
			e = diffEntry{Branch: w.Branch, Head: head, Base: base}
			if !shadowTried {
				shadowTried = true
				if sh, err := gitshadow.New(ctx, l.R, gitDir); err == nil {
					defer sh.Remove()
					env = sh.Env(os.Environ())
				}
			}
			if env != nil {
				if s, err := diffstat.Count(ctx, l.R, w.Dir, env, base, head); err == nil {
					s.Base = name
					e.Stat = &s
				}
			}
		}
		now[w.Slug] = e
		if e.Stat != nil {
			out[w.Slug] = e.Stat
		}
	}
	if changed || len(now) != len(was) {
		if data, err := json.Marshal(now); err == nil {
			if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
				_ = tomlfile.WriteAtomic(path, data, 0o600)
			}
		}
	}
	return out
}
