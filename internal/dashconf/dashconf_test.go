package dashconf

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/machine"
)

func dirs(t *testing.T) machine.Dirs {
	d := t.TempDir()
	return machine.Dirs{Config: filepath.Join(d, "config"), Data: filepath.Join(d, "data"), Quadlet: filepath.Join(d, "q")}
}

// TestPresets (D319): in each preset the cards stand apart from the ground,
// and every text color reads on the ground, the insets and the cards.
func TestPresets(t *testing.T) {
	for _, name := range PresetNames {
		for _, dark := range []bool{false, true} {
			f := &File{Light: Mode{Base: name}, Dark: Mode{Base: name}}
			c := f.Colors(dark)
			for _, tok := range append(slices.Clone(Tokens), Fixed...) {
				if len(c[tok]) != 7 {
					t.Fatalf("%s dark=%v: %s = %q", name, dark, tok, c[tok])
				}
			}
			card, apart := c["bg2"], 1.1 // --card in app.css
			if !dark {
				card, apart = paler(c["bg2"]), 1.15
			}
			if got := Contrast(c["bg"], card); got < apart {
				t.Errorf("%s dark=%v: card %s on ground %s is %.2f:1, below %.2f:1", name, dark, card, c["bg"], got, apart)
			}
			for _, tok := range Tokens[2:] {
				for _, on := range []string{c["bg"], c["bg2"], card, blend(c["green"], card, 0.09)} { // the last, a running agent's row
					if got := Contrast(c[tok], on); got < 4.5 {
						t.Errorf("%s dark=%v: %s %s on %s is %.1f:1, below 4.5:1", name, dark, tok, c[tok], on, got)
					}
				}
			}
			if got := Contrast(c["text"], c["sel"]); got < 4.5 {
				t.Errorf("%s dark=%v: text on sel is %.1f:1, below 4.5:1", name, dark, got)
			}
		}
	}
}

// paler is hex at 40% on white.
func paler(hex string) string {
	var r, g, b int
	fmt.Sscanf(hex, "#%02X%02X%02X", &r, &g, &b)
	return fmt.Sprintf("#%02X%02X%02X", (2*r+3*255)/5, (2*g+3*255)/5, (2*b+3*255)/5)
}

func TestRoundTrip(t *testing.T) {
	d := dirs(t)
	f, err := Load(d)
	if err != nil {
		t.Fatal(err)
	}
	if f.Light.Base != "wall" || f.Dark.Base != "wall" || len(f.Light.Overrides)+len(f.Dark.Overrides) != 0 {
		t.Fatalf("default: %+v", f)
	}
	if err := f.Set(true, "", map[string]string{"accent": "#da702d", "bg": "#17161C"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(d); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(Path(d))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{"schema = 1", "[colors.dark]", `accent = "#DA702D"`} {
		if !strings.Contains(s, want) {
			t.Errorf("file lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "bg =") {
		t.Errorf("unchanged token written:\n%s", s)
	}
	g, err := Load(d)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.Colors(true), f.Colors(true)) || g.Dark.Overrides["accent"] != "#DA702D" || len(g.Dark.Overrides) != 1 {
		t.Errorf("reloaded %+v, want %+v", g, f)
	}
	g.Reset(true)
	if len(g.Dark.Overrides) != 0 || g.Dark.Base != "wall" {
		t.Errorf("reset: %+v", g.Dark)
	}
}

func TestSetRejects(t *testing.T) {
	for _, tc := range []struct {
		base string
		ov   map[string]string
		want string
	}{
		{"", map[string]string{"link": "#000000"}, "link"},
		{"", map[string]string{"bg": "#12345"}, "#12345"},
		{"", map[string]string{"border": "#000000"}, "border"},
		{"neon", nil, "neon"},
	} {
		f := &File{Light: Mode{Base: "flexoki"}, Dark: Mode{Base: "flexoki"}}
		err := f.Set(false, tc.base, tc.ov)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Set(%q, %v) = %v, want error naming %q", tc.base, tc.ov, err, tc.want)
		}
	}
}

func writeFile(t *testing.T, d machine.Dirs, s string) {
	if err := os.MkdirAll(d.Config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(d), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResetKeepsBase(t *testing.T) {
	f := &File{Light: Mode{Base: "flexoki"}, Dark: Mode{Base: "flexoki"}}
	if err := f.Set(false, "paper", map[string]string{"accent": "#123456"}); err != nil {
		t.Fatal(err)
	}
	f.Reset(false)
	want := (&File{Light: Mode{Base: "paper"}}).Colors(false)
	if f.Light.Base != "paper" || len(f.Light.Overrides) != 0 || !reflect.DeepEqual(f.Colors(false), want) {
		t.Errorf("reset: %+v", f.Light)
	}
}

func TestPresetEqualOverrideDropped(t *testing.T) {
	d := dirs(t)
	f, _ := Load(d)
	if err := f.Set(true, "", map[string]string{"bg": "#17161C"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Set(true, "paper", nil); err != nil {
		t.Fatal(err)
	}
	if bg := f.Colors(true)["bg"]; bg != "#18181B" {
		t.Errorf("bg = %s, want paper #18181B", bg)
	}
	if err := f.Save(d); err != nil {
		t.Fatal(err)
	}
	g, err := Load(d)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.Colors(true), f.Colors(true)) || !reflect.DeepEqual(g.Dark, f.Dark) {
		t.Errorf("disk %+v != memory %+v", g.Dark, f.Dark)
	}
}

func TestNewerSchema(t *testing.T) {
	d := dirs(t)
	writeFile(t, d, "schema = 2\n")
	if _, err := Load(d); err == nil || !strings.Contains(err.Error(), "newer railswitch") {
		t.Errorf("err = %v", err)
	}
}

func TestUnknownKey(t *testing.T) {
	d := dirs(t)
	writeFile(t, d, "schema = 1\n[colors.light]\nfoo = \"#000000\"\n")
	if _, err := Load(d); err == nil || !strings.Contains(err.Error(), "foo") {
		t.Errorf("err = %v", err)
	}
}

func TestContrast(t *testing.T) {
	if r := Contrast("#000000", "#FFFFFF"); math.Abs(r-21) > 1e-9 {
		t.Errorf("black/white = %v", r)
	}
	c := (&File{Light: Mode{Base: "flexoki"}}).Colors(false)
	if r := Contrast(c["text"], c["bg"]); r < 4.5 {
		t.Errorf("flexoki light text/bg = %v", r)
	}
	c = map[string]string{"bg": "#FFFFFF", "text": "#AAAAAA"}
	w := Warnings(c)
	if len(w) != 1 || !strings.HasPrefix(w[0], "text: contrast ") || !strings.HasSuffix(w[0], ":1 against bg (below 4.5:1)") {
		t.Errorf("warnings = %q", w)
	}
}

// Review focus (D153): the office set and the colors survive each other's saves.
func TestOfficeSetRoundTrip(t *testing.T) {
	d := dirs(t)
	f, err := Load(d)
	if err != nil || f.OfficeSet != "" {
		t.Fatalf("no file: %v %q", err, f.OfficeSet)
	}
	if err := f.Set(true, "solar", nil); err != nil {
		t.Fatal(err)
	}
	f.OfficeSet = "cabin"
	if err := f.Save(d); err != nil {
		t.Fatal(err)
	}
	g, err := Load(d)
	if err != nil || g.OfficeSet != "cabin" || g.Dark.Base != "solar" {
		t.Fatalf("reload: %v %+v", err, g)
	}
	if err := g.Set(false, "paper", nil); err != nil { // the colors editor's save
		t.Fatal(err)
	}
	if err := g.Save(d); err != nil {
		t.Fatal(err)
	}
	if h, _ := Load(d); h.OfficeSet != "cabin" || h.Light.Base != "paper" {
		t.Errorf("after a colors save: %+v", h)
	}
}

// D168: [office.tv.jellyfin] round-trips, and a url that could add to the
// office page's CSP, or carry a key or query, is refused.
func TestJellyfin(t *testing.T) {
	d := dirs(t)
	f, _ := Load(d)
	f.OfficeSet = "cabin"
	f.Jellyfin = Jellyfin{URL: "https://media.example.lan/jf", Playlist: `Lounge "late"`, User: "sam"}
	if err := f.Save(d); err != nil {
		t.Fatal(err)
	}
	if g, err := Load(d); err != nil || g.Jellyfin != f.Jellyfin || g.OfficeSet != "cabin" {
		t.Fatalf("reload: %v %+v", err, g)
	}
	for u, want := range map[string]string{
		"https://media.example.lan":     "https://media.example.lan",
		"http://127.0.0.1:8096/jf/":     "http://127.0.0.1:8096",
		"http://[::1]:8096":             "http://[::1]:8096",
		"ftp://media.example.lan":       "",
		"https://u:p@media.example.lan": "",
		"https://media.example.lan/?a":  "",
		"https://media.example.lan;x":   "",
		"https://a.lan/x;script-src *":  "",
		"https://a.lan%20b":             "",
		"media.example.lan":             "",
	} {
		got, err := TVOrigin(u)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("TVOrigin(%q) = %q, %v; want %q", u, got, err, want)
		}
	}
	for _, j := range []Jellyfin{{URL: "https://a.lan"}, {Playlist: "x"}, {URL: "https://a.lan", Playlist: "x\ny"}} {
		if j.Check() == nil {
			t.Errorf("%+v passed", j)
		}
	}
}

// TestWallPreset (D312): the default has every token, and each text color
// reads on both the ground and the sheet.
func TestWallPreset(t *testing.T) {
	for _, dark := range []bool{false, true} {
		c := (&File{Light: Mode{Base: "wall"}, Dark: Mode{Base: "wall"}}).Colors(dark)
		if len(c) != len(Tokens)+len(Fixed) {
			t.Errorf("dark=%v: %d tokens", dark, len(c))
		}
		for _, tok := range []string{"text", "muted", "accent", "blue", "green", "yellow", "purple", "red"} {
			for _, on := range []string{"bg", "bg2"} {
				if r := Contrast(c[tok], c[on]); r < 4.5 {
					t.Errorf("dark=%v: %s on %s is %.1f:1", dark, tok, on, r)
				}
			}
		}
	}
}

// TestInk: the text on a worktree's color is the theme's own where that reads
// at 4.5:1, and no further from it than that needs.
func TestInk(t *testing.T) {
	f := &File{Light: Mode{Base: "flexoki"}, Dark: Mode{Base: "flexoki"}}
	for _, c := range []struct{ fill, want string }{
		{"#5E409D", f.Colors(false)["bg2"]},  // dark: the theme's paper
		{"#D0A215", f.Colors(false)["text"]}, // pale: its black
	} {
		if got := Ink(c.fill, f.Colors(false)); got != c.want {
			t.Errorf("Ink(%s) = %s; want %s", c.fill, got, c.want)
		}
	}
	if got := Ink("#767676", f.Colors(false)); got == f.Colors(false)["bg2"] || Contrast(got, "#767676") < 4.5 {
		t.Errorf("Ink on a middle gray = %s, %.1f:1", got, Contrast(got, "#767676"))
	}
}

// TestWorktrees (D332): every preset colors the base worktree and twelve
// more with text of at least 4.5:1, running and stopped. The computed ones
// also differ from each other and from the state colors; wall's are older.
func TestWorktrees(t *testing.T) {
	for _, name := range PresetNames {
		for _, dark := range []bool{false, true} {
			f := &File{Light: Mode{Base: name}, Dark: Mode{Base: name}}
			ws, c := f.Worktrees(dark), f.Colors(dark)
			if len(ws) != 1+len(worktreeHues) {
				t.Fatalf("%s dark=%v: %d colors", name, dark, len(ws))
			}
			for i, w := range ws {
				if got := Contrast(w.Ink, w.Fill); got < 4.5 {
					t.Errorf("%s dark=%v w%d: %s on %s is %.1f:1", name, dark, i, w.Ink, w.Fill, got)
				}
				if got := Contrast(w.SoftInk, w.Soft); got < 4.5 {
					t.Errorf("%s dark=%v w%d stopped: %s on %s is %.1f:1", name, dark, i, w.SoftInk, w.Soft, got)
				}
				if name == "wall" {
					continue
				}
				for j, o := range ws[:i] {
					if d := apart(w.Fill, o.Fill); d < 0.05 {
						t.Errorf("%s dark=%v: w%d %s and w%d %s look alike (%.3f)", name, dark, i, w.Fill, j, o.Fill, d)
					}
				}
				for _, state := range []string{"red", "yellow", "green"} {
					if d := apart(w.Fill, c[state]); i > 0 && d < 0.045 {
						t.Errorf("%s dark=%v: w%d %s looks like the state color %s (%.3f)", name, dark, i, w.Fill, state, d)
					}
				}
			}
		}
	}
	f := &File{}
	if err := f.Set(false, "solar", map[string]string{"cyan": "#123456"}); err != nil {
		t.Fatal(err)
	}
	if w := f.Worktrees(false); w[4].Fill != "#123456" || w[6].Fill == "#123456" {
		t.Errorf("a changed cyan gives w4 %s, w6 %s", w[4].Fill, w[6].Fill)
	}
	// Another preset drops the changes to the one before; the same one keeps them.
	if err := f.Set(false, "solar", nil); err != nil || len(f.Light.Overrides) != 1 {
		t.Errorf("the same preset: %v, %v", f.Light.Overrides, err)
	}
	if err := f.Set(false, "gruvbox", map[string]string{"red": "#102030"}); err != nil || len(f.Light.Overrides) != 1 || f.Light.Overrides["red"] == "" {
		t.Errorf("another preset: %v, %v", f.Light.Overrides, err)
	}
}

// apart is how far two #RRGGBB colors look from each other (OKLab).
func apart(a, b string) float64 {
	lab := func(hex string) [3]float64 {
		var v [3]int
		fmt.Sscanf(hex, "#%02X%02X%02X", &v[0], &v[1], &v[2])
		var c [3]float64
		for i := range v {
			if c[i] = float64(v[i]) / 255; c[i] <= 0.04045 {
				c[i] /= 12.92
			} else {
				c[i] = math.Pow((c[i]+0.055)/1.055, 2.4)
			}
		}
		l := math.Cbrt(0.4122*c[0] + 0.5363*c[1] + 0.0515*c[2])
		m := math.Cbrt(0.2119*c[0] + 0.6807*c[1] + 0.1074*c[2])
		s := math.Cbrt(0.0883*c[0] + 0.2817*c[1] + 0.63*c[2])
		return [3]float64{0.2105*l + 0.7936*m - 0.0041*s, 1.978*l - 2.4286*m + 0.4506*s, 0.026*l + 0.7828*m - 0.8087*s}
	}
	x, y := lab(a), lab(b)
	return math.Hypot(math.Hypot(x[0]-y[0], x[1]-y[1]), x[2]-y[2])
}
