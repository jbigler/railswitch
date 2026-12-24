package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/workspace"
)

const proposalUsage = "usage: railswitch [--json] proposal ls | [--json] proposal show <id> | proposal approve <id> --hash <hash> [--edit]  (the edit on stdin) | proposal cancel <id> | proposal run <id>"

// proposalRow is one proposal as `proposal ls` and `show` print it.
type proposalRow struct {
	proposals.Proposal
	Hash string `json:"hash"` // what approve takes
}

// railswitch proposal ls|show|approve|cancel|run: what the project's
// orchestrator proposes (D272, D275). approve checks a proposal against
// how things are now and marks it; run does its next step, which the
// dashboard starts as a job.
func cmdProposal(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", proposalUsage)
	}
	var fs *flag.FlagSet
	hash, edit := new(string), new(bool)
	want := 1
	switch args[0] {
	case "ls":
		fs, want = e.flags("proposal ls"), 0
	case "show":
		fs = e.flags("proposal show")
	case "approve":
		fs = e.flags("proposal approve")
		hash = fs.String("hash", "", "the `hash` of the proposal as read (proposal show --json; required)")
		edit = fs.Bool("edit", false, `change it first: {"branch", "title", "text", "follow_up"}, each optional, on stdin`)
	case "cancel":
		fs = e.flags("proposal cancel")
	case "run":
		fs = e.flags("proposal run")
	default:
		return e.usageErr("proposal: unknown subcommand %q\n%s", args[0], proposalUsage)
	}
	pos, code, ok := parseMixed(fs, args[1:])
	if !ok {
		return code
	}
	if len(pos) != want || args[0] == "approve" && *hash == "" {
		return e.usageErr("%s", proposalUsage)
	}
	id := 0
	if want == 1 {
		var err error
		if id, err = strconv.Atoi(pos[0]); err != nil || id <= 0 {
			return e.usageErr("proposal %s: %q is not a proposal's id (proposal ls)", args[0], pos[0])
		}
	}
	ws, err := workspace.Root(e.dir)
	if err != nil {
		return e.fail(err)
	}
	switch args[0] {
	case "ls":
		return proposalLs(e, ws)
	case "show":
		return proposalShow(e, ws, id)
	case "cancel":
		err = proposalCancel(e, ws, id)
	case "approve":
		err = e.proposalApprove(ctx, ws, id, *hash, *edit)
	case "run":
		err = e.proposalRun(ctx, ws, id)
	}
	if err != nil {
		return e.fail(fmt.Errorf("proposal %s: %w", args[0], err))
	}
	return 0
}

func proposalLs(e *env, ws string) int {
	f, err := proposals.Read(ws)
	if err != nil {
		return e.fail(err)
	}
	if e.json {
		rows := []proposalRow{}
		for _, p := range f.Proposals {
			rows = append(rows, proposalRow{p, p.Hash()})
		}
		if err := json.NewEncoder(e.stdout).Encode(struct {
			Proposals []proposalRow `json:"proposals"`
		}{rows}); err != nil {
			return e.fail(err)
		}
		return 0
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATE\tPROPOSAL\tERROR")
	for _, p := range f.Proposals {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", p.ID, p.State, safefile.Printable(proposalTitle(p)), safefile.Printable(p.Error))
	}
	if err := tw.Flush(); err != nil {
		return e.fail(err)
	}
	return 0
}

// proposalTitle says in a few words what p proposes.
func proposalTitle(p proposals.Proposal) string {
	switch {
	case p.Kind == proposals.Issue:
		return "new issue: " + p.Title
	case p.Kind == proposals.Work && p.Asked != 0:
		return "answer the agent in " + p.Worktree
	case p.Kind == proposals.Work:
		return "work for " + p.Worktree
	case p.FromPR != 0:
		return fmt.Sprintf("new worktree for PR #%d on %s", p.FromPR, p.Branch)
	case p.FromIssue != 0:
		return fmt.Sprintf("new worktree for issue #%d on %s", p.FromIssue, p.Branch)
	case p.Base != "":
		return fmt.Sprintf("new worktree on new branch %s from %s", p.Branch, p.Base)
	}
	return "new worktree on branch " + p.Branch
}

func proposalShow(e *env, ws string, id int) int {
	f, err := proposals.Read(ws)
	if err != nil {
		return e.fail(err)
	}
	p, err := f.Get(id)
	if err != nil {
		return e.fail(err)
	}
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(proposalRow{*p, p.Hash()}); err != nil {
			return e.fail(err)
		}
		return 0
	}
	fmt.Fprintf(e.stdout, "%d: %s (%s)\n", p.ID, safefile.Printable(proposalTitle(*p)), p.State)
	for _, w := range p.Warnings {
		fmt.Fprintf(e.stdout, "warning: %s\n", safefile.Printable(w))
	}
	if p.Error != "" {
		fmt.Fprintf(e.stdout, "error: %s\n", safefile.Printable(p.Error))
	}
	if p.Answers != "" {
		fmt.Fprintf(e.stdout, "it answers: %s\n", safefile.Printable(p.Answers))
	}
	if p.Request != "" {
		fmt.Fprintf(e.stdout, "with request %s and its files\n", safefile.Printable(p.Request))
	}
	if p.FollowUp {
		fmt.Fprintln(e.stdout, "follow up: the orchestrator is told when it is done or needs you")
	}
	fmt.Fprintf(e.stdout, "\n%s\n\nhash %s\n", strings.TrimRight(printableText([]byte(p.Text)), "\n"), p.Hash())
	return 0
}

func proposalCancel(e *env, ws string, id int) error {
	err := proposals.Update(ws, func(f *proposals.File) error {
		p, err := f.Get(id)
		if err != nil {
			return err
		}
		switch {
		case p.Ended != 0:
			return fmt.Errorf("proposal %d is %s already", id, p.State)
		case p.Started != 0:
			return fmt.Errorf("proposal %d is running (%s): cancel its job", id, p.Step)
		}
		p.End(proposals.Cancelled, time.Now())
		return nil
	})
	if err == nil {
		fmt.Fprintf(e.stdout, "cancelled proposal %d\n", id)
	}
	return err
}

// proposalApprove marks proposal id approved when hash is what it holds
// now, after the edit on stdin and a check of how things are now. What
// fails the check stays, with the reason (D275). Approving one whose step
// failed tries that step again.
func (e *env) proposalApprove(ctx context.Context, ws string, id int, hash string, edit bool) error {
	f, err := proposals.Read(ws)
	if err != nil {
		return err
	}
	cur, err := f.Get(id)
	if err != nil {
		return err
	}
	p := *cur
	if err := approvable(p, hash); err != nil {
		return err
	}
	if edit {
		if err := e.editProposal(&p); err != nil {
			return err
		}
	}
	if err := checkProposalText(p); err != nil {
		return err
	}
	l, err := e.loadLifecycle(ctx)
	if err != nil {
		return err
	}
	now := e.checkProposal(ctx, l, p)
	err = proposals.Update(ws, func(f *proposals.File) error {
		cur, err := f.Get(id)
		if err != nil {
			return err
		}
		if err := approvable(*cur, hash); err != nil { // replaced or run while this looked
			return err
		}
		cur.Branch, cur.Title, cur.Text, cur.FollowUp = p.Branch, p.Title, p.Text, p.FollowUp
		if now != nil {
			cur.Fail(now)
			return nil
		}
		if cur.Step == "" {
			cur.Step = cur.FirstStep()
		}
		cur.State, cur.Approved, cur.Error = proposals.Approved, time.Now().Unix(), ""
		p = *cur
		return nil
	})
	if err = errors.Join(now, err); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "approved proposal %d; next: %s\n", id, stepText(p))
	return nil
}

// approvable reports why p can't be approved by hash.
func approvable(p proposals.Proposal, hash string) error {
	switch {
	case p.Ended != 0:
		return fmt.Errorf("proposal %d is %s", p.ID, p.State)
	case p.State == proposals.Approved && p.Error == "":
		return fmt.Errorf("proposal %d is approved already", p.ID)
	case p.Hash() != hash:
		return fmt.Errorf("proposal %d changed since it was read: show it again", p.ID)
	}
	return nil
}

func stepText(p proposals.Proposal) string {
	switch p.Step {
	case proposals.Add:
		return "add its worktree"
	case proposals.Start:
		return "start " + p.Worktree + " and its agent"
	case proposals.Open:
		return "open the issue"
	}
	return "give the text to the agent in " + p.Worktree
}

// editProposal changes p as stdin's JSON says.
func (e *env) editProposal(p *proposals.Proposal) error {
	data, err := e.readStdin()
	if err != nil {
		return err
	}
	var ed struct {
		Branch, Title, Text *string
		FollowUp            *bool `json:"follow_up"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&ed); err != nil {
		return fmt.Errorf("the edit on stdin: %w", err)
	}
	if ed.Branch != nil && *ed.Branch != p.Branch {
		if p.Kind != proposals.Worktree || p.Base == "" || p.Worktree != "" {
			return errors.New("only the name of a new branch can be changed, before it is added")
		}
		p.Branch = *ed.Branch
	}
	if ed.Title != nil && *ed.Title != p.Title {
		if p.Kind != proposals.Issue {
			return errors.New("only a new issue has a title")
		}
		p.Title = *ed.Title
	}
	if ed.FollowUp != nil && *ed.FollowUp != p.FollowUp {
		if p.Kind == proposals.Issue || p.Asked != 0 {
			return errors.New("only a new worktree and work that answers nothing have a follow-up")
		}
		p.FollowUp = *ed.FollowUp
	}
	if ed.Text != nil {
		p.Text = strings.TrimSuffix(strings.ReplaceAll(*ed.Text, "\r\n", "\n"), "\n")
	}
	return nil
}

// checkProposalText checks p's own words, which need no look at the
// project: what the commands it stands for would refuse.
func checkProposalText(p proposals.Proposal) error {
	for _, r := range p.Branch + p.Title + p.Text {
		if safefile.Invisible(r) { // a card couldn't show what its approval sends
			return fmt.Errorf("the text holds the invisible character %U: write it without", r)
		}
	}
	if p.Kind == proposals.Issue {
		return prs.CheckIssue(p.Title, p.Text)
	}
	if strings.TrimSpace(p.Text) == "" {
		return errors.New("the prompt is empty")
	}
	if p.Kind == proposals.Worktree && p.FromPR == 0 && strings.Trim(p.Branch, "0123456789") == "" {
		return fmt.Errorf("branch name %q: wt add would take it for a PR's number", p.Branch)
	}
	return lifecycle.CheckSendText(p.Text)
}

// checkProposal looks at how things are now and reports why p can't run:
// its branch has a worktree by now, its PR is closed, its worktree is
// gone, or its agent has moved on from the question (D275).
func (e *env) checkProposal(ctx context.Context, l *lifecycle.L, p proposals.Proposal) error {
	repo, repoErr := prs.Repo(l.WS.Project.Project.Repo)
	if p.Kind == proposals.Issue {
		return repoErr
	}
	if err := l.CheckPromptAgent(ctx); err != nil {
		return err
	}
	if err := checkProposalRequest(l.WS.Root, p); err != nil {
		return err
	}
	m, err := e.manager(ctx)
	if err != nil {
		return err
	}
	if p.Worktree != "" { // work for one, or a new one that is added already
		if ok, err := m.Registered(p.Worktree); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("worktree %s is gone", p.Worktree)
		}
		if p.Asked != 0 {
			_, err := l.CheckAnswer(ctx, p.Worktree, p.Asked)
			return err
		}
		return nil
	}
	if p.FromPR != 0 {
		if repoErr != nil {
			return repoErr
		}
		h, err := prs.HeadOf(ctx, e.run, repo, p.FromPR)
		if err != nil {
			return err
		}
		if h.State != "open" && h.State != "draft" {
			return fmt.Errorf("PR #%d is %s", p.FromPR, h.State)
		}
	}
	found, err := m.Find(ctx, p.Branch)
	if err != nil {
		return err
	}
	switch {
	case found.Worktree != "":
		return fmt.Errorf("branch %s has worktree %s already", p.Branch, found.Worktree)
	case p.Base != "" && found.Exists:
		return fmt.Errorf("branch %s exists by now: pick another name for a new one", p.Branch)
	case p.Base == "" && p.FromPR == 0 && !found.Exists:
		return fmt.Errorf("branch %s is gone", p.Branch)
	}
	return nil
}

// checkProposalRequest reports why the request p was made from can't go with
// it: the orchestrator doesn't have it (nor p's worktree, from a try cut
// short), or its line and the text are too long together.
func checkProposalRequest(ws string, p proposals.Proposal) error {
	if p.Request == "" {
		return nil
	}
	r, err := attachments.Get(ws, naming.OrchestratorSlug, p.Request)
	if errors.Is(err, fs.ErrNotExist) && p.Worktree != "" {
		r, err = attachments.Get(ws, p.Worktree, p.Request)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("request %s is gone: it was removed, or went to another worktree", p.Request)
	case err != nil:
		return err
	case r.Status != attachments.Sent && r.Status != attachments.Queued:
		return fmt.Errorf("request %s is %s", p.Request, r.Status)
	}
	if err := lifecycle.CheckSendText(r.Message(p.Text, attachmentsHome)); err != nil {
		return fmt.Errorf("the text and the line that names its request: %w", err)
	}
	return nil
}

// attachmentsHome is an agent's attachments as it is told of them.
const attachmentsHome = "~/attachments"

// workRequest is the request p's text is for its worktree, with the files of
// the one p was made from, which it hands over. The orchestrator keeps them
// while another proposal needs them. Its id is the same at every try.
func workRequest(ws string, p proposals.Proposal) (requests.Request, error) {
	at := time.Unix(p.Created, 0)
	w := requests.Request{ID: attachments.IDAt(at, uint16(p.ID)), Kind: requests.KindWork, Text: p.Text, Files: p.Request, Created: at.UnixMilli(), FollowUp: p.FollowUp}
	if p.Request == "" {
		return w, nil
	}
	f, err := proposals.Read(ws)
	if err != nil {
		return w, err
	}
	needed := slices.ContainsFunc(f.Proposals, func(q proposals.Proposal) bool {
		return q.ID != p.ID && q.Ended == 0 && q.Request == p.Request
	})
	_, err = attachments.Hand(ws, naming.OrchestratorSlug, p.Worktree, p.Request, !needed)
	if err != nil || needed {
		return w, err
	}
	return w, requests.Update(ws, naming.OrchestratorSlug, func(l *requests.List) error {
		l.Remove(p.Request)
		return nil
	})
}

// proposalRun does approved proposal id's next step. The step is marked
// before it starts, so one cut short (a killed job, a restart) is reported
// and tried again only when the user says so: an issue is never opened
// twice, nor a prompt typed twice, unseen.
func (e *env) proposalRun(ctx context.Context, ws string, id int) error {
	unlock, ok, err := proposals.TryRun(ws, id)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintf(e.stdout, "proposal %d runs already\n", id)
		return nil
	}
	defer unlock()
	var p proposals.Proposal
	var cut error
	if err := proposals.Update(ws, func(f *proposals.File) error {
		cur, err := f.Get(id)
		switch {
		case err != nil:
			return err
		case cur.State != proposals.Approved:
			return fmt.Errorf("proposal %d is %s, not approved", id, cur.State)
		case cur.Error != "":
			return fmt.Errorf("proposal %d failed: %s; approve it again to try again", id, cur.Error)
		case cur.Started != 0:
			cut = fmt.Errorf("it was cut short while it tried to %s; see what came of it, then try again", stepText(*cur))
			cur.Fail(cut)
			return nil
		}
		cur.Started = time.Now().Unix()
		p = *cur
		return nil
	}); err != nil || cut != nil {
		return errors.Join(err, cut)
	}
	did, stepErr := e.proposalStep(ctx, &p)
	err = proposals.Update(ws, func(f *proposals.File) error {
		cur, err := f.Get(id)
		if err != nil {
			return err
		}
		if stepErr != nil {
			cur.Fail(stepErr)
			return nil
		}
		cur.Worktree, cur.Number, cur.URL, cur.Started = p.Worktree, p.Number, p.URL, 0
		if p.Step == proposals.Add {
			cur.Step = proposals.Start
			return nil
		}
		cur.End(proposals.Done, time.Now())
		return nil
	})
	if stepErr == nil {
		fmt.Fprintln(e.stdout, did)
	}
	return errors.Join(stepErr, err)
}

// proposalStep does p's step and records in p what came of it.
func (e *env) proposalStep(ctx context.Context, p *proposals.Proposal) (string, error) {
	l, err := e.loadLifecycle(ctx)
	if err != nil {
		return "", err
	}
	switch p.Step {
	case proposals.Add:
		m, err := e.manager(ctx)
		if err != nil {
			return "", err
		}
		m.TTY = false // the name comes from the branch, as the card said
		target := p.Branch
		if p.FromPR != 0 {
			target = strconv.Itoa(p.FromPR)
		}
		w, err := m.Add(ctx, target, "")
		if err != nil {
			return "", err
		}
		p.Worktree = w.Slug
		return fmt.Sprintf("added worktree %s (branch %s)", w.Slug, safefile.Printable(w.Branch)), nil
	case proposals.Start:
		r, err := workRequest(l.WS.Root, *p)
		if err != nil {
			return "", err
		}
		if why, err := l.StartWork(ctx, p.Worktree, r); err != nil {
			return "", err
		} else if why != "" {
			return fmt.Sprintf("it waits for the agent in %s: %s", p.Worktree, why), nil
		}
		return fmt.Sprintf("the agent works in %[1]s: railswitch -w %[1]s agent joins it", p.Worktree), nil
	case proposals.Send:
		r, err := workRequest(l.WS.Root, *p)
		if err != nil {
			return "", err
		}
		typed, err := l.AgentWork(ctx, p.Worktree, r, p.Asked)
		if err != nil {
			return "", err
		}
		if !typed {
			return fmt.Sprintf("request %s waits for the agent in %s", r.ID, p.Worktree), nil
		}
		return fmt.Sprintf("typed it into the agent in %s", p.Worktree), nil
	case proposals.Open:
		repo, err := prs.Repo(l.WS.Project.Project.Repo)
		if err != nil {
			return "", err
		}
		if p.Number, p.URL, err = prs.CreateIssue(ctx, e.run, repo, p.Title, p.Text); err != nil {
			return "", err
		}
		return fmt.Sprintf("opened #%d: %s", p.Number, p.URL), nil
	}
	return "", fmt.Errorf("unknown step %q: a newer railswitch wrote it?", p.Step)
}
