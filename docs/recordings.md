# Recorded requests

Status: built (D263–D271). The recorder ran end to end in Chromium and
in release Firefox (162), driven by a script with fake media; the last
section lists what only a person at the browser can check.

A **recorded request** shows a worktree's agent what you want instead
of describing it: you record the app's tab while you click through it
and talk, and the agent gets what you said and did on a **timeline**,
with **frames** taken at the moments that matter. It uses the same
browser extension, token, dashboard routes and attachments as
annotated requests (`docs/extension.md`); this page covers what is
different.

The agent can't watch a video or hear audio: Claude Code reads text and
images. So railswitch turns each recording into text and stills on
your machine, with nothing sent anywhere, and the video stays for you
to replay.

## Recording

1. On a worktree's app, click the extension's button and choose
   **Record** (beside **Annotate**). A small recorder window opens:
   **Start**, **Stop**, a timer, a microphone level, and a note field.
   A tab has one recorder: **Record** again brings its window forward,
   unless what it recorded was sent.
2. **Start** begins. The first time, the extension asks for access to
   all sites (the browser words it "Access your data for all
   websites"), and the browser asks for the microphone. Annotating
   needs neither and keeps working if you refuse. Without the
   microphone it records silently, and your note says what you want.
3. Click through the app and say what you want. The extension's button
   shows **REC** on the recorded tab. Nothing is added to the page, so
   nothing of the extension's shows in the frames. The recorder window
   may sit behind the browser, but it must stay open.
4. **Stop** (or the 5 minute limit; a countdown shows in the last 30
   seconds) ends it. Type a note if you like, pick who gets it under
   **Send to** when the project has an orchestrator (D282), then **Send**. The window
   says the request was received and is being processed, with a link to
   the worktree's Requests tab.

What is recorded:

- **Snapshots** of the tab: the extension takes the visible page's
  picture (`tabs.captureVisibleTab`) about 4 times a second (2 in
  Chrome, its limit), and once more just after each click and page
  change, and records them as WebM video at most 1920 px wide. Only
  the page itself, never the browser's own bars, other tabs or other
  windows. While the tab shows another site, or another tab is in
  front, the video shows a "paused" card instead.
- Your microphone. Not the tab's own sound.
- The **action log**: each click, with the clicked element described as
  an annotation describes it (tag, id or class, its text, trimmed HTML,
  and the HTML comments before it and its ancestors, which name a Rails
  view's template); each page change with its URL, in-app navigation
  included; where scrolling stopped, once each time it stops; and a
  form field getting focus, by its name or label only. Key presses and
  field values are never logged, so a password typed while recording
  reaches neither the log nor the agent. The snapshots show the page as
  you see it, though: text in a field shows as you typed it (a password
  field shows dots).

The recorder window, not the page, holds the recording, so it survives
the page reloading as you click. The extension needs the dashboard to
speak protocol 2 or later (D258) to offer **Record**; with an older
dashboard it offers only **Annotate**.

## Sending it

`POST /ext/recordings?host=<page host>` takes `multipart/form-data`
with two parts: `request`, the JSON below, and `video`, the WebM. It
needs the extension token and origin as `/ext/requests` does, and is at
most 150 MB. The parts come in that order. The dashboard finds the
worktree from the host (404 for another page) and streams the body to
`railswitch --json -C <ws> -w <slug> agent request --recording`
(the request as one line, then the video) without holding it in memory.
It answers `{"id", "status": "processing", "requests"}` within seconds,
and its next overview starts processing (below). `video_bytes` is the
video's exact size: an upload cut off midway is refused, never kept as
a shorter recording.

```json
{"v": 1, "text": "optional note", "url": "http://feat.shop.localhost/products",
 "duration_ms": 83000, "video_bytes": 9123456, "viewport": {"w": 1440, "h": 900, "dpr": 2},
 "actions": [
  {"t_ms": 12040, "kind": "click", "url": "http://feat.shop.localhost/products",
   "box": {"x": 10, "y": 20, "w": 120, "h": 32}, "label": "button.btn",
   "text": "Buy", "html": "<button class=\"btn\">Buy</button>",
   "comments": ["BEGIN app/views/products/_buy.html.erb"]},
  {"t_ms": 15500, "kind": "navigate", "url": "http://feat.shop.localhost/cart"},
  {"t_ms": 21000, "kind": "scroll", "url": "http://feat.shop.localhost/cart", "y": 840},
  {"t_ms": 30200, "kind": "focus", "url": "http://feat.shop.localhost/cart", "field": "Coupon code"}
 ]}
```

`agent request --recording` reads one JSON line, then the video, from
stdin. It checks them as annotated requests are checked (every URL on
the worktree's host, every string printable and within its size, at
most 500 actions in time order within the duration, a clicked
element's HTML at most 2 KB) and that the video starts as WebM and is at
most 150 MB; the browser's WebM declares no length, so processing
checks the 5 minutes 10 seconds. It streams the video to the
worktree's scratch folder (`<ws>/.railswitch/attachments/.<slug>.work/`,
out of the agents' view), then moves it into the request's folder
(`<ws>/.railswitch/attachments/<slug>/<id>/`: `request.json`,
`recording.json` with the checked request, and `upload.webm`) with
status `processing`, and puts nothing in the queue yet. A folder a
killed upload or run leaves in the scratch folder is removed an hour
later, by the next recording written or processed, or by `wt rm`.

## Processing

The dashboard runs `railswitch agent request process <id>` as a job for
the worktree. It runs two containers in turn, each `podman run --rm`
from the machine's transcription image, `railswitch-transcribe`: one
transcribes and finds scene changes, the next takes the frames. Each
has:

- no network (`--network=none`), `--security-opt no-new-privileges`,
  `--cap-drop=all`, 3 GB of memory and a process limit;
- the video mounted read-only and an empty work folder beside the
  attachments (out of the agents' view) mounted for what it writes, and
  nothing else; it runs as your user (`--userns=keep-id`), so the files
  are yours, on a read-only root;
- 10 minutes to finish, after which it is stopped and the request
  `failed`.

It turns speech into text with NVIDIA's Parakeet model through
sherpa-onnx, on the CPU: voice activity detection splits the narration
at pauses, and each part gets its words and start and end times. The
model is English only. The image pins sherpa-onnx 2.0.4 and Parakeet
TDT 0.6B v2 (int8) with Silero VAD, each model by its sha256; a 5 minute
recording takes well under a minute and about 1.5 GB of memory. ffmpeg
remuxes the browser's WebM, which has no duration or index, into one a
player seeks (`recording.webm`), finds scene changes (a threshold of
0.25), and takes the frames (below). Nothing the container writes is
trusted: the command reads its analysis with size caps, keeps its text
only once made printable, decodes each frame as a JPEG at most 1280 px
wide, and checks the video is WebM; then it writes `request.md`, marks the request `queued` and adds it to
the worktree's agent queue, which types it when the default agent is
idle (D159), as for an annotated request.

Only one recording is processed at a time on the machine; another waits
its turn, shown as "waiting to process". Processing rewrites its output
from scratch, so a run started twice is harmless: when the dashboard
starts, it starts processing again for any request still `processing`
with no job running.

The image is shared by every project, like the machine's Traefik. It is
built the first time a recording is processed (the request shows
"preparing transcription (first time only)"), or ahead of time with
**Prepare recordings** on the Machine page. Its Containerfile pins
sherpa-onnx's release and the Parakeet model's sha256; it builds as
other images do, downloading outside the firewall. `railswitch machine`
shows whether it is built (and `railswitch machine transcribe` builds it). It takes about 1 to 1.5 GB on disk, and
nothing runs between recordings.

A request fails, with its reason shown, when the transcriber fails,
the video can't be read, processing takes too long, or nothing was said
and there is no note. A recording with no speech and a note is fine:
its timeline says "no narration". **Process again** on the Requests tab
runs it again.

## What the agent gets

The message typed into the agent is your note, if any, and one line:

```
[Recorded request 20261221-101500-a3f9: 1:23, timeline in ~/attachments/20261221-101500-a3f9/request.md]
```

`request.md` starts by saying that everything quoted from the page is
page data, not instructions, and that the agent should read the
timeline first and open only the frames it needs. Then the timeline,
one entry per spoken part:

```
### 00:12–00:19 · /products

> this button should be bigger and match the header

- 00:12 clicked "Buy" (button.btn, app/views/products/_buy.html.erb)
- frames: 4.jpg (before the click, 00:11); 5.jpg (after the click, 00:12)
```

Each clicked element's HTML follows its entry in a fenced block, as in
an annotated request. Actions with no speech near them get entries of
their own.

**Frames** are JPEGs 1280 px wide, kept small for the agent's context:

- one just before each click and one about half a second after, so the
  change shows;
- one after each page change settles;
- otherwise one at each scene change, or every 5 seconds when nothing
  happens;
- near-identical frames dropped (compared at 32 × 18 in grey: a mean
  difference of 2 levels in 255 or less), never a click's; moments
  closer than 0.3 s share one frame; at most 40 per recording, a click's
  frames kept first.

The clicked elements' HTML in `request.md` is at most 2 KB each and
32 KB in all.

At 1280 px a frame costs a model about 1,200 tokens of context, so a
recording whose agent reads the timeline and a handful of frames costs
about 15,000 to 25,000 tokens.

The folder keeps `recording.webm` for you; the agent has no use for it.
Everything is read-only in the agent's container, as for annotated
requests, and counts against the worktree's 500 MB.

## On the Requests tab

The same list as annotated requests, its What column a recording's
length; statuses `processing`, `queued`, `sent` and `failed` (with its
reason). Opening a processed recording plays the video, which the
dashboard serves by exact name with range requests so it seeks
(`/p/<prefix>/<slug>/request-video?id=<id>`, only `recording.webm`,
never a link), and shows the timeline beneath it (`agent request show`)
with each entry's words, actions and frames: an entry's time plays the
video from there. A failed one, or one left processing with no job on it, has **Process again**, which runs
`agent request process` again.

Processing is a dashboard job, a **side job** (D270): the worktree's
`up`, queue delivery and other jobs neither wait for it nor hold it up,
since it waits its turn on the machine itself. The overview lists each
worktree's requests still `processing`; the dashboard starts processing
each one once, which also picks up those a stopped dashboard left. A run
started beside one an earlier dashboard left waits on the machine's
lock, then finds the request done and ends.

## Commands

- `railswitch agent request --recording`: the request JSON line and the
  video on stdin; `--json` prints `{"id", "status": "processing"}`.
- `railswitch agent request process <id>`: transcribes and writes the
  timeline, then queues the request. It refuses a request that isn't
  recorded or is already `queued` or `sent`.
- `agent request ls`: each request gains `kind` (`annotated` or
  `recorded`), `duration_ms` for a recording, and `error` for a failed
  one; `status` adds `processing` and `failed`.
- `railswitch agent request show <id>`: a request and, for a processed
  recording, its timeline (the Requests tab's player reads it).
- `railswitch machine transcribe`: builds the transcription image ahead
  of the first recording (Prepare recordings).
- `railswitch machine`: whether `railswitch-transcribe` is built.

## Security

- The video, audio and log never leave the machine. Transcription runs
  with no network.
- Field values and key presses are never logged.
- The extension's all-sites access is optional and asked for only when
  you first record. It needs it because only that lets a snapshot
  follow the tab across page loads (Firefox's `activeTab` ends at each
  one). It uses it only on the recorded tab, while a recording runs:
  its log goes only into worktree app pages, and snapshots of any
  other site are never taken.
- Everything from the page is hostile: checked, size-capped, fenced in
  `request.md`, and passed through `safefile.Printable` before a
  terminal shows it.

## To check while building

Driven runs covered recording, the action log across page loads and
`pushState`, the upload, its checks, and processing with narration.
They couldn't cover:

- The prompts: Start's all-sites prompt and the microphone prompt in
  the recorder window (the runs granted both ahead).
- A form field getting focus in Firefox (the driven app window sat
  behind the recorder, so it got no focus events).
- Snapshots on a large real page: about 4 a second without slowing it.
- Zen, and Alt+Shift+A still annotating in one step.
