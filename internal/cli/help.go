package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// synopses are each flag set's command line after "railswitch ", its
// arguments included: --help prints it above the flags. Every name passed
// to e.flags has one (TestEveryFlagSetHasSynopsis).
var synopses = map[string]string{
	"agent":                       "agent [--new-term] [--no-token | --watch] [<name>] [-- <args>...]",
	"agent add":                   "agent add <name> [--use <ref>] [--run on-demand|service]",
	"agent default apply":         "agent default apply [<name>] [--all]",
	"agent default changes":       "agent default changes [<name>] [--shared]",
	"agent default promote":       "agent default promote [<name>] [--shared] [--item <item>]... [--hash <hash>] [--all]",
	"agent default rm":            "agent default rm [<name>]",
	"agent stop":                  "agent stop [<name>]",
	"agent setup":                 "agent setup --again [<name>] [--all] | --log [<name>]  (setup runs again at its next start; the last run's output)",
	"agent screen":                "agent screen [<name>]",
	"agent request":               "agent request [--recording] [--orchestrator]  (the request on stdin: docs/extension.md, docs/recordings.md)",
	"agent request add":           "agent request add [--issue <n>] [--follow-up] [<text>...]  (default: the text on stdin)",
	"agent request again":         "agent request again <id>  (give the agent a copy next)",
	"agent request answer":        "agent request answer <id>  (the answer on stdin)",
	"agent request cancel":        "agent request cancel <id>  (stops the agent; what it changed stays)",
	"agent request done":          "agent request done <id>  (interrupts nothing)",
	"agent request edit":          "agent request edit <id>  (the text on stdin)",
	"agent request follow-up":     "agent request follow-up <id>|checks on|off  (tell the orchestrator when it is done or needs you, or when checks fail on the worktree's PRs)",
	"agent request move":          "agent request move <id> <position>  (1 goes first)",
	"agent request next":          "agent request next  (type the next request into a free agent)",
	"agent request pause":         "agent request pause",
	"agent request resume":        "agent request resume",
	"agent request show":          "agent request show <id>",
	"agent request process":       "agent request process <id>",
	"agent request ls":            "agent request ls",
	"agent request rm":            "agent request rm <id>...",
	"agent send":                  "agent send [<name>]  (the text on stdin)",
	"issue create":                "issue create  (the title, an empty line and the description on stdin)",
	"issue ls":                    "issue ls",
	"issue show":                  "issue show <number>",
	"notes ls":                    "notes ls",
	"notes search":                "notes search <words>",
	"notes show":                  "notes show <name>",
	"notes write":                 "notes write <name> --if-hash <hash>  (the text on stdin)",
	"notes rm":                    "notes rm <name> --if-hash <hash>",
	"notes inbox ls":              "notes inbox ls",
	"notes inbox show":            "notes inbox show <worktree> <name>",
	"notes inbox accept":          "notes inbox accept <worktree> <name> --hash <hash> [--as <name>]",
	"notes inbox reject":          "notes inbox reject <worktree> <name>",
	"whiteboard show":             "whiteboard show  (the worktree's office whiteboard)",
	"office set check":            "office set check <dir>  (a Virtual Office set's folder against the piece list)",
	"office set add":              "office set add <dir>  (check, then install it)",
	"office set ls":               "office set ls",
	"office set use":              "office set use <name>",
	"office set rm":               "office set rm <name>  (an installed set)",
	"office tv":                   "office tv  (the sources the lounge's big screen offers)",
	"office tv jellyfin set":      "office tv jellyfin set [--url <url>] [--playlist <name>] [--user <name>]",
	"office tv jellyfin key":      "office tv jellyfin key  (the Jellyfin API key, on stdin)",
	"office tv jellyfin rm":       "office tv jellyfin rm  (remove the source and its key)",
	"whiteboard write":            "whiteboard write --if-hash <hash>  ({\"scene\", \"png\"} on stdin)",
	"whiteboard rm":               "whiteboard rm --if-hash <hash>",
	"agent update":                "agent update [<name>]",
	"agent usage":                 "agent usage [--days <n>] [--all]",
	"allow-ports":                 "allow-ports",
	"build":                       "build [--force] [--pull]",
	"completion":                  "completion bash|zsh|fish",
	"containerfile eject":         "containerfile eject <name> [--force]",
	"containerfile list":          "containerfile list",
	"containerfile new":           "containerfile new <name>",
	"containerfile show":          "containerfile show <name> [--default]",
	"containerfile write":         "containerfile write <name> --if-hash <hash> [--dry-run] [--restart]  (the file on stdin)",
	"dashboard":                   "dashboard",
	"dashboard colors":            "dashboard colors [set|reset ...]",
	"dashboard colors reset":      "dashboard colors reset [--dark]",
	"dashboard colors set":        "dashboard colors set [--dark] [--base <preset>] [<token>=#rrggbb...]",
	"dashboard serve":             "dashboard serve",
	"db restore":                  "db restore [--from <dir>] [--yes] [<database>|<service>...]",
	"db snapshot restore":         "db snapshot restore [--yes] <name>  (reset the worktree's data to it)",
	"deps":                        "deps -- <command> [<args>...]",
	"doctor":                      "doctor",
	"down":                        "down [--yes]",
	"env":                         "env [<service>]",
	"extension path":              "extension path  (write the browser extension's folder, print it)",
	"exec":                        "exec [--fresh] -- <command> [<args>...]",
	"fw allow":                    "fw allow [--for <duration>] <service> <host|ip>...",
	"fw show":                     "fw show [<service>]",
	"gc":                          "gc [--dry-run] [--volumes] [--yes]",
	"panic":                       "panic",
	"hooks backup":                "hooks backup [<hook>...]",
	"hooks check":                 "hooks check",
	"hooks restore":               "hooks restore [--force]",
	"library add":                 "library add <url> --alias <alias> [--branch <branch>]",
	"library fetch":               "library fetch [<alias>]",
	"library index":               "library index <dir> --library <id> [--serial <n>]",
	"library ls":                  "library ls",
	"library rm":                  "library rm <alias>",
	"library rotate":              "library rotate <dir> --old-key <private-key-file> --new <public-key-file>",
	"library sign":                "library sign <dir> --key <private-key-file>",
	"library trust":               "library trust <alias|dir> --fingerprint <fp> [--rotation | --new-signer]",
	"library verify":              "library verify <dir>",
	"lock":                        "lock [--review | --accept <hash> [--restart]]",
	"logs":                        "logs [-f] [<service>]",
	"machine":                     "machine",
	"machine transcribe":          "machine transcribe",
	"nvim":                        "nvim [--new-term] [<file>[:<line>[:<col>]]]",
	"nvim reset-config":           "nvim reset-config [--yes]",
	"nvim update":                 "nvim update [--restart]",
	"orchestrator":                "orchestrator",
	"orchestrator config changes": "orchestrator config changes",
	"orchestrator config discard": "orchestrator config discard",
	"orchestrator config ls":      "orchestrator config ls",
	"orchestrator config save":    "orchestrator config save [--item <item>]... [--hash <hash>]",
	"orchestrator mcp":            "orchestrator mcp",
	"orchestrator stop":           "orchestrator stop",
	"overview":                    "overview",
	"pack eject":                  "pack eject <ref> [--as <name>]",
	"pack export":                 "pack export <ref> --to <dir>",
	"pack file rm":                "pack file rm <ref> <path> --if-hash <hash>",
	"pack file show":              "pack file show <ref> <path>",
	"pack file write":             "pack file write <ref> <path> --if-hash <hash> [--dry-run] [--restart]  (the file on stdin)",
	"pack import":                 "pack import <dir> [--as <name>] [--accept <sha256>] [--restart]",
	"pack ls":                     "pack ls",
	"pack new":                    "pack new [--option <slot>] <name>",
	"pack show":                   "pack show <ref>",
	"pr ls":                       "pr ls",
	"pr show":                     "pr show [<number>]  (default: the worktree's PR)",
	"proposal approve":            "proposal approve <id> --hash <hash> [--edit]  (the edit, JSON, on stdin)",
	"proposal cancel":             "proposal cancel <id>",
	"proposal ls":                 "proposal ls",
	"proposal run":                "proposal run <id>",
	"proposal show":               "proposal show <id>",
	"pr merge":                    "pr merge [<number>] [--method merge|squash|rebase] [--auto]",
	"pr ready":                    "pr ready [<number>]",
	"pr rerun":                    "pr rerun [<number>]  (the failed jobs of its Actions runs)",
	"pr comment":                  "pr comment [<number>]  (the text on stdin)",
	"pr review":                   "pr review [<number>] --approve|--request-changes|--comment  (the text on stdin)",
	"pr reply":                    "pr reply <thread>  (the text on stdin)",
	"pr resolve":                  "pr resolve <thread>",
	"pr unresolve":                "pr unresolve <thread>",
	"pr agent":                    "pr agent [<number>] [--thread <thread>]...  (default: every unresolved thread)",
	"project detect":              "project detect <repo> [--branch <branch>] [--pack <ref>]",
	"project init":                "project init  (in a clone of the workspace repo)",
	"project ls":                  "project ls",
	"project new":                 "project new <dir> --repo <url> --prefix <prefix> [flags]",
	"project rm":                  "project rm <prefix> [--yes] [--purge]",
	"project show":                "project show",
	"project write":               "project write --if-hash <hash>  (the whole project.toml on stdin)",
	"render":                      "render [--check]",
	"restart":                     "restart [<service>]",
	"secret add":                  "secret add <name> --service <id>... [--env <VAR>] [--machine] [--git-signing]",
	"secret clear":                "secret clear <name>  (removes the value; the declaration stays)",
	"secret edit":                 "secret edit <name> [--env <VAR> | --file] [--service <id>...]",
	"secret ls":                   "secret ls",
	"secret rm":                   "secret rm <name>  (removes the declaration and the value)",
	"secret set":                  "secret set <name> [--restart]  (the value on stdin, or asked for)",
	"settings apply":              "settings apply --if-hash <hash> [--accept-install <review-hash>] [--restart]  (the edit list on stdin)",
	"settings preview":            "settings preview  (the edit list on stdin)",
	"share":                       "share [<worktree>]",
	"signer add":                  "signer add <library> <public-key-file|->",
	"signer ls":                   "signer ls",
	"signer revoke":               "signer revoke <library> <fingerprint>",
	"signer rm":                   "signer rm <library> <fingerprint>",
	"branch ls":                   "branch ls",
	"branch fetch":                "branch fetch  (git fetch --prune origin)",
	"branch rm":                   "branch rm [--force] [--remote] <branch>...",
	"branch pull":                 "branch pull <branch>...  (fast-forward only)",
	"stack ls":                    "stack ls [--no-detail]",
	"stack switch":                "stack switch <branch>",
	"stack checkout":              "stack checkout <pr>  (the PR's whole gh stack, with gh stack checkout)",
	"stats":                       "stats [--all]",
	"status":                      "status",
	"start":                       "start <service>",
	"stop":                        "stop [<service>]",
	"task":                        "task [--new-term] <name> [<args>...] | task ls | task set <name> <command> | task rm <name> | task restore <name>",
	"tidy":                        "tidy [--all] [--days <n>] [--rm [--force] <id>...]",
	"template check":              "template check [--accept <sha256>]",
	"template export":             "template export [--name <name>] [--version <N>] [--description <text>] [--to <dir>]",
	"template import":             "template import <dir> [--accept <sha256>]",
	"template ls":                 "template ls",
	"template show":               "template show <ref>",
	"term":                        "term",
	"unshare":                     "unshare [<worktree>]",
	"up":                          "up",
	"wt add":                      "wt add [--name <name>] [--up | --agent --prompt] <branch|PR number|new branch>  (or --issue <n> for the target)",
	"wt ls":                       "wt ls",
	"wt rename":                   "wt rename [--up] <path|branch|name> <new name>",
	"wt rm":                       "wt rm [--force] <path|branch|name>",
}

// printHelp is a flag set's --help: its command line, then its flags with
// the "--" the docs use (one dash still parses).
func printHelp(w io.Writer, name string, fs *flag.FlagSet) {
	fmt.Fprintf(w, "usage: railswitch %s\n", synopses[name])
	printFlags(w, "flags", fs)
}

// printFlags lists fs's flags under heading, long names with "--".
func printFlags(w io.Writer, heading string, fs *flag.FlagSet) {
	first := true
	fs.VisitAll(func(f *flag.Flag) {
		if first {
			fmt.Fprintf(w, "\n%s:\n", heading)
			first = false
		}
		arg, usage := flag.UnquoteUsage(f)
		dash := "--"
		if len(f.Name) == 1 {
			dash = "-"
		}
		line := "  " + dash + f.Name
		if arg != "" {
			line += " " + arg
		}
		if def := f.DefValue; def != "" && def != "false" && def != "0" && def != "[]" {
			usage += fmt.Sprintf(" (default %q)", def)
		}
		fmt.Fprintf(w, "%s\n      %s\n", line, strings.ReplaceAll(usage, "\n", "\n      "))
	})
}
