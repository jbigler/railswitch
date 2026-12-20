package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jbigler/railswitch/internal/agentqueue"
	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/safefile"
)

const agentRequestUsage = "usage: railswitch [--json] agent request (the request as JSON on stdin) | railswitch [--json] agent request ls | railswitch agent request rm <id>..."

// requestsDoc is agent request ls --json.
type requestsDoc struct {
	Slug     string               `json:"slug"`
	Requests []attachments.Record `json:"requests"`
}

// railswitch agent request [ls|rm]: the worktree's annotated requests
// (D255–D259). Without a subcommand it reads one from stdin, as the
// dashboard passes on what the browser extension sent, writes its
// attachments and queues it for the default agent, typing it at once when
// the queue allows.
func cmdAgentRequest(ctx context.Context, e *env, args []string) int {
	sub := ""
	if len(args) > 0 && (args[0] == "ls" || args[0] == "rm") {
		sub, args = args[0], args[1:]
	}
	var fs *flag.FlagSet
	switch sub {
	case "":
		fs = e.flags("agent request")
	default:
		fs = e.flags("agent request " + sub)
	}
	pos, code, ok := parseMixed(fs, args)
	if !ok {
		return code
	}
	if (sub == "rm") != (len(pos) > 0) {
		return e.usageErr("%s", agentRequestUsage)
	}
	l, slug, code := e.lifecycle(ctx, "agent request")
	if code != 0 {
		return code
	}
	ws := l.WS.Root
	switch sub {
	case "":
		data, err := io.ReadAll(io.LimitReader(e.stdin, attachments.MaxStdin+1))
		if err != nil {
			return e.fail(err)
		}
		rec, warn, err := l.AgentRequest(ctx, slug, data, func(ctx context.Context) string { return e.prLead(ctx, l.WS, slug) })
		if err != nil {
			return e.fail(err)
		}
		if warn != "" {
			fmt.Fprintf(e.stderr, "railswitch: agent request %s: %s\n", rec.ID, warn)
		}
		if e.json {
			return e.writeJSON(struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			}{rec.ID, rec.Status})
		}
		if rec.Status == attachments.Sent {
			fmt.Fprintf(e.stdout, "sent request %s to the agent in %s\n", rec.ID, slug)
		} else {
			fmt.Fprintf(e.stdout, "queued request %s for the agent in %s (#%d)\n", rec.ID, slug, rec.Queue)
		}
	case "ls":
		recs, err := attachments.List(ws, slug)
		if err != nil {
			return e.fail(err)
		}
		if e.json {
			return e.writeJSON(requestsDoc{Slug: slug, Requests: recs})
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tSTATUS\tANNOTATIONS\tSIZE\tTEXT")
		for _, r := range recs {
			first, _, _ := strings.Cut(r.Text, "\n")
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", r.ID, r.Status, r.Annotations, size(r.Bytes), safefile.Printable(first))
		}
		if err := tw.Flush(); err != nil {
			return e.fail(err)
		}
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
