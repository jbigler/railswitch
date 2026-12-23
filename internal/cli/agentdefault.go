package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/safefile"
)

const agentDefaultUsage = "usage: railswitch [--json] agent default changes [<name>] | agent default promote [<name>] [--item <item>]… [--hash <hash>] [--all] | agent default apply [<name>] [--all]"

// railswitch agent default changes [<name>]: what the worktree's agent
// config ([config] paths of its home) has that the saved one hasn't.
// railswitch agent default promote [<name>]: saves those changes, or the
// --item ones, as the project's default for that agent; --all also has
// every other worktree's home take it.
// railswitch agent default apply [<name>] [--all]: the worktree's home
// (--all: every worktree's) takes the default. A home takes it at its
// agent's next start; a new home always does (D135, D286).
func cmdAgentDefault(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", agentDefaultUsage)
	}
	verb := args[0]
	var fs *flag.FlagSet
	var o lifecycle.PromoteOptions
	all := new(bool)
	switch verb {
	case "changes":
		fs = e.flags("agent default changes")
	case "promote":
		fs = e.flags("agent default promote")
		fs.Var((*stringList)(&o.Items), "item", "save only this `item` of agent default changes (repeatable; default: each one)")
		fs.StringVar(&o.Hash, "hash", "", "refuse when the changes aren't the ones listed with this `hash`")
		all = fs.Bool("all", false, "every other worktree's home takes it too")
	case "apply":
		fs = e.flags("agent default apply")
		all = fs.Bool("all", false, "every worktree's home")
	default:
		return e.usageErr("%s", agentDefaultUsage)
	}
	pos, code, ok := parseMixed(fs, args[1:])
	if !ok {
		return code
	}
	if len(pos) > 1 {
		return e.usageErr("%s", agentDefaultUsage)
	}
	agent := ""
	if len(pos) == 1 {
		agent = pos[0]
	}
	l, slug, code := e.lifecycle(ctx, "agent default")
	if code != 0 {
		return code
	}
	o.All = *all
	var name string
	var requested []string
	var err error
	switch verb {
	case "changes":
		var c *lifecycle.ConfigChanges
		if c, err = l.AgentConfigChanges(ctx, slug, agent); err == nil {
			return e.agentDefaultChanges(c)
		}
	case "promote":
		var r *lifecycle.PromoteResult
		r, err = l.PromoteAgentDefault(ctx, slug, agent, o)
		if r != nil {
			name, requested = r.Agent, r.Requested
			for _, p := range r.Skipped {
				fmt.Fprintf(e.stderr, "railswitch: skipped %s (not a regular file or directory)\n", safefile.Printable(p))
			}
			for _, id := range r.Saved {
				fmt.Fprintf(e.stdout, "saved %s\n", safefile.Printable(id))
			}
		}
		switch {
		case err != nil:
		case len(r.Saved) == 0:
			fmt.Fprintf(e.stdout, "%s's %s config has no changes to save\n", slug, name)
		default:
			fmt.Fprintf(e.stdout, "%s's changes are in the project's default for %s; new worktrees start from it\n", slug, name)
		}
	case "apply":
		name, requested, err = l.ApplyAgentDefault(ctx, slug, agent, *all)
	}
	if err != nil {
		var u *lifecycle.UsageError
		if errors.As(err, &u) {
			return e.usageErr("%s", u.Msg)
		}
		return e.fail(err)
	}
	switch {
	case len(requested) > 0:
		fmt.Fprintf(e.stdout, "%s takes it at the next start of %s in: %s (a running one: railswitch agent stop %s, then start it again)\n", name, name, strings.Join(requested, ", "), name)
	case verb == "apply":
		fmt.Fprintf(e.stdout, "%s has not run here yet: it starts from the default\n", name)
	}
	return 0
}

func (e *env) agentDefaultChanges(c *lifecycle.ConfigChanges) int {
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(c); err != nil {
			return e.fail(err)
		}
		return 0
	}
	for _, p := range c.Skipped {
		fmt.Fprintf(e.stderr, "railswitch: skipped %s (not a regular file or directory)\n", safefile.Printable(p))
	}
	switch {
	case c.Pending:
		fmt.Fprintf(e.stdout, "%s takes the saved config at its next start\n", c.Agent)
		return 0
	case len(c.Changes) == 0:
		fmt.Fprintf(e.stdout, "%s's config has no unsaved changes\n", c.Agent)
		return 0
	case !c.Recorded:
		fmt.Fprintf(e.stderr, "railswitch: what %s started from isn't recorded: every difference is listed, also what changed only in the saved config\n", c.Agent)
	}
	for _, ch := range c.Changes {
		note := ""
		if ch.Runs {
			note += "  (runs commands)"
		}
		if ch.Newer {
			note += "  (replaces a newer one)"
		}
		fmt.Fprintf(e.stdout, "%s %s%s\n%s\n", ch.Change, safefile.Printable(ch.ID), note, printableText([]byte(ch.Diff)))
	}
	fmt.Fprintf(e.stdout, "hash %s\n", c.Hash)
	return 0
}
