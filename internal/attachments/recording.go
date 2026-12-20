package attachments

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// Limits of a recorded request (docs/recordings.md, D263–D265).
const (
	// MaxVideo is the most a recording's video may be.
	MaxVideo = 150 << 20
	// minVideo is the least: a WebM header and a frame.
	minVideo = 1 << 10
	// MaxMeta bounds the request JSON line before the video.
	MaxMeta = 2 << 20
	// MaxDuration is the longest recording, with a little room past the
	// recorder's 5 minute stop.
	MaxDuration = 5*60*1000 + 10*1000
	// MaxActions is the most actions a recording's log may hold.
	MaxActions = 500
	// MaxActionHTML bounds one clicked element's HTML: the timeline puts it
	// in front of the agent, so it is kept short (D268).
	MaxActionHTML = 2 << 10
	// MaxLabel bounds an action's element label, text and field name.
	MaxLabel = 256
)

// Kinds of a request.
const (
	KindAnnotated = "annotated"
	KindRecorded  = "recorded"
)

// Statuses a recorded request adds (D267).
const (
	Processing = "processing"
	Failed     = "failed"
)

// Files of a recorded request's folder.
const (
	UploadFile    = "upload.webm"    // the video as the browser recorded it, until processed
	VideoFile     = "recording.webm" // the video remuxed so a player seeks it
	RecordingFile = "recording.json" // the checked request: note, URL, action log
	TimelineFile  = "timeline.json"  // the timeline, for the Requests tab
)

// Action is one entry of a recording's action log (D264).
type Action struct {
	TMS      int64    `json:"t_ms"` // since the recording started
	Kind     string   `json:"kind"` // click, navigate, scroll or focus
	URL      string   `json:"url"`
	Box      *Box     `json:"box,omitempty"`      // click
	Label    string   `json:"label,omitempty"`    // click: tag#id or tag.class
	Text     string   `json:"text,omitempty"`     // click: the element's text
	HTML     string   `json:"html,omitempty"`     // click: its HTML, trimmed
	Comments []string `json:"comments,omitempty"` // click: comments before it and its ancestors
	Y        float64  `json:"y,omitempty"`        // scroll: where it stopped, CSS px
	Field    string   `json:"field,omitempty"`    // focus: the field's name or label, never its value
}

// Recording is a recorded request's JSON line, as agent request
// --recording reads it before the video.
type Recording struct {
	V          int    `json:"v"`
	Text       string `json:"text"` // the user's note, may be empty
	URL        string `json:"url"`
	DurationMS int64  `json:"duration_ms"`
	// VideoBytes is the video's exact size: a shorter one is an upload
	// cut off, never a recording.
	VideoBytes int64    `json:"video_bytes"`
	Viewport   Viewport `json:"viewport"`
	Actions    []Action `json:"actions"`
}

// ParseRecording decodes and checks a recording's JSON line, whose pages
// must be on host.
func ParseRecording(data []byte, host string) (*Recording, error) {
	if len(data) > MaxMeta {
		return nil, fmt.Errorf("agent request: the recording's request is more than %d bytes", MaxMeta)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Recording
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("agent request: %w", err)
	}
	if r.V != 1 {
		return nil, fmt.Errorf("agent request: version %d is not 1: update railswitch", r.V)
	}
	if err := text("text", r.Text, MaxText, true); err != nil {
		return nil, err
	}
	if err := pageURL(r.URL, host); err != nil {
		return nil, fmt.Errorf("agent request: %w", err)
	}
	if r.VideoBytes < minVideo || r.VideoBytes > MaxVideo {
		return nil, fmt.Errorf("agent request: a video of %d bytes: %d to %d MB", r.VideoBytes, minVideo, MaxVideo>>20)
	}
	if r.DurationMS < 0 || r.DurationMS > MaxDuration {
		return nil, fmt.Errorf("agent request: a recording of %d ms: at most %d", r.DurationMS, MaxDuration)
	}
	for _, n := range []float64{r.Viewport.W, r.Viewport.H, r.Viewport.DPR} {
		if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 || n > 1e6 {
			return nil, errors.New("agent request: the viewport is out of range")
		}
	}
	if len(r.Actions) > MaxActions {
		return nil, fmt.Errorf("agent request: %d actions: at most %d", len(r.Actions), MaxActions)
	}
	if r.Actions == nil {
		r.Actions = []Action{}
	}
	var last int64
	for i, a := range r.Actions {
		if err := checkAction(a, host, r.DurationMS); err != nil {
			return nil, fmt.Errorf("agent request: action %d: %w", i+1, err)
		}
		if a.TMS < last {
			return nil, fmt.Errorf("agent request: action %d is out of time order", i+1)
		}
		last = a.TMS
	}
	return &r, nil
}

func checkAction(a Action, host string, dur int64) error {
	if a.TMS < 0 || a.TMS > dur+1000 {
		return fmt.Errorf("its time %d ms is outside the recording", a.TMS)
	}
	if err := pageURL(a.URL, host); err != nil {
		return err
	}
	for _, f := range []struct {
		name, s string
		max     int
		lines   bool
	}{{"label", a.Label, MaxLabel, false}, {"text", a.Text, MaxLabel, false}, {"html", a.HTML, MaxActionHTML, true}, {"field", a.Field, MaxLabel, false}} {
		if err := text(f.name, f.s, f.max, f.lines); err != nil {
			return err
		}
	}
	if len(a.Comments) > MaxComments {
		return fmt.Errorf("%d comments: at most %d", len(a.Comments), MaxComments)
	}
	for _, s := range a.Comments {
		if err := text("comment", s, MaxComment, true); err != nil {
			return err
		}
	}
	nums := []float64{a.Y}
	if a.Box != nil {
		nums = append(nums, a.Box.X, a.Box.Y, a.Box.W, a.Box.H)
	}
	for _, n := range nums {
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e7 {
			return errors.New("a number is out of range")
		}
	}
	switch a.Kind {
	case "click":
		if a.Box == nil {
			return errors.New("a click without its box")
		}
	case "navigate", "scroll":
	case "focus":
		if a.Field == "" {
			return errors.New("a focus without its field")
		}
	default:
		return fmt.Errorf("kind %q is not click, navigate, scroll or focus", safefile.Printable(a.Kind))
	}
	return nil
}

// pageURL refuses s unless it is an http(s) address on host.
func pageURL(s, host string) error {
	if err := text("url", s, MaxURL, false); err != nil {
		return err
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return fmt.Errorf("url %q is not an http(s) address", safefile.Printable(s))
	}
	if !strings.EqualFold(u.Hostname(), host) {
		return fmt.Errorf("url %q is not on the worktree's host %s", safefile.Printable(s), host)
	}
	return nil
}

// ReadRecordingStream reads what agent request --recording takes on
// stdin: one JSON line, then the video.
func ReadRecordingStream(r io.Reader, host string) (*Recording, io.Reader, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	line, err := readLine(br, MaxMeta)
	if err != nil {
		return nil, nil, err
	}
	rec, err := ParseRecording(line, host)
	if err != nil {
		return nil, nil, err
	}
	return rec, br, nil
}

func readLine(br *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > max {
			return nil, fmt.Errorf("agent request: the recording's request is more than %d bytes", max)
		}
		if err == nil {
			return bytes.TrimRight(line, "\r\n"), nil
		}
		if err != bufio.ErrBufferFull {
			return nil, fmt.Errorf("agent request: the recording's request line: %w", err)
		}
	}
}

// webmMagic is the EBML header every WebM starts with.
var webmMagic = []byte{0x1A, 0x45, 0xDF, 0xA3}

// WriteRecording stores recorded request rec and its video (at most
// MaxVideo, a WebM) as id in worktree slug's attachments with status
// Processing, after making room as Write does. The video is streamed to a
// folder beside the attachments before the lock is taken.
func WriteRecording(ws, slug, id string, rec *Recording, video io.Reader, now time.Time) (Record, error) {
	if !ValidID(id) {
		return Record{}, fmt.Errorf("agent request: %q is not a request id", id)
	}
	if err := os.MkdirAll(Dir(ws, slug), 0o700); err != nil {
		return Record{}, err
	}
	if err := Sweep(ws, slug, now); err != nil {
		return Record{}, err
	}
	tmp, err := Scratch(ws, slug, "tmp-"+id)
	if err != nil {
		return Record{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(tmp)
		}
	}()
	n, err := writeVideo(filepath.Join(tmp, UploadFile), video, rec.VideoBytes)
	if err != nil {
		return Record{}, err
	}
	meta, err := json.Marshal(rec)
	if err != nil {
		return Record{}, err
	}
	r := Record{Schema: 1, ID: id, Kind: KindRecorded, Created: now.UnixMilli(), Status: Processing, Text: rec.Text, DurationMS: rec.DurationMS,
		Bytes: n + int64(len(meta)) + 1<<10}
	data, err := json.Marshal(r)
	if err != nil {
		return Record{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, RecordingFile), meta, 0o600); err != nil {
		return Record{}, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "request.json"), data, 0o600); err != nil {
		return Record{}, err
	}
	unlock, err := lock(ws, slug)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	// Processing writes about as much again: the remuxed video and frames.
	if err := makeRoom(ws, slug, 2*r.Bytes); err != nil {
		return Record{}, err
	}
	if err := os.Rename(tmp, filepath.Join(Dir(ws, slug), id)); err != nil {
		return Record{}, err
	}
	keep = true
	return r, nil
}

func writeVideo(p string, video io.Reader, want int64) (int64, error) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	head := make([]byte, len(webmMagic))
	if _, err := io.ReadFull(video, head); err != nil || !bytes.Equal(head, webmMagic) {
		return 0, errors.New("agent request: the recording is not a WebM video")
	}
	if _, err := f.Write(head); err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(video, want+1-int64(len(head))))
	if err != nil {
		return 0, fmt.Errorf("agent request: reading the video: %w", err)
	}
	n += int64(len(head))
	if n != want {
		return 0, fmt.Errorf("agent request: the video is %d bytes, not the %d its request says: the upload was cut off", n, want)
	}
	return n, f.Close()
}

// ReadRecording is recorded request id's checked request.
func ReadRecording(ws, slug, id string) (*Recording, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("agent request: %q is not a request id", id)
	}
	data, err := safefile.Read(filepath.Join(Dir(ws, slug), id, RecordingFile), MaxMeta)
	if err != nil {
		return nil, err
	}
	var r Recording
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Get is request id's record.
func Get(ws, slug, id string) (Record, error) {
	if !ValidID(id) {
		return Record{}, fmt.Errorf("agent request: %q is not a request id", id)
	}
	return read(ws, slug, id)
}

// RecordedMessage is what the agent is typed for recorded request id.
func RecordedMessage(text, id string, durationMS int64, mount string) string {
	line := fmt.Sprintf("[Recorded request %s: %s, timeline in %s/%s/request.md]", id, Clock(durationMS), mount, id)
	if t := strings.TrimRight(text, "\n\t "); strings.TrimSpace(t) != "" {
		return t + "\n\n" + line
	}
	return line
}

// Clock is ms as m:ss.
func Clock(ms int64) string {
	s := (ms + 500) / 1000
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// frameNameRE is a frame's file name.
var frameNameRE = regexp.MustCompile(`^[1-9][0-9]?\.jpg$`)

// FrameName reports whether name is a frame's file name.
func FrameName(name string) bool { return frameNameRE.MatchString(name) }

// Finish moves a processed recording's checked files from staged (frames
// n.jpg, VideoFile, TimelineFile, request.md: nothing else) into request
// id's folder, removing the upload and an earlier run's frames, and marks
// it Queued with its length and size. A request removed meanwhile is an
// error.
func Finish(ws, slug, id, staged string, durationMS int64) (Record, error) {
	if !ValidID(id) {
		return Record{}, fmt.Errorf("agent request: %q is not a request id", id)
	}
	unlock, err := lockExisting(ws, slug)
	if err != nil {
		return Record{}, err
	}
	defer unlock()
	dir := filepath.Join(Dir(ws, slug), id)
	r, err := read(ws, slug, id)
	if err != nil {
		return Record{}, err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return Record{}, err
	}
	for _, e := range ents {
		if FrameName(e.Name()) || e.Name() == "request.md" || e.Name() == TimelineFile {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return Record{}, err
			}
		}
	}
	news, err := os.ReadDir(staged)
	if err != nil {
		return Record{}, err
	}
	for _, e := range news {
		n := e.Name()
		if !e.Type().IsRegular() || !(FrameName(n) || n == VideoFile || n == TimelineFile || n == "request.md") {
			return Record{}, fmt.Errorf("agent request: processing left %q", safefile.Printable(n))
		}
		if err := os.Rename(filepath.Join(staged, n), filepath.Join(dir, n)); err != nil {
			return Record{}, err
		}
	}
	if err := os.Remove(filepath.Join(dir, UploadFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Record{}, err
	}
	var size int64
	ents, err = os.ReadDir(dir)
	if err != nil {
		return Record{}, err
	}
	for _, e := range ents {
		if fi, err := e.Info(); err == nil {
			size += fi.Size()
		}
	}
	r.Status, r.Error, r.DurationMS, r.Bytes = Queued, "", durationMS, size+1<<10
	data, err := json.Marshal(r)
	if err != nil {
		return Record{}, err
	}
	return r, tomlfile.WriteAtomic(filepath.Join(dir, "request.json"), data, 0o600)
}
