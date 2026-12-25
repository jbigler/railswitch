package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
)

const agentRequestUsage = `usage: railswitch [--json] agent request [--recording] [--orchestrator] (the request on stdin)
       railswitch agent request add [--issue <n>] [--follow-up] [<text>...] (else the text on stdin)
       railswitch [--json] agent request ls
       railswitch [--json] agent request show <id>
       railswitch agent request edit <id> (the text on stdin)
       railswitch agent request move <id> <position>
       railswitch agent request rm <id>...
       railswitch agent request answer <id> (the answer on stdin)
       railswitch agent request done | cancel | again <id>
       railswitch agent request follow-up <id>|checks on | off
       railswitch agent request pause | resume | next
       railswitch [--json] agent request process <id>`

// requestsDoc is agent request ls --json.
type requestsDoc struct {
	Slug   string `json:"slug"`
	Paused bool   `json:"paused"`
	// Interrupt: agent request cancel can stop the agent while it works.
	Interrupt bool         `json:"interrupt"`
	Requests  []requestRow `json:"requests"`
}

// requestRow is a request with what its files are (zero without any).
type requestRow struct {
	requests.Request
	Annotations int    `json:"annotations"`
	DurationMS  int64  `json:"duration_ms"`
	Bytes       int64  `json:"bytes"`
	Error       string `json:"error"` // why a recording failed
}

// requestDoc is agent request show --json: a request and, for a processed
// recording, its timeline.
type requestDoc struct {
	Slug     string                `json:"slug"`
	Request  requestRow            `json:"request"`
	Timeline *attachments.Timeline `json:"timeline"`
}

// requestRows is worktree slug's requests: the open one, the waiting in
// their order, recordings that aren't processed, then the finished, the
// last one first.
func requestRows(ws, slug string) (*requests.List, []requestRow, error) {
	list, err := requests.Read(ws, slug)
	if err != nil {
		return nil, nil, err
	}
	recs, err := attachments.List(ws, slug)
	if err != nil {
		return nil, nil, err
	}
	files := map[string]attachments.Record{}
	for _, r := range recs {
		files[r.ID] = r
	}
	rows := []requestRow{}
	listed := map[string]bool{}
	add := func(r requests.Request) {
		f := files[r.Files]
		rows = append(rows, requestRow{Request: r, Annotations: f.Annotations, DurationMS: f.DurationMS, Bytes: f.Bytes, Error: f.Error})
	}
	for _, r := range list.Requests {
		listed[r.Files] = true
		add(r)
	}
	for _, f := range recs {
		if listed[f.ID] {
			continue
		}
		// not in the list: a recording not processed yet, else one sent
		// before there was a list
		r := requests.Request{ID: f.ID, Kind: f.Kind, Status: requests.Done, Text: f.Text, Files: f.ID, Created: f.Created, Ended: f.Created}
		if f.Status == attachments.Processing || f.Status == attachments.Failed {
			r.Status, r.Ended = f.Status, 0
		}
		add(r)
	}
	rank := func(r requestRow) int {
		switch {
		case r.Finished():
			return 3
		case r.Status == attachments.Processing || r.Status == attachments.Failed:
			return 2
		case r.Status == requests.Waiting:
			return 1
		}
		return 0
	}
	slices.SortStableFunc(rows, func(a, b requestRow) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.Ended, a.Ended))
	})
	return list, rows, nil
}

// railswitch agent request [<subcommand>]: the worktree's requests (D300).
// Without a subcommand it reads one from stdin, as the dashboard passes on
// what the browser extension sent: an annotated request is written and
// waits for the default agent; a recorded one (--recording) is written for
// process.
func cmdAgentRequest(ctx context.Context, e *env, args []string) int {
	sub := ""
	if len(args) > 0 && slices.Contains([]string{"add", "again", "answer", "cancel", "done", "edit", "follow-up", "ls", "move", "next", "pause", "process", "resume", "rm", "show"}, args[0]) {
		sub, args = args[0], args[1:]
	}
	var fs *flag.FlagSet
	var recording, orchestrator *bool
	issue, followUp := new(int), new(bool)
	switch sub {
	case "":
		fs = e.flags("agent request")
		recording = fs.Bool("recording", false, "a recorded request: a JSON line, then the video")
		orchestrator = fs.Bool("orchestrator", false, "for the project's orchestrator, not the agent of the worktree the page is from")
	case "add":
		fs = e.flags("agent request add")
		issue = fs.Int("issue", 0, "send GitHub issue `n` as wt add --issue --agent words it")
		followUp = fs.Bool("follow-up", false, "tell the project's orchestrator when it is done or needs you")
	default:
		fs = e.flags("agent request " + sub)
	}
	pos, code, ok := parseMixed(fs, args)
	if !ok {
		return code
	}
	ids := pos // the ones that must be a request's
	switch sub {
	case "add":
		if *issue < 0 || *issue > 0 && len(pos) > 0 {
			return e.usageErr("%s", agentRequestUsage)
		}
		ids = nil
	case "rm":
		if len(pos) == 0 {
			return e.usageErr("%s", agentRequestUsage)
		}
	case "show", "process", "edit", "answer", "done", "cancel", "again":
		if len(pos) != 1 {
			return e.usageErr("%s", agentRequestUsage)
		}
	case "move", "follow-up":
		if len(pos) != 2 || sub == "follow-up" && pos[1] != "on" && pos[1] != "off" {
			return e.usageErr("%s", agentRequestUsage)
		}
		if ids = pos[:1]; sub == "follow-up" && pos[0] == "checks" {
			ids = nil
		}
	default:
		if len(pos) > 0 {
			return e.usageErr("%s", agentRequestUsage)
		}
	}
	for _, id := range ids {
		if !attachments.ValidID(id) {
			return e.usageErr("agent request %s: %q is not a request id (agent request ls)", sub, id)
		}
	}
	l, slug, code := e.lifecycle(ctx, "agent request")
	if code != 0 {
		return code
	}
	ws := l.WS.Root
	switch sub {
	case "":
		page := slug
		if *orchestrator {
			slug = naming.OrchestratorSlug
		}
		if *recording {
			rec, err := l.AgentRecording(ctx, page, slug, e.stdin)
			if err != nil {
				return e.fail(err)
			}
			if e.json {
				return e.writeJSON(struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				}{rec.ID, rec.Status})
			}
			fmt.Fprintf(e.stdout, "received recorded request %s for %s: process it with railswitch agent request process %s\n", rec.ID, slug, rec.ID)
			return 0
		}
		data, err := io.ReadAll(io.LimitReader(e.stdin, attachments.MaxStdin+1))
		if err != nil {
			return e.fail(err)
		}
		rec, err := l.AgentRequest(ctx, page, slug, data)
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			return e.writeJSON(struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			}{rec.ID, rec.Status})
		}
		fmt.Fprintf(e.stdout, "request %s waits for the agent in %s: the dashboard types it when the agent is free\n", rec.ID, slug)
	case "add":
		text, err := e.requestText(ctx, l.WS.Project.Project.Repo, *issue, pos)
		if err != nil {
			return e.fail(err)
		}
		kind := requests.KindText
		if *issue > 0 {
			kind = requests.KindIssue
		}
		r := lifecycle.NewRequest(kind, text)
		r.FollowUp = *followUp
		if err := l.SendRequest(ctx, slug, r); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "request %s waits for the agent in %s: the dashboard types it when the agent is free\n", r.ID, slug)
	case "edit":
		text, err := e.requestText(ctx, "", 0, nil)
		if err != nil {
			return e.fail(err)
		}
		if err := l.EditRequest(slug, pos[0], text); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "changed request %s\n", pos[0])
	case "answer":
		text, err := e.requestText(ctx, "", 0, nil)
		if err != nil {
			return e.fail(err)
		}
		if err := l.AnswerRequest(ctx, slug, pos[0], text); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "answered request %s\n", pos[0])
	case "done":
		if err := l.FinishRequest(ctx, slug, pos[0]); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "request %s is done\n", pos[0])
	case "cancel":
		if err := l.CancelRequest(ctx, slug, pos[0]); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "cancelled request %s: what the agent changed stays in the checkout\n", pos[0])
	case "again":
		r, err := l.SendAgain(ctx, slug, pos[0])
		if err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "request %s goes next to the agent in %s\n", r.ID, slug)
	case "move":
		n, err := strconv.Atoi(pos[1])
		if err != nil || n < 1 {
			return e.usageErr("agent request move: %q is not a position (1 goes first)", pos[1])
		}
		if err := requests.Update(ws, slug, func(l *requests.List) error { return l.Move(pos[0], n) }); err != nil {
			return e.fail(err)
		}
		fmt.Fprintf(e.stdout, "moved request %s\n", pos[0])
	case "follow-up":
		if pos[0] == "checks" {
			if err := l.MarkChecks(ctx, slug, pos[1] == "on"); err != nil {
				return e.fail(err)
			}
			if pos[1] == "on" {
				fmt.Fprintf(e.stdout, "the orchestrator is told when checks fail on the pull request of %s, or one of its stack\n", slug)
			} else {
				fmt.Fprintf(e.stdout, "the orchestrator isn't told of failed checks in %s\n", slug)
			}
			return 0
		}
		if err := l.MarkRequest(ctx, slug, pos[0], pos[1] == "on"); err != nil {
			return e.fail(err)
		}
		if pos[1] == "on" {
			fmt.Fprintf(e.stdout, "the orchestrator is told when request %s is done or needs you\n", pos[0])
		} else {
			fmt.Fprintf(e.stdout, "the orchestrator isn't told of request %s\n", pos[0])
		}
	case "pause", "resume":
		if err := requests.Update(ws, slug, func(l *requests.List) error { l.Paused = sub == "pause"; return nil }); err != nil {
			return e.fail(err)
		}
		if sub == "pause" {
			fmt.Fprintf(e.stdout, "no request goes to the agent in %s until: railswitch -w %s agent request resume\n", slug, slug)
		} else {
			fmt.Fprintf(e.stdout, "the requests of %s go on\n", slug)
		}
	case "next":
		lead := func(ctx context.Context) string { return e.prLead(ctx, l.WS, slug) }
		if slug == naming.OrchestratorSlug { // it is on no branch
			lead = nil
		}
		r, why, err := l.RequestNext(ctx, slug, lead)
		if err != nil {
			return e.fail(err)
		}
		if r == nil {
			fmt.Fprintf(e.stdout, "held: %s\n", why)
			return 0
		}
		fmt.Fprintf(e.stdout, "gave request %s to the agent in %s\n", r.ID, slug)
	case "ls":
		list, rows, err := requestRows(ws, slug)
		if err != nil {
			return e.fail(err)
		}
		if len(rows) > 0 && rows[0].Open() {
			a, err := l.DefaultAgentRow(ctx, slug)
			if err != nil {
				return e.fail(err)
			}
			rows[0].Request = lifecycle.RequestShown(rows[0].Request, a)
		}
		if e.json {
			return e.writeJSON(requestsDoc{Slug: slug, Paused: list.Paused, Interrupt: l.CanInterrupt(ctx, slug), Requests: rows})
		}
		if list.Paused {
			fmt.Fprintln(e.stdout, "paused: none goes until agent request resume")
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tSTATUS\tWHAT\tSIZE\tTEXT")
		for _, r := range rows {
			first, _, _ := strings.Cut(r.Text, "\n")
			what, bytes := "-", "-"
			if r.Bytes > 0 {
				what, bytes = fmt.Sprintf("%d marked", r.Annotations), size(r.Bytes)
				if r.DurationMS > 0 {
					what = attachments.Clock(r.DurationMS)
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, statusWords(r.Status)+followUpWords(r.Request), what, bytes, safefile.Printable(first))
		}
		if err := tw.Flush(); err != nil {
			return e.fail(err)
		}
		for _, r := range rows {
			if r.Open() && r.Summary != "" {
				fmt.Fprintf(e.stdout, "%s %s: %s\n", r.ID, statusWords(r.Status), safefile.Printable(r.Summary))
			}
			if r.Status == attachments.Failed {
				fmt.Fprintf(e.stdout, "%s failed: %s\n", r.ID, safefile.Printable(r.Error))
			}
		}
	case "show":
		doc, err := showRequest(ws, slug, pos[0])
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			return e.writeJSON(doc)
		}
		r := doc.Request
		fmt.Fprintf(e.stdout, "%s  %s  %s", r.ID, r.Kind, statusWords(r.Status)+followUpWords(r.Request))
		if r.Bytes > 0 {
			fmt.Fprintf(e.stdout, "  %s", size(r.Bytes))
		}
		fmt.Fprintln(e.stdout)
		if r.Summary != "" {
			fmt.Fprintln(e.stdout, safefile.Printable(r.Summary))
		}
		for _, s := range r.Suggestions {
			fmt.Fprintf(e.stdout, "  suggested: %s\n", safefile.Printable(s))
		}
		if r.Error != "" {
			fmt.Fprintf(e.stdout, "failed: %s\n", safefile.Printable(r.Error))
		}
		if t := strings.TrimSpace(r.Text); t != "" {
			fmt.Fprintf(e.stdout, "\n%s\n", safefile.Printable(t))
		}
		if doc.Timeline != nil {
			for _, en := range doc.Timeline.Entries {
				fmt.Fprintf(e.stdout, "\n%s  %s\n", attachments.Clock(en.StartMS), safefile.Printable(en.Path))
				if en.Said != "" {
					fmt.Fprintf(e.stdout, "  said: %s\n", safefile.Printable(en.Said))
				}
				for _, st := range en.Steps {
					fmt.Fprintf(e.stdout, "  %s %s\n", attachments.Clock(st.TMS), safefile.Printable(st.Text))
				}
			}
		}
	case "process":
		rec, err := l.ProcessRequest(ctx, slug, pos[0])
		if errors.Is(err, lifecycle.ErrProcessed) {
			return e.fail(fmt.Errorf("agent request process: %s is already %s", pos[0], rec.Status))
		}
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			return e.writeJSON(rec)
		}
		fmt.Fprintf(e.stdout, "request %s waits for the agent in %s: the dashboard types it when the agent is free\n", rec.ID, slug)
	case "rm":
		var errs []error
		for _, id := range pos {
			listed := false
			err := requests.Update(ws, slug, func(l *requests.List) error {
				listed = l.Find(id) != nil
				l.Remove(id)
				return nil
			})
			if err == nil && !listed { // a recording that isn't processed
				err = attachments.Remove(ws, slug, id, false)
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			fmt.Fprintf(e.stdout, "removed request %s from %s\n", id, slug)
		}
		if err := errors.Join(errs...); err != nil {
			return e.fail(err)
		}
	}
	return 0
}

// statusWords is status for a person.
func statusWords(status string) string { return strings.ReplaceAll(status, "_", " ") }

// followUpWords is what r's status says of its follow-up, "" for none.
func followUpWords(r requests.Request) string {
	switch {
	case r.FollowUp:
		return ", follow up"
	case r.Told != 0:
		return ", orchestrator told " + time.UnixMilli(r.Told).Format("Jan 2 15:04")
	}
	return ""
}

// showRequest is request id with its timeline when it has one.
func showRequest(ws, slug, id string) (requestDoc, error) {
	_, rows, err := requestRows(ws, slug)
	if err != nil {
		return requestDoc{}, err
	}
	i := slices.IndexFunc(rows, func(r requestRow) bool { return r.ID == id })
	if i < 0 {
		return requestDoc{}, fmt.Errorf("agent request: %s has no request %s", slug, id)
	}
	doc := requestDoc{Slug: slug, Request: rows[i]}
	if r := rows[i]; r.DurationMS > 0 && r.Status != attachments.Processing && r.Status != attachments.Failed {
		tl, err := attachments.ReadTimeline(ws, slug, r.Files)
		if err != nil {
			return requestDoc{}, err
		}
		doc.Timeline = &tl
	}
	return doc, nil
}

// size is n bytes for a person: KB or MB, rounded up.
func size(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// writeJSON prints v as one JSON document.
func (e *env) writeJSON(v any) int {
	if err := json.NewEncoder(e.stdout).Encode(v); err != nil {
		return e.fail(err)
	}
	return 0
}
