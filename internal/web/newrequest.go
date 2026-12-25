package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/jobs"
)

// newRequestView is the New request dialog (D300).
type newRequestView struct {
	Slug, AddURL string
	FollowUp     bool // the project has an orchestrator to tell
}

func (s *Server) newRequestDialog(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.lookup(w, r)
	if !ok {
		return
	}
	ov, err := s.overviewOf(r.Context(), p.Prefix, p.Workspace)
	s.html(w, http.StatusOK, "newrequest", newRequestView{Slug: wt.Slug, AddURL: worktreePath(p, wt.Slug) + "/requests/add", FollowUp: err == nil && ov.Orchestrator != nil})
}

// requestsAction runs agent request
// add|edit|move|follow-up|pause|resume|answer|done|cancel|again as a job; a text goes
// on its stdin, an issue by number.
func (s *Server) requestsAction(w http.ResponseWriter, r *http.Request) {
	p, wt, ok := s.requestsOf(w, r)
	if !ok {
		return
	}
	verb, id := r.PathValue("verb"), r.PostFormValue("id")
	if verb == "again" { // its button sits in the form that deletes the selected ids
		id = r.PostFormValue("again")
	}
	argv := []string{s.c.Exe, "-C", p.Workspace, "-w", wt.Slug, "agent", "request", verb}
	var stdin []byte
	label := verb + " requests"
	switch verb {
	case "add":
		label = "send a request"
		if r.PostFormValue("follow_up") != "" {
			argv = append(argv, "--follow-up")
		}
		if n := r.PostFormValue("issue"); n != "" {
			i, err := strconv.Atoi(strings.TrimPrefix(n, "#"))
			if err != nil || i <= 0 || i > 1e9 {
				http.Error(w, "not an issue number", http.StatusBadRequest)
				return
			}
			argv = append(argv, "--issue", strconv.Itoa(i))
			label = fmt.Sprintf("send issue #%d", i)
			break
		}
		if stdin, ok = requestText(w, r); !ok {
			return
		}
	case "edit", "move", "follow-up", "answer", "done", "cancel", "again":
		checks := verb == "follow-up" && id == "checks" // its pull request's (D326)
		if !checks && !attachments.ValidID(id) {
			http.Error(w, "no such request", http.StatusBadRequest)
			return
		}
		argv = append(argv, id)
		label = verb + " request " + id
		if verb == "again" || verb == "done" {
			label = map[string]string{"again": "send again request ", "done": "mark done request "}[verb] + id
		}
		if verb == "edit" || verb == "answer" {
			if stdin, ok = requestText(w, r); !ok {
				return
			}
			break
		}
		if verb == "follow-up" {
			on := r.PostFormValue("on")
			if on != "on" && on != "off" {
				http.Error(w, "on or off", http.StatusBadRequest)
				return
			}
			argv = append(argv, on)
			if label = "follow up " + on + " for request " + id; checks {
				label = followChecksLabel + on
			}
			break
		}
		if verb != "move" {
			break
		}
		to, err := strconv.Atoi(r.PostFormValue("to"))
		if err != nil || to < 1 || to > 1000 {
			http.Error(w, "not a position", http.StatusBadRequest)
			return
		}
		argv = append(argv, strconv.Itoa(to))
	case "pause", "resume":
	default:
		http.NotFound(w, r)
		return
	}
	s.start(w, r, jobs.Spec{Project: p.Prefix, Slug: wt.Slug, Label: label, Dir: p.Workspace, Argv: argv}, stdin, worktreePath(p, wt.Slug))
}

// requestText is the form's text; the command checks its 4096 bytes, after
// CRLFs. ok false: it answered.
func requestText(w http.ResponseWriter, r *http.Request) (text []byte, ok bool) {
	t := r.PostFormValue("text")
	switch {
	case len(t) > 2*4096:
		http.Error(w, "the text is over 4096 bytes", http.StatusRequestEntityTooLarge)
		return nil, false
	case strings.TrimSpace(t) == "":
		http.Error(w, "write something", http.StatusBadRequest)
		return nil, false
	}
	return []byte(t), true
}
