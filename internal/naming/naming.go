// Package naming holds the rules for worktree slugs, prefixes and service ids,
// and builds every podman/systemd object name (D6, D7). Names are only ever
// built, never parsed back into their parts.
package naming

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// WorktreesDir is the workspace folder that holds every worktree, apart
// from the project's own files and folders at the root: no worktree name
// can collide with them (D143).
const WorktreesDir = "worktrees"

// WorktreeDir is worktree slug's checkout in workspace ws.
func WorktreeDir(ws, slug string) string { return filepath.Join(ws, WorktreesDir, slug) }

// SlugMaxLen caps a worktree slug: it keeps DNS labels well under 63 chars.
const SlugMaxLen = 40

// reservedSlugs are the dashboard's own words at /p/{prefix}/<word>: a
// worktree slug among them would hide that worktree's page (or, for tty,
// its actions) behind the dashboard's.
var reservedSlugs = []string{"virtual-office", "settings", "images", "library", "review", "tty", "ttys", "notes", "palette", "tidy", OrchestratorSlug}

// OrchestratorSlug is the worktree name the orchestrator's container, network
// and folders are named with (D288): no worktree can have it.
const OrchestratorSlug = "orchestrator"

// ReservedSlug reports whether s is one of the dashboard's own page words,
// which no worktree may take.
func ReservedSlug(s string) bool { return slices.Contains(reservedSlugs, s) }

// ErrEmptyName is returned by Sanitize when nothing of the name is left.
var ErrEmptyName = errors.New("name has no letters or digits")

var (
	prefixRe  = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)
	serviceRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
)

// Sanitize turns a branch or worktree name into a slug: lowercase, every
// character other than an ASCII letter or digit becomes '-', runs of '-'
// collapse, leading and trailing '-' go, the result is capped at SlugMaxLen
// and any '-' the cap left at the end goes too. A port of rails-dev-podman's
// lib.sh sanitize_worktree_name.
func Sanitize(name string) (string, error) {
	var b strings.Builder
	dash := false
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > SlugMaxLen {
		s = strings.TrimRight(s[:SlugMaxLen], "-")
	}
	if s == "" {
		return "", ErrEmptyName
	}
	return s, nil
}

// ValidPrefix checks a project prefix (D7): no '-' or '_', since both
// separate the parts of object names.
func ValidPrefix(p string) error {
	if !prefixRe.MatchString(p) {
		return fmt.Errorf("prefix %q must match %s (lowercase letters and digits, 2-16 chars, no - or _)", p, prefixRe)
	}
	return nil
}

// ValidService checks a service id: ^[a-z][a-z0-9-]{0,30}$ and not an
// HSTS-preloaded TLD.
func ValidService(id string) error {
	if !serviceRe.MatchString(id) {
		return fmt.Errorf("service id %q must match %s", id, serviceRe)
	}
	if hstsTLDs[id] {
		return fmt.Errorf("service id %q is an HSTS-preloaded TLD: browsers force HTTPS on the host %q; pick another id", id, id)
	}
	return nil
}

// Container is the name of a worktree's service container, its .container
// file and its .service unit: "demo-feat-rails".
func Container(prefix, slug, svc string) string {
	return prefix + "-" + slug + "-" + svc
}

// DevNetworkUnit is a worktree's dev network unit file: "demo-feat-dev.network".
func DevNetworkUnit(prefix, slug string) string {
	return DevNetwork(prefix, slug) + ".network"
}

// WorktreeVolume is a per-worktree volume: "demo-feat-db-data-pg16".
func WorktreeVolume(prefix, slug, vol string) string {
	return prefix + "-" + slug + "-" + vol
}

// Shared is a project-wide object shared by every worktree: "demo_npm_cache".
func Shared(prefix, what string) string {
	return prefix + "_" + what
}

// DevNetwork is a worktree's dev network (NetworkName=): "demo-feat-dev".
func DevNetwork(prefix, slug string) string {
	return prefix + "-" + slug + "-dev"
}

// ProxyNetwork is the project's proxy network (NetworkName=): "demo_proxy".
func ProxyNetwork(prefix string) string {
	return Shared(prefix, "proxy")
}

// ProxyNetworkUnit is the project's proxy network unit file: "demo-proxy.network".
func ProxyNetworkUnit(prefix string) string {
	return prefix + "-proxy.network"
}

// OrchestratorSocketUnit is the systemd user socket a project's orchestrator
// reaches railswitch over (D274): "railswitch-orchestrator-demo.socket".
func OrchestratorSocketUnit(prefix string) string {
	return "railswitch-orchestrator-" + prefix + ".socket"
}

// OrchestratorServiceUnit is the template systemd starts per connection to
// OrchestratorSocketUnit: "railswitch-orchestrator-demo@.service".
func OrchestratorServiceUnit(prefix string) string {
	return "railswitch-orchestrator-" + prefix + "@.service"
}

// GitHost is the host of a git URL: scheme://[user@]host[:port]/…, or the
// scp-like [user@]host:path; not ok for a local path.
func GitHost(repo string) (string, bool) {
	if strings.Contains(repo, "://") {
		u, err := url.Parse(repo)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		return strings.ToLower(u.Hostname()), true
	}
	i := strings.IndexByte(repo, ':')
	if i < 0 || strings.Contains(repo[:i], "/") {
		return "", false
	}
	h := repo[:i]
	if at := strings.LastIndexByte(h, '@'); at >= 0 {
		h = h[at+1:]
	}
	if h == "" {
		return "", false
	}
	return strings.ToLower(h), true
}
