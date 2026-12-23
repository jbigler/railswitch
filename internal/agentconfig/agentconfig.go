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
	"strings"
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
	// linked are the entries of rules.Shared that a home reads from the
	// saved config: no change, whatever that one holds by now.
	linked map[string]bool
}

type item struct {
	path  string   // the file or directory, relative to dir
	keys  []string // a JSON file's key; nil: the file or directory itself
	value any      // that key's value
	hash  string
	exec  bool // a directory with a file its owner may execute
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
	c := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
	for _, p := range rules.Paths {
		if err := c.Copy(home, p, dir); err != nil {
			return nil, fmt.Errorf("copy %s: %w", p, err)
		}
	}
	cfg, err := Read(dir, rules)
	if err != nil {
		return nil, err
	}
	if cfg.linked, err = links(home, rules); err != nil {
		return nil, err
	}
	for _, p := range c.Skipped {
		if !cfg.linked[p] {
			cfg.Skipped = append(cfg.Skipped, p)
		}
	}
	return cfg, nil
}

// links are the entries of rules.Shared in home that link to the same entry
// of the saved config, by what the link says: it is never followed.
func links(home string, rules pack.AgentConfig) (map[string]bool, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := map[string]bool{}
	for _, p := range rules.Shared {
		if fi, err := root.Lstat(p); err != nil || !fi.IsDir() {
			continue
		}
		f, err := root.Open(p)
		if err != nil {
			return nil, err
		}
		ents, err := f.ReadDir(maxFiles)
		f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, e := range ents {
			id := path.Join(p, e.Name())
			if to, err := root.Readlink(id); err == nil && to == path.Join(pack.AgentDefaultMount, id) {
				out[id] = true
			}
		}
	}
	return out, nil
}

// shared reports whether id is an entry of a directory in rules.Shared.
func shared(rules pack.AgentConfig, id string) bool {
	return slices.ContainsFunc(rules.Shared, func(p string) bool { return strings.HasPrefix(id, p+"/") })
}

// Start brings base, what an agent started from, up to date for a new start
// of its container: of the shared entries it gets the saved ones, except
// where home has its own.
func Start(home string, saved *Config, base map[string]string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	ids := slices.Collect(maps.Keys(base))
	for id := range saved.items {
		if _, ok := base[id]; !ok {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		if !shared(saved.rules, id) {
			continue
		}
		if fi, err := root.Lstat(id); err == nil && fi.Mode()&fs.ModeSymlink == 0 {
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
		h := sha256.New()
		if err := c.walk(it.path, func(rel string, mode fs.FileMode, data []byte) {
			x := mode&0o100 != 0
			it.exec = it.exec || x
			fmt.Fprintf(h, "%q %t %d\n", rel, x, len(data))
			h.Write(data)
		}); err != nil {
			return err
		}
		it.hash = hex.EncodeToString(h.Sum(nil))
		c.items[it.path] = it
	}
	return nil
}

// walk calls fn for each file of the item at p, by name order; rel is
// relative to p ("." for a file itself).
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
		data, err := safefile.Read(f, maxBytes)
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
	data, err := safefile.Read(filepath.Join(c.dir, filepath.FromSlash(p)), maxJSON)
	if err != nil {
		return err
	}
	var top map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&top); err != nil {
		return fmt.Errorf("%s is not a JSON object: %w", p, err)
	}
	keys, listed := c.rules.Keys[p]
	c.rest[p] = map[string]any{}
	for k, v := range top {
		obj, isObj := v.(map[string]any)
		switch {
		case isObj && slices.Contains(keys, k+".*"):
			for sub, v := range obj {
				c.addKey(p, v, k, sub)
			}
		case !listed, slices.Contains(keys, k), slices.Contains(keys, k+".*"), slices.Contains(keys, "*"):
			c.addKey(p, v, k)
		default:
			c.rest[p][k] = v
		}
	}
	return nil
}

func (c *Config) addKey(p string, v any, keys ...string) {
	v, keep := c.strip(v)
	if !keep {
		return
	}
	data, err := json.Marshal(v)
	if err != nil { // decoded JSON: can't fail
		panic(err)
	}
	c.items[keyID(p, keys)] = item{path: p, keys: keys, value: v, hash: hash(data)}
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
		ch.Diff = textdiff.Unified("saved", "this worktree", shown(a), shown(b))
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

// shown is s with each character nobody would see spelled out: the list is
// the user's check of what an agent wrote.
func shown(s string) string {
	if strings.IndexFunc(s, safefile.Invisible) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if safefile.Invisible(r) {
			fmt.Fprintf(&b, "<%U>", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// text is item id as its difference shows it; "" when c lacks it.
func (c *Config) text(id string) (string, error) {
	it, ok := c.items[id]
	if !ok {
		return "", nil
	}
	if it.keys != nil {
		data, err := encode(it.value)
		return string(data), err
	}
	var b strings.Builder
	err := c.walk(it.path, func(rel string, mode fs.FileMode, data []byte) {
		if rel != "." {
			fmt.Fprintf(&b, "── %s", rel)
			if mode&0o100 != 0 {
				b.WriteString(" (runs)")
			}
			b.WriteString("\n")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			fmt.Fprintf(&b, "(not text: %d bytes, sha256 %s)\n", len(data), hash(data))
			return
		}
		b.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			b.WriteString("\n")
		}
	})
	return b.String(), err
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
	for _, id := range slices.Sorted(maps.Keys(from)) {
		c := from[id]
		it := c.items[id]
		if it.keys == nil {
			t := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
			if err := t.Copy(c.dir, it.path, dir); err != nil {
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

// copyRest copies c's files that rules.Paths doesn't list into dir.
func (c *Config) copyRest(dir string) error {
	t := &safefile.TreeCopy{Files: maxFiles, Bytes: maxBytes}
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
		listed := slices.Contains(c.rules.Paths, rel)
		switch {
		case listed && d.IsDir():
			return filepath.SkipDir
		case listed, d.IsDir():
			return nil
		}
		return t.Copy(c.dir, rel, dir)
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
