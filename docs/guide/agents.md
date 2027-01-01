# Agents

An agent is an AI coding assistant (Claude Code is built in) running in
its own container beside the app. It sees the worktree and the app's
runtimes, and nothing else of your machine.

## Adding one

A new project gets the built-in default agent unless you untick it. To add
one later:

```bash
railswitch agent add claude                 # the built-in claude@1
railswitch agent add helper --use local:helper@1 --run service
```

That adds `[agents.<name>]` to `project.toml`, declares the secrets its
package needs, ejects its Containerfile so you can change its image, and
renders. It is all or nothing: when a step fails, `project.toml`,
`stack.lock` and the Containerfiles are as they were.
Then set its secret, for Claude a token from `claude setup-token`:

```bash
railswitch secret set claude_token
```

## Running it

```bash
railswitch agent                    # the default agent, in this terminal
railswitch agent omp                # another one, by name
railswitch agent --new-term claude  # in a new terminal window
railswitch agent stop
railswitch agent --no-token         # without the token: it uses the login in its home
```

`--no-token` runs an on-demand agent without the secret that holds its
package's token (for Claude, `claude_token`), so it uses the login kept in
its home instead: at the first run, log in from inside (Claude: `/login`),
and that worktree keeps the login. The token stays set; run without the
flag to use it again.

With several agents, a command without a name (`agent`, `agent update`,
`agent default promote`) uses the default: the one you mark in
`project.toml`, else Claude (the built-in default agent).

```toml
[agents.omp]
use = "local:omp@1"
default = true
```

`railswitch agent` starts the worktree first (`up`), but doesn't
wait for the app to answer on its URL: an app that is still booting, or
unhealthy, never holds up the agent. (It does wait while the worktree's
`[hooks] create` haven't run yet, since they need the app.)

An agent runs **on demand** (a container for as long as you use it, in
one terminal) or as a **service** (below), as its package says unless
`[agents.<name>] run` says otherwise. The built-in `claude@1` runs as a
service, so the dashboard can show its screen and type to it; `up` starts
it once its token is set (`railswitch secret set claude_token`), and
starts the rest of the worktree without it until then. For on demand, set
`[agents.claude] run = "on-demand"`. One agent runs at a time per
worktree. Agents start from the terminal; the dashboard shows when one is
waiting on you: a permission prompt, a question, a finished reply (`N
need input`, which opens a list of them).

```toml
[agents.claude]
use = "claude@1"
run = "on-demand"
```

### A service agent: one session, many terminals

A service agent's container is its environment, ready before you need it:
`up` starts the default agent's container when it runs as a service (and
no agent runs in the worktree). The agent itself runs in a terminal
session inside it (tmux), which `railswitch agent` starts, or joins when it
is already running:

```bash
railswitch agent                     # join the session, or start the agent in one
railswitch agent -- --resume         # start it with arguments (only when no session runs)
railswitch agent --watch             # watch it, without typing into it
railswitch agent screen              # print its screen as it shows now
echo 'run the specs' | railswitch agent send   # type a line into it, then Enter
```

`agent screen` and `agent send` work without a terminal (the dashboard
uses them). `send` takes its text on stdin, at most 4 KiB, with no
control characters but line breaks and tabs; a multi-line text is pasted
as one input. It types only into a running session and never starts one.

To start an agent on something in a new worktree, give `wt add` its
first prompt on stdin (D277). It adds the worktree, brings it up, starts
the default agent in the background and types the prompt, exactly as you
wrote it, so a `/` command works too:

```bash
echo '/pr-review 322' | railswitch wt add --agent --prompt 322   # a PR, a branch or a new branch
railswitch wt add --issue 42 --agent --prompt < prompt.md        # instead of the usual issue prompt
```

The limits are `send`'s, and the agent must run as a service. A prompt
that can't be typed is refused before anything is made.

To line up work for later, send it as a request: the worktree's agent gets
them one at a time, never while it works or waits on you. Sending one starts an agent that is off. Claude
counts as working while its subagents run, and as waiting on you when its
last message ends in `?` (D283).

```bash
railswitch agent request add "then update the changelog"
railswitch agent request add --issue 42   # as wt add --issue --agent words it
railswitch agent request add --follow-up "fix the flaky test"   # then the orchestrator proposes what comes next
railswitch agent request ls               # move, edit and rm change it; pause and resume hold it
```

The agent reports on each one. The next goes only when it says this one is
done; when it needs you, or ends without a report, the worktree moves to
**Needs you** and its **Requests** tab shows what it asks. Click one of the
answers it suggests or type your own. **Mark done** closes a request
yourself, **Cancel** also stops the agent, and **Send again** gives it a
copy. In a terminal: `agent request answer|done|cancel|again <id>`.

The dashboard's **Requests** tab shows the same list, and `pr agent` adds
review threads to it. `docs/requests.md` has the details.

- **Several terminals at once.** Run `railswitch agent` in as many
  terminals as you like: each shows the same agent, live, and each can
  type into it. The window follows whoever typed last.
- **Leaving.** Close the terminal: the agent keeps running, and
  `railswitch agent` joins it again. Every key goes to the agent (there is
  no tmux prefix key). The mouse wheel scrolls back through its output;
  hold Shift to select text.
- **When the agent exits** (`/exit`), its session ends but the container
  stays: the next `railswitch agent` starts a fresh agent at once.
  `railswitch agent stop` stops the container.
- **Changes wait for the session.** A change to the agent's settings or
  image doesn't restart a container whose agent has a session (`up` says
  so); `railswitch agent stop`, then `railswitch agent`, takes it.
- **Scrolling is shared.** Scrolling back puts the agent's pane into
  scroll mode for every terminal; type `q` (or scroll to the bottom) to
  return to the agent.
- **Another agent.** `railswitch agent omp` stops a service agent that has
  no session (saying so) and starts omp; one with a session is never
  stopped for you.
- **Cost.** An agent waiting at its prompt spends no tokens; an idle
  container holds only memory.

A project with its own `agent-base` needs tmux 3.6 or later in it, as the
default has (`railswitch containerfile show agent-base` shows the default's
change). With an older one, an agent started without a terminal, by a request
say, takes dark colours and keeps them when you open it in a light one.
Other projects get it once they accept the agent base update (Review update)
and the agent's container is restarted.

**Updating it.** An agent's image holds the agent's version from when it
was built (Claude Code's own updater is off). To take the latest release,
use **Update to latest** in the agent's `⋯` menu on the dashboard's
worktree page, or:

```bash
railswitch agent update claude
```

It fetches npm's record of Claude Code's current release and downloads
Claude Code again only if the release changed. Everything else in the
image comes from the build cache, so an update with nothing new takes
seconds. Any agent works the same way when its Containerfile downloads
the agent at build time. One that `ADD`s an `https://` URL, such as its
release record, before the download gets the same cached rebuild; any
other is rebuilt without the cache, every step again (D250). If you
edited your own copy of `Containerfile.claude` on the Images page, merge
the `ADD` line from the default to get the faster update. **Run setup again** is different: it
reruns your setup commands, not the agent's install. Every worktree uses that image: each agent started
afterwards runs the new version, and a running one keeps the old version
until you stop it.

Its home, logins and history included, is a folder per worktree
(`.railswitch/agent-home/<worktree>/<agent>`), kept across `down` and
deleted by `wt rm --force`.

### In the browser

**Agent** on a worktree's row of the dashboard, and in its head, opens
the agent in a live terminal in the page (D149), the same session
`railswitch agent` joins, so slash suggestions, `/plugin` and other menus
work as in your terminal. Closing the panel leaves a service agent
running.

### Its token usage over time

When the agent's package counts its session's tokens (claude@1 does),
railswitch keeps a 90-day history per day, worktree and agent:

```bash
railswitch agent usage               # this worktree, the last 14 days
railswitch agent usage --all --days 30   # every worktree of the project
```

The dashboard draws it as a bar chart under the worktree list, shows each
worktree's total in its Agent area, and warns in the banner when a
worktree's agents use far more today than on a usual day. The history is
recorded while the dashboard runs (or whenever you run `overview` or
`agent usage`). Cost shows only when the package reports one.

## Pointing at the page: annotated requests

To show the agent what you mean instead of describing it, use the
railswitch browser extension in your own Firefox, Zen or Chrome:

1. Install it. Until releases carry it, run `railswitch extension path`
   and load the folder it prints: Chrome's **Load unpacked** at
   `chrome://extensions` (Developer mode on), or Firefox/Zen's
   `about:debugging`, **This Firefox**, **Load Temporary Add-on**, its
   `manifest.json`.
2. On the dashboard's Machine page, **Browser extension**, click **Show
   token**, copy it, and paste it into the extension's settings.
3. Open a worktree's app, click the extension's button, choose
   **Annotate** (or press Alt+Shift+A), click elements or drag over
   areas, write what should change, and **Send**.
4. Or choose **Record**: click through the app and say what you want,
   then **Stop** and **Send**. railswitch turns what you said and
   clicked into text and stills on your machine, and the agent gets
   them a minute or so later (`docs/recordings.md`). The first
   recording builds a 1.4 GB transcription image; the Machine page's
   **Prepare recordings** builds it ahead.

The default agent gets your text and a line pointing at
`~/attachments/<id>/request.md`, which holds each annotation's
screenshots, HTML and styles. A busy agent gets it when it is free, as
any request. The worktree's **Requests** tab lists them.
An agent started before railswitch had this needs a restart to see
`~/attachments`. `docs/extension.md` has the details.

## Its sandbox

- **Firewall.** An agent's firewall is always enforce: it reaches only its
  package's hosts (Claude: Anthropic's API, GitHub, npm), the project's
  `agent` list, and the worktree's own containers. It can't change its own
  rules.
- **The rest of the project too.** An agent edits code the app, workers
  and installs run, so a project with agents has them on enforce as well.
  See [The firewall](firewall.md).
- **No host credentials.** No SSH keys, SSH agent or git config file reach
  it (only your git name and email are passed in). For a GitHub
  repository, `project new` declares a `github_token` secret for the
  agents and nvim: `railswitch secret set github_token` gives them git
  over HTTPS. To sign commits, add a signing-only key with `secret add
  --git-signing`.
- **GitHub CLI.** Agents have `gh`, its current release whenever the image is built. A `github_token` (a secret with
  `git_host = "github.com"`) an agent receives reaches it as `GH_TOKEN`
  too, so `gh pr`, `gh stack` and the like work with the token you set
  (not when the agent already gets a `GH_TOKEN` of its own). A project
  made before this gets `gh` once it accepts the agent base update
  (Review update) and, when its `Containerfile.agent-base` is its own
  copy, takes the new default in Settings → Images.
- **Git hooks are guarded.** The worktree's `.git/hooks` are mounted
  read-only, and `railswitch hooks check` (and `doctor`) report hooks or
  git config an agent changed.

## Setting up its home

An agent's home is its own per worktree, so tools it keeps there (`gh`
extensions, agent skills) go in its setup list, in Settings → Agent setup
or `project.toml`:

```toml
[agents.claude]
use = "claude@1"
setup = [
  "gh extension install github/gh-stack --force",
  "gh skill install github/gh-stack --all --scope user --agent claude-code --force",
]
```

The commands run in the agent's container, one per line in its own shell,
before it first starts in a worktree, and again whenever you change one.
Each runs once: a command that succeeded doesn't run again at the next
start, and the first one to fail stops the rest and is reported in the
agent's session with its exit status; the agent starts anyway, and the
next start goes on from the command that failed. A changed command runs
again, so make commands safe to run twice where you can (`--force` above).

What a setup run prints shows in the agent's terminal until the agent
starts over it, and is kept in its home as `~/.railswitch-setup.log`
(the last run only, at most 256 KiB, its end): on the host,
`<workspace>/.railswitch/agent-home/<worktree>/<agent>/.railswitch-setup.log`.
A failed run's last line names it. Print it with:

```sh
railswitch agent setup --log claude
```

To run the whole list again (a tool it installed broke, or you removed
it), clear its markers, then start the agent again:

```sh
railswitch agent setup --again claude         # this worktree
railswitch agent setup --again claude --all   # every worktree
```

It first prints the end of the last run's log, then removes
`~/.railswitch-setup-*` and `~/.railswitch-setup.d` from the agent's home
and nothing else; a running agent keeps running, so stop it
(`railswitch agent stop claude`) and start it again. The dashboard's
Agent card has the same action, **Run claude's setup again**.

They run with no terminal, so nothing can prompt; pass the flags that
answer instead. For `gh skill install` that means a skill name or
`--all` (without either it only lists the repository's skills) and
`--agent claude-code` (without a terminal it installs for GitHub
Copilot). An agent package needs an entrypoint for this. Agents are
yours: templates leave them out.

## Claude's instructions

railswitch's instructions for Claude (the browser, the firewall, git
worktrees) are
refreshed on every start as `~/.claude/railswitch.md`, and
`~/.claude/CLAUDE.md` imports them with one line, `@railswitch.md`.
The rest of `CLAUDE.md` is yours: lines a tool adds there (`rtk init`'s
`@RTK.md`, say) or you write survive restarts. They tell it how a blocked host shows
(a name that doesn't resolve, or a refused connection) and to ask you to
allow the host rather than retry.

## Your config for every worktree's agent

Set an agent up the way you like in one worktree (theme, plugins and
marketplaces, skills, settings), then save it for all your projects:

```bash
railswitch agent default changes claude            # what this worktree has that isn't saved
railswitch agent default promote claude --shared   # save all of it, for all projects
railswitch agent default promote claude --shared --item .claude/skills/pr-review   # or one item of the list
railswitch agent default apply claude              # this worktree takes the saved config
railswitch agent default apply claude --all        # every worktree of this project does
```

For something only one project needs, leave out `--shared`: the project
then has its own config, which starts as a copy of the shared one. From
then on it uses only its own, and gets nothing you save for all projects,
until you drop it:

```bash
railswitch agent default promote claude            # save for this project only
railswitch agent default promote claude --all      # …and every other worktree takes it too
railswitch agent default rm claude                 # back to the config for all projects
```

A config you saved before railswitch had one for all projects is its
project's own. To switch, run `promote --shared` in a worktree of that
project which has all of it (it saves what that worktree's agent has), then
`rm`.

Or in the dashboard: a worktree's Settings tab says how many config changes
are unsaved, and lists them under **Agent config**. Open one to see its
difference, untick what you don't want to share, choose **All projects** or
**This project only**, then **Save**. Tick **Also update this project's other
worktrees** for what they don't get by themselves, such as `CLAUDE.md`.

Only what you changed is saved: the rest of the saved config stays, also
what another worktree saved since this one's agent started. Read the list
first. The agent can write its own setup, and what is marked **runs
commands** runs in every worktree that takes it.

It holds only the files the agent's package lists as its config
(for Claude: `settings.json`, `keybindings.json`, the status line,
`CLAUDE.md`, `CLAUDE.local.md`, `agents/`, `commands/`, `hooks/`, `skills/`,
`output-styles/`, the plugins and marketplaces, and the preferences in
`.claude.json`), never its login, sessions or history. The one for all
projects lives in `~/.config/railswitch/agent-config/<agent package>/`, a
project's own in `.railswitch/agent-default/<agent>/`.

**Skills, subagents and commands are shared as soon as you save them:**
every worktree's agent reads the saved ones, read-only, from the next time
its container starts (`railswitch agent stop`, then start it again). To
change one, ask the agent in any worktree: it works on a copy of its own,
which only that worktree uses until you save it. To take one out for every
worktree, delete it in one and name it: `promote --item
.claude/skills/<name>`. An agent from before this keeps the copies that
differ from the saved ones until you `apply`.

**Plugins too:** install one in any worktree and save it, and every worktree
has it at its agent's next start, also in your other projects. They don't
update themselves. Update one in a worktree, then save:

```bash
claude plugin marketplace update <marketplace>     # also before installing another plugin from it
claude plugin update <plugin>@<marketplace>
```

One you turn off or uninstall in a worktree stays off there. To take it out
for every worktree, uninstall it in one and save its removal by name, as for
a skill, before that agent starts again. The plugins your projects had
before this move by themselves: at `railswitch up`, each worktree's agent
gets its own copy of those it uses. If you saved your config before that, save
it once more: `changes` lists the plugins with their files, which it lacks.

Everything else is a copy. A new worktree's agent starts from it; an
existing one takes it the next time it starts after `apply` (stop a running
one first). Each item it has replaces the home's,
and the replaced ones are kept in `~/.railswitch-default-backup` in the
agent's home; Claude's `.claude.json` is merged instead, keeping each
worktree's own project entries.

## Shared notes

What the project's agents should all know (a command that must be run a
certain way, a gotcha, a convention) goes in the project's notes: one
folder, `notes/` in the workspace, which every agent of every kind (Claude,
your own packages) reads as `~/notes/`, in every worktree. Agents can't
change it: they suggest notes, and you decide what goes in.

- **A note is a Markdown file named for what it says,** words joined by
  underscores: `run_db_prepare_after_a_schema_change.md`. You write them,
  with any editor or by accepting an agent's suggestion.
- **Agents suggest notes in their worktree's inbox** (`~/notes-inbox/`):
  a new note, or the whole new text of an existing one under its name.
  `railswitch notes inbox ls` lists every worktree's suggestions, `notes
  inbox show <worktree> <name>` prints one, `notes inbox accept <worktree>
  <name> --hash <hash> [--as <name>]` moves it into `notes/` (the hash
  `show --json` printed, so an edit since you read it is refused), and
  `notes inbox reject <worktree> <name>` drops it. The dashboard's Notes
  page does the same with a count of what's waiting. One agent can't
  slip instructions to every other agent this way: nothing reaches them
  until you accept it.
- **Every agent starts with the list of notes:** the rule for using them,
  then every note's file name, newest first. Only names: it reads a whole
  note when its name is relevant (or searches them with `grep`), so the
  notes' size never costs context. Claude gets this at every session start and after a
  compaction; a package of your own gets it the way it delivers context
  (see [the package format](../packs.md)).
- **Accepted notes are for everyone at once:** a note is in every agent's
  index at its next start, and any agent can read it right away.
- **They are kept:** `wt rm` and `down` never touch `notes/`; back it up,
  edit it or commit it somewhere as you like.
- **From railswitch:** `railswitch notes ls` lists them, `notes search
  <words>` lists those whose file name or text holds every word, `notes show
  <name>` prints one, `notes write <name> --if-hash <hash>` replaces it
  with stdin (the hash `notes show --json` printed; `--if-hash ""` adds a
  new note), and `notes rm <name> --if-hash <hash>` removes it. A note
  changed since you read it is refused, not overwritten.

Never put secrets, credentials or personal data in a note, and in a
healthcare project no patient data: every agent reads them.

## Handing out work: the orchestrator

The dashboard's **Orchestrator** page has one more agent per project,
which you type to about the project as a whole: "make a worktree for PR 322 and run our PR review skill", "tell
feat-login to use option B", "file an issue for that". It sees the
worktrees, their agents, issues and pull requests, but has no code, no
shell and no GitHub login, and changes nothing itself. It makes
proposals. Each waits on a card beside its terminal until you press
**Start** or **Send**, and you can change its text first. Start several at
once: they are added one after another and start side by side. It works
without the dashboard too:

```bash
railswitch orchestrator        # join it in this terminal, starting it if needed
railswitch orchestrator stop   # and end its conversation
railswitch proposal ls
railswitch proposal show 3                       # all of it, with its hash
railswitch proposal approve 3 --hash <hash>
railswitch proposal run 3                        # what the dashboard does by itself; twice for a new worktree
```

You can also send it a page from your browser: in the extension, pick
**the orchestrator** under **Send to**. What it proposes from that takes
your screenshots or recording along to the worktree's agent.

It acts when you type to it. To have it go on after a piece of work, tick
**Follow up** on a proposal's card or a request: when that request is done or
needs you, the orchestrator is told, and proposes what comes next. **Follow up on
failed checks**, on a worktree's Requests tab, does the same when CI fails on its
pull request or another in its stack. A browser
notification says so. It is told only while it runs and is free, and at most
every 10 minutes; **Pause** on its page holds follow-ups back.

It has its own skills, instructions and settings, one set for all your
projects. Ask it for a skill, or pick a theme in it, then save that from
its page under **Orchestrator config…** (or `railswitch orchestrator config
save`). Or put files in `~/.config/railswitch/orchestrator/claude/`
yourself, laid out as in Claude's home (`.claude/skills/<name>/SKILL.md`).
Every project's orchestrator takes what changed there when it next starts,
and keeps what you changed inside it. With several agents that can do this, mark one
`orchestrator = true` in `project.toml`. The whole story: [The orchestrator](../orchestrator.md).

## Claude's own memory

Claude Code's auto memory is off in railswitch's agents: the project's
shared notes are Claude's memory, so what it learns reaches every agent
rather than one tool's private store. Memory files from earlier runs
(rails-dev-podman's `.container-config/claude-memory/`, a
`~/.claude/projects/*/memory/` folder) can be copied into `notes/`; give
each a name that says what it holds (their own names, like
`feedback_testing.md`, are often too vague for an agent to know when to
read them). Claude's own `MEMORY.md` index file is left out of the list.

```bash
cp /path/to/old-memory/project_setup.md notes/ci_caches_gems_per_ruby_version.md
```

## Your own agent

An agent package is a folder with `agent.toml` (its hosts, mounts, secrets
and environment) and a Containerfile built on the agent base image. Copy
the built-in one (`railswitch pack eject claude@1`) or start from scratch
in `agents/<name>/`; see [the package format](../packs.md).

Agents are each person's own choice: templates never carry them
([Sharing](sharing.md)).

Next: [The editor](editor.md).
