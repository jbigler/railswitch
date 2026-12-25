// Package requests is a worktree's list of requests (D300): the work the user
// handed to its agent, in order, kept on the host in
// <ws>/.railswitch/requests/<slug>/, which no container mounts. The files of
// an annotated or recorded one are in internal/attachments.
package requests

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// Limits: a text is at most what agent send types at once; a list holds at
// most MaxWaiting waiting requests and the last MaxFinished finished ones.
const (
	MaxText     = 4096
	MaxWaiting  = 20
	MaxFinished = 100
	maxFile     = 4 << 20
)

// Statuses of a request in the list. A recording joins it once processed:
// until then its record alone says attachments.Processing or Failed.
const (
	Waiting    = "waiting"
	InProgress = "in_progress"
	NeedsYou   = "needs_you" // its agent reported that it needs the user
	NoReport   = "no_report" // its agent's turn ended without a report
	Done       = "done"
	Cancelled  = "cancelled"
)

// Kinds of a request beside attachments.KindAnnotated and KindRecorded.
const (
	KindText   = "text"   // typed by the user
	KindIssue  = "issue"  // a GitHub issue
	KindReview = "review" // review threads of a pull request
	KindWork   = "work"   // approved work the orchestrator proposed
	// KindFollowUp is railswitch's to the orchestrator (D322).
	KindFollowUp = "follow_up"
)

// Request is a piece of work for the worktree's agent. Times are Unix
// milliseconds, 0 for not yet.
type Request struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Text   string `json:"text"`
	// Files is the attachments request whose files go with it, "" for none:
	// its own id, or for work the request the proposal was made from (D282).
	Files   string `json:"files,omitempty"`
	Created int64  `json:"created_ms"`
	Sent    int64  `json:"sent_ms,omitempty"`
	Ended   int64  `json:"ended_ms,omitempty"`
	// Reports: its agent was asked to report on it (D301). Without, it is
	// done once the agent is free: the orchestrator's, and one given to an
	// agent that started before it had the command.
	Reports bool `json:"reports,omitempty"`
	// Judged is the ts of the agent status that ended its last turn so far.
	Judged int64 `json:"judged,omitempty"`
	// Summary and Suggestions are what the agent said when that turn ended.
	Summary     string   `json:"summary,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
	// FollowUp: the orchestrator is to be told when it is done or waits for
	// the user (D321). Told is when it was told that it is done, which clears
	// FollowUp; ToldTurn the Judged of the last wait it was told of.
	FollowUp bool  `json:"follow_up,omitempty"`
	Told     int64 `json:"told_ms,omitempty"`
	ToldTurn int64 `json:"told_turn,omitempty"`
}

// Finished reports whether nothing more is to come of r.
func (r Request) Finished() bool { return r.Status == Done || r.Status == Cancelled }

// Open reports whether the agent has r.
func (r Request) Open() bool { return !r.Finished() && r.Status != Waiting }

// Asks reports whether r, still open, waits for the user.
func (r Request) Asks() bool { return r.Status == NeedsYou || r.Status == NoReport }

// Checks is what pr ls last saw of the checks of an open pull request of a
// worktree marked Follow up on failed checks (D326).
type Checks struct {
	PR     int    `json:"pr"`
	Head   string `json:"head"`                // its commit
	Failed int64  `json:"failed_ms,omitempty"` // seen to have failed there; 0: they didn't
	Told   string `json:"told,omitempty"`      // the commit whose failure the orchestrator was last told of
}

// NoteChecks records seen, all the open pull requests of worktree slug, when
// it is marked; of what it knew it keeps since when each failed and what was
// told.
func NoteChecks(ws, slug string, seen []Checks) error {
	l, err := Read(ws, slug)
	if err != nil || !l.FollowChecks || slices.Equal(l.noted(seen), l.Checks) {
		return err
	}
	return Update(ws, slug, func(l *List) error {
		if l.FollowChecks {
			l.Checks = l.noted(seen)
		}
		return nil
	})
}

func (l *List) noted(seen []Checks) []Checks {
	seen = slices.Clone(seen)
	for i := range seen {
		c := &seen[i]
		for _, was := range l.Checks {
			if was.PR != c.PR {
				continue
			}
			if c.Told = was.Told; c.Failed != 0 && was.Failed != 0 && was.Head == c.Head {
				c.Failed = was.Failed
			}
		}
	}
	return seen
}

// List is a worktree's list. The waiting requests go in their order in it.
type List struct {
	Schema int  `json:"schema"`
	Paused bool `json:"paused"`
	// Start is set by a request sent while the agent was off, and cleared by
	// the delivery that starts it: nothing else starts an agent (D306).
	Start bool `json:"start"`
	// Delivered is when the last delivery started (Unix seconds): the
	// agent's status must be newer before the next one.
	Delivered int64 `json:"delivered"`
	// Free is the ts of an agent status that means the agent takes the next
	// request, whatever it says: it reported this one done with a question at
	// the end, or was interrupted, which no status tells.
	Free int64 `json:"free"`
	// Sending is the request being typed now, which can take minutes when it
	// starts the agent.
	Sending string `json:"sending,omitempty"`
	// FollowChecks: the orchestrator is to be told when checks fail on the
	// worktree's pull request, or one of its stack (D326). Checks are those.
	FollowChecks bool      `json:"follow_checks,omitempty"`
	Checks       []Checks  `json:"checks,omitempty"`
	Requests     []Request `json:"requests"`
}

// Close ends open request id as status, Done or Cancelled; free is what
// List.Free becomes, 0 to leave it.
func (l *List) Close(id, status string, free int64) error {
	r := l.Find(id)
	if r == nil || !r.Open() {
		return fmt.Errorf("agent request: the agent doesn't have %s", id)
	}
	r.Status, r.Ended = status, time.Now().UnixMilli()
	r.FollowUp = r.FollowUp && status == Done
	if free != 0 {
		l.Free = free
	}
	return nil
}

// First makes r the next to go.
func (l *List) First(r Request) error {
	if err := l.Add(r); err != nil {
		return err
	}
	return l.Move(r.ID, 1)
}

// Open is the request the agent has, nil for none.
func (l *List) Open() *Request {
	if i := slices.IndexFunc(l.Requests, Request.Open); i >= 0 {
		return &l.Requests[i]
	}
	return nil
}

// Waiting is the waiting requests, in order.
func (l *List) Waiting() []Request {
	return slices.DeleteFunc(slices.Clone(l.Requests), func(r Request) bool { return r.Status != Waiting })
}

// Find is request id, nil when the list has none.
func (l *List) Find(id string) *Request {
	if i := slices.IndexFunc(l.Requests, func(r Request) bool { return r.ID == id }); i >= 0 {
		return &l.Requests[i]
	}
	return nil
}

// Add puts r last among the waiting.
func (l *List) Add(r Request) error {
	switch {
	case len(r.Text) > MaxText:
		return fmt.Errorf("agent request: more than %d bytes", MaxText)
	case len(l.Waiting()) >= MaxWaiting:
		return fmt.Errorf("agent request: %d requests wait already", MaxWaiting)
	case l.Find(r.ID) != nil:
		return fmt.Errorf("agent request: %s is in the list already", r.ID)
	}
	r.Status = Waiting
	l.Requests = append(l.Requests, r)
	return nil
}

// Remove drops request id.
func (l *List) Remove(id string) {
	l.Requests = slices.DeleteFunc(l.Requests, func(r Request) bool { return r.ID == id })
}

// Move makes waiting request id the pos-th (from 1) that goes; past the end
// is last.
func (l *List) Move(id string, pos int) error {
	r := l.Find(id)
	if r == nil || r.Status != Waiting {
		return fmt.Errorf("agent request: %s does not wait", id)
	}
	moved := *r
	l.Remove(id)
	at := len(l.Requests)
	for i, n := 0, 0; i < len(l.Requests); i++ {
		if l.Requests[i].Status == Waiting {
			if n++; n == pos {
				at = i
				break
			}
		}
	}
	l.Requests = slices.Insert(l.Requests, at, moved)
	return nil
}

// Dir is worktree slug's requests directory.
func Dir(ws, slug string) string { return filepath.Join(ws, ".railswitch", "requests", slug) }

func file(ws, slug string) string { return filepath.Join(Dir(ws, slug), "requests.json") }

// Read is worktree slug's list; an empty one when it has none.
func Read(ws, slug string) (*List, error) {
	l := &List{Schema: 1}
	data, err := safefile.Read(file(ws, slug), maxFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if l.Requests, err = oldQueue(ws, slug); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, l); err != nil {
			return nil, fmt.Errorf("agent request: %s: %w", file(ws, slug), err)
		}
	}
	if l.Schema > 1 {
		return nil, fmt.Errorf("agent request: %s was written by a newer railswitch (schema %d)", file(ws, slug), l.Schema)
	}
	if l.Requests == nil {
		l.Requests = []Request{}
	}
	return l, nil
}

func oldQueueFile(ws, slug string) string {
	return filepath.Join(ws, ".railswitch", "queue", slug, "queue.json")
}

// oldQueue is what waited in the agent queue this list replaced (D300), none
// without its file. The first Update writes it as this list.
func oldQueue(ws, slug string) ([]Request, error) {
	data, err := safefile.Read(oldQueueFile(ws, slug), maxFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var q struct {
		Items []struct {
			ID      int    `json:"id"`
			Text    string `json:"text"`
			Added   int64  `json:"added"`
			Request string `json:"request"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &q); err != nil {
		return nil, fmt.Errorf("agent request: %s: %w", oldQueueFile(ws, slug), err)
	}
	var rs []Request
	for _, it := range q.Items {
		r := Request{ID: attachments.IDAt(time.Unix(it.Added, 0), uint16(it.ID)), Kind: KindText, Status: Waiting, Text: it.Text, Created: it.Added * 1000}
		if it.Request != "" { // its text ended with the line that names its files
			r.ID, r.Files, r.Kind = it.Request, it.Request, attachments.KindAnnotated
			if i := strings.LastIndex(r.Text, "[Recorded request "+it.Request); i >= 0 {
				r.Kind, r.Text = attachments.KindRecorded, r.Text[:i]
			} else if i := strings.LastIndex(r.Text, "[Annotated request "+it.Request); i >= 0 {
				r.Text = r.Text[:i]
			}
			r.Text = strings.TrimRight(r.Text, "\n")
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// Update applies fn to worktree slug's list under its lock and writes it
// (0600, atomically) when fn succeeds. Finished requests over MaxFinished
// go, oldest first. The files of a request that left the list are removed,
// and those only finished ones have may be, to make room (attachments.Sent).
func Update(ws, slug string, fn func(*List) error) error {
	unlock, ok, err := Lock(filepath.Join(Dir(ws, slug), "lock"), false)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	l, err := Read(ws, slug)
	if err != nil {
		return err
	}
	before := needed(l)
	if err := fn(l); err != nil {
		return err
	}
	for over := len(slices.DeleteFunc(slices.Clone(l.Requests), func(r Request) bool { return !r.Finished() })) - MaxFinished; over > 0; over-- {
		old := -1
		for i, r := range l.Requests {
			if r.Finished() && (old < 0 || r.Ended < l.Requests[old].Ended) {
				old = i
			}
		}
		l.Requests = slices.Delete(l.Requests, old, old+1)
	}
	l.Schema = 1
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := tomlfile.WriteAtomic(file(ws, slug), data, 0o600); err != nil {
		return err
	}
	errs := []error{writeOpen(ws, slug, l)}
	if err := os.Remove(oldQueueFile(ws, slug)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	after := needed(l)
	for id := range before {
		if _, ok := after[id]; !ok {
			errs = append(errs, attachments.Remove(ws, slug, id, true))
		}
	}
	for id, need := range after {
		if was, ok := before[id]; ok && was == need {
			continue
		}
		errs = append(errs, attachments.Update(ws, slug, id, func(r *attachments.Record) {
			if r.Status = attachments.Sent; need {
				r.Status = attachments.Queued
			}
		}))
	}
	return errors.Join(errs...)
}

// needed is l's attachments, by id: true for those of a request that isn't
// finished.
func needed(l *List) map[string]bool {
	m := map[string]bool{}
	for _, r := range l.Requests {
		if r.Files != "" {
			m[r.Files] = m[r.Files] || !r.Finished()
		}
	}
	return m
}

// TryDeliver takes worktree slug's delivery lock without waiting: ok false
// while another delivery holds it.
func TryDeliver(ws, slug string) (unlock func(), ok bool, err error) {
	return Lock(filepath.Join(Dir(ws, slug), "deliver.lock"), true)
}

// Lock flocks path (created 0600, its directory 0700), waiting unless nb;
// ok false when nb and another holds it.
func Lock(path string, nb bool) (unlock func(), ok bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, err
	}
	how := syscall.LOCK_EX
	if nb {
		how |= syscall.LOCK_NB
	}
	for {
		if err = syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("lock %s: %w", path, err)
	}
	return func() { f.Close() }, true, nil
}
