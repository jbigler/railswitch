# Requests

Status: parts 1 and 2 are built (see Build order). Part 3, what the
orchestrator adds, is designed, not built yet.

A **request** is a piece of work you hand to a worktree's agent: a page you
annotated, a recording, an issue, review threads on its pull request, or
something you typed. A worktree has one list of them. You fill it, leave,
and come back to see which are done, which need you and which haven't
started. The agent gets them one at a time, and reports on each.

This list replaces the agent queue (D300).

## Using it

A worktree's **Requests** tab, from top to bottom:

```
Requests · needs you                              [ New request ] [ Pause ]
┌─────────────────────────────────────────────────────────────────────────┐
│ Needs you · Greet in a second language                                  │
│ Which second language should greet.py use?                              │
│ [ Spanish, most of our users after English ]                            │
│ [ French, the translations already exist ]                              │
│ [ Your own answer…                                          ] [ Send ]  │
│                                               [ Mark done ] [ Cancel ]  │
└─────────────────────────────────────────────────────────────────────────┘
Waiting
 1  Issue #323: How to implement a sql-tap container     ↑ ↓  Edit  Remove
 2  Recording, 0:48                                      ↑ ↓  Edit  Remove
Finished
 ✓  Fix the footer on phones   "Stacked the columns under 600px"  Send again
```

- **New request** takes a text or an issue number.
- **The open request** is the one the agent has. It shows its state, the
  agent's summary or question, and what you can do about it.
- **Waiting** requests go in this order.
- **Finished** ones are newest first, each with its summary. A recording
  keeps its player and timeline (`docs/recordings.md`).

The tab's title says what matters most: "Requests · needs you" (also for
`no report`), else "Requests · 3 waiting". The Agent tab has one line that
links here.

## States

| State | Meaning | The next request |
|---|---|---|
| `processing` | A recording is being turned into text | goes past it |
| `failed` | That didn't work; **Process again** | goes past it |
| `waiting` | In the list | |
| `in progress` | The agent has it | waits |
| `needs you` | The agent reported that it needs an answer or a decision | waits |
| `no report` | The agent's turn ended without a report | waits |
| `done` | The agent reported it finished, or you marked it done | goes |
| `cancelled` | You cancelled it | goes |

The **open** request is the one that is `in progress`, `needs you` or `no
report`. A worktree has at most one. For work side by side, use more
worktrees: two requests at once would share one checkout, branch, app and
database.

`needs you` and `no report` put the worktree in the dashboard's **Needs
you** group and send a notification. A permission prompt or a question menu
leaves the request `in progress` and shows as it does without one.

## What makes a request

| From | How |
|---|---|
| The browser extension | an annotated or recorded request |
| The Requests tab | **New request**: a text or an issue number |
| A pull request's threads | **Send to agent**, which replaces **Queue for agent** too |
| The orchestrator | work for a worktree that you approved |
| A new worktree | its first prompt (`wt add --agent`, a proposal) |

Typing in the agent's terminal, `agent send` and `agent prompt` make none:
that is chat, and needs no report.

## How one is delivered

The dashboard types the first waiting request into the worktree's default
agent when no request is open, the list isn't paused, and the agent has
been free for 5 seconds. It never interrupts a turn, a permission prompt or
a question. An agent that reports no status (D58) is never typed into.

The agent gets your text and one line:

```
[Request 20261224-101502-a3f9. When it is finished, or you need something from the user, run: railswitch-report 20261224-101502-a3f9 done|needs-you "<summary>". With needs-you, add --suggest "<answer>" for each answer you would suggest, if there is a choice.]
```

The lines for attachments (`docs/extension.md`) and for the pull request's
state (D213) stay. A line that would take the text past 4096 bytes is left
out. A request that starts with `/` is typed exactly as written, since a
command must come first and takes the rest as its arguments. The agent
hears about the report when it is sent back.

**Sending a request starts the agent** when it is off, and brings the
worktree up first when needed, unless you paused the list. Nothing else
starts it. If you stop the agent, or the machine restarts, waiting requests
stay until you start the agent or send another request.

**Every turn belongs to the open request**, whoever typed it. What you type
in the terminal halfway through is part of it, and one report covers both.

## Reports

```
railswitch-report <id> done "<summary>"
railswitch-report <id> needs-you "<what it needs>" [--suggest "<answer>"]…
```

railswitch puts this command in every agent container, so any agent that
can run a shell command can report. The summary is one or two sentences.
With `needs-you`, the agent can suggest up to four answers, the one it
recommends first.

A summary has at most 500 characters and a suggested answer 200: the command
refuses more.

A report takes effect when the turn it was made in ends, once the agent has
been free for 5 seconds. If there were
several, the last one counts. A report for any request but the open one is
ignored.

**Sent back once.** An agent package can send its agent back when a turn
ends without a report, and `claude@1` does, with a `Stop` hook. It is asked
once per turn; if it still doesn't report, the request is `no report`. An
agent whose package can't do this gets `no report` at once. So does a turn
that an API error ended, with the error shown. Nothing is retried by
itself.

An agent isn't sent back while its subagents or a workflow still run
(D283), or when no request is open.

## Answering

When a request needs you, you can:

- click a suggested answer, which sends exactly that text;
- type your own in the box;
- answer in the agent's terminal;
- tell the orchestrator, which proposes the answer for you to approve.

An answer is refused when the agent went on or stopped since it asked. Any
of these makes it `in progress` again, and the agent reports again when
that turn ends.

## What you can do to a request

- **Waiting:** move it, edit its text, or remove it with its files.
- **Mark done** closes the open request, interrupts nothing and lets the
  next one go.
- **Cancel** interrupts the agent if it is working and closes the request.
  Its changes stay in the checkout, and the next request goes. To clean up
  first, press **Pause**, then **Cancel**.
  Its package names the keys (`[session]`, `docs/packs.md`): Escape for
  Claude, then Ctrl+C, since Escape puts a text not answered yet back in
  the input box. No hook runs after Escape, so railswitch looks at the
  agent's screen: one that stays the same for 3 seconds has stopped. An
  agent whose package names no key can't be cancelled while it works.
- **Pause** keeps the next request from going until **Resume**. It doesn't
  interrupt the open one.
- **Send again**, on a `no report` or finished request, closes it if it is
  open and puts a copy first in the list.

Pressing Esc in the terminal stops the agent but not the request. It stays
`in progress`, with no time limit, until you type, mark it done or cancel
it.

If the agent stops while it has a request, that request becomes `no report`
with "the agent stopped". Its next conversation knows nothing of it, and
the checkout may hold half the work, so it isn't sent again by itself.

Changes from several requests pile up on the branch, and nothing waits for
you to look at them. Work you want to review by itself belongs in its own
worktree.

## The orchestrator

- It sees each request's state, summary and suggested answers when you ask
  it something. It can propose an answer, but can't mark a request done.
- Suggestions come from the worktree's agent, which has the context. The
  orchestrator says whose they are, and gives its own view only when you
  ask for it.
- The Orchestrator page shows a card for each request in the project that
  needs you, with the same buttons as the Requests tab, beside the
  proposals. railswitch draws them, so they show when the orchestrator is
  off.
- Nothing wakes it when a request finishes.

Requests sent **to** the orchestrator need no report. It has no shell, and
what comes of them are proposals, which you approve. Its next one goes when
it is free, and one is `done` when its turn ends.

## Commands

- `railswitch agent request` (stdin: an annotated or recorded request, as
  the extension sends it) and `agent request add [--issue <n>] [<text>…]`
  (else the text on stdin).
- `agent request ls`, `agent request show <id>`.
- `agent request edit <id>` (the text on stdin), `move <id> <position>`,
  `rm <id>…`.
- `agent request answer <id>` (the answer on stdin), `done <id>`,
  `cancel <id>`, `again <id>`.
- `agent request pause` and `resume`.
- `agent request next`: delivers the next one when it may go. The dashboard
  runs it.
- `pr agent` always makes a request; its `--queue` is gone, and so is
  `agent queue`. What was queued before the upgrade becomes waiting
  requests, once, in the same order.

## Where they are kept

`<workspace>/.railswitch/requests/<slug>/requests.json` (0700, file 0600,
`schema = 1`) holds the list, its order, each state and whether it is
paused. No container mounts it, so an agent can't read what is waiting or
change it. Attachments stay where they are, read-only at `~/attachments`.

At most 20 wait. Finished ones are kept until you remove them or the
worktree, up to the last 100, and the 500 MB cap on attachments removes the
oldest finished ones first. An open or waiting request is never dropped.

railswitch writes the open request's id to `~/attachments/open.json`, which
containers can read but not change. The command writes the report beside the
agent's status file, as `<agent>.report.json`. The orchestrator, and an
agent that has run since before railswitch had the command, isn't asked for
a report: its request is `done` when it is free, or stops.

## Security

- **A report is written in a container, so it is hostile.** It can only set
  the open request's state, summary and suggested answers. It can't name
  another request, add one or change a text.
- **A false `done` only lets the next request go**, which you lined up for
  this agent anyway. A false status file could do that to the queue
  already.
- Reports are read as status files are: capped in size, no links followed,
  shown through `safefile.Printable` or escaped on the page. A suggested
  answer with invisible characters is refused (D290), so the button shows
  all that a click sends, and it goes only to the agent that wrote it.
- Request texts, answers and edits travel on stdin.

## Build order

Each part works without the ones after it.

1. **One list:** the store, the converted queue, the commands that need no
   report, the tab with its order, **Pause** and **New request**. Until
   part 2, a request is `done` when the agent is free, as the queue judged
   it.
2. **Reports:** `railswitch-report`, sending back, the remaining states,
   answers, suggestions, **Mark done**, **Cancel**, **Send again** and the
   notifications.
3. **The orchestrator:** what it reads, proposed answers and the cards on
   its page.

## To check while building

Seen on 2026-12-24 with Claude Code 2.1.357 in the agent image: a `Stop`
hook sends an agent back in the same turn; the hook is told when it already
did, and Claude Code ends the turn itself after 9 refusals in a row. Haiku
and Sonnet each reported a finished task and one that needed a decision
correctly, and since then suggested answers where there was a choice and none
where there wasn't. Text typed during a turn joins that turn. Still open:

- **Whether a cloud session or a background MCP task wakes Claude** when it
  ends (also open in `docs/orchestrator.md`).
