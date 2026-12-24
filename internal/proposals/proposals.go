// Package proposals keeps what a project's orchestrator proposes (D272,
// D275): on the host, in <ws>/.railswitch/proposals/ (no container mounts
// it). Nothing in it runs until the user approves it by its hash.
package proposals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/tomlfile"
)

// Limits: proposals waiting for the user, and ended ones kept.
const (
	MaxWaiting = 20
	KeepEnded  = 20
	maxError   = 2000
	maxFile    = 8 << 20
)

// Kinds.
const (
	Worktree = "worktree" // a new worktree with a first prompt
	Work     = "work"     // text for an existing worktree's agent
	Issue    = "issue"    // a new GitHub issue
)

// States. A proposal waits for the user, is approved until its last step
// has run, and ends in one of the others.
const (
	Waiting   = "waiting"
	Approved  = "approved"
	Done      = "done"
	Cancelled = "cancelled"
	Replaced  = "replaced"  // by the orchestrator, with another one
	Withdrawn = "withdrawn" // by the orchestrator
)

// Steps of an approved proposal. Add and Open are the project's, Start and
// Send the worktree's (D275).
const (
	Add   = "add"   // add the worktree
	Start = "start" // start it, its agent on the prompt
	Send  = "send"  // the text to the worktree's agent
	Open  = "open"  // open the issue
)

// Proposal is one proposal (docs/json.md, `proposal ls`). Every text in it
// came from the orchestrator, which reads what strangers write: hostile
// until made Printable.
type Proposal struct {
	ID    int    `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`

	// A new worktree: from this issue or PR (else 0), on this branch. Base
	// is the branch a new branch starts from, "" when Branch exists.
	FromIssue int    `json:"from_issue"`
	FromPR    int    `json:"from_pr"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	// Worktree is the one the text is for; a new worktree's once added.
	Worktree string `json:"worktree"`
	// Answers is the agent's message the text answers ("": none), Asked
	// its status's time: a later status means the agent has moved on.
	Answers string `json:"answers"`
	Asked   int64  `json:"asked"`
	// Title is a new issue's; Text its description, else the prompt.
	Title string `json:"title"`
	Text  string `json:"text"`
	// Request is the request, sent to the orchestrator from the browser,
	// that it was made from ("": none): its files go with the text (D282).
	Request string `json:"request"`
	// FollowUp marks the request that comes of it: the orchestrator is told
	// when that is done or waits for the user (D321).
	FollowUp bool `json:"follow_up"`
	// Warnings show on the card; they don't stop an approval.
	Warnings []string `json:"warnings"`

	Created  int64 `json:"created"` // Unix seconds, as the others
	Approved int64 `json:"approved"`
	Ended    int64 `json:"ended"`
	// Step is an approved proposal's next step; Started is when it
	// started, 0 while it isn't running. Error is why the last try failed.
	Step    string `json:"step"`
	Started int64  `json:"started"`
	Error   string `json:"error"`
	// By is the proposal that replaced this one, 0 for none. Number and URL
	// are the opened issue's.
	By     int    `json:"by"`
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Hash identifies what the card shows of p: approving takes it, so a
// proposal replaced or edited since is never run unseen (as notes, D199).
func (p Proposal) Hash() string {
	shown := Proposal{
		ID: p.ID, Kind: p.Kind, FromIssue: p.FromIssue, FromPR: p.FromPR, Branch: p.Branch, Base: p.Base,
		Worktree: p.Worktree, Answers: p.Answers, Asked: p.Asked, Title: p.Title, Text: p.Text, Request: p.Request, FollowUp: p.FollowUp, Warnings: p.Warnings,
	}
	if p.Kind == Worktree {
		shown.Worktree = "" // what came of it, not what was proposed
	}
	data, err := json.Marshal(shown)
	if err != nil { // strings and numbers: can't fail
		panic(err)
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Waits reports whether p waits for the user: to approve it, or to try
// again what failed.
func (p Proposal) Waits() bool { return p.Ended == 0 && (p.State == Waiting || p.Error != "") }

// FirstStep is what approving p runs first.
func (p Proposal) FirstStep() string {
	switch p.Kind {
	case Worktree:
		return Add
	case Issue:
		return Open
	}
	return Send
}

// Fail records why a step or an approval failed, on one line.
func (p *Proposal) Fail(err error) {
	msg := strings.TrimSpace(safefile.Printable(err.Error()))
	if len(msg) > maxError {
		msg = strings.ToValidUTF8(msg[:maxError], "") + " …"
	}
	p.Error, p.Started = msg, 0
}

// End ends p in state.
func (p *Proposal) End(state string, now time.Time) {
	p.State, p.Step, p.Started, p.Ended = state, "", 0, now.Unix()
	if state == Done {
		p.Error = ""
	}
}

// File is a project's proposals file.
type File struct {
	Schema    int        `json:"schema"`
	Next      int        `json:"next"` // the ID the next one gets
	Proposals []Proposal `json:"proposals"`
}

// Get is proposal id in f.
func (f *File) Get(id int) (*Proposal, error) {
	i := slices.IndexFunc(f.Proposals, func(p Proposal) bool { return p.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("no proposal %d", id)
	}
	return &f.Proposals[i], nil
}

// Dir is workspace ws's proposals directory.
func Dir(ws string) string { return filepath.Join(ws, ".railswitch", "proposals") }

func file(ws string) string { return filepath.Join(Dir(ws), "proposals.json") }

// Read is ws's proposals, oldest first; none when it has no file.
func Read(ws string) (*File, error) {
	data, err := safefile.Read(file(ws), maxFile)
	if errors.Is(err, fs.ErrNotExist) {
		return &File{Schema: 1, Next: 1, Proposals: []Proposal{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("proposals: %s: %w", file(ws), err)
	}
	if f.Schema > 1 {
		return nil, fmt.Errorf("proposals: %s was written by a newer railswitch (schema %d)", file(ws), f.Schema)
	}
	if f.Proposals == nil {
		f.Proposals = []Proposal{}
	}
	return &f, nil
}

// Update applies fn to ws's proposals under their lock and writes them
// (0600, atomically) when fn succeeds, without the oldest ended ones past
// KeepEnded.
func Update(ws string, fn func(*File) error) error {
	unlock, _, err := requests.Lock(filepath.Join(Dir(ws), "lock"), false)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := Read(ws)
	if err != nil {
		return err
	}
	if err := fn(f); err != nil {
		return err
	}
	f.prune()
	f.Schema = 1
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return tomlfile.WriteAtomic(file(ws), data, 0o600)
}

func (f *File) prune() {
	var ended []int64
	for _, p := range f.Proposals {
		if p.Ended != 0 {
			ended = append(ended, p.Ended)
		}
	}
	drop := len(ended) - KeepEnded
	if drop <= 0 {
		return
	}
	slices.Sort(ended)
	last := ended[drop-1]
	f.Proposals = slices.DeleteFunc(f.Proposals, func(p Proposal) bool { // oldest first: ties go by ID
		if p.Ended == 0 || p.Ended > last || drop == 0 {
			return false
		}
		drop--
		return true
	})
}

// Create adds p as a waiting proposal and returns it with its ID. replaces
// (0: none) is the waiting proposal it takes the place of.
func Create(ws string, p Proposal, replaces int, now time.Time) (Proposal, error) {
	err := Update(ws, func(f *File) error {
		p.ID = max(f.Next, 1)
		if replaces != 0 {
			old, err := f.Get(replaces)
			if err != nil {
				return err
			}
			if old.State != Waiting {
				return fmt.Errorf("proposal %d is %s, not waiting: it can't be replaced", replaces, old.State)
			}
			old.By = p.ID
			old.End(Replaced, now)
		}
		n := 0
		for _, q := range f.Proposals {
			if q.State == Waiting {
				n++
			}
		}
		if n >= MaxWaiting {
			return fmt.Errorf("%d proposals wait for the user already", MaxWaiting)
		}
		p.State, p.Created = Waiting, now.Unix()
		if p.Warnings == nil {
			p.Warnings = []string{}
		}
		f.Next = p.ID + 1
		f.Proposals = append(f.Proposals, p)
		return nil
	})
	return p, err
}

// TryRun takes proposal id's run lock without waiting: ok false while
// another run holds it.
func TryRun(ws string, id int) (unlock func(), ok bool, err error) {
	path := filepath.Join(Dir(ws), fmt.Sprintf("run-%d.lock", id))
	release, ok, err := requests.Lock(path, true)
	if !ok {
		return nil, ok, err
	}
	return func() { // removed while still held: a later run locks a new file
		os.Remove(path)
		release()
	}, true, nil
}

// Withdraw ends waiting proposal id for the orchestrator.
func Withdraw(ws string, id int, now time.Time) error {
	return Update(ws, func(f *File) error {
		p, err := f.Get(id)
		if err != nil {
			return err
		}
		if p.State != Waiting {
			return fmt.Errorf("proposal %d is %s, not waiting", id, p.State)
		}
		p.End(Withdrawn, now)
		return nil
	})
}
