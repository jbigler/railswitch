package requests

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// OpenFile, in a worktree's attachments, names the request its agent is to
// report on: {"id": "…"}, "" for none. Containers can only read it.
const OpenFile = "open.json"

type openFile struct {
	ID string `json:"id"`
}

// writeOpen writes OpenFile for l when it says something else.
func writeOpen(ws, slug string, l *List) error {
	want := openFile{ID: l.Sending}
	if r := l.Open(); r != nil {
		want.ID = ""
		if r.Reports {
			want.ID = r.ID
		}
	}
	path := filepath.Join(attachments.Dir(ws, slug), OpenFile)
	var have openFile
	data, err := safefile.Read(path, 4096)
	if err == nil {
		err = json.Unmarshal(data, &have)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err == nil && have == want {
		return nil
	}
	if data, err = json.Marshal(want); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return tomlfile.WriteAtomic(path, data, 0o644)
}

// Limits of a report, which railswitch-report holds an agent to (in
// characters; internal/render).
const (
	MaxSummary     = 500
	MaxSuggestion  = 200
	MaxSuggestions = 4
)

// Report is what an agent says of a request with railswitch-report (D301).
type Report struct {
	ID          string   `json:"id"`
	State       string   `json:"state"` // "done" or "needs-you"
	Summary     string   `json:"summary"`
	Suggestions []string `json:"suggestions"`
	TS          int64    `json:"ts"`
}

// ReadReport is the report at path, nil for none. A container
// writes it, so it is hostile: one that is no report is none, and a
// suggested answer the user couldn't see all of on its button is left out.
func ReadReport(path string) *Report {
	data, err := safefile.Read(path, 64<<10)
	var r Report
	if err != nil || json.Unmarshal(data, &r) != nil || r.State != "done" && r.State != "needs-you" {
		return nil
	}
	r.Summary = Line(r.Summary, MaxSummary)
	kept := []string{}
	for _, s := range r.Suggestions {
		if s = strings.TrimSpace(s); s != "" && s == Line(s, MaxSuggestion) && strings.IndexFunc(s, safefile.Invisible) < 0 && !slices.Contains(kept, s) && len(kept) < MaxSuggestions {
			kept = append(kept, s)
		}
	}
	if r.Suggestions = kept; r.State == "done" || len(kept) == 0 {
		r.Suggestions = nil
	}
	return &r
}

// Line is s on one line, printable, at most n characters.
func Line(s string, n int) string {
	s = strings.Join(strings.Fields(safefile.Printable(strings.ToValidUTF8(s, " "))), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}
