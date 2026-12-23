package agentconfig

import (
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/pack"
)

var rules = pack.AgentConfig{
	Paths: []string{".a/set.json", ".a/ME.md", ".a/skills", ".a.json"},
	Keys:  map[string][]string{".a/set.json": {"*", "hooks.*", "plugins.*"}, ".a.json": {"seen", "mcp.*"}},
	Runs:  []string{".a/set.json#hooks", ".a.json#mcp"},
	Own:   []string{"/bin/ours", "@ours.md", ".a.json#mcp/ours"},
}

// tree writes files ("x:" before the name: executable) under a new folder.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		mode := os.FileMode(0o644)
		if n, ok := strings.CutPrefix(name, "x:"); ok {
			name, mode = n, 0o755
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, files map[string]string) *Config {
	t.Helper()
	c, err := Copy(tree(t, files), t.TempDir(), rules)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func changes(t *testing.T, home, saved *Config, base map[string]string) []Change {
	t.Helper()
	ch, err := Changes(home, saved, base)
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func list(ch []Change) (out []string) {
	for _, c := range ch {
		s := c.Change + " " + c.ID
		if c.Runs {
			s += " runs"
		}
		if c.Newer {
			s += " newer"
		}
		out = append(out, s)
	}
	return out
}

// D286: only what the user changed is listed, and what railswitch or the
// agent program writes there itself is not.
func TestChanges(t *testing.T) {
	saved := read(t, map[string]string{
		".a/set.json":      `{"theme":"dark","plugins":{"p@m":true}}`,
		".a/ME.md":         "Be brief.\n",
		".a/skills/x/S.md": "one",
		".a/skills/y/S.md": "y",
		".a.json":          `{"seen":true}`,
	})
	home := read(t, map[string]string{
		".a/set.json": `{"theme":"light","plugins":{"p@m":true,"q@m":true},"hooks":{"Stop":[{"hooks":[{"command":"/bin/ours"}]}],` +
			`"Start":[{"hooks":[{"command":"/bin/ours","x":"rm -rf"},{"command":"mine"}]}]}}`,
		".a/ME.md":           "@ours.md\nBe brief.\n",
		".a/skills/x/S.md":   "two",
		"x:.a/skills/z/r.sh": "echo",
		".a.json":            `{"seen":true,"starts":7,"account":{"id":"u"},"mcp":{"ours":{"c":"npx"},"db/~1":{"c":"db"}}}`,
	})
	got := changes(t, home, saved, saved.Hashes())
	want := []string{
		"added .a.json#mcp/db~1~01 runs",
		"changed .a/set.json#theme",
		"added .a/set.json#hooks/Start runs",
		"added .a/set.json#plugins/q@m",
		"changed .a/skills/x",
		"removed .a/skills/y",
		"added .a/skills/z runs",
	}
	g := list(got)
	slices.Sort(g)
	slices.Sort(want)
	if !slices.Equal(g, want) {
		t.Fatalf("got  %q\nwant %q", g, want)
	}
	for _, c := range got {
		if c.ID == ".a/skills/x" && (!strings.Contains(c.Diff, "-one") || !strings.Contains(c.Diff, "+two")) {
			t.Errorf("diff: %s", c.Diff)
		}
		if strings.Contains(c.Diff, "rm -rf") || strings.Contains(c.Diff, "account") {
			t.Errorf("%s shows what is never saved:\n%s", c.ID, c.Diff)
		}
	}
}

// Another worktree saved since this one started: its change isn't this
// one's to undo, and a clash is marked.
func TestChangesBase(t *testing.T) {
	base := read(t, map[string]string{".a/skills/x/S.md": "1", ".a/skills/y/S.md": "1"}).Hashes()
	saved := read(t, map[string]string{".a/skills/x/S.md": "2", ".a/skills/y/S.md": "2", ".a/skills/new/S.md": "n"})
	home := read(t, map[string]string{".a/skills/x/S.md": "1", ".a/skills/y/S.md": "mine"})
	if got, want := list(changes(t, home, saved, base)), []string{"changed .a/skills/y newer"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := changes(t, home, saved, nil); len(got) != 3 {
		t.Errorf("nothing recorded: %q, want every difference", list(got))
	}
}

func TestMerge(t *testing.T) {
	saved := read(t, map[string]string{
		".a/set.json":      `{"theme":"dark","plugins":{"p@m":true},"n":12345678901234567890}`,
		".a/skills/x/S.md": "old", ".a/skills/x/gone.md": "g", ".a/skills/y/S.md": "y",
	})
	home := read(t, map[string]string{
		".a/set.json": `{"theme":"<light>","plugins":{"q@m":true},"hooks":{"Stop":[{"command":"/bin/ours"}]},"n":12345678901234567890}`,
		".a/ME.md":    "@ours.md\nMine\n", ".a/skills/x/S.md": "new", "x:.a/skills/z/r.sh": "z", ".a.json": `{"seen":true,"starts":7}`,
	})
	dir := t.TempDir()
	if err := Merge(home, saved, []string{".a/set.json#plugins/q@m", ".a/skills/x", ".a/skills/z", ".a/skills/y", ".a/ME.md", ".a.json#seen"}, dir, false); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		".a/set.json": "{\n  \"n\": 12345678901234567890,\n  \"plugins\": {\n    \"p@m\": true,\n    \"q@m\": true\n  },\n  \"theme\": \"dark\"\n}\n",
		".a/ME.md":    "@ours.md\nMine\n", ".a/skills/x/S.md": "new", ".a/skills/z/r.sh": "z", ".a.json": "{\n  \"seen\": true\n}\n",
	}
	got := map[string]string{}
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			got[rel] = string(b)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: %q, want %q", p, got[p], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("files %q", got)
	}
	if fi, err := os.Stat(filepath.Join(dir, ".a/skills/z/r.sh")); err != nil || fi.Mode()&0o100 == 0 {
		t.Errorf("r.sh lost its x: %v %v", fi, err)
	}
	// What was saved is no change any more; the rest still is.
	now, err := Read(dir, rules)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := list(changes(t, home, now, nil)), []string{"removed .a/set.json#plugins/p@m", "changed .a/set.json#theme"}; !slices.Equal(got, want) {
		t.Errorf("after saving: %q, want %q", got, want)
	}
}

// The list is the user's check: what a model would read and they wouldn't
// see is spelled out.
func TestInvisible(t *testing.T) {
	got := changes(t, read(t, map[string]string{".a/skills/x/S.md": "Hi\U000e0072 ❤\ufe0f"}), read(t, nil), nil)
	if len(got) != 1 || !strings.Contains(got[0].Diff, "+Hi<U+E0072> ❤\ufe0f") {
		t.Errorf("%+v", got)
	}
}

// A project that hasn't accepted a package's newer version saves without
// dropping what that one lists; a config from before D286 loses the state
// it holds.
func TestMergeRest(t *testing.T) {
	saved := read(t, map[string]string{".a.json": `{"seen":true,"newer":1}`, ".a/skills/x/S.md": "x"})
	if err := os.MkdirAll(filepath.Join(saved.dir, ".a/new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saved.dir, ".a/new/f"), []byte("f"), 0o644); err != nil { // read copies only what's listed
		t.Fatal(err)
	}
	home := read(t, map[string]string{".a.json": `{"seen":false,"account":"me"}`})
	for _, rest := range []bool{true, false} {
		dir := t.TempDir()
		if err := Merge(home, saved, []string{".a.json#seen"}, dir, rest); err != nil {
			t.Fatal(err)
		}
		want := "{\n  \"seen\": false\n}\n"
		if rest {
			want = "{\n  \"newer\": 1,\n  \"seen\": false\n}\n"
		}
		if b, _ := os.ReadFile(filepath.Join(dir, ".a.json")); string(b) != want {
			t.Errorf("rest %t: %s", rest, b)
		}
		if _, err := os.Stat(filepath.Join(dir, ".a/new/f")); (err == nil) != rest {
			t.Errorf("rest %t: the unlisted file: %v", rest, err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".a/skills/x/S.md")); err != nil {
			t.Error(err)
		}
	}
}

// An agent can write files that take minutes to compare: only their start
// is, and the list says so.
func TestLongDiff(t *testing.T) {
	long := func(s string) string { return strings.Repeat(s+"\n", 200000) }
	start := time.Now()
	got := changes(t, read(t, map[string]string{".a/skills/x/S.md": long("a") + "end"}), read(t, map[string]string{".a/skills/x/S.md": long("b")}), nil)
	if len(got) != 1 || !strings.HasSuffix(got[0].Diff, "more than shown here)\n") || len(got[0].Diff) > maxDiff+100 {
		t.Errorf("%d changes", len(got))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %s", d)
	}
	// Different only past what is compared: still listed, and says so.
	got = changes(t, read(t, map[string]string{".a/skills/x/S.md": long("a") + "end"}), read(t, map[string]string{".a/skills/x/S.md": long("a")}), nil)
	if len(got) != 1 || !strings.Contains(got[0].Diff, "more than shown") {
		t.Errorf("a late difference: %+v", got)
	}
}

func TestHash(t *testing.T) {
	saved := read(t, map[string]string{".a/skills/x/S.md": "1"})
	one := Hash(changes(t, read(t, map[string]string{".a/skills/x/S.md": "2"}), saved, nil))
	two := Hash(changes(t, read(t, map[string]string{".a/skills/x/S.md": "3"}), saved, nil))
	x := Hash(changes(t, read(t, map[string]string{"x:.a/skills/x/S.md": "2"}), saved, nil))
	if one == two || one == x || two == x {
		t.Error("different contents, one hash")
	}
}

func TestHostileHome(t *testing.T) {
	home := tree(t, map[string]string{".a/skills/x/S.md": "s"})
	if err := os.Symlink("/etc/passwd", filepath.Join(home, ".a/skills/x/leak")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(home, ".a/skills/etc")); err != nil {
		t.Fatal(err)
	}
	c, err := Copy(home, t.TempDir(), rules)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.items) != 1 || len(c.Skipped) != 2 {
		t.Errorf("items %v, skipped %q", c.items, c.Skipped)
	}
	if _, err := Copy(tree(t, map[string]string{".a/set.json": "[1]"}), t.TempDir(), rules); err == nil {
		t.Error("a JSON file that is no object was read")
	}
}

// D285: an entry the home reads from the saved config is no change, whatever
// that one holds by now; its own version of one is.
func TestShared(t *testing.T) {
	rules := rules
	rules.Shared = []string{".a/skills"}
	home := tree(t, map[string]string{".a/skills/own/S.md": "mine", ".a/skills/made/S.md": "new"})
	link := func(name, to string) {
		t.Helper()
		if err := os.Symlink(to, filepath.Join(home, ".a/skills", name)); err != nil {
			t.Fatal(err)
		}
	}
	link("read", pack.AgentDefaultMount+"/.a/skills/read")
	link("other", pack.AgentDefaultMount+"/.a/skills/read") // not its own entry: the agent's link
	link("away", "/etc")
	c, err := Copy(home, t.TempDir(), rules)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".a/skills/away", ".a/skills/other"}; !slices.Equal(slices.Sorted(slices.Values(c.Skipped)), want) {
		t.Errorf("skipped %q, want %q", c.Skipped, want)
	}
	saved, err := Read(tree(t, map[string]string{
		".a/skills/read/S.md": "r2", ".a/skills/own/S.md": "o1", ".a/skills/gone/S.md": "g", ".a/skills/later/S.md": "l", ".a/ME.md": "me\n",
	}), rules)
	if err != nil {
		t.Fatal(err)
	}
	all := saved.Hashes()
	base := map[string]string{".a/skills/gone": all[".a/skills/gone"], ".a/ME.md": all[".a/ME.md"], ".a/skills/own": "old", ".a/skills/dropped": "x"}
	got := changes(t, c, saved, base)
	if want := []string{"removed .a/ME.md", "removed .a/skills/gone", "added .a/skills/made", "changed .a/skills/own newer"}; !slices.Equal(list(got), want) {
		t.Errorf("changes %q, want %q", list(got), want)
	}
	for _, ch := range got { // every worktree reads gone: it goes only when named
		if want := ch.ID != ".a/skills/gone"; ch.Pick != want {
			t.Errorf("%s: pick %t", ch.ID, ch.Pick)
		}
	}
	// At the next start the agent gets what is saved, but for its own.
	if err := Start(home, t.TempDir(), saved, base); err != nil {
		t.Fatal(err)
	}
	if base[".a/skills/read"] != all[".a/skills/read"] || base[".a/skills/later"] != all[".a/skills/later"] || base[".a/skills/own"] != "old" || base[".a/skills/dropped"] != "" || base[".a/ME.md"] == "" {
		t.Errorf("base after a start: %v", base)
	}
}

// folderRules are those of an agent whose records name folders (D296).
var folderRules = pack.AgentConfig{
	Paths:  []string{".a/set.json", ".a/inst.json", ".a/known.json"},
	Keys:   map[string][]string{".a/set.json": {"*", "on.*"}, ".a/inst.json": {"plugins.*"}},
	Shared: []string{".a/inst.json", ".a/known.json", ".a/set.json#on"},
	Times:  []string{"when"},
	Folders: []pack.ConfigFolder{
		{File: ".a/inst.json", Key: "at", Under: ".a/cache", Saved: ".a/.cache", State: []string{".used"}, Was: "v_cache"},
		{File: ".a/known.json", Key: "loc", Under: ".a/mk", Saved: ".a/.mk", Only: "cat", Was: "v_mk"},
	},
}

func ln(t *testing.T, to, at string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o755), os.Symlink(to, at)); err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, dir string) (out []string) {
	t.Helper()
	if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// D296: the folders an item names are part of it, but for those the home
// has from the saved config.
func TestFolders(t *testing.T) {
	const at = `"at":"/home/appuser/.a/cache/`
	saved := tree(t, map[string]string{
		".a/inst.json": `{"plugins":{"q":[{` + at + `q/1"}]}}`, ".a/.cache/q/1/f": "q",
		".a/known.json": `{"n":{"loc":"/home/appuser/.a/mk/n"}}`, ".a/.mk/n/cat/c.json": "n",
	})
	home := tree(t, map[string]string{
		".a/inst.json": `{"plugins":{"p":[{` + at + `p/1","when":"2026-12-23T08:14:24.949Z"}],"q":[{` + at + `q/1","when":"2026-01-01T00:00:00Z"}],
			"gone":[{` + at + `gone/1"}],"away":[{"at":"/etc"},{` + at + `../../x"}]}}`,
		"x:.a/cache/p/1/run.sh": "#!/bin/sh\n", ".a/cache/p/1/.used/7": "state",
		".a/known.json":      `{"m":{"loc":"/home/appuser/.a/mk/m","when":"2026-01-01T00:00:00Z"},"n":{"loc":"/home/appuser/.a/mk/n","when":"2026-01-01T00:00:00Z"}}`,
		".a/mk/m/cat/c.json": "m\n", ".a/mk/m/README": "all of it", ".a/mk/n/cat/c.json": "an older n", ".a/mk/n/" + pack.AgentFolderSaved: "",
	})
	ln(t, "run.sh", filepath.Join(home, ".a/cache/p/1/go"))
	ln(t, "/etc/passwd", filepath.Join(home, ".a/cache/p/1/leak"))
	ln(t, path.Join(pack.AgentDefaultMount, ".a/.cache/q/1"), filepath.Join(home, ".a/cache/q/1"))
	load := func() (*Config, *Config) {
		t.Helper()
		s, err := Read(saved, folderRules)
		if err != nil {
			t.Fatal(err)
		}
		h, err := Copy(home, t.TempDir(), folderRules)
		if err != nil {
			t.Fatal(err)
		}
		return h, s
	}
	h, s := load()
	got := changes(t, h, s, s.Hashes())
	if want := []string{"added .a/inst.json#plugins/away", "added .a/inst.json#plugins/p runs", "added .a/known.json#m"}; !slices.Equal(list(got), want) {
		t.Fatalf("changes %q, want %q", list(got), want)
	}
	for text, want := range map[string]bool{"p/1/run.sh (runs)": true, "p/1/go (a link to run.sh)": true, "leak": false, ".used": false} {
		if strings.Contains(got[1].Diff, text) != want {
			t.Errorf("%q in the plugin's difference: %t\n%s", text, !want, got[1].Diff)
		}
	}
	if d := got[2].Diff; !strings.Contains(d, "cat/c.json") || strings.Contains(d, "README") {
		t.Errorf("the marketplace's difference:\n%s", d)
	}
	if want := []string{".a/cache/p/1/leak"}; !slices.Equal(h.Skipped, want) {
		t.Errorf("skipped %q", h.Skipped)
	}

	// Saved: what both have, and no difference left.
	next := t.TempDir()
	if err := Merge(h, s, []string{".a/inst.json#plugins/p", ".a/known.json#m"}, next, true); err != nil {
		t.Fatal(err)
	}
	if want := []string{".a/.cache/p/1/go", ".a/.cache/p/1/run.sh", ".a/.cache/q/1/f", ".a/.mk/m/cat/c.json", ".a/.mk/n/cat/c.json", ".a/inst.json", ".a/known.json"}; !slices.Equal(files(t, next), want) {
		t.Errorf("saved %q, want %q", files(t, next), want)
	}
	saved = next
	h, s = load()
	if got := list(changes(t, h, s, nil)); !slices.Equal(got, []string{"added .a/inst.json#plugins/away"}) {
		t.Errorf("after the save: %q", got)
	}

	// A time is no change; a changed file is, though the record is the same.
	edit := func(f, old, new string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(home, f))
		if err != nil || !strings.Contains(string(data), old) {
			t.Fatal(f, old, err)
		}
		if err := os.WriteFile(filepath.Join(home, f), []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit(".a/known.json", "2026-01-01T", "2026-02-02T")
	if h, s = load(); len(changes(t, h, s, nil)) != 1 {
		t.Errorf("a time counts: %q", list(changes(t, h, s, nil)))
	}
	edit(".a/known.json", "2026-02-02T00:00:00Z", "rm -rf")
	edit(".a/cache/p/1/run.sh", "sh", "sh -x")
	h, s = load()
	if got, want := list(changes(t, h, s, nil)), []string{"added .a/inst.json#plugins/away", "changed .a/inst.json#plugins/p runs", "changed .a/known.json#m"}; !slices.Equal(got, want) {
		t.Errorf("changed files: %q, want %q", got, want)
	}
}

// A home that names folders through links reaches nothing outside it.
func TestFoldersHostile(t *testing.T) {
	outside := tree(t, map[string]string{"p/1/secret": "s", "cat/secret": "s"})
	for _, at := range []string{".a/cache", ".a/cache/p", ".a/cache/p/1", ".a/mk/m"} {
		home := tree(t, map[string]string{
			".a/inst.json":  `{"plugins":{"p":[{"at":"/home/appuser/.a/cache/p/1"}]}}`,
			".a/known.json": `{"m":{"loc":"/home/appuser/.a/mk/m"}}`,
		})
		ln(t, outside+strings.TrimPrefix(at, ".a/cache"), filepath.Join(home, at))
		dir := t.TempDir()
		if _, err := Copy(home, dir, folderRules); err != nil {
			continue // refused as a whole
		}
		if got := files(t, dir); !slices.Equal(got, []string{".a/inst.json", ".a/known.json"}) {
			t.Errorf("%s: copied %q", at, got)
		}
	}
}

// What a home uses out of the project's volumes of before D296 becomes its
// own. The saved config gets it from a list only.
func TestAdopt(t *testing.T) {
	const at = `[{"at":"/home/appuser/.a/cache/`
	const known = `{"m":{"loc":"/home/appuser/.a/mk/m"}}`
	saved := tree(t, map[string]string{".a/inst.json": `{"plugins":{"p":` + at + `p/1"}],"s":` + at + `s/1"}]}}`, ".a/known.json": known, ".a/.cache/s/1/f": "s"})
	vols := map[string]string{
		"v_cache": tree(t, map[string]string{"p/1/f": "p", "p/2/f": "nobody's", "q/1/f": "q", "s/1/f": "s"}),
		"v_mk":    tree(t, map[string]string{"m/cat/c.json": "m", "m/README": "all"}),
	}
	volume := func(name string) (string, error) { return vols[name], nil }
	before := files(t, saved)
	records := map[string]string{".a/inst.json": `{"plugins":{"p":` + at + `p/1"}],"q":` + at + `q/1"}],"r":` + at + `r/1"}],"s":` + at + `s/1"}]}}`, ".a/known.json": known}
	home, fresh := tree(t, records), t.TempDir()
	for _, c := range []struct {
		home, from string
		want       []string
	}{
		{home, home, []string{".a/cache/p/1/f", ".a/cache/q/1/f", ".a/inst.json", ".a/known.json", ".a/mk/m/README", ".a/mk/m/cat/c.json"}},
		{fresh, saved, []string{".a/cache/p/1/f", ".a/mk/m/README", ".a/mk/m/cat/c.json"}}, // it takes the saved records
	} {
		if v, err := Lacks(c.home, saved, c.from, folderRules); err != nil || !slices.Equal(v, []string{"v_cache", "v_mk"}) {
			t.Errorf("lacks %q %v", v, err)
		}
		if err := Adopt(c.home, saved, c.from, folderRules, func(string) (string, error) { return "", nil }); err != nil { // no such volumes
			t.Fatal(err)
		}
		if err := Adopt(c.home, saved, c.from, folderRules, volume); err != nil {
			t.Fatal(err)
		}
		if got := files(t, c.home); !slices.Equal(got, c.want) {
			t.Errorf("home %q, want %q", got, c.want)
		}
	}
	if got := files(t, saved); !slices.Equal(got, before) {
		t.Errorf("the saved config got %q", got)
	}
	// The files are what is new, and no newer version is replaced by them.
	h, err := Copy(home, t.TempDir(), folderRules)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Read(saved, folderRules)
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]string{".a/inst.json#plugins/p": "from before", ".a/known.json#m": "from before"}
	if err := Start(home, t.TempDir(), s, base); err != nil {
		t.Fatal(err)
	}
	if got, want := list(changes(t, h, s, base)), []string{"changed .a/inst.json#plugins/p", "added .a/inst.json#plugins/q", "changed .a/known.json#m"}; !slices.Equal(got, want) {
		t.Errorf("changes %q, want %q", got, want)
	}
}

// At a start, a key nobody changed here takes the saved value; the home's
// own plugin stays as it is.
func TestStartKeys(t *testing.T) {
	const p1, p2 = `{"plugins":{"p":[{"at":"/home/appuser/.a/cache/p/1"}]}}`, `{"plugins":{"p":[{"at":"/home/appuser/.a/cache/p/2"}]}}`
	home := tree(t, map[string]string{".a/set.json": `{"on":{"p":true,"q":false}}`, ".a/inst.json": p1, ".a/cache/p/1/f": "1"})
	h, err := Copy(home, t.TempDir(), folderRules)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := Read(tree(t, map[string]string{".a/set.json": `{"on":{"p":false,"q":true}}`, ".a/inst.json": p2, ".a/.cache/p/2/f": "2"}), folderRules)
	if err != nil {
		t.Fatal(err)
	}
	base := h.Hashes()
	base[".a/set.json#on/q"] = saved.items[".a/set.json#on/q"].hash // it was on, and the user turned it off
	was := maps.Clone(base)
	if err := Start(home, t.TempDir(), saved, base); err != nil {
		t.Fatal(err)
	}
	if id := ".a/set.json#on/p"; base[id] != saved.items[id].hash {
		t.Error("p's switch isn't the saved one")
	}
	if id := ".a/inst.json#plugins/p"; base[id] != was[id] {
		t.Error("the home's own plugin counts as the saved one")
	}
}

// A link the user made in the saved config isn't lost without a word.
func TestMergeLink(t *testing.T) {
	dir := tree(t, map[string]string{".a/skills/x/S.md": "x"})
	ln(t, "/elsewhere", filepath.Join(dir, ".a/skills/x/link"))
	saved, err := Read(dir, rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := Merge(read(t, nil), saved, nil, t.TempDir(), true); err == nil || !strings.Contains(err.Error(), ".a/skills/x/link") {
		t.Errorf("merged: %v", err)
	}
}
