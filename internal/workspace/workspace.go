// Package workspace finds a project's workspace and current worktree, writes
// its stack.lock, and is the single path that renders its units. It is used
// by internal/cli, lifecycle, worktree and doctor, and imports none of them.
package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jbigler/railswitch/internal/buildinfo"
	"github.com/jbigler/railswitch/internal/config"
	"github.com/jbigler/railswitch/internal/firewall"
	"github.com/jbigler/railswitch/internal/gitguard"
	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/podman"
	"github.com/jbigler/railswitch/internal/render"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/sys"
)

const (
	projectFile = "project.toml"
	lockFile    = "stack.lock"
)

// Workspace is a loaded project workspace.
type Workspace struct {
	Root    string
	Project *config.Project
	Catalog *pack.Catalog
	Stack   *pack.Stack
	Lock    *config.Lock
	Dirs    machine.Dirs
	Slug    string // current worktree, "" at the root
	// Pending are the packages whose content changed under an unchanged
	// ref and that run from the store's accepted copy (D97), sorted.
	Pending []pack.Ref

	overlay map[string][]byte // WithFile's files, by workspace-relative path (nil: removed)
}

// Root walks up from startDir (the working directory when empty) to the
// first directory holding project.toml.
func Root(startDir string) (string, error) {
	start, err := absDir(startDir)
	if err != nil {
		return "", err
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		fi, err := os.Stat(filepath.Join(dir, projectFile))
		if err == nil && fi.Mode().IsRegular() {
			return dir, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("no %s in %s or any parent directory (pass -C <workspace>)", projectFile, start)
		}
	}
}

func absDir(dir string) (string, error) {
	if dir == "" {
		return os.Getwd()
	}
	return filepath.Abs(dir)
}

// Load finds the workspace from startDir and loads it. The worktree is slug
// when set (-w), else the first path element of startDir below the root's
// worktrees/ folder.
// stack.lock must exist (an error wrapping config.ErrNoLock otherwise); it
// may be out of date (see CheckLock), so teardown and diagnosis still work.
// A package whose content changed under the ref stack.lock pins runs the
// store's copy of what the lock accepted (Pending).
func Load(ctx context.Context, startDir, slug string) (*Workspace, error) {
	return load(startDir, slug, nil, nil)
}

// LoadEdited is Load of the workspace at root, with cat (a LoadCatalog of
// root with edits in memory, Catalog.WithFile) as its catalog: the project
// as an edit of package edited would leave it, written nowhere. edited
// keeps its edited content; any other package runs what the lock accepted.
func LoadEdited(_ context.Context, root string, cat *pack.Catalog, edited pack.Ref) (*Workspace, error) {
	return load(root, "", cat, []pack.Ref{edited})
}

func load(startDir, slug string, cat *pack.Catalog, keep []pack.Ref) (*Workspace, error) {
	root, err := Root(startDir)
	if err != nil {
		return nil, err
	}
	if slug != "" {
		if s, err := naming.Sanitize(slug); err != nil || s != slug {
			return nil, fmt.Errorf("-w %q is not a worktree slug (lowercase letters, digits and -, at most %d chars)", slug, naming.SlugMaxLen)
		}
	} else {
		slug = slugAt(root, startDir)
	}
	p, err := loadProject(root)
	if err != nil {
		return nil, err
	}
	if cat == nil {
		if cat, err = LoadCatalog(root); err != nil {
			return nil, err
		}
	}
	lock, err := config.ReadLock(filepath.Join(root, lockFile))
	if err != nil {
		if errors.Is(err, config.ErrNoLock) {
			return nil, fmt.Errorf("%w: run railswitch lock", err)
		}
		return nil, err
	}
	dirs, err := machine.DefaultDirs()
	if err != nil {
		return nil, err
	}
	// The swap comes before Resolve: an update that no longer resolves
	// (or a local package broken in an editor) still runs what was accepted.
	cat, pending, _ := runAccepted(cat, p, lock, store(dirs), keep)
	st, err := cat.Resolve(p)
	if err != nil {
		return nil, err
	}
	return &Workspace{Root: root, Project: p, Catalog: cat, Stack: st, Lock: lock, Dirs: dirs, Slug: slug, Pending: pending}, nil
}

// slugAt is the worktree startDir is in: its first path element below
// root's worktrees/, or "" anywhere else or in a dir whose name is not a
// slug.
func slugAt(root, startDir string) string {
	start, err := absDir(startDir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(filepath.Join(root, naming.WorktreesDir), start)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if s, err := naming.Sanitize(first); err != nil || s != first {
		return ""
	}
	return first
}

func loadProject(root string) (*config.Project, error) {
	path := filepath.Join(root, projectFile)
	p, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// WithProject is w with project p in place of its own: p's stack, and a
// lock of that stack's packages that keeps w's image digests, in memory
// only, so p renders without writing stack.lock.
func (w *Workspace) WithProject(p *config.Project) (*Workspace, error) {
	st, err := w.Catalog.Resolve(p)
	if err != nil {
		return nil, err
	}
	want, err := lockEntries(st)
	if err != nil {
		return nil, err
	}
	l := *w.Lock
	l.Packs, l.Options, l.Agents, l.Tools, l.Base = want.Packs, want.Options, want.Agents, want.Tools, want.Base
	c := *w
	c.Project, c.Stack, c.Lock = p, st, &l
	return &c, nil
}

// WithFile is a copy of w whose renders read data at rel, a
// workspace-relative slash path (nil: rel is removed), in memory only.
func (w *Workspace) WithFile(rel string, data []byte) *Workspace {
	c := *w
	c.overlay = maps.Clone(w.overlay)
	if c.overlay == nil {
		c.overlay = map[string][]byte{}
	}
	c.overlay[rel] = data
	return &c
}

// Hash is the content hash of a project.toml: "sha256:<hex>".
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// lockEntries is the lock's package entries for st. Packs, options and
// tools are keyed by name, agents by ref string ("local:probe@1"), the agent
// base by baseKey; a workspace-local package's source is "local" (D43).
func lockEntries(st *pack.Stack) (*config.Lock, error) {
	l := &config.Lock{}
	for _, sp := range stackPackages(st) {
		e, err := sp.entry()
		if err != nil {
			return nil, err
		}
		table(l, sp.kind)[sp.key] = e
	}
	return l, nil
}

// stackPkg is one package of a resolved stack, as stack.lock keys it.
type stackPkg struct {
	kind, key string // pack.KindPack etc.; the lock table's key
	ref       pack.Ref
	files     fs.FS
	origin    *pack.LibraryOrigin // a library package's; nil otherwise
}

// lockKinds are stack.lock's package tables, in the order reviews list
// them.
var lockKinds = []string{pack.KindPack, pack.KindOption, pack.KindAgent, pack.KindTool, pack.KindBase}

// baseKey is the agent base image's key in [base] (D107).
const baseKey = "agent"

// refVersion is r's version as a lock entry writes it: "" for an
// unversioned tool or the agent base image.
func refVersion(r pack.Ref) string {
	if r.Version == 0 {
		return ""
	}
	return strconv.Itoa(r.Version)
}

// stackPackages are st's pack, options and agent packages, its tools and,
// with agents, the agent base image (D107), one per key.
func stackPackages(st *pack.Stack) []stackPkg {
	out := []stackPkg{{pack.KindPack, st.Pack.Name, st.PackRef, st.Pack.Files, st.Pack.Origin}}
	for _, ch := range st.Options {
		out = append(out, stackPkg{pack.KindOption, ch.Option.Name, ch.Ref, ch.Option.Files, ch.Option.Origin})
	}
	seen := map[string]bool{}
	for _, a := range st.Agents {
		if key := a.Ref.String(); !seen[key] {
			seen[key] = true
			out = append(out, stackPkg{pack.KindAgent, key, a.Ref, a.Agent.Files, a.Agent.Origin})
		}
	}
	for _, t := range st.Tools {
		out = append(out, stackPkg{pack.KindTool, t.Name, pack.Ref{Name: t.Name}, t.Files, nil})
	}
	if st.AgentBase != nil {
		out = append(out, stackPkg{pack.KindBase, baseKey, pack.AgentBaseRef, st.AgentBase, nil})
	}
	return out
}

// entry is sp's lock entry, its content hashed. A library package's
// records its library, commit and signer (D105).
func (sp stackPkg) entry() (config.LockEntry, error) {
	e := config.LockEntry{Version: refVersion(sp.ref), Source: "built in (railswitch " + buildinfo.Version + ")"}
	switch {
	case sp.ref.Local:
		e.Source = localSource
	case sp.ref.Library != "":
		e.Source = librarySource
		if o := sp.origin; o != nil {
			e.Source, e.Commit, e.Signer = librarySource+o.ID, o.Commit, o.Signer
		}
	}
	sum, err := pack.ContentHash(sp.files)
	if err != nil {
		return config.LockEntry{}, fmt.Errorf("%s %s: %w", sp.kind, sp.ref, err)
	}
	e.SHA256 = sum
	return e, nil
}

// table is l's table of kind, made when nil.
func table(l *config.Lock, kind string) map[string]config.LockEntry {
	t := map[string]*map[string]config.LockEntry{pack.KindPack: &l.Packs, pack.KindOption: &l.Options, pack.KindAgent: &l.Agents, pack.KindTool: &l.Tools, pack.KindBase: &l.Base}[kind]
	if *t == nil {
		*t = map[string]config.LockEntry{}
	}
	return *t
}

// Pins reports whether e locks ref r: its version and where it comes from
// (built in, local or a library). A library entry pins a library ref only
// when its library (by id) is the one r's alias names on this machine
// (libs): acme's redis@1 never pins evil:redis@1, nor acme:redis@1 once
// the alias acme names another library.
func Pins(e config.LockEntry, r pack.Ref, libs pack.Libraries) bool {
	if e.Version != refVersion(r) || sourceKind(e.Source) != refKind(r) {
		return false
	}
	id, ok := LibraryID(e)
	return !ok || id != "" && libs != nil && libs.Alias(id) == r.Library
}

// sameSource reports whether two lock sources name the same place: the
// same kind, and for library packages the same library. The built-in
// source text, which carries the railswitch version, is not compared.
func sameSource(a, b string) bool {
	return sourceKind(a) == sourceKind(b) && (sourceKind(a) != fromLibrary || a == b)
}

// localSource is a workspace-local package's lock source; librarySource
// prefixes a library package's, "library <id>".
const (
	localSource   = "local"
	librarySource = "library "
)

// Where a package comes from: sourceKind of a lock entry's source, refKind
// of a ref.
const (
	fromBuiltin = "built in"
	fromLocal   = "local"
	fromLibrary = "library"
)

func sourceKind(src string) string {
	switch {
	case src == localSource:
		return fromLocal
	case strings.HasPrefix(src, librarySource):
		return fromLibrary
	}
	return fromBuiltin
}

func refKind(r pack.Ref) string {
	switch {
	case r.Local:
		return fromLocal
	case r.Library != "":
		return fromLibrary
	}
	return fromBuiltin
}

// LibraryID is the library a lock entry's package comes from; ok is false
// for a built-in or local one.
func LibraryID(e config.LockEntry) (id string, ok bool) {
	return strings.CutPrefix(e.Source, librarySource)
}

// ErrStaleLock is wrapped by CheckLock's (and so Render's) error when
// stack.lock differs from the resolved stack.
var ErrStaleLock = errors.New("stack.lock is out of date")

// CheckLock refuses a stack.lock whose package entries differ from the
// resolved stack by version, content hash or where it comes from (a
// built-in, a local and a library copy of it are different packages, even
// byte for byte), or that lacks or has an extra one: the hash exists to
// stop unreviewed package content (docs/packs.md "Locking"). The built-in source
// text, which carries the railswitch version, is not compared.
func (w *Workspace) CheckLock() error {
	want, err := lockEntries(w.Stack)
	if err != nil {
		return err
	}
	have := w.Lock
	var stale []string
	// label names an entry in the error: [local:]name@version for packs and
	// options, the key itself for agents (already a ref string).
	// adopt: an entry the lock lacks is not stale. The nvim tool and the
	// agent base ran built in and unlocked before D107; until a lock write
	// adds them (as resolved) they run as resolved, so an upgrade never
	// stops up.
	cmp := func(have, want map[string]config.LockEntry, label func(string, config.LockEntry) string, adopt ...bool) {
		for _, name := range sortedKeys(want) {
			h, ok := have[name]
			x := want[name]
			if !ok && len(adopt) > 0 {
				continue
			}
			if !ok || h.Version != x.Version || h.SHA256 != x.SHA256 || !sameSource(h.Source, x.Source) {
				stale = append(stale, label(name, x))
			}
		}
		for _, name := range sortedKeys(have) {
			if _, ok := want[name]; !ok {
				stale = append(stale, label(name, have[name]))
			}
		}
	}
	versioned := func(name string, e config.LockEntry) string {
		switch sourceKind(e.Source) {
		case fromLocal:
			return config.LocalPrefix + name + "@" + e.Version
		case fromLibrary:
			return name + "@" + e.Version + " (" + strings.TrimSpace(e.Source) + ")"
		}
		return name + "@" + e.Version
	}
	cmp(have.Packs, want.Packs, versioned)
	cmp(have.Options, want.Options, versioned)
	cmp(have.Agents, want.Agents, func(key string, _ config.LockEntry) string { return key })
	cmp(have.Tools, want.Tools, func(key string, _ config.LockEntry) string { return "tool " + key }, true)
	cmp(have.Base, want.Base, func(string, config.LockEntry) string { return pack.AgentBaseRef.String() }, true)
	if len(stale) > 0 {
		return fmt.Errorf("%w for %s: %s", ErrStaleLock, strings.Join(stale, ", "), reviewHint)
	}
	return nil
}

// Model builds the project's render model from the registry: the project's
// subnet and every registered worktree of it. It sets w.Root to the
// registered workspace path, which Root may reach through a symlink.
func (w *Workspace) Model(reg *machine.Registry, host render.Host) (*render.Model, error) {
	prefix := w.Project.Project.Prefix
	pe, ok := reg.Project(prefix)
	if !ok {
		return nil, fmt.Errorf("project %s is not registered on this machine", prefix)
	}
	if !samePath(pe.Workspace, w.Root) {
		return nil, fmt.Errorf("project prefix %s is registered for workspace %s, not %s", prefix, pe.Workspace, w.Root)
	}
	// Reached through another path (a symlink): every rendered path, marker
	// and Apply target uses the registered one, so renders agree byte for byte.
	w.Root = filepath.Clean(pe.Workspace)
	var wts []render.Worktree
	for _, e := range reg.WorktreesOf(prefix) {
		dir := naming.WorktreeDir(w.Root, e.Slug)
		wts = append(wts, render.Worktree{Slug: e.Slug, ID: e.ID, Dir: dir, Branch: branchOf(dir), Share: e.Share})
	}
	gen, err := config.LoadGenerated(w.Root)
	if err != nil {
		return nil, err
	}
	cfg, err := machine.LoadConfig(w.Dirs)
	if err != nil {
		return nil, err
	}
	mounts, missing := machineMounts(cfg, prefix)
	host.Missing = missing
	shared := map[string]string{}
	for _, a := range w.Stack.Agents {
		if len(a.Agent.Config.Paths) == 0 {
			continue
		}
		if dir, own := render.AgentConfigDir(w.Root, w.Dirs.Config, a.Name, a.Agent.Name); !own {
			shared[a.Name] = dir
		}
	}
	return render.Build(render.Inputs{
		Workspace:     w.Root,
		Project:       w.Project,
		Stack:         w.Stack,
		Lock:          w.Lock,
		Machine:       pe,
		Worktrees:     wts,
		Generated:     gen,
		Host:          host,
		ConfigDir:     w.Dirs.Config,
		SharedConfigs: shared,
		Mounts:        mounts,
		LAN:           machineLAN(cfg, prefix),
		Overlay:       w.overlay,
	})
}

// GitGuard runs git-guard's check (D60) on the base worktree, with the
// project's other registered worktrees as the linked ones (none without a
// registry). A workspace reached through another path than the registered
// one (a symlink) is checked at the registered path, the one git recorded.
func (w *Workspace) GitGuard(ctx context.Context, r sys.Runner) ([]gitguard.Finding, error) {
	base, err := w.baseSlug()
	if err != nil {
		return nil, err
	}
	root := w.Root
	var linked []string
	switch reg, err := machine.Read(w.Dirs.Data); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		prefix := w.Project.Project.Prefix
		if pe, ok := reg.Project(prefix); ok && samePath(pe.Workspace, w.Root) {
			root = filepath.Clean(pe.Workspace)
		}
		for _, e := range reg.WorktreesOf(prefix) {
			if e.Slug != base {
				linked = append(linked, e.Slug)
			}
		}
	}
	return gitguard.Check(ctx, r, root, naming.WorktreeDir(root, base), linked)
}

// BaseDir is the base worktree's directory, <root>/worktrees/<sanitize(base_branch)>.
func (w *Workspace) BaseDir() (string, error) {
	base, err := w.baseSlug()
	if err != nil {
		return "", err
	}
	return naming.WorktreeDir(w.Root, base), nil
}

func (w *Workspace) baseSlug() (string, error) {
	b := w.Project.Project.BaseBranch
	slug, err := naming.Sanitize(b)
	if err != nil {
		return "", fmt.Errorf("[project] base_branch %q: %w", b, err)
	}
	return slug, nil
}

// machineLAN are cfg's [[lan]]s of project prefix (D196).
func machineLAN(cfg *machine.Config, prefix string) []render.MachineLAN {
	var out []render.MachineLAN
	for _, l := range cfg.LAN {
		if len(l.Projects) == 0 || slices.Contains(l.Projects, prefix) {
			out = append(out, render.MachineLAN{Service: l.Service, Host: l.Host})
		}
	}
	return out
}

// machineMounts are cfg's [[mount]]s of project prefix (D57), and which of
// their optional sources are missing now (render leaves those out; a
// missing non-optional source fails Preflight).
func machineMounts(cfg *machine.Config, prefix string) ([]render.MachineMount, map[string]bool) {
	var out []render.MachineMount
	var missing map[string]bool
	for i, m := range cfg.Mounts {
		if len(m.Projects) > 0 && !slices.Contains(m.Projects, prefix) {
			continue
		}
		out = append(out, render.MachineMount{Service: m.Service, Source: m.Source, Target: m.Target, RO: m.ReadOnly(), Relabel: m.Relabels(), Optional: m.Optional, Index: i})
		if m.Optional {
			if _, err := os.Stat(m.Source); err != nil {
				if missing == nil {
					missing = map[string]bool{}
				}
				missing[m.Source] = true
			}
		}
	}
	return out, missing
}

// samePath reports whether a and b name the same directory, through
// symlinks when both resolve.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// Render checks stack.lock (CheckLock), opens the registry, builds the
// Model, records the Model's port bases in the registry when they differ
// (SetPorts), merges every source into one render.Plan (the units and files
// of the Model, the firewall's files, the machine's proxy units) and Applies
// it; with check it writes nothing, and differing port bases are a change
// in the Diff. It is the only path that writes units. Without check it also
// writes the dashboard's unit; failing that is a Diff warning, not an error.
func (w *Workspace) Render(ctx context.Context, r sys.Runner, check bool) (*render.Diff, error) {
	if err := w.CheckLock(); err != nil {
		return nil, err
	}
	host, err := ReadHost(ctx, r)
	if err != nil {
		return nil, err
	}
	if host.NetworkDir, err = NetworkDir(ctx, r); err != nil {
		return nil, err
	}
	reg, err := machine.Open(w.Dirs.Data)
	if err != nil {
		return nil, err
	}
	defer reg.Close() // held through Apply: renders of the machine are serial
	m, err := w.Model(reg.Registry, host)
	if err != nil {
		return nil, err
	}
	prefix := w.Project.Project.Prefix
	pe, _ := reg.Project(prefix) // Model found it
	bases := m.PortBases()
	portsChanged := !maps.Equal(pe.Ports, bases)
	if portsChanged && !check {
		if err := reg.SetPorts(prefix, bases); err != nil {
			return nil, err
		}
		if err := reg.Save(); err != nil {
			return nil, err
		}
	}
	p, err := m.Plan()
	if err != nil {
		return nil, err
	}
	fw, err := firewall.Files(prefix, w.Root, host.NetworkDir, w.Stack, w.Project.Firewall)
	if err != nil {
		return nil, err
	}
	maps.Copy(p.Files, fw)
	maps.Copy(p.Units, machine.ProxyUnits(reg.Registry))
	d, err := render.Apply(p, w.Root, w.Dirs.Quadlet, prefix, check)
	if err == nil && !check {
		// A container whose unit render removed (a service no longer in
		// the stack, D28) keeps running, and holds its volume, until it
		// is stopped: stop it while systemd still has the unit loaded.
		var gone []string
		for _, n := range d.Removed {
			if base, ok := strings.CutSuffix(n, ".container"); ok {
				gone = append(gone, base+".service")
			}
		}
		if err := (podman.Systemd{R: r}).StopLoaded(ctx, gone...); err != nil {
			return d, fmt.Errorf("stop a removed unit: %w", err)
		}
		// Generated values still in mise.local.toml move to their own file
		// (D132): a mise-shimmed tool run in the workspace (gh stack)
		// refuses that file as untrusted.
		switch moved, kept, err := config.MigrateGenerated(w.Root); {
		case err != nil:
			d.Warnings = append(d.Warnings, "move the generated values to "+config.GeneratedFile+": "+err.Error())
		case moved && kept:
			d.Warnings = append(d.Warnings, "moved the generated values to "+config.GeneratedFile+"; "+config.LegacyGeneratedFile+" holds more than railswitch wrote, so it stays (railswitch no longer reads it)")
		}
		// Units of other projects written before D130 still wait for
		// network-online.target, and Traefik starts their proxy networks.
		// Only units of projects the registry (held) still has: a removed
		// project's files are being deleted outside the lock.
		older, warns := machine.AddNoNetworkWait(w.Dirs.Quadlet, func(line1 string) bool {
			pfx, isMachine, ok := render.UnitOwner(line1)
			if !ok {
				return false
			}
			_, registered := reg.Project(pfx)
			return isMachine || registered
		})
		for _, wn := range warns {
			d.Warnings = append(d.Warnings, "turn off the network wait: "+wn)
		}
		for _, n := range older {
			if !slices.Contains(d.Changed, n) && !slices.Contains(d.Added, n) {
				d.Changed = append(d.Changed, n)
			}
		}
		slices.Sort(d.Changed)
		// The dashboard is a convenience: its unit failing to be written
		// must not stop an up.
		if werr := writeDashboardUnit(w.Dirs); werr != nil {
			d.Warnings = append(d.Warnings, machine.DashboardService+": "+werr.Error())
		}
	}
	if err != nil || !portsChanged || !check {
		return d, err
	}
	d.Changed = append(d.Changed, "registry.toml")
	d.Text += "--- a/registry.toml\n+++ b/registry.toml\n-ports " + prefix + portList(pe.Ports) + "\n+ports " + prefix + portList(bases) + "\n"
	return d, nil
}

// executable is the running railswitch, symlinks resolved: the dashboard
// unit's ExecStart. Tests replace it.
var executable = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// writeDashboardUnit is render's: it rewrites the dashboard's unit
// (machine.WriteDashboardUnit) for the railswitch it already runs, so
// another copy that renders (a clone's build) never takes the dashboard
// over; only `railswitch dashboard` (WriteDashboardUnit) changes which one.
// With no unit yet, or one whose railswitch is gone, it is this one. `up`
// restarts a running dashboard whose unit file is newer than its start.
func writeDashboardUnit(d machine.Dirs) error {
	exe, err := machine.DashboardUnitExe(d)
	if err != nil {
		return err
	}
	if !keepableExe(exe) {
		if exe, err = executable(); err != nil {
			return fmt.Errorf("the dashboard unit needs railswitch's path: %w", err)
		}
	}
	_, err = machine.WriteDashboardUnit(d, exe)
	return err
}

// keepableExe reports whether render may keep exe as the dashboard's
// railswitch: an absolute path to a regular, executable file this user
// owns that no one else can write. Anything else (a file another user put
// at a path a removed build had, say) gets this railswitch instead.
func keepableExe(exe string) bool {
	if !filepath.IsAbs(exe) {
		return false
	}
	fi, err := os.Stat(exe)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o100 == 0 || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// WriteDashboardUnit writes the dashboard's unit for this railswitch;
// changed says the file changed (systemd then needs a daemon-reload).
func WriteDashboardUnit(d machine.Dirs) (changed bool, err error) {
	exe, err := executable()
	if err != nil {
		return false, fmt.Errorf("the dashboard unit needs railswitch's path: %w", err)
	}
	return machine.WriteDashboardUnit(d, exe)
}

// WriteOrchestratorUnits writes the units behind the orchestrator's socket
// (machine.OrchestratorUnits) for this railswitch; container is the unit
// they stop with. changed as for WriteDashboardUnit.
func (w *Workspace) WriteOrchestratorUnits(runtime, container string) (changed bool, err error) {
	exe, err := executable()
	if err != nil {
		return false, fmt.Errorf("the orchestrator's socket needs railswitch's path: %w", err)
	}
	return machine.WriteUserUnits(w.Dirs, machine.OrchestratorUnits(w.Project.Project.Prefix, w.Root, exe, runtime, container))
}

// portList is " name=base" for each port, sorted by name.
func portList(ports map[string]int) string {
	var b strings.Builder
	for _, name := range sortedKeys(ports) {
		fmt.Fprintf(&b, " %s=%d", name, ports[name])
	}
	return b.String()
}

// NetworkDir is rootless podman's netavark network config dir,
// <GraphRoot>/networks, where the firewall hook reads each network's subnets.
func NetworkDir(ctx context.Context, r sys.Runner) (string, error) {
	g, err := podman.Podman{R: r}.GraphRoot(ctx)
	if err != nil {
		return "", fmt.Errorf("podman info (the firewall hook needs the graph root): %w", err)
	}
	if g == "" {
		return "", errors.New("podman info reported no graph root (the firewall hook reads <graph root>/networks)")
	}
	return filepath.Join(g, "networks"), nil
}

// LocalHost is what render needs from the host without running anything:
// CPU count and $HOME, no git identity.
func LocalHost() render.Host {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(run) { // as systemd sets it for the user's units
		run = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return render.Host{CPUs: runtime.NumCPU(), Home: os.Getenv("HOME"), RuntimeDir: run}
}

// ReadHost reads what render needs from the host: LocalHost and the host
// git identity (`git config --global user.name/user.email`; unset or no
// git = "").
func ReadHost(ctx context.Context, r sys.Runner) (render.Host, error) {
	h := LocalHost()
	for _, f := range []struct {
		key string
		dst *string
	}{{"user.name", &h.GitName}, {"user.email", &h.GitEmail}} {
		res, err := r.Run(ctx, sys.Cmd{Name: "git", Args: []string{"config", "--global", f.key}})
		if err != nil {
			if ctx.Err() != nil {
				return render.Host{}, ctx.Err()
			}
			continue
		}
		*f.dst = strings.TrimSpace(string(res.Stdout))
	}
	h.DNSFilter = HasDNSFilter(ctx, r, DNSFilterDirs)
	return h, nil
}

// DNSFilterDirs are where a load looks for the DNS filter's dnsmasq: the
// hook's PATH. Tests whose fake runner counts calls empty it, so the
// host's dnsmasq doesn't add one.
var DNSFilterDirs = render.HookPathDirs

// HasDNSFilter reports whether the first dnsmasq in dirs (the hook's PATH,
// render.HookPathDirs) was built with nftset, which the DNS filter needs
// (D182).
func HasDNSFilter(ctx context.Context, r sys.Runner, dirs []string) bool {
	for _, d := range dirs {
		p := filepath.Join(d, "dnsmasq")
		if _, err := os.Stat(p); err != nil {
			continue
		}
		res, err := r.Run(ctx, sys.Cmd{Name: p, Args: []string{"--version"}, Timeout: 5 * time.Second})
		return err == nil && slices.Contains(strings.Fields(string(res.Stdout)), "nftset")
	}
	return false
}

// branchOf is the branch checked out in worktree dir, read from its git
// files (a worktree's files are hostile: safefile only); "" when detached or
// unreadable.
func branchOf(dir string) string {
	head, _ := readHead(dir)
	branch, ok := strings.CutPrefix(head, "ref: refs/heads/")
	if !ok || strings.ContainsAny(branch, "\r\n\x00") {
		return ""
	}
	return branch
}

// readHead is worktree dir's HEAD, trimmed, and its git dir: .git, or where
// a linked worktree's .git file points; "" when unreadable.
func readHead(dir string) (head, gitDir string) {
	gitDir = filepath.Join(dir, ".git")
	if data, err := safefile.Read(gitDir, safefile.Limit); err == nil {
		// A linked worktree: .git is a file "gitdir: <path>".
		gd, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !ok {
			return "", ""
		}
		if !filepath.IsAbs(gd) {
			gd = filepath.Join(dir, gd)
		}
		gitDir = gd
	}
	data, err := safefile.Read(filepath.Join(gitDir, "HEAD"), safefile.Limit)
	if err != nil {
		return "", ""
	}
	return strings.TrimSpace(string(data)), gitDir
}

// HeadCommit is the commit checked out in worktree dir, read from its git
// files as branchOf reads the branch, running no git: a detached HEAD, else
// its branch's loose ref, else its line in packed-refs, both in the common
// dir. "" when unreadable (a reftable repo too). A container can write
// these files: the commit says what was checked out, it proves nothing.
func HeadCommit(dir string) string {
	head, gd := readHead(dir)
	if isCommit(head) {
		return head
	}
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/heads/") {
		return ""
	}
	common := gd
	if data, err := safefile.Read(filepath.Join(gd, "commondir"), safefile.Limit); err == nil {
		common = strings.TrimSpace(string(data))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gd, common)
		}
	}
	return RefCommit(common, ref)
}

// RefCommit is the commit ref (refs/heads/… or refs/remotes/…) names in
// the repository whose common dir is common, read as HeadCommit reads a
// branch, running no git: its loose ref, else its line in packed-refs. ""
// when unreadable, not a commit name, or ref is not a plain ref path.
func RefCommit(common, ref string) string {
	if !(strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/")) ||
		strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") ||
		strings.ContainsAny(ref, "\r\n\x00\\") {
		return ""
	}
	if data, err := safefile.Read(filepath.Join(common, filepath.FromSlash(ref)), safefile.Limit); err == nil {
		if c := strings.TrimSpace(string(data)); isCommit(c) {
			return c
		}
		return ""
	}
	data, err := safefile.Read(filepath.Join(common, "packed-refs"), packedRefsMax)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		if c, r, ok := strings.Cut(strings.TrimSpace(line), " "); ok && r == ref && isCommit(c) {
			return c
		}
	}
	return ""
}

// packedRefsMax caps the packed-refs HeadCommit reads.
const packedRefsMax = 64 << 20

// isCommit: s is a full SHA-1 or SHA-256 object name.
func isCommit(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
