package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// The browser extension's routes (D257, D258, docs/extension.md): under
// /ext/ only, with their own token and an extension Origin; the
// dashboard's cookie is never accepted there, and the extension token
// nowhere else.
const (
	// extProtocol is the /ext/ routes' protocol; minExtProtocol the
	// oldest extension protocol they serve.
	extProtocol    = 2 // 2: recordings (D265)
	minExtProtocol = 1
	// recordingProtocol is the first extension protocol that records.
	recordingProtocol = 2
	// extRequestTimeout bounds agent request: it writes and may send.
	extRequestTimeout = 30 * time.Second
	// extRecordingTimeout bounds agent request --recording: it reads up
	// to 150 MB from the upload as it arrives.
	extRecordingTimeout = 2 * time.Minute
	// maxRecordingBody is the most a recording's upload may be: the video,
	// its request, and the multipart framing.
	maxRecordingBody = attachments.MaxVideo + attachments.MaxMeta + 64<<10
)

// extTokenFile is the extension token's file.
func (s *Server) extTokenFile() string {
	return filepath.Join(s.c.Data, "dashboard", "extension-token")
}

// extToken is the extension token; with create, one is made when there is
// none. "" without create when there is none.
func (s *Server) extToken(create bool) (string, error) {
	data, err := os.ReadFile(s.extTokenFile())
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return "", nil
		}
		return s.newExtToken()
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// newExtToken replaces the extension token with a new one (0600, its
// folder 0700): the old one stops working at once.
func (s *Server) newExtToken() (string, error) {
	dir := filepath.Dir(s.extTokenFile())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	if err := tomlfile.WriteAtomic(s.extTokenFile(), []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

// extOrigin reports whether o is a browser extension's origin.
func extOrigin(o string) bool {
	for _, p := range []string{"moz-extension://", "chrome-extension://"} {
		if rest, ok := strings.CutPrefix(o, p); ok {
			return rest != "" && !strings.ContainsAny(rest, "/?#@ \t\r\n")
		}
	}
	return false
}

// ext serves /ext/: called by guard before the cookie check.
func (s *Server) ext(w http.ResponseWriter, r *http.Request) {
	// A web page's request always names its origin, which is refused
	// here; an extension's names its own, or none (Firefox sends none on
	// a GET with host access). The token is what admits it.
	origin := r.Header.Get("Origin")
	if origin != "" && !extOrigin(origin) {
		extError(w, http.StatusForbidden, "origin", "forbidden origin: the /ext/ routes are for the railswitch browser extension")
		return
	}
	h := w.Header()
	h.Set("Vary", "Origin")
	if origin != "" {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Railswitch-Extension-Protocol")
		h.Set("Access-Control-Allow-Methods", "GET, POST")
		h.Set("Access-Control-Max-Age", "600")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tok, err := s.extToken(false)
	if err != nil {
		extError(w, http.StatusInternalServerError, "token", err.Error())
		return
	}
	got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" || subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
		extError(w, http.StatusUnauthorized, "token", "The extension's token is not the dashboard's: copy it from the Machine page (Browser extension).")
		return
	}
	if p, err := strconv.Atoi(r.Header.Get("X-Railswitch-Extension-Protocol")); err != nil || p < minExtProtocol {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "extension_too_old", "message": "Update the railswitch extension: see the dashboard's Machine page.", "protocol": extProtocol, "min_extension_protocol": minExtProtocol})
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/ext/hello":
		s.extHello(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/ext/requests":
		s.extRequest(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/ext/recordings":
		s.extRecording(w, r)
	default:
		extError(w, http.StatusNotFound, "route", "no such extension route")
	}
}

func extError(w http.ResponseWriter, code int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": kind, "message": msg})
}

// extWorktree is a worktree as the extension sees it.
type extWorktree struct {
	Project string    `json:"project"`
	Prefix  string    `json:"prefix"`
	Slug    string    `json:"slug"`
	URL     string    `json:"url"` // its page on the dashboard
	Agent   *extAgent `json:"agent"`
}

type extAgent struct {
	Name  string `json:"name"`
	State string `json:"state"` // idle, working, …, or "stopped"
}

func newExtAgent(a *agent) *extAgent {
	if a == nil {
		return nil
	}
	if !a.Running {
		return &extAgent{Name: a.Name, State: "stopped"}
	}
	return &extAgent{Name: a.Name, State: a.State}
}

// extTo is where a request sent from worktree slug's app goes, by ?to=: the
// worktree, or the project's orchestrator (D282). It is the slug its
// requests are kept under, and agent request's flags for it.
func extTo(r *http.Request, slug string) (string, []string, error) {
	switch to := r.URL.Query().Get("to"); to {
	case "":
		return slug, nil, nil
	case naming.OrchestratorSlug:
		return to, []string{"--orchestrator"}, nil
	}
	return "", nil, errors.New("to is orchestrator, or left out for the page's worktree")
}

// worktreeAt finds the worktree whose app is served at host
// (<slug>.<prefix>.localhost), and its project with its overview; ok false
// for any other host.
func (s *Server) worktreeAt(ctx context.Context, host string) (projectRow, overview, worktree, bool, error) {
	host = strings.ToLower(host)
	rest, ok := strings.CutSuffix(host, ".localhost")
	if !ok || rest == "" {
		return projectRow{}, overview{}, worktree{}, false, nil
	}
	// The project's prefix is the last label (<slug>.<prefix>.localhost),
	// or the whole name for an app served at <prefix>.localhost. The
	// worktree is the one whose app link has this host.
	prefix := rest
	if i := strings.LastIndexByte(rest, '.'); i >= 0 {
		prefix = rest[i+1:]
	}
	p, ok, err := s.project(ctx, prefix)
	if err != nil || !ok {
		return projectRow{}, overview{}, worktree{}, false, err
	}
	ov, err := s.overviewOf(ctx, p.Prefix, p.Workspace)
	if err != nil {
		return projectRow{}, overview{}, worktree{}, false, err
	}
	for _, wt := range ov.Worktrees {
		for _, l := range wt.Links {
			if u, err := url.Parse(l.URL); err == nil && l.Group == "app" && strings.EqualFold(u.Hostname(), host) {
				return p, ov, wt, true, nil
			}
		}
	}
	return projectRow{}, overview{}, worktree{}, false, nil
}

// extHello: the protocol, and the worktree whose app is at ?host=.
func (s *Server) extHello(w http.ResponseWriter, r *http.Request) {
	doc := struct {
		Protocol    int          `json:"protocol"`
		MinProtocol int          `json:"min_extension_protocol"`
		Version     string       `json:"version"` // the dashboard's railswitch, for the panel
		Worktree    *extWorktree `json:"worktree"`
		// Orchestrator is the project's, which a request can go to instead
		// (D282); null: it has none.
		Orchestrator *extAgent `json:"orchestrator"`
	}{Protocol: extProtocol, MinProtocol: minExtProtocol, Version: s.c.Version}
	p, ov, wt, ok, err := s.worktreeAt(r.Context(), r.URL.Query().Get("host"))
	if err != nil {
		extError(w, http.StatusBadGateway, "overview", err.Error())
		return
	}
	if ok {
		e := &extWorktree{Project: p.Prefix, Prefix: p.Prefix, Slug: wt.Slug, URL: "http://" + r.Host + worktreePath(p, wt.Slug)}
		e.Agent = newExtAgent(wt.Agent)
		doc.Worktree = e
		if ov.Orchestrator != nil {
			doc.Orchestrator = newExtAgent(ov.Orchestrator.worktree().Agent)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

// extRequest runs agent request with the body on stdin for the worktree
// whose app is at ?host=, and answers its {"id", "status"}.
func (s *Server) extRequest(w http.ResponseWriter, r *http.Request) {
	p, _, wt, ok, err := s.worktreeAt(r.Context(), r.URL.Query().Get("host"))
	if err != nil {
		extError(w, http.StatusBadGateway, "overview", err.Error())
		return
	}
	if !ok {
		extError(w, http.StatusNotFound, "worktree", "This page is not a railswitch worktree's app.")
		return
	}
	to, flags, err := extTo(r, wt.Slug)
	if err != nil {
		extError(w, http.StatusBadRequest, "to", err.Error())
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, attachments.MaxStdin+1))
	if err != nil {
		extError(w, http.StatusBadRequest, "body", err.Error())
		return
	}
	if len(body) > attachments.MaxStdin {
		extError(w, http.StatusRequestEntityTooLarge, "body", "the request is over 32 MiB")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), extRequestTimeout)
	defer cancel()
	out, err := s.c.CLI.RunInput(ctx, body, append([]string{"--json", "-C", p.Workspace, "-w", wt.Slug, "agent", "request"}, flags...)...)
	if err != nil {
		extError(w, http.StatusBadRequest, "request", strings.TrimSpace(err.Error()))
		return
	}
	var res struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if !lastJSON(out, &res) || !attachments.ValidID(res.ID) {
		shown := safefile.Printable(strings.TrimSpace(string(out)))
		if len(shown) > 300 {
			shown = shown[:300] + "…"
		}
		log.Printf("dashboard: ext: agent request in %s/%s printed no request: %q", p.Prefix, wt.Slug, out)
		extError(w, http.StatusBadGateway, "request", fmt.Sprintf("agent request printed no request (it may still be in the list: see the Requests tab); it printed: %q", shown))
		return
	}
	wake(s.wakeOV) // its requests changed
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id": res.ID, "status": res.Status, "requests": "http://" + r.Host + worktreePath(p, to) + "#requests"})
}

// extRecording streams a recorded request (D265: multipart, the request
// JSON then the WebM) to agent request --recording for the worktree whose
// app is at ?host=, and answers its {"id", "status": "processing"}; the
// next overview starts processing it.
func (s *Server) extRecording(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxRecordingBody {
		extError(w, http.StatusRequestEntityTooLarge, "body", fmt.Sprintf("the recording is over %d MB", attachments.MaxVideo>>20))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRecordingBody)
	// refuse reads the rest of the upload first: a browser still sending
	// when the answer comes may show a network error, not the message.
	refuse := func(code int, kind, msg string) {
		_, _ = io.Copy(io.Discard, r.Body)
		extError(w, code, kind, msg)
	}
	if p, _ := strconv.Atoi(r.Header.Get("X-Railswitch-Extension-Protocol")); p < recordingProtocol {
		refuse(http.StatusConflict, "extension_too_old", "Update the railswitch extension to record.")
		return
	}
	p, _, wt, ok, err := s.worktreeAt(r.Context(), r.URL.Query().Get("host"))
	if err != nil {
		refuse(http.StatusBadGateway, "overview", err.Error())
		return
	}
	if !ok {
		refuse(http.StatusNotFound, "worktree", "This page is not a railswitch worktree's app.")
		return
	}
	to, flags, err := extTo(r, wt.Slug)
	if err != nil {
		refuse(http.StatusBadRequest, "to", err.Error())
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		refuse(http.StatusBadRequest, "body", "not a multipart upload: "+err.Error())
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "request" {
		refuse(http.StatusBadRequest, "body", "the upload's first part is not the request")
		return
	}
	meta, err := io.ReadAll(io.LimitReader(part, attachments.MaxMeta+1))
	if err != nil || len(meta) > attachments.MaxMeta {
		refuse(http.StatusBadRequest, "body", "the request part is unreadable or too large")
		return
	}
	// agent request --recording reads the request as one line.
	var line bytes.Buffer
	if err := json.Compact(&line, meta); err != nil {
		refuse(http.StatusBadRequest, "body", "the request part is not JSON")
		return
	}
	line.WriteByte('\n')
	video, err := mr.NextPart()
	if err != nil || video.FormName() != "video" {
		refuse(http.StatusBadRequest, "body", "the upload's second part is not the video")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), extRecordingTimeout)
	defer cancel()
	out, err := s.c.CLI.RunStream(ctx, io.MultiReader(&line, video), append([]string{"--json", "-C", p.Workspace, "-w", wt.Slug, "agent", "request", "--recording"}, flags...)...)
	if err != nil {
		code := http.StatusBadRequest
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			code = http.StatusRequestEntityTooLarge
		}
		refuse(code, "request", strings.TrimSpace(err.Error()))
		return
	}
	var res struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if !lastJSON(out, &res) || !attachments.ValidID(res.ID) {
		log.Printf("dashboard: ext: agent request --recording in %s/%s printed no request: %q", p.Prefix, wt.Slug, out)
		refuse(http.StatusBadGateway, "request", "agent request --recording printed no request: see the Requests tab")
		return
	}
	wake(s.wakeOV) // the next overview starts processing it
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id": res.ID, "status": res.Status, "requests": "http://" + r.Host + worktreePath(p, to) + "#requests"})
}

// machineExtToken shows the extension token (made when there is none):
// the Machine page's Show, never in the page itself.
func (s *Server) machineExtToken(w http.ResponseWriter, r *http.Request) {
	tok, err := s.extToken(true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, tok)
}

// machineExtTokenNew replaces the extension token and shows the new one.
func (s *Server) machineExtTokenNew(w http.ResponseWriter, r *http.Request) {
	tok, err := s.newExtToken()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, tok)
}

// lastJSON decodes the last line of out that is a JSON object into v:
// agent request --json prints its document last, after anything a step
// before it wrote.
func lastJSON(out []byte, v any) bool {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "{") && json.Unmarshal([]byte(l), v) == nil {
			return true
		}
	}
	return false
}
