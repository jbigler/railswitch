# railswitch

railswitch runs Rails development environments on rootless podman. This glossary fixes the words the project uses for its own concepts.

## Language

### Dashboard

**Read command**:
A railswitch command that changes nothing and can print its result as one JSON document.
_Avoid_: query, getter

**Action**:
A railswitch command the dashboard starts on the user's behalf that changes something, such as starting a worktree.
_Avoid_: mutation, operation

**Dashboard contract**:
The set of read commands and actions the dashboard depends on, with the exact arguments it passes and the JSON fields it reads from each.
_Avoid_: dashboard API, JSON schema

**Welcome page**:
The dashboard's page at `/` while no project is registered: the machine checks and the two ways to start a first project.
_Avoid_: onboarding, wizard, setup page

**Machine checks**:
`doctor`'s host checks as the dashboard shows them, each failure or warning with its fix.
_Avoid_: health check, diagnostics

**Pushed commit**:
The commit a worktree's branch has on `origin` as the local git last saw it (`refs/remotes/origin/<branch>`), which a push or a fetch moves; the dashboard reads the PRs again when it moves (D252).
_Avoid_: upstream, remote head

**Whiteboard**:
A worktree's one Excalidraw drawing, kept on the host with a dark and a light picture of it, shown by the Virtual Office's glass wall and the worktree page's Whiteboard tab, and deleted with the worktree.
_Avoid_: board (alone), canvas, sketch

### Worktrees

**Services**:
The containers a worktree runs, such as its app, database and agents. The worktree has their combined state: a **running** (`up`), **stopped**, **partial** or **failed** worktree.
_Avoid_: stack, environment, runtime

**On-demand service**:
A tool service (the browser, mail, a tool package) set to `start = "on-demand"`: it keeps its unit, but `up` leaves it stopped until `railswitch start <service>` (D248). Not an **on-demand agent**, which has no unit at all and runs as a transient container.
_Avoid_: manual service, lazy service

**Lock file**:
`stack.lock`, the project's record of the packages it accepted and their exact content. Its filename is fixed, like `project.toml`'s `[stack]` table and a template's `stack.toml`; the packages themselves are never called a stack.
_Avoid_: the stack (for the chosen packages)

### Branches

**Stack**:
A chain of branches, each built on the one below, that gh stack tracks and GitHub shows as one stack of pull requests. "Stack" means only this.
_Avoid_: stack for a worktree's services, branch stack, PR chain

**Could go**:
What Tidy offers to remove: a worktree whose pull request is done or that has sat stopped, an image no worktree uses, a branch whose upstream is gone, whose pull request is done or that is merged into the base branch. The Branches page marks the same branches.
_Avoid_: stale, orphaned, garbage

**Upstream gone**:
A local branch whose remote branch on origin no longer exists, usually because its pull request was merged and GitHub deleted the branch.
_Avoid_: orphan branch, stale branch

**Local counts**:
A branch's committed changes against its base, counted with the local git: files changed, lines added, lines removed, shown as `(3/+200/−54)` after the branch. The base is the branch under it in its stack, else the base branch; when that branch was rewritten under it (it needs a restack), the commit it was stacked on, so the counts are its own commits, what its pull request shows once restacked. They cover commits not pushed yet and branches with no pull request; a pull request's own counts, from GitHub, are its **PR counts**.
_Avoid_: diff size, local diff, change count

### Annotations

**Annotation**:
One element or area of a page that the user marked in their own browser for an agent, together with what the page showed there. It is not one of Rails' view annotations, the template comments that name a view's file.
_Avoid_: pick, selection, highlight

**Annotated request**:
What the user asks an agent to do, written in their own words, together with the annotations it refers to by number (`[Annotation 1]`), delivered to the worktree's agent as one message.
_Avoid_: annotation message, pick message, feedback

**Recorded request**:
What the user asks an agent to do, shown in a recording of the page with their narration, delivered to the worktree's agent as one message.
_Avoid_: recording message, video feedback

**Narration**:
What the user says while recording a recorded request, turned into text for the agent.
_Avoid_: voice-over, audio, commentary

**Action log**:
What the user did during a recording, each with its moment: the clicks, page changes, where scrolling stopped and the form fields they moved to, never what they typed.
_Avoid_: event log, click log, trace

**Timeline**:
A recorded request as the agent reads it: the narration, the action log and the frames, merged in order of time.
_Avoid_: transcript, summary, storyboard

**Snapshot**:
One picture of the recorded tab's page, taken several times a second while recording; the recording's video is made of them.
_Avoid_: screen capture, tab capture

**Frame**:
A still picture taken from a recording at a moment that matters, which the agent can look at.
_Avoid_: screenshot, thumbnail, keyframe

**Side job**:
A dashboard job that runs beside a worktree's other jobs instead of waiting for them, because it guards itself; processing a recording is one.
_Avoid_: background job

**Attachment**:
A file that comes with an annotated or recorded request, such as a screenshot, kept on the host for the worktree's agents to read but never change, and deleted with the worktree.
_Avoid_: upload, handoff, inbox item

### Notes

**Note**:
A Markdown file in the workspace's shared notes, which every agent reads and only the user writes. Its **title** is its file name's words ("Agent queue design" for `agent_queue_design.md`).
_Avoid_: memo, doc, memory

**Suggested note**:
A note an agent proposes from a worktree, which the user accepts into the notes or rejects.
_Avoid_: draft, inbox item
