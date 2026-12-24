// Package attachments keeps a worktree's annotated and recorded requests
// (D255, D256, D263–D268):
// what the browser extension sent, checked, written as files the
// worktree's agents read through a read-only mount, with a record of
// each request's delivery. Everything in a request came from a web page
// or the user's browser, so it is checked as hostile, and railswitch
// names every file it writes.
package attachments

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig: the viewport screenshots
	_ "image/png"  // DecodeConfig: the element screenshots
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// Rel is the workspace folder of every worktree's attachments,
// <Rel>/<slug>/<id>/.
const Rel = ".railswitch/attachments"

// Limits of a request (docs/extension.md).
const (
	MaxStdin       = 32 << 20
	MaxText        = 3 << 10
	MaxNote        = 1 << 10
	MaxURL         = 2 << 10
	MaxHTML        = 16 << 10
	MaxComments    = 20
	MaxComment     = 512
	MaxStyle       = 256
	MaxAnnotations = 10
	MaxPNG         = 2 << 20
	MaxJPEG        = 1 << 20
	MaxPixels      = 8000
	// Cap is the most a worktree's attachments may hold.
	Cap int64 = 500 << 20
	// maxRecord bounds request.json when it is read back.
	maxRecord = 64 << 10
)

// capBytes is Cap, lowered by tests.
var capBytes = Cap

// Statuses of a request's files, which requests.Update keeps: Queued while a
// request in the worktree's list needs them, Sent once all that had them are
// finished (makeRoom may remove them). A recorded one adds Processing and
// Failed, before it joins the list.
const (
	Queued = "queued"
	Sent   = "sent"
)

// StyleKeys are the computed styles an annotation may carry.
var StyleKeys = []string{"display", "position", "width", "height", "margin", "padding", "color", "background-color", "font-family", "font-size", "font-weight", "line-height", "border", "gap"}

var idRE = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{4}$`)

// ValidID reports whether id is a request id.
func ValidID(id string) bool { return idRE.MatchString(id) }

// Box is a rectangle in CSS pixels of the viewport.
type Box struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Viewport is the page's viewport in CSS pixels and its device pixel ratio.
type Viewport struct {
	W   float64 `json:"w"`
	H   float64 `json:"h"`
	DPR float64 `json:"dpr"`
}

// Annotation is one element or area the user marked.
type Annotation struct {
	Kind       string            `json:"kind"` // element or area
	Note       string            `json:"note"`
	URL        string            `json:"url"`
	Viewport   Viewport          `json:"viewport"`
	Box        Box               `json:"box"`
	HTML       string            `json:"html"`
	Comments   []string          `json:"comments"`
	Styles     map[string]string `json:"styles"`
	Screenshot string            `json:"screenshot"` // data:image/png;base64,…
	Context    string            `json:"context"`    // data:image/jpeg;base64,…, or ""
}

// Request is an annotated request as agent request reads it on stdin.
type Request struct {
	V           int          `json:"v"`
	Text        string       `json:"text"`
	Annotations []Annotation `json:"annotations"`
}

// Checked is a request that passed Parse, with its screenshots decoded.
type Checked struct {
	Request
	png  [][]byte
	jpeg [][]byte
}

// Parse decodes and checks a request whose pages must be on host (the
// worktree's app host, no port).
func Parse(data []byte, host string) (*Checked, error) {
	if len(data) > MaxStdin {
		return nil, fmt.Errorf("agent request: more than %d bytes", MaxStdin)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Request
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("agent request: %w", err)
	}
	if r.V != 1 {
		return nil, fmt.Errorf("agent request: version %d is not 1: update railswitch", r.V)
	}
	if err := text("text", r.Text, MaxText, true); err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Text) == "" {
		return nil, errors.New("agent request: the request has no text")
	}
	if len(r.Annotations) == 0 || len(r.Annotations) > MaxAnnotations {
		return nil, fmt.Errorf("agent request: %d annotations: 1 to %d", len(r.Annotations), MaxAnnotations)
	}
	c := &Checked{Request: r}
	for i := range r.Annotations {
		a := &c.Annotations[i]
		png, jpeg, err := check(a, host)
		if err != nil {
			return nil, fmt.Errorf("agent request: annotation %d: %w", i+1, err)
		}
		c.png = append(c.png, png)
		c.jpeg = append(c.jpeg, jpeg)
	}
	return c, nil
}

func check(a *Annotation, host string) (png, jpeg []byte, err error) {
	if a.Kind != "element" && a.Kind != "area" {
		return nil, nil, fmt.Errorf("kind %q is not element or area", a.Kind)
	}
	for _, f := range []struct {
		name, s string
		max     int
		lines   bool
	}{{"note", a.Note, MaxNote, true}, {"url", a.URL, MaxURL, false}, {"html", a.HTML, MaxHTML, true}} {
		if err := text(f.name, f.s, f.max, f.lines); err != nil {
			return nil, nil, err
		}
	}
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, nil, fmt.Errorf("url %q is not an http(s) address", safefile.Printable(a.URL))
	}
	if !strings.EqualFold(u.Hostname(), host) {
		return nil, nil, fmt.Errorf("url %q is not on the worktree's host %s", safefile.Printable(a.URL), host)
	}
	if len(a.Comments) > MaxComments {
		return nil, nil, fmt.Errorf("%d comments: at most %d", len(a.Comments), MaxComments)
	}
	for _, s := range a.Comments {
		if err := text("comment", s, MaxComment, true); err != nil {
			return nil, nil, err
		}
	}
	for k, v := range a.Styles {
		if !slices.Contains(StyleKeys, k) {
			return nil, nil, fmt.Errorf("style %q is not one of %s", safefile.Printable(k), strings.Join(StyleKeys, ", "))
		}
		if err := text("style "+k, v, MaxStyle, false); err != nil {
			return nil, nil, err
		}
	}
	for _, n := range []float64{a.Box.X, a.Box.Y, a.Box.W, a.Box.H, a.Viewport.W, a.Viewport.H, a.Viewport.DPR} {
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e6 {
			return nil, nil, errors.New("a box or viewport number is out of range")
		}
	}
	if a.Box.W < 0 || a.Box.H < 0 || a.Viewport.W <= 0 || a.Viewport.H <= 0 || a.Viewport.DPR <= 0 {
		return nil, nil, errors.New("a box or viewport size is not positive")
	}
	if png, err = picture(a.Screenshot, "png", MaxPNG); err != nil {
		return nil, nil, fmt.Errorf("screenshot: %w", err)
	}
	if a.Context != "" {
		if jpeg, err = picture(a.Context, "jpeg", MaxJPEG); err != nil {
			return nil, nil, fmt.Errorf("context: %w", err)
		}
	}
	return png, jpeg, nil
}

// text refuses s over max bytes, not UTF-8, or with a control character
// (line breaks and tabs allowed when lines).
func text(name, s string, max int, lines bool) error {
	if len(s) > max {
		return fmt.Errorf("agent request: %s: more than %d bytes", name, max)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("agent request: %s: not UTF-8", name)
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && (r == '\n' || r == '\t')) {
			return fmt.Errorf("agent request: %s: control character %U", name, r)
		}
	}
	return nil
}

// picture decodes a data URL of an image of format, at most max bytes and
// MaxPixels a side, that decodes as what it claims.
func picture(s, format string, max int) ([]byte, error) {
	b64, ok := strings.CutPrefix(s, "data:image/"+format+";base64,")
	if !ok {
		return nil, fmt.Errorf("not a data:image/%s;base64 address", format)
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > max+2 {
		return nil, fmt.Errorf("larger than %d bytes", max)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("base64: %w", err)
	}
	if len(data) > max {
		return nil, fmt.Errorf("larger than %d bytes", max)
	}
	cfg, got, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("not an image: %w", err)
	}
	if got != format {
		return nil, fmt.Errorf("a %s image, not %s", got, format)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxPixels || cfg.Height > MaxPixels {
		return nil, fmt.Errorf("%d × %d pixels: at most %d a side", cfg.Width, cfg.Height, MaxPixels)
	}
	return data, nil
}

// Record is a request's request.json, and a row of agent request ls.
type Record struct {
	Schema      int    `json:"schema"`
	ID          string `json:"id"`
	Created     int64  `json:"created_ms"` // Unix milliseconds: orders requests of one second
	Status      string `json:"status"`
	Text        string `json:"text"`
	Annotations int    `json:"annotations"`
	Bytes       int64  `json:"bytes"`
	// Kind is KindAnnotated or KindRecorded; a record written before
	// recordings has none and reads as annotated.
	Kind       string `json:"kind"`
	DurationMS int64  `json:"duration_ms,omitempty"` // a recording's length
	Error      string `json:"error,omitempty"`       // why a recording failed
}

// Dir is worktree slug's attachments folder.
func Dir(ws, slug string) string { return filepath.Join(ws, filepath.FromSlash(Rel), slug) }

// WorkDir is worktree slug's scratch folder, beside its attachments and
// out of the agents' view: uploads being written and recordings being
// processed. A slug never starts with a dot, so it names no worktree; wt
// rm removes it.
func WorkDir(ws, slug string) string {
	return filepath.Join(ws, filepath.FromSlash(Rel), "."+slug+".work")
}

// Scratch is a new, empty folder name in worktree slug's WorkDir.
func Scratch(ws, slug, name string) (string, error) {
	if err := os.MkdirAll(WorkDir(ws, slug), 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(WorkDir(ws, slug), name)
	if err := os.RemoveAll(p); err != nil {
		return "", err
	}
	return p, os.Mkdir(p, 0o700)
}

// staleWork is how old a scratch folder is when nothing can still be
// using it: longer than an upload or a processing run takes.
const staleWork = time.Hour

// Sweep removes what a killed upload or processing run left in worktree
// slug's WorkDir: folders older than staleWork.
func Sweep(ws, slug string, now time.Time) error {
	ents, err := os.ReadDir(WorkDir(ws, slug))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil || now.Sub(fi.ModTime()) < staleWork {
			continue
		}
		errs = append(errs, os.RemoveAll(filepath.Join(WorkDir(ws, slug), e.Name())))
	}
	return errors.Join(errs...)
}

// Message is what the agent is typed for request id: the user's text, then
// a line naming the request's file in mount (the folder as the agent sees
// it).
func Message(text, id string, n int, mount string) string {
	s := "s"
	if n == 1 {
		s = ""
	}
	return fmt.Sprintf("%s\n\n[Annotated request %s: %d annotation%s, details in %s/%s/request.md]", strings.TrimRight(text, "\n\t "), id, n, s, mount, id)
}

// Message is what an agent is typed for r: text, then a line naming r's file
// in mount.
func (r Record) Message(text, mount string) string {
	if r.Kind == KindRecorded {
		return RecordedMessage(text, r.ID, r.DurationMS, mount)
	}
	return Message(text, r.ID, r.Annotations, mount)
}

// Hand gives request id, sent to worktree from's agent, to worktree to
// (D282), and with move takes it from from. Its files are linked: none is
// ever changed in place. One that to has already is left as it is, so a try
// cut short can be made again.
func Hand(ws, from, to, id string, move bool) (Record, error) {
	r, err := Get(ws, to, id)
	if errors.Is(err, fs.ErrNotExist) {
		r, err = link(ws, from, to, id)
	}
	if err != nil || !move {
		return r, err
	}
	return r, Remove(ws, from, id, true)
}

func link(ws, from, to, id string) (Record, error) {
	gone := fmt.Errorf("request %s is gone: it was removed, or went to another worktree", id)
	unlock, err := lockExisting(ws, from)
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, gone
	}
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	r, err := read(ws, from, id)
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, gone
	}
	if err != nil {
		return Record{}, err
	}
	unlockTo, err := lock(ws, to)
	if err != nil {
		return Record{}, err
	}
	defer unlockTo()
	if err := makeRoom(ws, to, r.Bytes); err != nil {
		return Record{}, err
	}
	src := filepath.Join(Dir(ws, from), id)
	ents, err := os.ReadDir(src)
	if err != nil {
		return Record{}, err
	}
	tmp, err := Scratch(ws, to, "tmp-"+id)
	if err != nil {
		return Record{}, err
	}
	for _, e := range ents {
		if err := os.Link(filepath.Join(src, e.Name()), filepath.Join(tmp, e.Name())); err != nil {
			return Record{}, errors.Join(err, os.RemoveAll(tmp))
		}
	}
	if err := os.Rename(tmp, filepath.Join(Dir(ws, to), id)); err != nil {
		return Record{}, errors.Join(err, os.RemoveAll(tmp))
	}
	return r, nil
}

// NewID is a request id for now: sortable by time, then four random hex digits.
func NewID(now time.Time) string {
	b := make([]byte, 2)
	rand.Read(b)
	return IDAt(now, uint16(b[0])<<8|uint16(b[1]))
}

// IDAt is the request id for t that ends in n: the same one for the same two.
func IDAt(t time.Time, n uint16) string {
	return fmt.Sprintf("%s-%04x", t.Format("20060102-150405"), n)
}

// Write stores request c as id in worktree slug's attachments, removing
// the oldest requests that aren't queued while the folder would pass Cap,
// and refusing it when the queued ones alone leave no room. mount is the
// folder as the agents see it, for request.md's paths. It returns the
// record, status Queued.
func Write(ws, slug, id string, c *Checked, mount string, now time.Time) (Record, error) {
	if !ValidID(id) {
		return Record{}, fmt.Errorf("agent request: %q is not a request id", id)
	}
	files := map[string][]byte{"request.md": []byte(Markdown(c, id, mount))}
	for i := range c.Annotations {
		files[fmt.Sprintf("%d.png", i+1)] = c.png[i]
		if c.jpeg[i] != nil {
			files[fmt.Sprintf("%d-context.jpg", i+1)] = c.jpeg[i]
		}
	}
	rec := Record{Schema: 1, ID: id, Kind: KindAnnotated, Created: now.UnixMilli(), Status: Queued, Text: c.Text, Annotations: len(c.Annotations)}
	for _, d := range files {
		rec.Bytes += int64(len(d))
	}
	rec.Bytes += 1 << 10 // request.json
	unlock, err := lock(ws, slug)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	if err := makeRoom(ws, slug, rec.Bytes); err != nil {
		return Record{}, err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return Record{}, err
	}
	files["request.json"] = data
	tmp, err := Scratch(ws, slug, "tmp-"+id)
	if err != nil {
		return Record{}, err
	}
	for name, d := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), d, 0o600); err != nil {
			os.RemoveAll(tmp)
			return Record{}, err
		}
	}
	if err := os.Rename(tmp, filepath.Join(Dir(ws, slug), id)); err != nil {
		os.RemoveAll(tmp)
		return Record{}, err
	}
	return rec, nil
}

// makeRoom removes the oldest requests that aren't queued or being
// processed until need more bytes fit under Cap; called under the lock.
func makeRoom(ws, slug string, need int64) error {
	recs, err := List(ws, slug)
	if err != nil {
		return err
	}
	var total int64
	for _, r := range recs {
		total += r.Bytes
	}
	for i := len(recs) - 1; i >= 0 && total+need > capBytes; i-- { // List is newest first
		if recs[i].Status == Queued || recs[i].Status == Processing {
			continue
		}
		if err := os.RemoveAll(filepath.Join(Dir(ws, slug), recs[i].ID)); err != nil {
			return err
		}
		total -= recs[i].Bytes
	}
	if total+need > capBytes {
		return fmt.Errorf("agent request: the queued requests of %s hold %d MB of the %d MB its attachments may use: deliver or remove some (railswitch agent request rm)", slug, total>>20, capBytes>>20)
	}
	return nil
}

// List is worktree slug's requests, newest first; none when it has no folder.
func List(ws, slug string) ([]Record, error) {
	ents, err := os.ReadDir(Dir(ws, slug))
	if errors.Is(err, fs.ErrNotExist) {
		return []Record{}, nil
	}
	if err != nil {
		return nil, err
	}
	recs := []Record{}
	for _, e := range ents {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		r, err := read(ws, slug, e.Name())
		if err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	slices.SortFunc(recs, func(a, b Record) int {
		if a.Created != b.Created {
			return cmp.Compare(b.Created, a.Created)
		}
		return strings.Compare(b.ID, a.ID)
	})
	return recs, nil
}

func read(ws, slug, id string) (Record, error) {
	p := filepath.Join(Dir(ws, slug), id, "request.json")
	data, err := safefile.Read(p, maxRecord)
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return Record{}, fmt.Errorf("%s: %w", p, err)
	}
	if r.Schema > 1 {
		return Record{}, fmt.Errorf("%s was written by a newer railswitch (schema %d)", p, r.Schema)
	}
	r.ID = id
	if r.Kind == "" {
		r.Kind = KindAnnotated
	}
	return r, nil
}

// Update applies fn to request id's record under the lock and writes it;
// a request removed meanwhile is no error and fn doesn't run.
func Update(ws, slug, id string, fn func(*Record)) error {
	if !ValidID(id) {
		return fmt.Errorf("agent request: %q is not a request id", id)
	}
	unlock, err := lockExisting(ws, slug)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	r, err := read(ws, slug, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	fn(&r)
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tomlfile.WriteAtomic(filepath.Join(Dir(ws, slug), id, "request.json"), data, 0o600)
}

// Remove deletes request id; a missing one is an error unless quiet.
func Remove(ws, slug, id string, quiet bool) error {
	if !ValidID(id) {
		return fmt.Errorf("agent request: %q is not a request id", id)
	}
	unlock, err := lockExisting(ws, slug)
	if errors.Is(err, fs.ErrNotExist) {
		if quiet {
			return nil
		}
		return fmt.Errorf("agent request: %s has no request %s", slug, id)
	}
	if err != nil {
		return err
	}
	defer unlock()
	dir := filepath.Join(Dir(ws, slug), id)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		if quiet {
			return nil
		}
		return fmt.Errorf("agent request: %s has no request %s", slug, id)
	}
	return os.RemoveAll(dir)
}

// lock flocks worktree slug's attachments, creating its folder (0700); the
// lock file sits beside the folder, not in what the agents see.
func lock(ws, slug string) (func(), error) {
	if err := os.MkdirAll(Dir(ws, slug), 0o700); err != nil {
		return nil, err
	}
	return flock(ws, slug)
}

// lockExisting is lock for a change to requests that are there: a
// worktree whose attachments wt rm removed (a recording still being
// processed) gets fs.ErrNotExist, and nothing is made again.
func lockExisting(ws, slug string) (func(), error) {
	if _, err := os.Lstat(Dir(ws, slug)); err != nil {
		return nil, err
	}
	return flock(ws, slug)
}

func flock(ws, slug string) (func(), error) {
	p := Dir(ws, slug) + ".lock"
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", p, err)
	}
	return func() { f.Close() }, nil
}
