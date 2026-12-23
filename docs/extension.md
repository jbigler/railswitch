# The browser extension

Status: built (D255–D262); signing not yet run. A release signs the
extension for Firefox and Zen once the repository has the AMO keys
(`AMO_JWT_ISSUER`, `AMO_JWT_SECRET`); until a release carries
`railswitch.xpi`, install it with `railswitch extension path`. The last
section lists what is still to check.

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
  themselves, and `railswitch-chrome.zip` for Chrome (unzip it and load
  the folder at `chrome://extensions` with Developer mode on). Until
  releases carry them, and with a build from source, run
  `railswitch extension path`: it writes the extension embedded in this
  railswitch to `~/.local/share/railswitch/extension/` and prints that
  folder. Chrome loads it with **Load unpacked**; Firefox and Zen with
  `about:debugging`, **This Firefox**, **Load Temporary Add-on**, its
  `manifest.json` (until the browser restarts).
- **Token**: hidden until you click **Show**, with **Copy** and **New
  token**. Paste it once into the extension's settings, with the
  dashboard's address if it isn't `http://railswitch.localhost:7700`.
  **New token** stops the old one at once; the extension then asks for
  the new one.

## Releasing it

The extension has its own version, `version` in
`internal/extension/files/manifest.json`, apart from railswitch's.
Mozilla signs a version once, so any change to the extension's files
raises it (`TestVersionBumped` fails until it does, then `go test
./internal/extension -update` records it). A release (`v*` tag) runs
`tools/extension/release.sh` (D262):

- `railswitch-chrome.zip`: the folder, for Chrome.
- `railswitch.xpi`: signed by Mozilla as **unlisted** (not on the add-on
  store; `web-ext sign --channel unlisted` with the AMO keys from the
  repository's secrets, through the environment). A version the previous
  release already signed is reused from it, not signed again.
- `updates.json`: the extension's version, its `.xpi`'s link and
  sha256. The manifest's `update_url` is
  `https://github.com/jbigler/railswitch/releases/latest/download/updates.json`,
  so Firefox and Zen update an installed extension from the latest
  release.

To set it up once: sign in at `https://addons.mozilla.org/developers/`
with a Firefox account and accept the developer agreement; make API
credentials at `https://addons.mozilla.org/developers/addon/api/key/`;
store them with `gh secret set AMO_JWT_ISSUER` and `gh secret set
AMO_JWT_SECRET`, which prompt for the value.

## Annotating

1. Open the worktree's app in the browser, click the extension's button
   and choose **Annotate** (or press its shortcut, Alt+Shift+A, which
   starts annotating at once). The button's menu asks the dashboard
   which worktree serves the page; on any other page it says "Not a
   railswitch page" and offers nothing. Its **Record** makes a
   recorded request instead (`docs/recordings.md`).
2. In annotate mode, hovering outlines an element. **Click** annotates
   that element; **drag** annotates an area, described by the smallest
   element that contains it. Each gets a numbered badge, and you can
   type a note for it.
3. The panel in the corner (light or dark as the system is) shows the
   worktree, its agent and the agent's state (idle, working or not
   running), the dashboard's railswitch version, the annotations (each
   removable), and the request text. In a project with an orchestrator,
   **Send to** picks who gets it: this worktree's agent, or the
   orchestrator (D282, `docs/orchestrator.md`). **Send** sends the request;
   **Clear** drops it. Esc leaves annotate mode and keeps the
   annotations; leaving the page drops them.

**Send** returns as soon as the request is in the worktree's queue: the
panel says it was added to the agent's queue, with a link to the
worktree's Requests tab. The dashboard types it into the default agent
once the agent has been idle a few seconds (D159), busy or not when you
sent it, and the Requests tab then shows it `sent`. The
extension opens that link itself, in a new tab: from the app's page the
dashboard's `SameSite=Strict` cookie would not go with it.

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
  agent (with `--orchestrator`, for the project's orchestrator; `-w` is
  then only the page's worktree), then runs the queue once (`agent queue next`), so it is typed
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
only there. Each needs `Authorization: Bearer <extension token>`. An
`Origin`, when the browser sends one, must be `moz-extension://…` or
`chrome-extension://…` (Firefox sends none on a GET it has host access
for; a web page always sends its own, and is refused); the dashboard's
cookie is not accepted on them, and the extension token is not accepted
anywhere else. Every refusal is JSON `{"error", "message"}`, and the
extension shows the message.

- `GET /ext/hello?host=<page host>`: `{"protocol", "min_extension_protocol",
  "version", "worktree", "orchestrator"}` (`version` is the dashboard's railswitch, which
  the panel and the settings' test show), where `worktree` is `{"project", "prefix", "slug",
  "url", "agent": {"name", "state"}}` for the worktree whose app link
  has that host, else `null`. `orchestrator` is `{"name", "state"}`, or
  `null` when that project has none. The project is the host's last label
  before `.localhost`, or the whole name (`<prefix>.localhost`).
- `POST /ext/requests?host=<page host>`: the request JSON. The dashboard
  finds the worktree again (404 for another page), runs `railswitch
  --json -C <ws> -w <slug> agent request` with the body on stdin (it
  writes and queues, typing nothing, so it takes a moment), and answers `{"id", "status", "requests"}` (the Requests tab's URL), or
  400 with its error. `&to=orchestrator` adds `--orchestrator`, and
  `requests` is then the Orchestrator page. Before sending, the extension refuses a request
  whose JSON is over 32 MiB.
- `POST /ext/recordings?host=<page host>` (protocol 2): a recorded
  request (`docs/recordings.md`), `multipart/form-data` with two parts in
  this order, `request` (its JSON) then `video` (the WebM), at most
  150 MB in all (413 above it, checked against `Content-Length` before
  anything is read). The dashboard writes the request as one line, then
  streams the video, to `railswitch --json -C <ws> -w <slug> agent
  request --recording` (`&to=orchestrator` as above), never holding the video in memory, and answers
  `{"id", "status": "processing", "requests"}`. The next overview starts
  its processing. An extension below protocol 2 gets 409.

The extension sends `X-Railswitch-Extension-Protocol: <n>`. Each side
refuses only below the other's minimum: an extension older than
`min_extension_protocol` gets 409 and shows "Update the extension"; a
dashboard older than the extension's minimum makes it show "Update
railswitch". Both link the Machine page. A change to these routes that
an older extension can still use leaves the protocol alone.

## The Requests tab

A worktree whose project has agents has a **Requests** tab, titled
with the queued count ("Requests · 2 queued"). Requests appear only
there, not on Overview: an open agent hides Overview's other cards
(D260). The tab lists `agent request ls`, newest first: time, status,
the first line of the text, what it holds (`<n> marked`, or a
recording's length) and size, each row with a
checkbox, and one in the header that selects them all. **Delete selected** asks first, then runs `agent request rm`
with the ids as a job. Opening a row shows the whole text and the
screenshots, which the dashboard serves by exact name from the
request's folder (`/p/<prefix>/<slug>/request-file?id=<id>&file=<n>.png`
or `<n>-context.jpg`, only names `agent request` writes, with
`X-Content-Type-Options: nosniff`). A recorded request is described in
`docs/recordings.md` (On the Requests tab).

## Security

- Everything from the page is hostile: checked, size-capped, passed
  through `safefile.Printable` before a terminal shows it, and fenced as
  untrusted page content in `request.md`.
- Screenshots and the page go only to the worktree's own agents, or to the
  project's orchestrator when you pick it, and from there to a worktree
  only with a proposal you approve.
- The extension asks for `activeTab`, `scripting` and `storage`, and
  host access to the dashboard only: it reads a page only after you
  click its button there. Recording alone asks for all-sites access,
  optional and only when you first start one (D271,
  `docs/recordings.md`).
- Attachments are read-only inside containers, and railswitch writes
  every file name.

## Later

- **Send the whiteboard**: the Whiteboard tab's picture as an
  attachment of a new request.
- An ACP chat with Claude Code (through `claude-agent-acp`) in the
  dashboard, first for the orchestrator (D280).

## To check while building

The code is written; these need a browser, a signed release or a
running agent to confirm:

- That one Manifest V3 manifest loads in Firefox, Zen and Chrome
  (`background.scripts` beside `service_worker`; Chrome warns about the
  first and uses the second).
- That `activeTab` covers `tabs.captureVisibleTab` and script injection
  in Firefox and Zen, so annotating needs no host permission for the
  app (from Firefox 126 it does: `captureVisibleTab` takes `activeTab`
  or `<all_urls>`).
- That the content script decodes the screenshot (a `data:` URL) on an
  app whose CSP sets `img-src 'self'`. If Firefox blocks it, crop and
  encode in the background script with `createImageBitmap` and
  `OffscreenCanvas`.
- The first signed release: that `web-ext sign` creates the unlisted
  add-on under the Gecko id, that AMO's checks pass the manifest (both
  `background.scripts` and `service_worker`), and that Firefox and Zen
  then update from `updates.json` (GitHub's `latest/download` redirect).
- That the attachments mount reads correctly as the agent's user under
  rootless podman, as `~/notes` does (the folder is 0700 on the host,
  as the notes inbox is).
