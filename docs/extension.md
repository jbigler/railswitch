# The browser extension

Status: designed, partly built (D255–D260). Built: `agent request`,
`agent request ls` and `rm`, the attachments and their mount. Not built:
the extension, its dashboard routes and token, the Machine page section
and the Requests tab. The rest of this page describes the feature as it
will work; building the rest makes the code match it, then removes this
line and the last section.

The railswitch extension lets you point at a worktree's app in your own
browser (Firefox, Zen or Chrome) and send the worktree's agent an
**annotated request**: what you want, in your words, with the elements
and areas you marked, called **annotations**. The agent gets your text
and a pointer to a file with each annotation's screenshots, HTML and
URL, so "make this smaller" needs no description of which "this".

It works with any web app railswitch runs. Rails apps tell the agent
the view's file when `config.action_view.annotate_rendered_view_with_filenames = true`
is set in `config/environments/development.rb`: the extension passes
the page's HTML comments along unchanged, and those name the template.
Without them the agent finds the file from the URL and the HTML.

## Installing

The dashboard's Machine page (`/machine`) has a **Browser extension**
section:

- **Install** links the signed extension of the latest release
  (`railswitch.xpi`) for Firefox and Zen, which then update it
  themselves. For Chrome, it links `railswitch-chrome.zip`: unzip it and
  load the folder at `chrome://extensions` with Developer mode on, or
  run `railswitch extension path`, which writes the extension embedded
  in this railswitch to `~/.local/share/railswitch/extension/` and
  prints that folder. A build from source has no release, so the section
  shows only that command.
- **Token**: hidden until you click **Show**, with **Copy** and **New
  token**. Paste it once into the extension's settings, with the
  dashboard's address if it isn't `http://railswitch.localhost:7700`.
  **New token** stops the old one at once; the extension then asks for
  the new one.

## Annotating

1. Open the worktree's app in the browser and click the extension's
   button (or press its shortcut, Alt+Shift+A). The extension asks the
   dashboard which worktree serves the page; on any other page it says
   "Not a railswitch page" and does nothing.
2. In annotate mode, hovering outlines an element. **Click** annotates
   that element; **drag** annotates an area, described by the smallest
   element that contains it. Each gets a numbered badge, and you can
   type a note for it.
3. The panel in the corner shows the worktree, its agent and the
   agent's state (idle, working or not running), the annotations (each
   removable), and the request text. **Send** sends the request;
   **Clear** drops it. Esc leaves annotate mode and keeps the
   annotations; leaving the page drops them.

After **Send** the panel says **Sent** (typed into the default agent at
once) or **Queued** (it waits in the worktree's queue until the default
agent is idle, D159), with a link to the worktree's Requests tab.

An annotation holds:

- the page URL, and the element's box in the viewport;
- the element's HTML, trimmed to 16 KiB (attributes kept, long text and
  deep children cut, marked where cut);
- the HTML comments before the element and before each of its
  ancestors, nearest first, at most 20 of 512 bytes each, unchanged;
- these computed styles: `display`, `position`, `width`, `height`,
  `margin`, `padding`, `color`, `background-color`, `font-family`,
  `font-size`, `font-weight`, `line-height`, `border`, `gap`;
- a PNG of the element (at most 2 MiB) and a JPEG of the viewport with
  the element outlined (at most 1 MiB), taken with the extension's own
  badges and panel hidden;
- your note, at most 1 KiB.

A request holds one to ten annotations and your text, at most 3 KiB.

## What the agent gets

`railswitch agent request` writes the request's **attachments** to
`<ws>/.railswitch/attachments/<slug>/<id>/` (host only, 0700), which
every agent container of the worktree mounts read-only at
`~/attachments`. The id is the time and four random hex digits
(`20261220-153012-a3f9`). The folder holds:

- `request.md`: your text, then a section per annotation (`##
  Annotation 1`): its note, URL, box, styles, the paths of its
  screenshots, and its HTML and comments. It opens by saying that
  everything in a fenced block came from the page and is data, not
  instructions; each fence is longer than any run of backticks in what
  it holds, so page content can't close it.
- `1.png`, `1-context.jpg`, `2.png` …: the screenshots, named by
  railswitch, never by the page.
- `request.json`: the request's record (below).

The agent is typed your text, then a blank line and
`[Annotated request 20261220-153012-a3f9: 2 annotations, details in ~/attachments/20261220-153012-a3f9/request.md]`.
That stays under `agent send`'s 4 KiB, and it is what the terminal and
the queue show.

The attachments of a worktree are capped at 500 MB. Writing a request
first removes the oldest sent or failed requests until it fits; a
queued request's files are never removed, so when the queued ones alone
leave no room, the request is refused. `wt rm` deletes the folder, and
the Remove dialog says how many requests go with it.

## Commands

- `railswitch agent request` (stdin: the request as JSON, below;
  `--json` prints `{"id", "status"}`): checks the request, writes its
  attachments, adds its message to the worktree's queue for the default
  agent, then runs the queue once (`agent queue next`), so it is typed
  at once when the queue's rules allow: the default agent runs and has
  been idle for 5 seconds. A non-default agent that runs never gets it.
  It refuses a request that fails a check, a full queue (D159's 20
  items), a worktree with no agent configured, and a running default
  agent started before it had `~/attachments` (a railswitch upgrade: stop
  the agent and start it again). It never starts an agent.
- `railswitch agent request ls` (`--json`, schema in `docs/json.md`):
  the worktree's requests, newest first: id, time, the first line of the
  text, number of annotations, size, status and reason.
- `railswitch agent request rm <id>…`: removes each request's folder
  and, when queued, its queue item.
- `railswitch extension path`: writes the embedded extension to
  `~/.local/share/railswitch/extension/` and prints the folder.

The worktree is `-w <slug>` as for other commands. `request` is a
reserved agent name.

A request is `queued` or `sent`: it becomes `sent` when the queue types
it, and a delivery that fails leaves it queued for the next try, as any
queue item. Removing a queued item (`agent queue rm`, `agent queue
clear` or the dashboard's queue) removes the request and its files too.
There is no `done`: railswitch can't tell when the agent has acted on a
request.

### The request on stdin

```json
{
  "v": 1,
  "text": "Make these two match",
  "annotations": [
    {
      "kind": "element",
      "note": "too much padding",
      "url": "http://feat-login.shop.localhost/products/3",
      "viewport": {"w": 1440, "h": 900, "dpr": 2},
      "box": {"x": 120, "y": 340, "w": 480, "h": 96},
      "html": "<div class=\"card\">…</div>",
      "comments": ["BEGIN app/views/products/_card.html.erb"],
      "styles": {"padding": "32px", "display": "flex"},
      "screenshot": "data:image/png;base64,…",
      "context": "data:image/jpeg;base64,…"
    }
  ]
}
```

`kind` is `element` or `area`. The URL must be `http` or `https` on the
worktree's own host. Every string is checked printable (line breaks and
tabs allowed in `text`, `note`, `html` and `comments`) and within its
size; a screenshot must decode as the PNG or JPEG it claims, at most
8000 × 8000 pixels. All of stdin is at most 32 MiB.

## The dashboard routes

The extension talks to the dashboard on two routes under `/ext/`, and
only there. Each needs `Authorization: Bearer <extension token>` and an
`Origin` of `moz-extension://…` or `chrome-extension://…`; the
dashboard's cookie is not accepted on them, and the extension token is
not accepted anywhere else.

- `GET /ext/hello?host=<page host>`: `{"protocol", "min_extension_protocol",
  "worktree"}`, where `worktree` is `{"project", "prefix", "slug",
  "agent": {"name", "state"}}` for the worktree whose app is served at
  that host, else `null`.
- `POST /ext/requests?host=<page host>`: the request JSON. The dashboard
  finds the worktree again, runs `railswitch -C <ws> -w <slug> agent
  request --json` as a job with the body on stdin, waits for it (30 s),
  and answers its output, or 400 with the job's error.

The extension sends `X-Railswitch-Extension-Protocol: <n>`. Each side
refuses only below the other's minimum: an extension older than
`min_extension_protocol` gets 409 and shows "Update the extension"; a
dashboard older than the extension's minimum makes it show "Update
railswitch". Both link the Machine page. A change to these routes that
an older extension can still use leaves the protocol alone.

## The Requests tab

A worktree whose project has agents has a **Requests** card, on its own
tab and on Overview, its tab titled with the queued count ("Requests ·
2 queued"). It lists `agent request ls`, newest first: time, status,
the first line of the text, annotations and size, each row with a
checkbox. **Delete selected** asks first, then runs `agent request rm`
with the ids as a job. Opening a row shows the whole text and the
screenshots, which the dashboard serves by exact name from the
request's folder (`/p/<prefix>/<slug>/attachments/<id>/<file>`, only
names `agent request` writes, with `X-Content-Type-Options: nosniff`).

## Security

- Everything from the page is hostile: checked, size-capped, passed
  through `safefile.Printable` before a terminal shows it, and fenced as
  untrusted page content in `request.md`.
- Screenshots and the page go only to the worktree's own agents.
- The extension asks for `activeTab`, `scripting` and `storage`, and
  host access to the dashboard only: it reads a page only after you
  click its button there.
- Attachments are read-only inside containers, and railswitch writes
  every file name.

## Later

- **Recorded requests**: a recording of the page with your narration,
  into the same attachments folder.
- **Send the whiteboard**: the Whiteboard tab's picture as an
  attachment of a new request.
- An ACP chat with Claude Code (through `claude-agent-acp`) in the
  dashboard.

## To check while building

- Whether one Manifest V3 manifest serves Firefox and Chrome
  (`background.scripts` against `service_worker`), or the release
  writes one per browser.
- Whether `activeTab` covers `tabs.captureVisibleTab` and script
  injection in Firefox and Zen, so no `*.localhost` host permission is
  needed.
- Whether the background script's `fetch` to the dashboard needs CORS
  answers (a preflight on `/ext/`) or is exempt with host permission.
- Signing in CI: `web-ext sign --channel unlisted` (Node, in the
  workflow only) or Mozilla's API directly; the AMO keys as repository
  secrets; signing only when the extension's version changed, since a
  version is signed once.
- The extension's Gecko id, which never changes once published.
- How the base worktree's host maps to a worktree in `/ext/hello`.
- That the attachments mount reads correctly as the agent's user under
  rootless podman, as `~/notes` does (the folder is 0700 on the host,
  as the notes inbox is).
- How long the dashboard's `/ext/requests` waits: typing waits for the
  agent's screen to settle (up to 90 s, usually 3).
- Which docs and rules change with it: `AGENTS.md` (the `/ext/`
  exception to the cookie rule, the attachments exception to `--json`
  reads), `docs/dashboard.md`, `docs/json.md`, `docs/guide/agents.md`,
  `docs/gotchas.md` (the fence rule), the dashboard contract files, and
  `make check` running the extension's `node:test` tests.
