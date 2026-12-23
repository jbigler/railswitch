package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/naming"
	"github.com/jbigler/railswitch/internal/safefile"
)

const agentRequestUsage = "usage: railswitch [--json] agent request [--recording] (the request on stdin) | railswitch [--json] agent request ls | railswitch [--json] agent request show <id> | railswitch [--json] agent request process <id> | railswitch agent request rm <id>..."

// requestsDoc is agent request ls --json.
type requestsDoc struct {
	Slug     string               `json:"slug"`
	Requests []attachments.Record `json:"requests"`
}

// requestDoc is agent request show --json: a request's record and, for a
// processed recording, its timeline.
type requestDoc struct {
	Slug     string                `json:"slug"`
	Request  attachments.Record    `json:"request"`
	Timeline *attachments.Timeline `json:"timeline"`
}

// railswitch agent request [ls|show|process|rm]: the worktree's annotated
// and recorded requests (D255–D259, D263–D268). Without a subcommand it
// reads one from stdin, as the dashboard passes on what the browser
// extension sent: an annotated request is written and queued for the
// default agent; a recorded one (--recording) is written for process.
func cmdAgentRequest(ctx context.Context, e *env, args []string) int {
	sub := ""
	if len(args) > 0 && slices.Contains([]string{"ls", "rm", "show", "process"}, args[0]) {
		sub, args = args[0], args[1:]
	}
	var fs *flag.FlagSet
	var recording, orchestrator *bool
	switch sub {
	case "":
		fs = e.flags("agent request")
		recording = fs.Bool("recording", false, "a recorded request: a JSON line, then the video")
		orchestrator = fs.Bool("orchestrator", false, "for the project's orchestrator, not the agent of the worktree the page is from")
	default:
		fs = e.flags("agent request " + sub)
	}
	pos, code, ok := parseMixed(fs, args)
	if !ok {
		return code
	}
	switch sub {
	case "rm":
		if len(pos) == 0 {
			return e.usageErr("%s", agentRequestUsage)
		}
	case "show", "process":
		if len(pos) != 1 {
			return e.usageErr("%s", agentRequestUsage)
		}
		if !attachments.ValidID(pos[0]) {
			return e.usageErr("agent request %s: %q is not a request id (agent request ls)", sub, pos[0])
		}
	default:
		if len(pos) > 0 {
			return e.usageErr("%s", agentRequestUsage)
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
		fmt.Fprintf(e.stdout, "queued request %s for the agent in %s (#%d): the dashboard types it when the agent is idle\n", rec.ID, slug, rec.Queue)
	case "ls":
		recs, err := attachments.List(ws, slug)
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			return e.writeJSON(requestsDoc{Slug: slug, Requests: recs})
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tSTATUS\tWHAT\tSIZE\tTEXT")
		for _, r := range recs {
			first, _, _ := strings.Cut(r.Text, "\n")
			what := fmt.Sprintf("%d marked", r.Annotations)
			if r.Kind == attachments.KindRecorded {
				what = attachments.Clock(r.DurationMS)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, r.Status, what, size(r.Bytes), safefile.Printable(first))
		}
		if err := tw.Flush(); err != nil {
			return e.fail(err)
		}
		for _, r := range recs {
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
		fmt.Fprintf(e.stdout, "%s  %s  %s  %s\n", r.ID, r.Kind, r.Status, size(r.Bytes))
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
		fmt.Fprintf(e.stdout, "queued request %s for the agent in %s (#%d): the dashboard types it when the agent is idle\n", rec.ID, slug, rec.Queue)
	case "rm":
		for _, id := range pos {
			if !attachments.ValidID(id) {
				return e.usageErr("agent request rm: %q is not a request id (agent request ls)", id)
			}
		}
		var errs []error
		for _, id := range pos {
			if err := agentqueue.Update(ws, slug, func(q *agentqueue.Queue) error {
				q.Items = slices.DeleteFunc(q.Items, func(it agentqueue.Item) bool { return it.Request == id })
				return nil
			}); err != nil {
				errs = append(errs, err)
				continue
			}
			if err := attachments.Remove(ws, slug, id, false); err != nil {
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

// showRequest is request id with its timeline when it has one.
func showRequest(ws, slug, id string) (requestDoc, error) {
	r, err := attachments.Get(ws, slug, id)
	if errors.Is(err, fs.ErrNotExist) {
		return requestDoc{}, fmt.Errorf("agent request: %s has no request %s", slug, id)
	}
	if err != nil {
		return requestDoc{}, err
	}
	doc := requestDoc{Slug: slug, Request: r}
	if r.Kind == attachments.KindRecorded && (r.Status == attachments.Queued || r.Status == attachments.Sent) {
		tl, err := attachments.ReadTimeline(ws, slug, id)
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
