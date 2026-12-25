# The orchestrator

The **orchestrator** is an agent you type to on a project's page to hand
out work: "the footer's broken on mobile, fix it in its own worktree",
"make a worktree for PR 322 and run our PR review skill", "tell
feat-login to use option B", "file an issue for that instead". It finds
or proposes the worktree and writes the first prompt; the worktree's own
agent does the work.

It changes nothing itself. It makes **proposals**, and each one runs only
when you approve it.

## Using it

A project's **Orchestrator** page is linked in the header beside
Worktrees:

```
RailSwitch  [shop]  Worktrees  Orchestrator ·2  Branches  Images  …
┌──────────────────────────────────┬─────────────────────────────┐
│ > the footer's broken on mobile, │ Waiting for you (2)         │
│   fix it in its own worktree     │ ┌─────────────────────────┐ │
│                                  │ │ New worktree            │ │
│ I've proposed a new worktree,    │ │ fix-footer-mobile       │ │
│ fix-footer-mobile, from main.    │ │ [ Start ]  [ Cancel ]   │ │
│                                  │ └─────────────────────────┘ │
│ > _                              │ Done                        │
│                                  │  ✓ issue-12 started 14:02   │
└──────────────────────────────────┴─────────────────────────────┘
```

- **Left:** the agent's own terminal, as on a worktree's Agent tab
  (D149, D205). A chat over ACP can replace it later; the tools, the
  proposals and the cards don't depend on which it is.
- **Right:** a card per waiting proposal, then the recent ones with what
  came of them, each linking to its worktree or issue.
- **`·2`** in the header, on every page, counts the waiting proposals.
  There is no browser notification, as you have just asked for them, except
  for those made during a [follow-up](#follow-ups).

Opening the page starts the orchestrator when it isn't running; nothing
runs before that. It keeps running when you leave the page, until **Stop**
(or `railswitch orchestrator stop`); **Reopen** in the terminal starts it
again. Each start is a new conversation: it
looks up the state it needs, and an old conversation would mostly hold
what is no longer true. `up` never starts it, and stopping a worktree
never stops it.

It acts when you type to it, and when a request you marked **Follow up** is
done or stuck, or the checks of a pull request you marked fail
([Follow-ups](#follow-ups)). It doesn't watch
the worktrees, or go on by itself when any other one finishes.

## Proposals

| Kind | The card shows | When you approve it |
|---|---|---|
| New worktree | What it starts from, its branch, the first prompt | railswitch adds the worktree, brings it up, starts its agent and types the prompt |
| Work for a worktree | The worktree, its agent's last message, the text | The agent gets the text now or when it is idle (below) |
| New issue | Title and description | railswitch opens it on GitHub with your own `gh` login |

A new worktree starts from an issue, a PR, an existing branch or a new
branch from the base branch, as `wt add` does.

**How it splits work** (D325). A piece that stands alone, on a branch from the
base branch or with its own app or database, gets a worktree. What builds on
itself stays in one, whose agent can run subagents side by side. Several pull
requests can be one worktree: a stack (`gh stack`) belongs to the worktree that
holds it, and so does work on any of its pull requests and what goes on top.
Say how you want it split and it does that.

**The orchestrator doesn't wait for your click.** "Start issues 12, 14
and 15" gives three cards at once, and you can go on typing. It isn't
told when you click; it looks at the proposals when you next ask. To
change one, edit the card's branch name or text before you approve it, or
tell the orchestrator, which replaces it with a new one.

**You approve what you saw.** The card shows the whole text, never a
shortened one, and approving sends the hash of what the card showed, so a
proposal replaced meanwhile is refused rather than run unseen (as notes
are accepted, D199). A card that waits for you keeps its text and its
place until you click it, whatever happens to its proposal or the others
meanwhile, and text with invisible characters is never proposed at all
(D290).

**railswitch checks again when you approve**, however old the card is. If
the branch has a worktree by now, the PR is closed, the worktree is gone,
or the agent has moved on from the question being answered, the card
stays, with the reason. Proposals never expire: they wait until you
approve or cancel them or the orchestrator replaces them.

**Approve several at once** and they start side by side. A new worktree
takes two steps (a step cut short, by a stopped job or a restart, says so
on the card and waits for **Try again**, so no prompt is typed twice and no
issue opened twice unseen):

1. **Add it:** the branch, the checkout, its place in the project. One at
   a time, in the order you clicked, as a job of the project that doesn't
   wait for the worktrees' own jobs (D289); it is short, and the card
   shows "Waiting its turn" until then.
2. **Start it:** its containers, its agent, the prompt. This can take
   minutes, and is a job of the new worktree alone, so it holds up
   neither the next card nor any other worktree.

**A request that needs you has a card too** (D307), beside the proposals:
what the worktree's agent asked, a button for each answer it suggests, a box
for your own, **Mark done** and **Cancel**, as on its Requests tab.
railswitch draws these, so they show when the orchestrator is off. It can't
answer or close one itself.

Several apps starting together use the memory and CPU of that many
starts, as when you start them yourself. A proposal that fails keeps its
card, with the reason and **Try again**, which goes on from the step that
failed.

Two warnings can show on a card. Neither needs another click:

- **From a fork.** The PR's code is a stranger's, and starting the
  worktree runs it. The containers and the firewall still apply.
- **Not the PR's latest.** The branch exists on this machine and isn't at
  the PR's head, so the agent would start from older code.

### Work for an existing worktree

- **Its agent isn't running:** the text becomes a request of the worktree
  (`docs/requests.md`), which brings the worktree up, starts the agent and
  types the text.
- **It is running:** the request goes when the agent is free and those
  before it are done.
- **It needs something from you:** its open request needs you or ended
  without a report (`docs/requests.md`), or its last message asks you
  something. The proposal can then be the **answer**. The card shows what
  the agent asked with the answer under it, and
  approving types it at once, ahead of the requests that wait, which
  can't go before it is answered. A permission prompt or a menu still
  needs you in the agent's terminal.

### Prompts

The orchestrator writes plain sentences and never a `/` command. A
mistyped command is only an error in the new agent ("Unknown command"),
which then does nothing. "Review pull request #322 with this repo's PR
review skill (the user called it `pr-reveiw`)" lets the worktree's agent
pick the skill from the ones it can see.

The agent gets the text exactly as you approved it, so a card you edit to
start with `/` runs as a command. That is the only way to run a skill
marked `disable-model-invocation: true`, which an agent can't see or
start. A request that starts with `/` gets no pull request line
before it (D213), since a command must come first.

## What it can see and do

It reads, through railswitch:

- the worktrees: state, branch, pull request, how much has changed;
- each agent's state, last message and screen;
- the requests of each worktree, with their agents' summaries and suggested
  answers, and those you sent it;
- open issues and PRs with their text;
- each worktree's stack: its branches, and their pull requests' checks and
  reviews;
- the project's notes, read-only at `~/notes`.

It has no checkout of the project, and can't ask for files, diffs, logs or
secrets. An agent's screen can still show code.

It can't stop, restart or remove a worktree, merge a PR, answer a
permission prompt, or change settings, secrets or the firewall. There are
no tools for these, so no proposal can ask for them.

## Its container

One per project, `<prefix>-orchestrator-agent-<name>`, from the image and
login of the agent that runs it, under the rules every agent container has
(D34): no new privileges, no capabilities, memory and process limits. The
image is the base worktree's. It differs from a worktree agent's in what
it lacks:

- **No checkout, no `.git`, no GitHub token.** Its mounts are its home,
  `~/notes`, `~/attachments` (read-only), the socket, and the scripts of railswitch and its package. A package's volumes that the project's agents share (Claude's
  plugin cache) aren't among them: a worktree's agent can write there.
- **None of the project's settings but its own agent's**
  `[agents.<name>] env`, less any value with a placeholder: those describe
  a worktree, and `{env.DATABASE_URL}` holds a password. Of the project's
  secrets it gets only its package's login.
- **A network of its own**, `<prefix>-orchestrator-dev`, that nothing else
  joins, so it reaches neither Traefik nor any worktree's app: the firewall
  always lets a container reach its own networks.
- **Only the hosts its package lists for it**, its AI provider's, always
  enforced. It can't download a skill from GitHub: paste it, or copy it
  into the config folder.

It runs in a container and not on the host because the page shows its
terminal, and Claude Code runs what you type after `!` as a shell command
even with every tool off. On the host that would be a host shell in the
browser, which D149 rules out.

`railswitch panic` covers it like any other container, and `project rm`
removes it with its socket. A lint refuses a unit that breaks the rules
above (`orchestrator-alone`).

It is rendered as the only service of a worktree that doesn't exist, named
`orchestrator` (D288), so no worktree can take that name. A project with a
worktree already called that keeps it, and has no orchestrator until it is
removed.

### The socket

The container reaches railswitch over one Unix socket and nothing else.
`railswitch-orchestrator-<prefix>.socket`, a systemd user unit, listens at
`$XDG_RUNTIME_DIR/railswitch/<prefix>/mcp.sock` (0600, its folder 0700),
and the folder is mounted read-only in this container alone. It starts and
stops with the container. Each
connection starts `railswitch orchestrator mcp`, which speaks MCP, one
JSON message a line, on its stdin and stdout. In the container,
`/usr/local/bin/railswitch-mcp` joins stdin and stdout to the socket, so
any agent that can run an MCP server as a command can use it.

systemd listens rather than the dashboard, so a dashboard that restarts
(it does whenever the binary changes) doesn't cut the orchestrator off:
Claude Code doesn't reconnect such a server by itself: every call then
fails with "Connection closed", until `/mcp`, **Reconnect** or a new
start. The page says so when nothing in the container is connected. A
change to its `settings.json` doesn't end the connection.

Tools that read: `overview`, `agent_screen`, `issues`, `issue`,
`pull_requests`, `pull_request`, `stacks`, `requests`, `request`, `proposals`. Each returns
what the matching `railswitch --json` command prints. Tools that write
only proposals: `propose_worktree`, `propose_work`, `propose_issue` (each
can name the waiting proposal it replaces, and the first two the request
they come from) and `withdraw_proposal`.

Only the orchestrator can use these. A Claude you run on the host can't,
for now.

### Which agent runs it

An agent package says it can be the orchestrator, and which hosts it
needs then:

```toml
[orchestrator]
allow = ["api.anthropic.com", "claude.ai", "platform.claude.com", "meta:anthropic"]
```

railswitch sets `RAILSWITCH_ORCHESTRATOR=1` in that container, and the
package's entrypoint does the rest: it registers `railswitch-mcp` as the
only MCP server, and turns off what the orchestrator shouldn't have.
`claude@1` starts Claude Code with the `Skill`, `Read`, `Write` and `Edit`
tools only, in its `default` permission mode, which has to be asked for:
Claude Code's own default is `auto`, where a check on Anthropic's side
decides instead of you. railswitch's tools run without asking, since they
only read or propose, and so does reading `~/notes` and `~/attachments`.
It asks before it writes a file. It has no shell tool.

`claude@1` is the only built-in package with `[orchestrator]`. Another
agent works if it can use MCP servers. With several, railswitch takes the
one `project.toml` marks `[agents.<name>] orchestrator = true`, else the
project's default agent (D140) when it can do it, else the only one that
can. A project with none has no Orchestrator page.

## Its config

The **orchestrator config** is one for all your projects: the skills,
instructions, hooks and settings you want it to have, and nothing from
the repo or from the worktree agent config (`docs/agent-config.md`).

It lives in `~/.config/railswitch/orchestrator/<agent package>/`, laid out
as in the agent's home (`.claude/skills/<name>/SKILL.md`,
`.claude/CLAUDE.md`, `.claude/settings.json`), so you can edit it by hand.
The Machine page shows the folder and the skills found in it. An empty
folder is fine: railswitch's own instructions (what the tools do, plain
prompts, hand anything that needs code to a worktree) come with the
package.

Each time it starts, a project's orchestrator takes what changed in the
folder since its last start, item by item: a skill, a file, or a key of its
settings (D297). What you changed inside it stays. Copy files there, don't
link them: a link names nothing inside the container, and a start warns
about each. It warns too about what the agent's package doesn't list as
config (`[config] paths`), which isn't taken; a `README` or `.git` beside
it is left alone.

You can also change it from inside: pick a theme or a model, or type
"make a skill that sorts new issues". It asks before it writes each file,
and the change stays in this project's orchestrator until you save it.
The page then says how many config changes are unsaved, and
**Orchestrator config…** lists them, with **Save for all projects** and
**Discard**. Saving follows the rules of the worktree agent config: a list
of what was added, changed or removed, a tick for each, and only the ticked
ones saved, as they were listed. They go into the folder; the rest of it
stays as it is, but a JSON file that is saved to has its keys sorted. Other
projects' orchestrators take them when they next start. **Discard** puts
this one back to the saved config at its next start (press **Stop**, then
**Reopen**), and keeps what that replaced in `~/.railswitch-default-backup`
in its home.

Plugins aren't part of it for now. Copy the skill you want out of one.

## Send to orchestrator

The browser extension (`docs/extension.md`) has a **Send to** choice when
the project has an orchestrator: the page's worktree, which it always
starts on, or the orchestrator. It is for what has nothing to do with the
branch on screen. Annotated and recorded requests both go there.

- **It gets the request** as a worktree's agent does: the files are in its
  own folder, which it reads at `~/attachments`, and your text and the line
  that names them are typed when it is free (D300). Sending one doesn't
  start it: a request waits until you open its page. One started before
  railswitch had this must be stopped once first; the extension says so.
- **It names the request** in the proposals it makes from it, one or
  several. The card says that the request goes along.
- **When you approve one**, that worktree gets the request's files, and its
  agent the approved text with the line that names them; from then on it is
  one of that worktree's requests. The orchestrator keeps the files while
  another open proposal names them, then they are gone from its folder
  (D298). A request removed meanwhile fails the approval, with the reason.
- **Its page lists** the requests sent to it, under the cards, as a
  worktree's Requests tab does. An issue can't take one along.

In a terminal, `-w orchestrator` names it for the commands about
requests: `railswitch -w orchestrator agent request ls`.

## Follow-ups

A request marked **Follow up** wakes the orchestrator when it finishes or
gets stuck, so that it can propose what comes next: "start issue 12, and
when it's done, propose a worktree that reviews it". Without the mark
nothing does: the dashboard already shows you what became of a request.

The orchestrator doesn't watch anything. The dashboard does, on the timer it
already has, and that costs no tokens. While no marked request changes, the
orchestrator is typed nothing.

### Marking one

- **On a proposal:** the cards for a new worktree and for work have a
  **Follow up** tick. The orchestrator can set it when you asked for a next
  step, and you can change it before you approve. An answer has none: it
  belongs to a request that has its own.
- **On a request:** the Requests tab has the tick in **New request**, and on
  the open and the waiting ones. **Send again** keeps it.
- **On a worktree's pull request:** the Requests tab has **Follow up on failed
  checks** (D326). It is for the pull request of the branch the worktree is on
  and every other in its stack (at most 50), also those opened later, and stays
  until you clear it.

In a terminal: `agent request add --follow-up`, `agent request follow-up
<id> on|off` and `agent request follow-up checks on|off`.

The request shows "follow up" until the orchestrator was told that it is
done, then when it was told.

### What wakes it

| A marked request | Follow-up |
|---|---|
| is `done`, by the agent's report or by **Mark done** | yes, and the mark is used up |
| `needs you`, or `no report` | yes, once each time; the mark stays |
| is `cancelled`, or removed with its worktree | no, and the mark is gone |

A question answered before the follow-up goes is left out of it.

A marked pull request, open or a draft, wakes it when one of its checks fails:
once per commit, so a re-run that fails again doesn't, and the mark stays. It
is left out while the worktree's agent works, which may be on the fix, and when
the checks no longer fail. It goes at the first failed check, so others may
still run.

The dashboard learns of it as it reads the pull requests (D235): every 5
minutes, or every minute while checks run. For a marked one it does so with no
page open too, as long as the orchestrator runs.

### How it goes

A follow-up is a request to the orchestrator, delivered as those you send
it are: when it is free, after the ones you sent. There is at most one at a
time. Its text is written when it goes, so all that changed until then is in
that one. It waits:

- for one minute after the first change, so that agents that finish
  together make one follow-up;
- until 10 minutes after the last follow-up;
- while a proposal waits for you: more cards would pile up unread;
- while the orchestrator asks you something;
- until nobody has typed in its terminal for two minutes, so that it doesn't
  land in your sentence. Turning the wheel in it or opening the page counts
  as typing; a resize doesn't;
- while its requests are paused. **Pause** on its page is the switch that
  turns follow-ups off.

A sentence left half typed for longer isn't sent with it: railswitch first
presses the key with which the agent puts it aside (`stash` in its package,
D324), and the agent brings it back afterwards. An agent whose package names
no such key gets the follow-up after your words.

It never starts the orchestrator. While that is off, the changes wait until
you open its page. The page says that a follow-up waits, and for what.

### What it is told

```
[Follow-up from railswitch: request 20261224-101502-a3f9 of cart-drawer is done; request 20261224-094410-77c2 of search needs the user. Read these with the request tool, then propose what comes next, or say in one line that nothing is needed.]
```

Only railswitch's own words, the worktrees' names, the requests' ids and pull
requests' numbers: no summary, no text of an agent, no check's name. It names at
most 20 requests and pull requests; the rest go in the next one. Failed checks
read `checks failed on pull request #323 of search`, and the orchestrator looks
the pull request up with the `pull_request` tool, which has no logs: the
worktree's agent reads those.

The `request` tool gives one request of one worktree: its text, state,
summary and suggested answers. The `requests` tool gives the whole list,
which can hold 100 finished ones with their texts.

Its proposals wait for your click like any others. As you may not be on the
page, the ones it makes during a follow-up send a browser notification: one
per follow-up, which opens the Orchestrator page.

### What it costs

One turn per follow-up, at most six an hour, and none while cards wait for
you. A turn reads the whole conversation again, so a long one costs more:
**Stop** and **Reopen** starts a new one. A smaller model is set in the
orchestrator config, for everything it does.

## Worktree agents

Three changes make "waiting for you" more reliable, for the orchestrator
and for the requests that wait (D283, D299):

- railswitch's instructions tell each agent to end its message with a
  direct question when it needs something from you. An agent is taken to
  be waiting when its last message ends in `?` (D58).
- Claude's status hook doesn't report `done` while subagents or a
  workflow still run. It reports `working` until they finish, when Claude
  goes on by itself. Nothing else counts. A background shell doesn't: a
  dev server never ends, and would hold the next request for good.
- A turn that an API error ended asks "Go on?" (D299), so it waits for you
  instead of looking idle a minute later.

An agent can still stop to ask without a `?`. For a request that is no
matter: the next one goes only after the agent reported this one `done`
(`docs/requests.md`).

## Commands

- `railswitch wt add --agent --prompt <branch|PR|new branch>`: adds the
  worktree, brings it up and starts its agent on the prompt on stdin (at
  most 4096 bytes, checked as `agent send` checks it). With `--issue <n>`,
  `--prompt` replaces the usual issue prompt.
- `railswitch issue show <n>` and `railswitch issue create`: an issue with
  its text, and a new one from stdin (the title, an empty line, the
  description).
- `railswitch orchestrator [stop]`: joins it in this terminal, starting it
  when needed (the first start builds its image when the base worktree
  hasn't); stops it, and ends its conversation.
- `railswitch orchestrator config changes`: its unsaved config changes,
  with their hash; `config save [--item <item>]… [--hash <hash>]` saves
  them, or only those named, for all projects; `config discard` has it go
  back to the saved config at its next start.
- `railswitch orchestrator config ls`: the saved configs on this machine,
  with the skills in each. It needs no project.
- `railswitch proposal ls` and `proposal show <id>`: the proposals, and
  one in full with its hash.
- `railswitch proposal approve <id> --hash <hash>`: approves it, or one
  whose step failed, to try again; with `--edit`, changed first as the JSON
  on stdin says. `proposal cancel <id>` drops it.
- `railswitch proposal run <id>`: does an approved proposal's next step.
  The dashboard runs it: for a new worktree, once as a job of the project
  to add it, then as a job of the new worktree to start it. A dashboard
  that restarts in between goes on from there.

Every read takes `--json`. Proposals are kept in
`<workspace>/.railswitch/proposals/` (0700, files 0600, `schema = 1`), which
no container mounts: at most 20 waiting, and the last 20 that ended.

## Security

- **The orchestrator reads what strangers write**: issues, PRs, agents'
  screens, and the pages in requests you send it. It must be expected to be tricked by one. What that can do is
  bounded by the container and by your click, not by how its agent is
  configured: it can put a misleading card in front of you, and change
  its own setup in this project.
- **What comes over the socket is hostile:** capped in size, checked as
  the matching command checks it, refused with invisible characters
  (D290), escaped on the page and passed through `safefile.Printable`
  before a terminal shows it.
- **A follow-up carries no agent's text**, only names, ids and
  numbers. The orchestrator still reads the agent's summary when it looks the
  request up, now without you there, so a tricked agent can get a bad card
  made. It runs only when you approve it, and each round of proposal, work
  and follow-up needs your click, so none goes on by itself.
- **Prompts and issue text travel on stdin**, never in argv.
- **GitHub is railswitch's job**, on the host with your own login. The
  orchestrator never holds a token.
- **Nothing it writes reaches another project** until you save it from a
  list that shows it.

## Later

- A chat over ACP in place of the terminal.
- A new worktree on top of another worktree's branch, outside its stack.
- The tools for an agent you run on the host.
- Its own config in one project.
- A line of your own with **Follow up** ("then propose a review"), for the
  orchestrator that has a new conversation by then.
- The **Follow up** tick in the browser extension.
- Follow-ups on a pull request's new review comments.
- The orchestrator marking a pull request itself.

## Not checked yet

- The socket on a host with SELinux, which may refuse a container's
  connection to a host socket. Shown to work without it on 2026-12-23
  (podman 6.2.1): a container with no network, no capabilities, a
  read-only root and the agents' `keep-id` mapping reached a
  systemd-activated 0600 socket through a read-only mount of its folder,
  on two connections in a row.
- Whether a cloud session or a background MCP task wakes Claude when it
  ends, as subagents and workflows do (seen in 2.1.356). Until one is seen
  to, a turn that ends with only those running is `done`.
- How long adding a worktree takes on a large repo, since the next card
  waits for it. (Adding one while two others start loses no unit: seen on
  2026-12-23 with real git and rendering, but stand-ins for podman and
  systemd.)
- Several worktrees that start together and need the same new image: each
  may build it.
- Follow-ups with a real orchestrator: what one costs in a new conversation
  and in a long one, whether it keeps to the requests it was named, and
  whether one minute, two minutes and 10 minutes are the right lengths.
- A text you stashed yourself before a follow-up came: with an empty input
  box the same key brings it back, so it would go with the follow-up.
