// Package agentconfig compares an agent's own configuration in a worktree
// with the saved worktree agent config, item by item, and saves the items
// the user picked (D135, D284, D286). What an agent package's [config] lists
// says what the items are: this package knows nothing of any agent's files.
package agentconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/textdiff"
)

// Limits on a config: it is a setup, not data. maxDiff bounds one item's
// shown difference, maxText and maxLines what of each side is compared for
// it: the time a diff takes grows with the square of the lines.
const (
	maxFiles = 20000
	maxBytes = 256 << 20
	maxJSON  = 4 << 20
	maxDiff  = 64 << 10
	maxText  = 256 << 10
	maxLines = 5000
)

// Config is a config's items by ID, read from a folder only we write:
//
//	<path>              a file
//	<path>/<name>       an entry of a listed directory, whole
//	<path>#<key>[/<key>] a key of a JSON file ("~" and "/" escaped as in a
//	                    JSON pointer, so no two keys share an ID)
type Config struct {
	Skipped []string // paths of the home left out: symlinks and special files

	dir   string
	rules pack.AgentConfig
	items map[string]item
	rest  map[string]map[string]any // the JSON files' keys that rules doesn't list
	// linked are the items of rules.Shared that a home has from the saved
	// config: no change, whatever that one holds by now.
	linked map[string]bool
}

type item struct {
	path  string   // the file or directory, relative to dir
	keys  []string // a JSON file's key; nil: the file or directory itself
	value any      // that key's value
	hash  string
	exec  bool     // it holds a file its owner may execute
	files []string // the folders it names (rules.Folders), relative to dir, saved ones as saved: they belong to it
}

// Change is an item that differs from the saved config.
type Change struct {
	ID     string `json:"id"`
	Change string `json:"change"` // added, changed or removed
	Runs   bool   `json:"runs"`   // it runs commands, or can
	Newer  bool   `json:"newer"`  // the saved one changed since the agent took it
	// Pick: saving all changes takes it. Not when the home lacks a saved
	// item that it may never have had, or that is one every worktree reads.
	Pick bool   `json:"pick"`
	Diff string `json:"diff"` // from the saved one; hostile until Printable

	from, to string
}

// Copy copies the config rules list out of an agent's home, which is
// hostile, into the empty folder dir, and reads it there: what is listed,
// hashed and saved is one and the same copy.
func Copy(home, dir string, rules pack.AgentConfig) (*Config, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	c := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
	cp := func(p string) error {
		if err := c.CopyIn(root, p, out); err != nil {
			return fmt.Errorf("copy %s: %w", p, err)
		}
		return nil
	}
	for _, p := range rules.Paths {
		ents, err := entries(root, p)
		if err != nil {
			return nil, err
		}
		if ents == nil { // a file, or nothing
			ents = []string{""}
		}
		for _, e := range ents { // each by itself, as it is saved: no link from one to another
			if err := cp(path.Join(p, e)); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range rules.Folders {
		names, err := recorded(out, r)
		if err != nil {
			return nil, err
		}
		if err := copyFolders(c, root, out, r, slices.DeleteFunc(names, func(p string) bool { return !ownFolder(root, r, p) })); err != nil {
			return nil, err
		}
	}
	cfg, err := Read(dir, rules)
	if err != nil {
		return nil, err
	}
	if cfg.linked, err = links(root, rules); err != nil {
		return nil, err
	}
	for id, it := range cfg.items { // a plugin whose files aren't its own, or aren't there, is nothing to save
		if cfg.bare(it) {
			cfg.linked[id] = true
		}
	}
	for _, p := range c.Skipped {
		if !cfg.linked[p] {
			cfg.Skipped = append(cfg.Skipped, p)
		}
	}
	return cfg, nil
}

// bare reports whether it names folders and c has none of them.
func (c *Config) bare(it item) bool {
	return len(it.files) > 0 && !slices.ContainsFunc(it.files, func(p string) bool {
		_, err := os.Lstat(filepath.Join(c.dir, filepath.FromSlash(p)))
		return err == nil
	})
}

// entries are the names in directory p of root, nil when p is none.
func entries(root *os.Root, p string) ([]string, error) {
	if fi, err := root.Lstat(p); err != nil || !fi.IsDir() {
		return nil, nil
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(maxFiles)
	if errors.Is(err, io.EOF) { // an empty one
		return []string{}, nil
	}
	return names, err
}

// copyFolders copies what is saved of a home's folders names of r to where
// the saved config dst has them.
func copyFolders(c *safefile.TreeCopy, home, dst *os.Root, r pack.ConfigFolder, names []string) error {
	if len(names) == 0 {
		return nil
	}
	from, err := home.OpenRoot(r.Under)
	if err != nil {
		return err
	}
	defer from.Close()
	if err := dst.MkdirAll(r.Saved, 0o755); err != nil {
		return err
	}
	to, err := dst.OpenRoot(r.Saved)
	if err != nil {
		return err
	}
	defer to.Close()
	defer func(n int) {
		for i := n; i < len(c.Skipped); i++ {
			c.Skipped[i] = path.Join(r.Under, c.Skipped[i])
		}
	}(len(c.Skipped))
	for _, p := range names {
		if err := c.CopyIn(from, held(from, r, p), to); err != nil {
			return fmt.Errorf("copy %s: %w", path.Join(r.Under, p), err)
		}
		for _, s := range r.State {
			if err := to.RemoveAll(path.Join(p, s)); err != nil {
				return err
			}
		}
	}
	return nil
}

// recorded are the folders that r's file in root names, below r.Under; one
// inside another isn't named by itself.
func recorded(root *os.Root, r pack.ConfigFolder) ([]string, error) {
	v, err := readObject(root, r.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := named(r, v)
	return slices.DeleteFunc(names, func(p string) bool { return inside(p, names) }), nil
}

// inside reports whether p is in one of the folders.
func inside(p string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(p, f+"/") })
}

// readObject reads the JSON object in file p of root.
func readObject(root *os.Root, p string) (map[string]any, error) {
	data, err := safefile.ReadIn(root, p, maxJSON)
	if err != nil {
		return nil, err
	}
	var top map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&top); err != nil {
		return nil, fmt.Errorf("%s is not a JSON object: %w", p, err)
	}
	return top, nil
}

// named are the folders below r.Under that r.Key names anywhere in v,
// relative to it.
func named(r pack.ConfigFolder, v any) []string {
	var out []string
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			out = append(out, named(r, e)...)
		}
	case map[string]any:
		for k, e := range v {
			if s, ok := e.(string); ok && k == r.Key {
				if p, in := strings.CutPrefix(s, pack.AgentHome+"/"+r.Under+"/"); in && fs.ValidPath(p) {
					out = append(out, p)
				}
				continue
			}
			out = append(out, named(r, e)...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ownFolder reports whether the home's folder p of r is its own, not one
// the entrypoint put there from the saved config.
func ownFolder(home *os.Root, r pack.ConfigFolder, p string) bool {
	p = path.Join(r.Under, p)
	fi, err := home.Lstat(p)
	switch {
	case err != nil, fi.Mode()&fs.ModeSymlink != 0:
		return false
	case r.Only == "", !fi.IsDir():
		return true
	}
	_, err = home.Lstat(path.Join(p, pack.AgentFolderSaved))
	return errors.Is(err, fs.ErrNotExist)
}

// held is what is saved of folder p in root.
func held(root *os.Root, r pack.ConfigFolder, p string) string {
	if fi, err := root.Lstat(p); r.Only == "" || err == nil && fi.Mode().IsRegular() {
		return p
	}
	return path.Join(p, r.Only)
}

// links are the entries of rules.Shared's directories in home that link to
// the same entry of the saved config, by what the link says: it is never
// followed.
func links(home *os.Root, rules pack.AgentConfig) (map[string]bool, error) {
	out := map[string]bool{}
	for _, p := range rules.Shared {
		names, err := entries(home, p)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			id := path.Join(p, n)
			if to, err := home.Readlink(id); err == nil && to == path.Join(pack.AgentDefaultMount, id) {
				out[id] = true
			}
		}
	}
	return out, nil
}

// shared reports whether id is an item of rules.Shared.
func shared(rules pack.AgentConfig, id string) bool {
	return slices.ContainsFunc(rules.Shared, func(p string) bool {
		return strings.HasPrefix(id, p+"/") || strings.HasPrefix(id, p+"#")
	})
}

// Start brings base, what an agent started from, up to date for a new start
// of its container: of the shared items it gets the saved ones, except
// where home has its own. tmp is an empty folder.
func Start(home, tmp string, saved *Config, base map[string]string) error {
	have, err := Copy(home, tmp, saved.rules)
	if err != nil {
		return err
	}
	own := func(id string) bool {
		it, ok := have.items[id]
		if !ok || have.linked[id] || it.hash == saved.items[id].hash || saved.bare(saved.items[id]) {
			return false // saved without its files, before D296: the home's are what is new
		}
		// A key that nobody changed here takes the saved value. Files that
		// are the home's stay.
		return it.keys == nil || len(it.files) > 0 || it.hash != base[id]
	}
	ids := slices.Collect(maps.Keys(base))
	for id := range saved.items {
		if _, ok := base[id]; !ok {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if !shared(saved.rules, id) || own(id) {
			continue
		}
		if it, ok := saved.items[id]; ok {
			base[id] = it.hash
		} else {
			delete(base, id)
		}
	}
	return nil
}

// Lacks are the volumes (rules.Folders' Was) that may hold folders which
// the records in from name, and which neither home nor the saved config has.
// from is home, or saved for a home that takes that one's records.
func Lacks(home, saved, from string, rules pack.AgentConfig) ([]string, error) {
	var out []string
	for _, r := range rules.Folders {
		names, err := lacks(home, saved, from, r)
		if err != nil {
			return nil, err
		}
		if len(names) > 0 {
			out = append(out, r.Was)
		}
	}
	return out, nil
}

func lacks(home, saved, from string, r pack.ConfigFolder) ([]string, error) {
	records, err := os.OpenRoot(from)
	if errors.Is(err, fs.ErrNotExist) || r.Was == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer records.Close()
	names, err := recorded(records, r)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return slices.DeleteFunc(names, func(p string) bool {
		_, err := root.Lstat(path.Join(r.Under, p))
		if err != nil {
			_, err = os.Lstat(filepath.Join(saved, filepath.FromSlash(r.Saved), filepath.FromSlash(p)))
		}
		return err == nil
	}), nil
}

// Adopt copies the folders that Lacks finds into home, out of the volumes
// that held them before D296, as its own: each complete or not at all. The
// saved config gets none: every agent of the project could write there, and
// what other worktrees read is what the user saved from a list. volume is
// the path of one by its name, "" when there is none.
func Adopt(home, saved, from string, rules pack.AgentConfig, volume func(name string) (string, error)) error {
	c := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
	for _, r := range rules.Folders {
		names, err := lacks(home, saved, from, r)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			continue
		}
		vol, err := volume(r.Was)
		if err != nil {
			return err
		}
		if vol == "" {
			continue
		}
		if err := adopt(home, vol, r, names, c); err != nil {
			return fmt.Errorf("%s out of volume %s: %w", r.Under, r.Was, err)
		}
	}
	return nil
}

func adopt(home, vol string, r pack.ConfigFolder, names []string, c *safefile.TreeCopy) error {
	src, err := os.OpenRoot(vol)
	if err != nil {
		return err
	}
	defer src.Close()
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(r.Under, 0o755); err != nil {
		return err
	}
	dst, err := root.OpenRoot(r.Under)
	if err != nil {
		return err
	}
	defer dst.Close()
	const part = ".railswitch-new"
	for _, p := range names {
		if _, err := src.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue // it was gone already
		}
		if err := dst.RemoveAll(part); err != nil {
			return err
		}
		if err := dst.Mkdir(part, 0o755); err != nil {
			return err
		}
		tmp, err := dst.OpenRoot(part)
		if err != nil {
			return err
		}
		err = c.CopyIn(src, p, tmp)
		tmp.Close()
		if err == nil {
			err = dst.MkdirAll(path.Dir(p), 0o755)
		}
		if err == nil {
			err = dst.Rename(path.Join(part, p), p)
		}
		if err := errors.Join(err, dst.RemoveAll(part)); err != nil {
			return err
		}
	}
	return nil
}

// Read is the config in dir, a folder only railswitch writes; an absent one
// has no items.
func Read(dir string, rules pack.AgentConfig) (*Config, error) {
	c := &Config{dir: dir, rules: rules, items: map[string]item{}, rest: map[string]map[string]any{}}
	for _, p := range rules.Paths {
		fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return nil, err
		case fi.IsDir():
			err = c.readDir(p)
		case strings.HasSuffix(p, ".json"):
			err = c.readJSON(p)
		default:
			err = c.readFile(p)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, id := range rules.Own {
		delete(c.items, id)
	}
	return c, nil
}

func (c *Config) readDir(p string) error {
	ents, err := os.ReadDir(filepath.Join(c.dir, filepath.FromSlash(p)))
	if err != nil {
		return err
	}
	for _, e := range ents {
		it := item{path: path.Join(p, e.Name())}
		if it.hash, it.exec, err = c.sum(it.path); err != nil {
			return err
		}
		c.items[it.path] = it
	}
	return nil
}

// sum is a hash of the files at p, and whether one of them runs.
func (c *Config) sum(p string) (string, bool, error) {
	h, exec := sha256.New(), false
	err := c.walk(p, func(rel string, mode fs.FileMode, data []byte) {
		runs := mode.IsRegular() && mode&0o100 != 0
		kind := strconv.FormatBool(runs)
		if !mode.IsRegular() {
			kind = "link"
		}
		exec = exec || runs
		fmt.Fprintf(h, "%q %s %d\n", rel, kind, len(data))
		h.Write(data)
	})
	return hex.EncodeToString(h.Sum(nil)), exec, err
}

// walk calls fn for each file of the item at p, by name order; rel is
// relative to p ("." for a file itself). A symlink's data is its target.
func (c *Config) walk(p string, fn func(rel string, mode fs.FileMode, data []byte)) error {
	root := filepath.Join(c.dir, filepath.FromSlash(p))
	return filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if fi.Mode()&fs.ModeSymlink != 0 && f != root { // a copy holds none that leads out of the item
			var to string
			to, err = os.Readlink(f)
			data = []byte(to)
		} else {
			data, err = safefile.Read(f, maxBytes)
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), fi.Mode(), data)
		return nil
	})
}

// readFile reads a text file. The lines railswitch keeps there itself don't
// count, but stay in what is saved: a package may tell by them that the
// file is the user's.
func (c *Config) readFile(p string) error {
	data, err := safefile.Read(filepath.Join(c.dir, filepath.FromSlash(p)), maxBytes)
	if err != nil {
		return err
	}
	if text := c.ownText(string(data)); text != "" {
		c.items[p] = item{path: p, hash: hash([]byte(text))}
	}
	return nil
}

func (c *Config) ownText(s string) string {
	var out []string
	for line := range strings.Lines(s) {
		if !slices.Contains(c.rules.Own, strings.TrimRight(line, "\r\n")) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// readJSON reads the keys of a JSON file that count as config: those the
// package lists for it (rules.Keys), or each one.
func (c *Config) readJSON(p string) error {
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	top, err := readObject(root, p)
	if err != nil {
		return err
	}
	keys, listed := c.rules.Keys[p]
	c.rest[p] = map[string]any{}
	for k, v := range top {
		obj, isObj := v.(map[string]any)
		switch {
		case isObj && slices.Contains(keys, k+".*"):
			for sub, v := range obj {
				if err := c.addKey(root, p, v, k, sub); err != nil {
					return err
				}
			}
		case !listed, slices.Contains(keys, k), slices.Contains(keys, k+".*"), slices.Contains(keys, "*"):
			if err := c.addKey(root, p, v, k); err != nil {
				return err
			}
		default:
			c.rest[p][k] = v
		}
	}
	return nil
}

func (c *Config) addKey(root *os.Root, p string, v any, keys ...string) error {
	v, keep := c.strip(v)
	if !keep {
		return nil
	}
	data, err := json.Marshal(c.timeless(v))
	if err != nil {
		return err
	}
	it := item{path: p, keys: keys, value: v}
	for _, r := range c.rules.Folders {
		if r.File != p {
			continue
		}
		for _, f := range named(r, v) {
			f = held(root, r, path.Join(r.Saved, f))
			it.files = append(it.files, f)
			sum := "-"
			if _, err := root.Lstat(f); err == nil {
				var exec bool
				if sum, exec, err = c.sum(f); err != nil {
					return err
				}
				it.exec = it.exec || exec
			}
			data = fmt.Appendf(data, "\n%q %s", f, sum)
		}
	}
	it.hash = hash(data)
	c.items[keyID(p, keys)] = it
	return nil
}

// timeless is v without its rules.Times keys. What isn't a time stays:
// nothing else can hide there.
func (c *Config) timeless(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = c.timeless(e)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, e := range v {
			if s, ok := e.(string); ok && slices.Contains(c.rules.Times, k) {
				if _, err := time.Parse(time.RFC3339, s); err == nil {
					continue
				}
			}
			out[k] = c.timeless(e)
		}
		return out
	}
	return v
}

func keyID(p string, keys []string) string {
	esc := make([]string, len(keys))
	for i, k := range keys {
		esc[i] = strings.NewReplacer("~", "~0", "/", "~1").Replace(k)
	}
	return p + "#" + strings.Join(esc, "/")
}

// strip is v without what railswitch puts there itself (rules.Own): an
// object with such a value goes whole, and so does a list left empty.
// Stripped values are never saved either, so nothing hides behind them.
func (c *Config) strip(v any) (any, bool) {
	switch v := v.(type) {
	case string:
		return v, !slices.Contains(c.rules.Own, v)
	case []any:
		out := []any{}
		for _, e := range v {
			if e, keep := c.strip(e); keep {
				out = append(out, e)
			}
		}
		return out, len(out) > 0 || len(v) == 0
	case map[string]any:
		out := map[string]any{}
		for k, e := range v {
			e, keep := c.strip(e)
			if !keep {
				return nil, false
			}
			out[k] = e
		}
		return out, true
	}
	return v, true
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Hashes is each item's hash, by ID: what an agent started from, when it
// takes this config.
func (c *Config) Hashes() map[string]string {
	out := map[string]string{}
	for id, it := range c.items {
		out[id] = it.hash
	}
	return out
}

// Changes is what the user changed in home against saved, by ID. base is
// what the agent started from (Hashes of the config it took); nil when
// nothing recorded it: then every difference is listed. A wrong base can
// list too much or miss a Newer; what is saved is always what was listed.
func Changes(home, saved *Config, base map[string]string) ([]Change, error) {
	ids := slices.Collect(maps.Keys(home.items))
	for id := range saved.items {
		if _, ok := home.items[id]; !ok {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := []Change{}
	for _, id := range ids {
		if home.linked[id] {
			continue
		}
		h, s := home.items[id], saved.items[id]
		if h.hash == s.hash || base != nil && h.hash == base[id] {
			continue // the same, or changed in the saved one only
		}
		ch := Change{ID: id, Change: "changed", Pick: true, Newer: base != nil && s.hash != base[id], from: s.hash, to: h.hash}
		switch {
		case s.hash == "":
			ch.Change = "added"
		case h.hash == "":
			ch.Change, ch.Pick = "removed", base != nil && !shared(home.rules, id)
		}
		ch.Runs = h.exec || slices.ContainsFunc(home.rules.Runs, func(r string) bool {
			return id == r || strings.HasPrefix(id, r+"/") || strings.HasPrefix(id, r+"#")
		})
		a, err := saved.text(id)
		if err != nil {
			return nil, err
		}
		b, err := home.text(id)
		if err != nil {
			return nil, err
		}
		a, cutA := clip(a)
		b, cutB := clip(b)
		ch.Diff = textdiff.Unified("saved", "unsaved", safefile.Spelled(a), safefile.Spelled(b))
		if len(ch.Diff) > maxDiff {
			ch.Diff, cutA = strings.ToValidUTF8(ch.Diff[:maxDiff], ""), true
		}
		if cutA || cutB {
			ch.Diff += "\n… (there is more than shown here)\n"
		}
		out = append(out, ch)
	}
	return out, nil
}

// clip is the start of s that a difference is made of, and whether that
// isn't all of it.
func clip(s string) (string, bool) {
	n, lines := 0, 0
	for line := range strings.Lines(s) {
		if lines++; lines > maxLines || n+len(line) > maxText {
			return s[:n], true
		}
		n += len(line)
	}
	return s, false
}

// text is item id as its difference shows it; "" when c lacks it.
func (c *Config) text(id string) (string, error) {
	it, ok := c.items[id]
	if !ok {
		return "", nil
	}
	var b strings.Builder
	if it.keys == nil {
		err := c.show(&b, it.path, "")
		return b.String(), err
	}
	data, err := encode(it.value)
	b.Write(data)
	for _, f := range it.files {
		if _, serr := os.Lstat(filepath.Join(c.dir, filepath.FromSlash(f))); err == nil && serr == nil {
			err = c.show(&b, f, f+"/")
		}
	}
	return b.String(), err
}

// show writes the files at p to b, each under its name after prefix.
func (c *Config) show(b *strings.Builder, p, prefix string) error {
	return c.walk(p, func(rel string, mode fs.FileMode, data []byte) {
		if rel != "." || prefix != "" {
			fmt.Fprintf(b, "── %s", prefix+rel)
			if !mode.IsRegular() {
				fmt.Fprintf(b, " (a link to %s)\n", data)
				return
			}
			if mode&0o100 != 0 {
				b.WriteString(" (runs)")
			}
			b.WriteString("\n")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			fmt.Fprintf(b, "(not text: %d bytes, sha256 %s)\n", len(data), hash(data))
			return
		}
		b.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			b.WriteString("\n")
		}
	})
}

// Hash identifies changes, contents included: saving takes the hash of the
// list the user saw.
func Hash(changes []Change) string {
	h := sha256.New()
	for _, c := range changes {
		fmt.Fprintf(h, "%q %s %s %t\n", c.ID, c.from, c.to, c.Newer)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Merge writes into the empty folder dir the saved config with home's items
// ids in place of its own (an item home lacks goes). With rest, what
// rules doesn't list of the saved one stays: another project may have
// accepted a newer version of the package, which lists more. Without, it
// goes: a config from before D286 holds the agent's state too.
func Merge(home, saved *Config, ids []string, dir string, rest bool) error {
	files := map[string]map[string]any{}
	if rest {
		if err := saved.copyRest(dir); err != nil {
			return err
		}
		for p, keys := range saved.rest {
			if len(keys) > 0 {
				files[p] = keys
			}
		}
	}
	from := map[string]*Config{}
	for id := range saved.items {
		from[id] = saved
	}
	for _, id := range ids {
		delete(from, id)
		if _, ok := home.items[id]; ok {
			from[id] = home
		}
	}
	var copied []string
	order := slices.Sorted(slices.Values(ids)) // the picked first: a folder two items name is as listed
	for _, id := range slices.Sorted(maps.Keys(from)) {
		if !slices.Contains(ids, id) {
			order = append(order, id)
		}
	}
	for _, id := range order {
		c := from[id]
		if c == nil {
			continue // removed
		}
		it := c.items[id]
		if it.keys == nil {
			if err := keep(c.dir, it.path, dir); err != nil {
				return err
			}
			continue
		}
		m := files[it.path]
		if m == nil {
			m = map[string]any{}
			files[it.path] = m
		}
		if len(it.keys) == 2 {
			sub, _ := m[it.keys[0]].(map[string]any)
			if sub == nil {
				sub = map[string]any{}
				m[it.keys[0]] = sub
			}
			m = sub
		}
		m[it.keys[len(it.keys)-1]] = it.value
		for _, p := range it.files {
			src := c.dir
			if _, err := os.Lstat(filepath.Join(src, filepath.FromSlash(p))); err != nil {
				src = saved.dir // a home's item can name one it only reads
			}
			if slices.Contains(copied, p) || inside(p, copied) {
				continue
			}
			copied = append(copied, p)
			if err := keep(src, p, dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	for p, m := range files {
		data, err := encode(m)
		if err != nil {
			return err
		}
		f := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Due are the items an agent takes from the saved config at its start: those
// that differ and that nobody changed in its home since it took them, by
// base, which becomes what it has then.
func Due(home, saved *Config, base map[string]string) []string {
	all := map[string]bool{}
	for _, m := range []map[string]string{home.Hashes(), saved.Hashes(), base} {
		for id := range m {
			all[id] = true
		}
	}
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(all)) {
		h, s := home.items[id].hash, saved.items[id].hash
		if h != s {
			if h != base[id] {
				continue
			}
			ids = append(ids, id)
		}
		if base[id] = s; s == "" {
			delete(base, id)
		}
	}
	return ids
}

// Put replaces the items ids of have in dir, the folder it was copied from,
// with those of from, and removes there what from lacks. The rest of dir,
// which can be an agent's home and so hostile, stays as it is. It knows no
// rules.Folders.
func Put(dir *os.Root, have, from *Config, ids []string) error {
	src, err := os.OpenRoot(from.dir)
	if err != nil {
		return err
	}
	defer src.Close()
	const part = ".railswitch-new" // each file is whole before it takes the old one's place
	defer dir.RemoveAll(part)
	put := func(p string, write func(tmp *os.Root) error) error {
		if err := errors.Join(dir.RemoveAll(part), dir.MkdirAll(path.Join(part, path.Dir(p)), 0o755), dir.MkdirAll(path.Dir(p), 0o755)); err != nil {
			return err
		}
		tmp, err := dir.OpenRoot(part)
		if err != nil {
			return err
		}
		defer tmp.Close()
		if err := write(tmp); err != nil {
			return err
		}
		if err := dir.RemoveAll(p); err != nil {
			return err
		}
		return dir.Rename(path.Join(part, p), p)
	}
	t := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
	files := map[string]map[string]any{}
	for _, id := range ids {
		it, ok := from.items[id]
		if !ok {
			if it = have.items[id]; it.path == "" {
				continue
			}
		}
		switch {
		case it.keys != nil:
			top := files[it.path]
			if top == nil {
				if top, err = readObject(dir, it.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				if top == nil {
					top = map[string]any{}
				}
				files[it.path] = top
			}
			setKey(top, it.keys, it.value, ok)
		case ok:
			if err := put(it.path, func(tmp *os.Root) error { return t.CopyIn(src, it.path, tmp) }); err != nil {
				return err
			}
		default:
			if err := dir.RemoveAll(it.path); err != nil {
				return err
			}
		}
	}
	for p, top := range files {
		data, err := encode(top)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o600)
		if fi, err := dir.Lstat(p); err == nil {
			mode = fi.Mode().Perm()
		}
		if err := put(p, func(tmp *os.Root) error { return tmp.WriteFile(p, data, mode) }); err != nil {
			return err
		}
	}
	return nil
}

// setKey sets the one or two keys of a JSON object to v, or deletes it, and
// the object it leaves empty.
func setKey(top map[string]any, keys []string, v any, set bool) {
	if len(keys) == 1 {
		if top[keys[0]] = v; !set {
			delete(top, keys[0])
		}
		return
	}
	sub, _ := top[keys[0]].(map[string]any)
	if sub == nil {
		if !set {
			return
		}
		sub = map[string]any{}
		top[keys[0]] = sub
	}
	if setKey(sub, keys[1:], v, set); len(sub) == 0 {
		delete(top, keys[0])
	}
}

// keep copies item p of a config into the one that will replace the saved
// one: a link the user made there by hand can't come along, and mustn't go
// unnoticed.
func keep(src, p, dir string) error {
	t := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
	if err := t.Copy(src, p, dir); err != nil {
		return err
	}
	if len(t.Skipped) > 0 {
		return fmt.Errorf("%s in the saved config is no file or folder of its own: saving would lose it", strings.Join(t.Skipped, ", "))
	}
	return nil
}

// copyRest copies c's files that rules.Paths doesn't list into dir, but for
// the folders of rules.Folders, which go with their items.
func (c *Config) copyRest(dir string) error {
	return filepath.WalkDir(c.dir, func(f string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && f == c.dir {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(c.dir, f)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		listed := slices.Contains(c.rules.Paths, rel) ||
			slices.ContainsFunc(c.rules.Folders, func(r pack.ConfigFolder) bool { return r.Saved == rel })
		switch {
		case listed && d.IsDir():
			return filepath.SkipDir
		case listed, d.IsDir():
			return nil
		}
		return keep(c.dir, rel, dir)
	})
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	err := e.Encode(v)
	return b.Bytes(), err
}
