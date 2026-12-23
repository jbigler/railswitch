package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jbigler/railswitch/internal/prs"
	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/workspace"
)

const issueUsage = "usage: railswitch [--json] issue ls | [--json] issue show <number> | issue create  (the title, an empty line and the description on stdin)"

// railswitch issue ls|show|create: the project's GitHub issues (D144, D281),
// through the host's gh; the repo is project.toml's, as for pr ls.
func cmdIssue(ctx context.Context, e *env, args []string) int {
	if len(args) == 0 {
		return e.usageErr("%s", issueUsage)
	}
	var fs *flag.FlagSet
	want := 0
	switch args[0] {
	case "ls":
		fs = e.flags("issue ls")
	case "show":
		fs, want = e.flags("issue show"), 1
	case "create":
		fs = e.flags("issue create")
	default:
		return e.usageErr("%s", issueUsage)
	}
	if code, ok := parse(fs, args[1:]); !ok {
		return code
	}
	if fs.NArg() != want {
		return e.usageErr("%s", issueUsage)
	}
	n := 0
	if args[0] == "show" {
		var err error
		if n, err = strconv.Atoi(strings.TrimPrefix(fs.Arg(0), "#")); err != nil || n <= 0 {
			return e.usageErr("issue show: %q is not an issue number", fs.Arg(0))
		}
	}
	w, err := workspace.Load(ctx, e.dir, "")
	if err != nil {
		return e.fail(err)
	}
	repo, err := prs.Repo(w.Project.Project.Repo)
	if err != nil {
		return e.fail(fmt.Errorf("issue %s: %w", args[0], err))
	}
	switch args[0] {
	case "show":
		return e.issueShow(ctx, repo, n)
	case "create":
		return e.issueCreate(ctx, repo)
	}
	issues, err := prs.Issues(ctx, e.run, repo)
	if err != nil {
		return e.fail(err)
	}
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(struct {
			Me     string      `json:"me"`
			Issues []prs.Issue `json:"issues"`
		}{whoami(ctx, e), issues}); err != nil {
			return e.fail(err)
		}
		return 0
	}
	tw := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ISSUE\tAUTHOR\tASSIGNEES\tLABELS\tTITLE")
	for _, i := range issues {
		fmt.Fprintf(tw, "#%d\t%s\t%s\t%s\t%s\n", i.Number, safefile.Printable(i.Author), logins(i.Assignees), logins(i.Labels), safefile.Printable(i.Title))
	}
	if err := tw.Flush(); err != nil {
		return e.fail(err)
	}
	return 0
}

// issueShow prints issue n with its description and comments.
func (e *env) issueShow(ctx context.Context, repo string, n int) int {
	v, err := prs.ShowIssue(ctx, e.run, repo, n)
	if err != nil {
		return e.fail(err)
	}
	if e.json {
		if err := json.NewEncoder(e.stdout).Encode(v); err != nil {
			return e.fail(err)
		}
		return 0
	}
	p := safefile.Printable
	text := func(s string) { // line by line: Printable makes a newline a space
		for l := range strings.Lines(strings.TrimSpace(s)) {
			fmt.Fprintf(e.stdout, "  %s\n", p(strings.TrimRight(l, "\r\n")))
		}
	}
	fmt.Fprintf(e.stdout, "#%d %s\n%s · by %s · labels %s · assignees %s\n%s\n", v.Number, p(v.Title), p(v.State), p(v.Author), logins(v.Labels), logins(v.Assignees), p(v.URL))
	text(v.Body)
	for _, c := range v.Comments {
		fmt.Fprintf(e.stdout, "%s, %s:\n", p(c.Author), p(c.Created))
		text(c.Body)
	}
	return 0
}

// issueCreate opens an issue from stdin: the title, an empty line, the
// description, as a commit message is written.
func (e *env) issueCreate(ctx context.Context, repo string) int {
	in, err := e.readStdin()
	if err != nil {
		return e.fail(err)
	}
	title, rest, _ := strings.Cut(strings.ReplaceAll(string(in), "\r\n", "\n"), "\n")
	gap, body, _ := strings.Cut(rest, "\n")
	if strings.TrimSpace(gap) != "" {
		return e.fail(errors.New("issue create: the title's next line must be empty"))
	}
	n, url, err := prs.CreateIssue(ctx, e.run, repo, title, strings.TrimSpace(body))
	if err != nil {
		return e.fail(err)
	}
	fmt.Fprintf(e.stdout, "opened #%d: %s\n", n, url)
	return 0
}
