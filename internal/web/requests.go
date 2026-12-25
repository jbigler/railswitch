package web

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/jobs"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
)

// The Requests tab (D300, D260, D269): a worktree's requests, from agent
// request ls --json: the one its agent has, the waiting in their order, and
// the rest, newest first; selected ones deleted as a job. A processed recording plays here with its timeline
// (agent request show --json); a failed one can be processed again.

// requestsDoc is agent request ls --json.
type requestsDoc struct {
	Slug   string `json:"slug"`
	Paused bool   `json:"paused"`
	// Interrupt: cancel can stop the agent while it works (D305).
	Interrupt bool            `json:"interrupt"`
	Requests  []requestRecord `json:"requests"`
}

type requestRecord struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	CreatedMS   int64  `json:"created_ms"`
	Status      string `json:"status"`
	Text        string `json:"text"`
	Files       string `json:"files"`
	Annotations int    `json:"annotations"`
	DurationMS  int64  `json:"duration_ms"`
	Error       string `json:"error"`
	Bytes       int64  `json:"bytes"`
	Summary     string `json:"summary"`

	Suggestions []string `json:"suggestions"`

	FollowUp bool  `json:"follow_up"`
	ToldMS   int64 `json:"told_ms"`
}

// requestDoc is agent request show --json: the fields the tab uses.
type requestDoc struct {
	Request struct {
		Files string `json:"files"`
	} `json:"request"`
	Timeline *struct {
		Narrated bool `json:"narrated"`
		Entries  []struct {
			StartMS int64  `json:"start_ms"`
			Path    string `json:"path"`
			Said    string `json:"said"`
			Steps   []struct {
				TMS  int64  `json:"t_ms"`
				Text string `json:"text"`
			} `json:"steps"`
			Frames []struct {
				Name string `json:"name"`
				TMS  int64  `json:"t_ms"`
				Why  string `json:"why"`
			} `json:"frames"`
		} `json:"entries"`
	} `json:"timeline"`
}

// requestsOf is lookup for a page that shows requests: a worktree's, or the
// orchestrator's (D282).
func (s *Server) requestsOf(w http.ResponseWriter, r *http.Request) (projectRow, worktree, bool) {
	if r.PathValue("slug") == naming.OrchestratorSlug {
		if p, ok, err := s.project(r.Context(), r.PathValue("prefix")); ok && err == nil {
			if ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace); err == nil && ov.Orchestrator != nil {
				return p, ov.Orchestrator.worktree(), true
			}
		}
	}
	return s.lookup(w, r) // says what failed
}

type requestsView struct {
	Slug, URL, NewURL string // URL + "/<verb>" is what the forms post to
	Error             string
	Open              *requestRow
	Waiting           []requestRow
	Rows              []requestRow // recordings not processed, then the finished
	Paused            bool
	Orchestrator      bool
	CanFollowUp       bool   // the project has an orchestrator to tell
	CanFollowChecks   bool   // and the worktree can have a pull request
	FollowUpChecks    bool   // it is told when checks fail on that one or its stack's (D326)
	FollowUp          string // the orchestrator's follow-up that waits, and for what
	Asks              bool   // the open one needs the user, or its turn ended without a report
	Cancel            bool   // the open one can be cancelled
	Size              string
}

type requestRow struct {
	ID, When, Status, Line, Text, Size string
	File                               string // its request.md as the agent sees it; "" without one
	Summary                            string // what the agent said of it
	Suggestions                        []string
	Again                              bool   // it can be sent again
	FollowUp                           bool   // the orchestrator is to be told of it (D321)
	Told                               string // when it was told that it is done
	Pos, Up, Down                      int    // a waiting one's position, and where ↑ and ↓ move it (0: nowhere)
	Recorded                           bool
	What                               string   // "2 marked", a recording's length, or where it came from
	Shots                              []string // the element screenshots' URLs
	TimelineURL                        string   // a processed recording's player and timeline
	Failed                             string   // why it failed
	Stuck                              bool     // processing, with no job on it
}

// timelineRow is a timeline entry as the tab shows it: clicking it seeks
// the video to Seek seconds.
type timelineRow struct {
	At, Path, Said string
	Seek           string
	Steps          []string
	Frames         []frameLink
}

type frameLink struct{ URL, Title string }

// requestFileRE are the files of a request the tab shows: what agent
// request writes, by its names: screenshots, and a recording's frames.
var requestFileRE = regexp.MustCompile(`^[0-9]{1,2}(\.png|-context\.jpg|\.jpg)$`)

// clock is a moment in a recording, ms as m:ss, cut to the second it
// falls in (a length is rounded: attachments.Clock).
func clock(ms int64) string { return fmt.Sprintf("%d:%02d", ms/60000, ms/1000%60) }

func (s *Server) requestsPanel(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
	if !ok {
		return
	}
	base := worktreePath(p, wt.Slug)
	v := requestsView{Slug: wt.Slug, Orchestrator: wt.Slug == naming.OrchestratorSlug, URL: base + "/requests", NewURL: base + "/new-request"}
	doc, err := readJSON[requestsDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "ls")
	if err != nil {
		v.Error = err.Error()
	}
	v.Paused = doc.Paused
	if ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace); err == nil {
		v.CanFollowUp = ov.Orchestrator != nil && !v.Orchestrator
		v.CanFollowChecks, v.FollowUpChecks = v.CanFollowUp && !wt.Base, wt.Requests.FollowUpChecks
	}
	if f := wt.Requests.FollowUp; f != nil {
		var on []string
		if f.Requests > 0 {
			on = append(on, fmt.Sprintf("%d %s", f.Requests, plural(f.Requests, "request", "requests")))
		}
		if f.Checks > 0 {
			on = append(on, fmt.Sprintf("the failed checks of %d %s", f.Checks, plural(f.Checks, "pull request", "pull requests")))
		}
		v.FollowUp = "A follow-up on " + strings.Join(on, " and ") + " waits"
		if f.Hold != "" {
			v.FollowUp += ": " + f.Hold
		}
	}
	var total int64
	for _, rec := range doc.Requests {
		if !attachments.ValidID(rec.ID) {
			continue
		}
		total += rec.Bytes
		row := s.requestRow(p, wt.Slug, base, rec)
		switch rec.Status {
		case requests.Waiting:
			row.Pos = len(v.Waiting) + 1
			row.Up = row.Pos - 1
			if n := len(v.Waiting); n > 0 {
				v.Waiting[n-1].Down = row.Pos
			}
			v.Waiting = append(v.Waiting, row)
		case requests.InProgress, requests.NeedsYou, requests.NoReport:
			v.Open, v.Asks = &row, rec.Status != requests.InProgress
			v.Cancel, row.Again = v.Asks || doc.Interrupt, rec.Status == requests.NoReport
		default:
			row.Again = rec.Status == requests.Done || rec.Status == requests.Cancelled
			v.Rows = append(v.Rows, row)
		}
	}
	v.Size = byteSize(total)
	w.Header().Set("Cache-Control", "no-store")
	s.html(w, http.StatusOK, "requests-panel", v)
}

// firstLine is a request's first line, cut short.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return cutRunes(safefile.Printable(line), 80)
}

// requestRow is rec as the tab shows it.
func (s *Server) requestRow(p projectRow, slug, base string, rec requestRecord) requestRow {
	row := requestRow{
		ID: rec.ID, Status: strings.ReplaceAll(rec.Status, "_", " "),
		When: time.UnixMilli(rec.CreatedMS).Local().Format("2006-01-02 15:04"),
		Line: firstLine(rec.Text), Text: rec.Text, // the edit box needs all of it
		What: requestKinds[rec.Kind], Summary: safefile.Printable(rec.Summary), Suggestions: rec.Suggestions, FollowUp: rec.FollowUp,
	}
	if rec.ToldMS != 0 {
		row.Told = time.UnixMilli(rec.ToldMS).Format("Jan 2 15:04")
	}
	if !attachments.ValidID(rec.Files) || rec.Bytes == 0 {
		return row
	}
	row.File, row.Size = "~/attachments/"+rec.Files+"/request.md", byteSize(rec.Bytes)
	if rec.Annotations > 0 {
		row.What = fmt.Sprintf("%d marked", rec.Annotations)
	}
	if rec.DurationMS > 0 || rec.Kind == attachments.KindRecorded {
		s.recordingRow(p, slug, base, rec, &row)
	}
	for i := 1; i <= min(rec.Annotations, attachments.MaxAnnotations); i++ {
		row.Shots = append(row.Shots, fmt.Sprintf("%s/request-file?id=%s&file=%d.png", base, rec.Files, i))
	}
	return row
}

// requestKinds is what the tab says of a request without files.
var requestKinds = map[string]string{
	requests.KindText: "typed", requests.KindIssue: "issue", requests.KindReview: "review threads", requests.KindWork: "orchestrator",
	requests.KindFollowUp: "follow-up",
}

// recordingRow fills row for recorded request rec: its length, why it
// failed, and once processed where its player and timeline load from
// (when the row is opened: one agent request show each).
func (s *Server) recordingRow(p projectRow, slug, base string, rec requestRecord, row *requestRow) {
	row.Recorded, row.What = true, "recording"
	if rec.DurationMS > 0 {
		row.What = attachments.Clock(rec.DurationMS)
	}
	if row.Line == "" {
		row.Line = "(recorded, no note)"
	}
	switch rec.Status {
	case attachments.Failed:
		row.Failed, row.File = cutRunes(safefile.Printable(rec.Error), 500), ""
	case attachments.Processing:
		row.Stuck, row.File = !s.processing(p.Prefix, slug, rec.ID), ""
	default:
		row.TimelineURL = fmt.Sprintf("%s/request-timeline?id=%s", base, rec.ID)
	}
}

// timelineView is a processed recording's player and timeline.
type timelineView struct {
	Video    string
	Narrated bool
	Entries  []timelineRow
}

// requestTimeline is a processed recording's player and timeline, from
// agent request show: the Requests tab loads it when its row opens.
func (s *Server) requestTimeline(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	if !attachments.ValidID(id) {
		http.Error(w, "no such request", http.StatusNotFound)
		return
	}
	doc, err := readJSON[requestDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "show", id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if doc.Timeline == nil {
		http.Error(w, "this request has no timeline", http.StatusNotFound)
		return
	}
	id = doc.Request.Files // where the video and the frames are
	base := worktreePath(p, wt.Slug)
	v := timelineView{Video: fmt.Sprintf("%s/request-video?id=%s", base, id), Narrated: doc.Timeline.Narrated}
	for _, e := range doc.Timeline.Entries {
		tr := timelineRow{At: clock(e.StartMS), Path: cutRunes(safefile.Printable(e.Path), 200), Said: cutRunes(safefile.Printable(e.Said), 4096),
			Seek: strconv.FormatFloat(float64(e.StartMS)/1000, 'f', 1, 64)}
		for _, st := range e.Steps {
			tr.Steps = append(tr.Steps, clock(st.TMS)+" "+cutRunes(safefile.Printable(st.Text), 300))
		}
		for _, f := range e.Frames {
			if !requestFileRE.MatchString(f.Name) {
				continue
			}
			tr.Frames = append(tr.Frames, frameLink{URL: fmt.Sprintf("%s/request-file?id=%s&file=%s", base, id, f.Name),
				Title: f.Name + " · " + cutRunes(safefile.Printable(f.Why), 60) + " · " + clock(f.TMS)})
		}
		v.Entries = append(v.Entries, tr)
	}
	w.Header().Set("Cache-Control", "no-store")
	s.html(w, http.StatusOK, "request-timeline", v)
}

// requestVideo serves a processed recording's video by exact name from
// its folder (D269: written only by agent request process, after its
// checks), with range requests so the player seeks.
func (s *Server) requestVideo(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	if !attachments.ValidID(id) {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	f, err := os.OpenFile(filepath.Join(attachments.Dir(p.Workspace, wt.Slug), id, attachments.VideoFile), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > attachments.MaxVideo+(1<<20) {
		http.Error(w, "no such file", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "video/webm")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// requestsProcess processes a failed recording again (form value
// process): Process again, a side job like the first run (D267).
func (s *Server) requestsProcess(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
	if !ok {
		return
	}
	id := r.PostFormValue("process")
	if !attachments.ValidID(id) {
		http.Error(w, "no such request", http.StatusBadRequest)
		return
	}
	doc, err := readJSON[requestsDoc](r.Context(), s.c.CLI, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "ls")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	i := slices.IndexFunc(doc.Requests, func(rec requestRecord) bool { return rec.ID == id })
	if i < 0 || doc.Requests[i].Kind != attachments.KindRecorded {
		http.Error(w, "no such recording", http.StatusBadRequest)
		return
	}
	switch st := doc.Requests[i].Status; {
	case st == attachments.Failed:
	case st == attachments.Processing && !s.processing(p.Prefix, wt.Slug, id):
		// left processing with nothing on it (a run killed outright)
	default:
		http.Error(w, "only a failed recording, or one no job is processing, is processed again", http.StatusBadRequest)
		return
	}
	s.start(w, r, s.processSpec(p, wt.Slug, id), nil, worktreePath(p, wt.Slug))
}

// requestFile serves a request's screenshot by exact name from its folder
// (D260: written only by agent request, after its checks).
func (s *Server) requestFile(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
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
	p, wt, ok := s.requestsOf(w, r)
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

// processing reports whether a job of this dashboard is processing
// recorded request id.
func (s *Server) processing(prefix, slug, id string) bool {
	return slices.ContainsFunc(s.c.Jobs.Jobs(prefix, slug), func(j jobs.Snapshot) bool {
		return j.State == jobs.StateRunning && j.Spec.Label == processLabel(id)
	})
}

// recordingsPrepare builds the transcription image ahead of the first
// recording (D266): Prepare recordings on the Machine page.
func (s *Server) recordingsPrepare(w http.ResponseWriter, r *http.Request) {
	s.machineJob(w, r, "prepare recordings", []string{"machine", "transcribe"})
}
