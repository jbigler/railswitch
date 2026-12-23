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

const agentDefaultUsage = "usage: railswitch [--json] agent default changes [<name>] [--shared] | agent default promote [<name>] [--shared] [--item <item>]… [--hash <hash>] [--all] | agent default apply [<name>] [--all] | agent default rm [<name>]"

// railswitch agent default changes [<name>]: what the worktree's agent
// config ([config] paths of its home) has that the saved one hasn't.
// railswitch agent default promote [<name>]: saves those changes, or the
// --item ones, as the project's own config for that agent, or with
// --shared the one for all projects (D284); --all also has every other
// worktree's home take it.
// railswitch agent default rm [<name>]: drops the project's own config, so
// it uses the one for all projects.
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
		fs.BoolVar(&o.Shared, "shared", false, "against the config for all projects, also when this project has its own")
	case "promote":
		fs = e.flags("agent default promote")
		fs.BoolVar(&o.Shared, "shared", false, "save for all projects, not for this one only")
		fs.Var((*stringList)(&o.Items), "item", "save only this `item` of agent default changes (repeatable; default: each one)")
		fs.StringVar(&o.Hash, "hash", "", "refuse when the changes aren't the ones listed with this `hash`")
		all = fs.Bool("all", false, "every other worktree's home takes it too")
	case "apply":
		fs = e.flags("agent default apply")
		all = fs.Bool("all", false, "every worktree's home")
	case "rm":
		fs = e.flags("agent default rm")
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
		if c, err = l.AgentConfigChanges(ctx, slug, agent, o.Shared); err == nil {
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
			for _, id := range r.Kept {
				fmt.Fprintf(e.stdout, "kept %s, which %s lacks (--item takes it out)\n", safefile.Printable(id), slug)
			}
		}
		switch {
		case err != nil:
		case len(r.Saved) == 0:
			fmt.Fprintf(e.stdout, "%s's %s config has no changes to save\n", slug, name)
		default:
			which := "this project's own config"
			if o.Shared {
				which = "the config for all projects"
			}
			then := "new worktrees start from it"
			if !r.Used {
				then = "this project keeps its own (agent default rm " + name + " drops it)"
			}
			fmt.Fprintf(e.stdout, "%s's changes are in %s for %s; %s\n", slug, which, name, then)
		}
	case "rm":
		var kept string
		var shared bool
		name, kept, shared, err = l.RemoveAgentDefault(ctx, slug, agent)
		if kept != "" {
			fmt.Fprintf(e.stdout, "this project's own config for %s is kept in %s\n", name, kept)
		}
		switch {
		case err != nil:
		case shared:
			fmt.Fprintf(e.stdout, "new worktrees start from the config for all projects; the others take it with: railswitch agent default apply %s --all\n", name)
		default:
			fmt.Fprintln(e.stdout, "no config for all projects is saved yet (agent default promote --shared): new worktrees start without one")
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
		fmt.Fprintf(e.stdout, "%s has not run here yet: it starts from the saved config\n", name)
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
	case !c.Used:
		fmt.Fprintf(e.stderr, "railswitch: this project uses its own config for %s: every difference from the one for all projects is listed\n", c.Agent)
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
		if !ch.Pick {
			note += "  (stays saved, unless named with --item)"
		}
		fmt.Fprintf(e.stdout, "%s %s%s\n%s\n", ch.Change, safefile.Printable(safefile.Spelled(ch.ID)), note, printableText([]byte(ch.Diff)))
	}
	fmt.Fprintf(e.stdout, "hash %s\n", c.Hash)
	return 0
}
