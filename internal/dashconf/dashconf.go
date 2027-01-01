// Package dashconf holds the dashboard's settings in
// <config>/dashboard.toml (D39): its colors, a preset per light and dark
// mode plus the tokens changed from it, and the Virtual Office's set (D153).
package dashconf

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// SchemaVersion is the dashboard.toml schema this railswitch writes and reads.
const SchemaVersion = 1

// Tokens are the editable color tokens, in editor order.
var Tokens = []string{"bg", "bg2", "text", "muted", "accent", "red", "orange", "yellow", "green", "cyan", "blue", "purple", "magenta"}

// Fixed are the tokens each preset sets and the user can't change.
var Fixed = []string{"sel", "border"}

// PresetNames are the presets, in editor order.
var PresetNames = []string{"wall", "flexoki", "catppuccin", "gruvbox", "kanagawa", "rosepine", "tokyonight", "github", "paper", "solar", "contrast"}

const defaultBase = "wall"

// Mode is one mode's colors: a preset and the tokens changed from it.
type Mode struct {
	Base      string            `toml:"base" json:"base"`
	Overrides map[string]string `toml:"-" json:"overrides"` // token → #RRGGBB; flattened into the mode table in the file
}

// File is dashboard.toml.
type File struct {
	Light, Dark Mode
	// OfficeSet is [office] set: the Virtual Office's set (D153); "" is
	// the built-in default.
	OfficeSet string
	// Jellyfin is [office.tv.jellyfin]: a source the lounge's big screen
	// offers (D168); a zero Jellyfin is no such source. Later sources sit
	// beside it under [office.tv].
	Jellyfin Jellyfin
}

// Jellyfin is [office.tv.jellyfin]: the server at URL (http or https,
// maybe with a base path), the playlist by name, and the Jellyfin user
// whose playlist it is ("" asks without one). Its API key is in
// JellyfinKeyPath.
type Jellyfin struct {
	URL      string `toml:"url" json:"url"`
	Playlist string `toml:"playlist" json:"playlist"`
	User     string `toml:"user" json:"user"`
}

// JellyfinKeyPath is <d.Data>/dashboard/jellyfin-key: the Jellyfin API
// key, 0600 in the dashboard's 0700 directory, next to its token.
func JellyfinKeyPath(d machine.Dirs) string {
	return filepath.Join(d.Data, "dashboard", "jellyfin-key")
}

var (
	tvOrigin = regexp.MustCompile(`^https?://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)
	tvPath   = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*$`)
)

// TVOrigin checks a TV source's url and answers its origin, which goes into
// the office page's Content-Security-Policy: only plain host and path
// characters, so no URL can add to the policy.
func TVOrigin(u string) (string, error) {
	p, err := url.Parse(u)
	if err != nil || p.User != nil || p.RawQuery != "" || p.ForceQuery || p.Fragment != "" || p.Opaque != "" {
		return "", fmt.Errorf("office.tv: url %q: want http(s)://host[:port][/path]", u)
	}
	origin := p.Scheme + "://" + p.Host
	if !tvOrigin.MatchString(origin) || !tvPath.MatchString(strings.TrimSuffix(p.Path, "/")) {
		return "", fmt.Errorf("office.tv: url %q: want http(s)://host[:port][/path]", u)
	}
	return origin, nil
}

// Path is <d.Config>/dashboard.toml.
func Path(d machine.Dirs) string { return filepath.Join(d.Config, "dashboard.toml") }

func defaultMode() Mode { return Mode{Base: defaultBase, Overrides: map[string]string{}} }

// Load reads dashboard.toml; a missing file is wall in both modes with no
// overrides.
func Load(d machine.Dirs) (*File, error) {
	f := &File{Light: defaultMode(), Dark: defaultMode()}
	data, err := os.ReadFile(Path(d))
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	var raw struct {
		Schema int `toml:"schema"`
		Colors struct {
			Light map[string]string `toml:"light"`
			Dark  map[string]string `toml:"dark"`
		} `toml:"colors"`
		Office struct {
			Set string `toml:"set"`
			TV  struct {
				Jellyfin Jellyfin `toml:"jellyfin"`
			} `toml:"tv"`
		} `toml:"office"`
	}
	if err := tomlfile.Decode(data, SchemaVersion, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", Path(d), err)
	}
	if raw.Schema != SchemaVersion {
		return nil, fmt.Errorf("%s: schema = %d, want %d", Path(d), raw.Schema, SchemaVersion)
	}
	for _, m := range []struct {
		name string
		tbl  map[string]string
		dst  *Mode
	}{{"light", raw.Colors.Light, &f.Light}, {"dark", raw.Colors.Dark, &f.Dark}} {
		ov := map[string]string{}
		base := ""
		for k, v := range m.tbl {
			if k == "base" {
				base = v
			} else {
				ov[k] = v
			}
		}
		if err := m.dst.set(m.name == "dark", base, ov); err != nil {
			return nil, fmt.Errorf("%s: colors.%s: %w", Path(d), m.name, err)
		}
	}
	f.OfficeSet = raw.Office.Set
	if err := raw.Office.TV.Jellyfin.Check(); err != nil {
		return nil, fmt.Errorf("%s: %w", Path(d), err)
	}
	f.Jellyfin = raw.Office.TV.Jellyfin
	return f, nil
}

// Check refuses a Jellyfin with a bad url, or a url without a playlist; the
// playlist and user names only need no control characters (Save's
// strconv.Quote would write one as \x.., which TOML refuses).
func (t Jellyfin) Check() error {
	if t == (Jellyfin{}) {
		return nil
	}
	if t.URL == "" || t.Playlist == "" {
		return fmt.Errorf("office.tv.jellyfin: set both url and playlist")
	}
	if _, err := TVOrigin(t.URL); err != nil {
		return err
	}
	for _, v := range []string{t.Playlist, t.User} {
		if strings.ContainsFunc(v, unicode.IsControl) || len(v) > 200 {
			return fmt.Errorf("office.tv: a name is at most 200 bytes, with no control characters")
		}
	}
	return nil
}

// Save writes dashboard.toml atomically with only the changed tokens.
func (f *File) Save(d machine.Dirs) error {
	var b strings.Builder
	fmt.Fprintf(&b, "schema = %d\n", SchemaVersion)
	for i, m := range []struct {
		name string
		mode Mode
	}{{"light", f.Light}, {"dark", f.Dark}} {
		base := m.mode.Base
		if base == "" {
			base = defaultBase
		}
		fmt.Fprintf(&b, "\n[colors.%s]\nbase = %s\n", m.name, strconv.Quote(base))
		for _, tok := range Tokens {
			if v, ok := m.mode.Overrides[tok]; ok && v != presets[base][i][tok] {
				fmt.Fprintf(&b, "%s = %s\n", tok, strconv.Quote(v))
			}
		}
	}
	if f.OfficeSet != "" {
		fmt.Fprintf(&b, "\n[office]\nset = %s\n", strconv.Quote(f.OfficeSet))
	}
	if j := f.Jellyfin; j != (Jellyfin{}) {
		fmt.Fprintf(&b, "\n[office.tv.jellyfin]\nurl = %s\nplaylist = %s\n", strconv.Quote(j.URL), strconv.Quote(j.Playlist))
		if j.User != "" {
			fmt.Fprintf(&b, "user = %s\n", strconv.Quote(j.User))
		}
	}
	if err := os.MkdirAll(d.Config, 0o755); err != nil {
		return err
	}
	return tomlfile.WriteAtomic(Path(d), []byte(b.String()), 0o644)
}

func (f *File) mode(dark bool) *Mode {
	if dark {
		return &f.Dark
	}
	return &f.Light
}

// Set changes one mode: base "" keeps the preset; overrides map editable
// tokens to #RRGGBB (stored upper-cased). Nothing changes on an error.
func (f *File) Set(dark bool, base string, overrides map[string]string) error {
	m := f.mode(dark)
	next := Mode{Base: m.Base, Overrides: map[string]string{}}
	for k, v := range m.Overrides {
		next.Overrides[k] = v
	}
	if err := next.set(dark, base, overrides); err != nil {
		return err
	}
	*m = next
	return nil
}

// set applies base and overrides, then drops overrides equal to the base
// preset's value so memory matches what Save writes.
func (m *Mode) set(dark bool, base string, overrides map[string]string) error {
	var errs []error
	if base != "" {
		if _, ok := presets[base]; !ok {
			errs = append(errs, fmt.Errorf("unknown preset %q (presets: %s)", base, strings.Join(PresetNames, ", ")))
		} else {
			if m.Base != base {
				m.Overrides = nil // they were changes to the other preset (D332)
			}
			m.Base = base
		}
	}
	if m.Base == "" {
		m.Base = defaultBase
	}
	if m.Overrides == nil {
		m.Overrides = map[string]string{}
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, tok := range keys {
		v := overrides[tok]
		switch {
		case slices.Contains(Fixed, tok):
			errs = append(errs, fmt.Errorf("%s is fixed by the preset", tok))
		case !slices.Contains(Tokens, tok):
			errs = append(errs, fmt.Errorf("unknown token %q (tokens: %s)", tok, strings.Join(Tokens, ", ")))
		case !validHex(v):
			errs = append(errs, fmt.Errorf("%s: %q is not #RRGGBB", tok, v))
		default:
			m.Overrides[tok] = strings.ToUpper(v)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	i := 0
	if dark {
		i = 1
	}
	for tok, v := range m.Overrides {
		if presets[m.Base][i][tok] == v {
			delete(m.Overrides, tok)
		}
	}
	return nil
}

func validHex(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	_, err := strconv.ParseUint(s[1:], 16, 32)
	return err == nil
}

// Reset drops one mode's overrides and keeps its preset.
func (f *File) Reset(dark bool) { f.mode(dark).Overrides = map[string]string{} }

// Colors is one mode's preset with its overrides applied: all 15 tokens.
func (f *File) Colors(dark bool) map[string]string {
	m := f.mode(dark)
	base := m.Base
	if _, ok := presets[base]; !ok {
		base = defaultBase
	}
	i := 0
	if dark {
		i = 1
	}
	c := make(map[string]string, len(Tokens)+len(Fixed))
	for k, v := range presets[base][i] {
		c[k] = v
	}
	for k, v := range m.Overrides {
		if slices.Contains(Tokens, k) {
			c[k] = v
		}
	}
	return c
}

// WorktreeColor is one worktree color: Fill with Ink on it while the
// worktree runs, Soft with SoftInk while it is stopped.
type WorktreeColor struct {
	Fill    string `json:"fill"`
	Ink     string `json:"ink"`
	Soft    string `json:"soft"`
	SoftInk string `json:"soft_ink"`
}

// worktreeHues is the hue each place after the base worktree's is a shade
// of, in every preset, so a worktree keeps its hue when the preset changes
// (D332). "+" marks a hue's second, darker shade.
var worktreeHues = []string{"magenta", "purple+", "yellow", "cyan", "orange", "blue", "green", "purple", "orange+", "blue+", "yellow+", "red"}

// Worktrees are one mode's worktree colors, the base worktree's first. A hue
// the user changed changes its worktrees too.
func (f *File) Worktrees(dark bool) []WorktreeColor {
	m, i := f.mode(dark), 0
	if dark {
		i = 1
	}
	fills, ok := worktreeFills[m.Base]
	if !ok {
		fills = worktreeFills[defaultBase]
	}
	c := f.Colors(dark)
	var out []WorktreeColor
	for n, fill := range strings.Fields(fills[i]) {
		if n > 0 {
			hue, second := strings.CutSuffix(worktreeHues[n-1], "+")
			if own, ok := m.Overrides[hue]; ok {
				if fill = own; second {
					fill = blend(own, "#000000", 0.65)
				}
			}
		}
		if p := strings.Split(fill, "/"); len(p) == 4 {
			out = append(out, WorktreeColor{p[0], p[1], p[2], p[3]})
			continue
		}
		w := WorktreeColor{Fill: fill, Ink: Ink(fill, c), Soft: blend(fill, c["bg2"], 0.34), SoftInk: fill}
		if m.Base == "contrast" {
			w.Ink = readable(fill) // as strong as it gets
		}
		for t := 9; t >= 0 && Contrast(w.SoftInk, w.Soft) < 4.5; t-- {
			w.SoftInk = blend(fill, readable(w.Soft), float64(t)/10)
		}
		out = append(out, w)
	}
	return out
}

// Ink is the text on fill in the theme's own colors c: its lightest one where
// white would be readable, else its darkest, and nearer to white or black
// only as far as 4.5:1 needs.
func Ink(fill string, c map[string]string) string {
	end := readable(fill)
	own := slices.MinFunc([]string{c["bg"], c["bg2"], c["text"]}, func(a, b string) int {
		return cmp.Compare(Contrast(a, end), Contrast(b, end))
	})
	for t := 10; t > 0; t-- {
		if s := blend(own, end, float64(t)/10); Contrast(s, fill) >= 4.5 {
			return s
		}
	}
	return end
}

// readable is white, or black where white is below 4.5:1 on hex: one of the
// two always reaches it.
func readable(hex string) string {
	if Contrast("#FFFFFF", hex) < 4.5 {
		return "#000000"
	}
	return "#FFFFFF"
}

// blend is a at share t with b, both #RRGGBB.
func blend(a, b string, t float64) string {
	var x, y [3]int
	fmt.Sscanf(a, "#%02X%02X%02X", &x[0], &x[1], &x[2])
	fmt.Sscanf(b, "#%02X%02X%02X", &y[0], &y[1], &y[2])
	for i := range x {
		x[i] = int(math.Round(float64(x[i])*t + float64(y[i])*(1-t)))
	}
	return fmt.Sprintf("#%02X%02X%02X", x[0], x[1], x[2])
}

func luminance(hex string) float64 {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil || len(hex) != 7 {
		return 0
	}
	ch := func(v uint64) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(n>>16&0xFF) + 0.7152*ch(n>>8&0xFF) + 0.0722*ch(n&0xFF)
}

// Contrast is the WCAG contrast ratio of two #RRGGBB colors (1 to 21).
func Contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Warnings names each editable token other than bg and bg2 whose contrast
// against bg is below 4.5:1, in editor order.
func Warnings(c map[string]string) []string {
	var w []string
	for _, tok := range Tokens {
		if tok == "bg" || tok == "bg2" {
			continue
		}
		v, ok := c[tok]
		if !ok {
			continue
		}
		if r := Contrast(v, c["bg"]); r < 4.5 {
			w = append(w, fmt.Sprintf("%s: contrast %.1f:1 against bg (below 4.5:1)", tok, r))
		}
	}
	return w
}
