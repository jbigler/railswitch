package agentconfig

import (
	"os"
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
	if err := Start(home, saved, base); err != nil {
		t.Fatal(err)
	}
	if base[".a/skills/read"] != all[".a/skills/read"] || base[".a/skills/later"] != all[".a/skills/later"] || base[".a/skills/own"] != "old" || base[".a/skills/dropped"] != "" || base[".a/ME.md"] == "" {
		t.Errorf("base after a start: %v", base)
	}
}
