package web

import (
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/safefile"
)

// The Requests tab (D260): a worktree's annotated requests, from agent
// request ls --json, newest first; selected ones deleted as a job.

// requestsDoc is agent request ls --json.
type requestsDoc struct {
	Slug     string          `json:"slug"`
	Requests []requestRecord `json:"requests"`
}

type requestRecord struct {
	ID          string `json:"id"`
	CreatedMS   int64  `json:"created_ms"`
	Status      string `json:"status"`
	Text        string `json:"text"`
	Annotations int    `json:"annotations"`
	Bytes       int64  `json:"bytes"`
}

type requestsView struct {
	Slug, RmURL string
	Error       string
	Rows        []requestRow
	Queued      int
	Size        string
}

type requestRow struct {
	ID, When, Status, Line, Text, Size string
	Annotations                        int
	Shots                              []string // the element screenshots' URLs
}

// requestFileRE are the files of a request the tab shows: what agent
// request writes, by its names.
var requestFileRE = regexp.MustCompile(`^[0-9]{1,2}(\.png|-context\.jpg)$`)

func (s *Server) requestsPanel(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	base := worktreePath(p, wt.Slug)
	v := requestsView{Slug: wt.Slug, RmURL: base + "/requests/rm"}
	doc, err := readJSON[requestsDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "ls")
	if err != nil {
		v.Error = err.Error()
	}
	var total int64
	for _, rec := range doc.Requests {
		if !attachments.ValidID(rec.ID) {
			continue
		}
		line, _, _ := strings.Cut(rec.Text, "\n")
		row := requestRow{
			ID: rec.ID, Status: rec.Status, Annotations: rec.Annotations, Size: byteSize(rec.Bytes),
			When: time.UnixMilli(rec.CreatedMS).Local().Format("2006-01-02 15:04"),
			Line: cutRunes(safefile.Printable(line), 80), Text: cutRunes(rec.Text, 3072),
		}
		for i := 1; i <= min(rec.Annotations, attachments.MaxAnnotations); i++ {
			row.Shots = append(row.Shots, fmt.Sprintf("%s/request-file?id=%s&file=%d.png", base, rec.ID, i))
		}
		if rec.Status == attachments.Queued {
			v.Queued++
		}
		total += rec.Bytes
		v.Rows = append(v.Rows, row)
	}
	v.Size = byteSize(total)
	w.Header().Set("Cache-Control", "no-store")
	s.html(w, http.StatusOK, "requests-panel", v)
}

// requestFile serves a request's screenshot by exact name from its folder
// (D260: written only by agent request, after its checks).
func (s *Server) requestFile(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	id, name := r.URL.Query().Get("id"), r.URL.Query().Get("file")
	if !attachments.ValidID(id) || !requestFileRE.MatchString(name) {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	data, err := safefile.Read(filepath.Join(attachments.Dir(p.Workspace, wt.Slug), id, name), attachments.MaxPNG)
	if err != nil {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	ct := "image/png"
	if strings.HasSuffix(name, ".jpg") {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600") // a request's files never change
	_, _ = w.Write(data)
}

// requestsRemove deletes the selected requests (form values id), each one
// agent request ls lists, with agent request rm as a job.
func (s *Server) requestsRemove(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ids := r.PostForm["id"]
	if len(ids) == 0 || len(ids) > 200 {
		http.Error(w, "select the requests to delete", http.StatusBadRequest)
		return
	}
	doc, err := readJSON[requestsDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "ls")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for _, id := range ids {
		if !attachments.ValidID(id) || !slices.ContainsFunc(doc.Requests, func(rec requestRecord) bool { return rec.ID == id }) {
			http.Error(w, "no such request", http.StatusBadRequest)
			return
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	label := "delete request " + ids[0]
	if len(ids) > 1 {
		label = fmt.Sprintf("delete %d requests", len(ids))
	}
	argv := append([]string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "rm"}, ids...)
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: label, Dir: p.Workspace, Argv: argv}, nil, worktreePath(p, wt.Slug))
}

// byteSize is n bytes for a person.
func byteSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
