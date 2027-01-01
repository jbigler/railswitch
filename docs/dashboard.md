# The dashboard

RailSwitch's dashboard is a browser page for one project at a time. It
shows what is running, where each branch's pull request stands, and
whether an agent is waiting on you, and it gets you to the app, VNC or
any project shortcut in one click. Interactive work (`console`, `nvim`,
`agent`) stays in the terminal: the page runs only commands that need no
terminal, and opens a terminal for the rest.

The page changes nothing itself. Every action is a `railswitch` command,
and every read is a `railswitch … --json` command, so a script sees
exactly what the page sees (docs/json.md).

## Starting and stopping

- The dashboard is the plain systemd user unit
  `railswitch-dashboard.service` at
  `$XDG_CONFIG_HOME/systemd/user/railswitch-dashboard.service`. Its
  `ExecStart` is a `railswitch` (symlinks resolved) with `dashboard
  serve`: the one that last ran `railswitch dashboard`. Every render
  rewrites the unit but keeps that path (D129), so another copy on the
  machine (a clone's build) never takes the dashboard over; a render
  writes its own path only when there is no unit or its `railswitch` is
  gone or unsafe to keep (not an absolute path to a regular, executable
  file you own that no one else can write). `railswitch dashboard`
  restarts a running dashboard when it points the unit at itself.
- `railswitch dashboard` (D118) prints the login link, writes the unit and,
  unless it is already enabled and running, runs `systemctl --user enable
  --now railswitch-dashboard.service`: it starts now and at every login
  (`[Install] WantedBy=default.target`), on a machine with no project yet
  and after a reboot. Every app unit also `Wants=` it, so `up` starts it
  too. It keeps running after the last worktree stops (so its up buttons
  stay reachable) until you log out, unless linger is on (`loginctl
  enable-linger`; `doctor` warns when it is off), or you run `systemctl
  --user stop railswitch-dashboard.service`.
- A dashboard that fails to start never fails `up`: `up` prints a warning
  and carries on. Nor does a unit file render can't write (or railswitch's
  own path it can't find): `warning: railswitch-dashboard.service: <why>`.
- `railswitch machine` shows its unit, state and address.
- Reinstalling the binary restarts it: `dashboard serve` checks its
  executable's size and mtime every 5 s and, when they change and no job
  is running, exits 0; systemd starts the new binary 2 s later. When the
  unit file itself changes, `up` reloads systemd and restarts an active
  dashboard.
- It listens on `127.0.0.1:7700` and `[::1]:7700` only (`::1` when IPv6
  is on as it starts; turned on later, the next `railswitch dashboard` or
  `doctor` names anything else holding it), at
  `http://railswitch.localhost:7700/` (browsers resolve `*.localhost` to
  loopback). It has no Traefik route.

## Logging in

```sh
railswitch dashboard
```

writes the dashboard's unit and, unless it is enabled and running,
enables and starts it (D118). Then it asks `http://127.0.0.1:7700/healthz`
as the browser would (Host `railswitch.localhost:7700`) with a fresh
random nonce, and `http://[::1]:7700/healthz` too (browsers try IPv6
loopback first for `*.localhost`; the dashboard listens there as well,
so no other program can, and without IPv6 nothing is there); railswitch's dashboard answers `ok <version> <proof>`, an
HMAC of the nonce keyed by the login token (D127). Only when the proof is
right does it print `http://railswitch.localhost:7700/login?token=<token>`:
the link carries the token, so it never goes to another program on the
port. It waits up to 10 s while nothing answers or a dashboard answers
without the proof (one just started, or an older one restarting onto a
new binary). Another program answering (an older dashboard holding the
port), a dashboard with another token (another user's, an `ssh -L`
forward's), or nothing answering is reported on stderr with what to do,
no link, exit 1. `doctor` makes the same check (`dashboard answers`, a
warning). Open the link once: the dashboard sets the cookie
`railswitch_dashboard` (HttpOnly, SameSite=Strict, one year) and
redirects to `/`, so the token leaves the address bar. Without the cookie
every page answers 401 and tells you to run `railswitch dashboard`; a
wrong token answers 403.

The token is 32 random bytes in hex, in
`~/.local/share/railswitch/dashboard/token` (`$XDG_DATA_HOME`; file 0600,
directory 0700), kept across restarts. To rotate it, which logs out every
browser:

```sh
rm ~/.local/share/railswitch/dashboard/token
systemctl --user restart railswitch-dashboard.service
railswitch dashboard
```

## Security model

- **Loopback only** (127.0.0.1 and ::1, port 7700), and the `Host`
  header must be exactly
  `railswitch.localhost:7700`, `localhost:7700` or `127.0.0.1:7700`;
  anything else is 403 for every request (DNS rebinding), a text reply
  that quotes the `Host` it got and names the addresses that work.
- **Cookie on everything** except `/login` and `/healthz`, reads included.
  Another local user can't read the 0600 token file, so they can't read
  the page either.
- **Origin on POST:** a POST needs `Origin: http://<the request's Host>`;
  missing or different is 403 and nothing runs. Your worktree apps at
  `*.localhost` are same-site with the dashboard, so the browser sends
  them the cookie, but their Origin differs, so they cannot press a
  button.
- Every response carries `X-Frame-Options: DENY`, a strict
  `Content-Security-Policy` (no inline script or style, no framing),
  `Referrer-Policy: same-origin` (so a form posted without the script
  still carries the page's Origin) and `X-Content-Type-Options: nosniff`;
  pages and events are `Cache-Control: no-store`.
- **Terminals** (`GET /p/{prefix}/tty/{slug}/{kind}`, a WebSocket, D149)
  are a GET, which the POST rule above doesn't cover: the upgrade itself
  refuses an `Origin` other than the request's Host (403 before anything
  runs), so a page on `*.localhost` can't open one with your cookie.
- **The browser extension's routes** (`/ext/hello`, `/ext/requests`,
  `/ext/recordings`, D257) take its own token, `Authorization: Bearer`, from
  `<data>/dashboard/extension-token` (0600), never the cookie; an
  `Origin`, when sent, must be `moz-extension://` or
  `chrome-extension://`, so a web page can't call them. The token works
  nowhere else. `docs/extension.md` has the routes.
- No secret value ever reaches a page, an event, a job log or argv.
- `/healthz` needs only the Host check and answers `ok <version>`; with
  `?nonce=<32 hex>` it adds the proof, `ok <version> <hmac>` (D127),
  which shows nothing that logs in.

## Layout

Pages are `/p/<prefix>` and `/p/<prefix>/<slug>`; `/` opens the last
project you looked at. The URL of a worktree that no longer exists
(removed) redirects to its project's page, keeping `?sort=`; the address
bar follows the worktree the page shows.

When the live stream drops, a red line under the header says so:
"Disconnected — retrying" (the page retries every few seconds), or
"Logged out — run `railswitch dashboard` for a new link" when the cookie
is no longer accepted. What the page shows meanwhile may be stale.

**Narrow windows** (800 px or less) show one column (D166). The project
page shows one pane: `/p/<prefix>` the worktree list, `/p/<prefix>/<slug>`
that worktree's detail, with `← worktrees` above it back to the list (the
browser's back button works too). Clicking a worktree opens its detail;
↑↓ moves the selection without leaving the list. The header scrolls away
with the page, so a terminal gets the window's height. A worktree's row is
a card up to 920 px, and up to 1240 px it leaves out the tests and the
tokens, which the detail has (D309). The other pages stack
their two panes; a settings table
still wider than the window scrolls its pane. A Settings tab fits the
width of its own pane, not the window, since the side pane takes 340 px
even on a wide window (D242). Action buttons wrap instead of pushing a
table past the pane. A blocked firewall row's two buttons stack, at
one width, when the tab is narrower than 40rem, and go under the host
when it is narrower than 26rem. Tasks and Secrets are lists of the same
kind of row (D244): a secret's two buttons stack the same way, a task's
checkboxes wrap under its command together, and an add row wraps.

- **Header** (D170, D309): it stays at the top of the window as the page
  scrolls (D205). "RailSwitch", the project button (the prefix, or
  "Choose"; opens the switcher) and, with a project, its pages:
  `Worktrees` (at the worktree last shown: kept per project in the
  browser's `localStorage`), `Orchestrator`, `Branches`, `Notes`, `Office`
  (the Virtual Office) and the **Setup** menu: `Settings`, `Library`,
  `Images` and `Tidy`. The page shown is a filled button; one from the
  menu puts its name on the menu's button. On the right: `N need input`
  (D317: a menu of the worktrees whose agent waits on you, this project's
  first, or with one a link to it; each opens where the answer goes, the
  Requests tab for a request and else the Agent tab),
  `N of 8 open` (the terminals running, below), `GitHub` (the project's
  repository, `overview`'s `repo_url`; absent when the repo isn't on
  GitHub, #253), the **Help** menu (`Docs`, `Report issue`) and the
  **Machine** menu: `Settings` (the Machine page), `Checks`, `Logs`
  (Dozzle at `http://logs.localhost/`), `Notifications` until the browser
  permission is decided, and `Appearance` (theme, colors and fonts). A menu closes
  on a click outside it, on one of its items or with Esc. The tab title is
  `(N) RailSwitch`, N counting agents in permission, question or
  waiting-for-reply across all projects.
- **Banner** (under the header): a project's read errors ("Status
  unavailable", "PRs unavailable"); for each name in `overview`'s
  `defaults_changed`, "The default of your own Containerfile.<name>
  changed since you ejected it", linking to its Images editor; and, while `overview`'s
  `review_pending` is true, "Package update waiting for review. Review
  update" (the Review update page, below). The switcher marks such a
  project `update`. One line per `overview` `signer_warnings` entry, in
  red: "The signer of <ref> (<library>) is no longer trusted. The project
  keeps running what it has; replace it or re-check the library." While
  `overview`'s `template_update` is true: "The template <ref> changed
  since this project was made from it. See it in Settings" (the
  Settings page's Template changed notice, below; `<ref>` is
  `overview`'s `template.ref`). Agent usage never warns (D224).
- **Strip:** one entry, `◆ <project> / <worktree> · <phrase>` (`needs
  permission`, `has a question`, `is waiting for your reply`), for every
  other project's worktree that needs input; click it to go there.
- **Worktrees** (the climbing wall, D309): a filter field (a worktree
  shows while its name or branch holds the text; it is the page's, so a
  live update keeps it), **Refresh PRs** and **New worktree**; the column
  heads **Worktree**, **Agent** and **Pull request**, which sort; and a
  row per worktree.
  - **From 1600 px** (D313) the list stands beside the worktree shown, on
    the left, under the header, and scrolls on its own. Its rows are
    compact, so a dozen and more fit: two lines for a running worktree
    (name; what its agent does or waits on, and its PR's checks,
    D330), one for a stopped one, and four icon buttons. The one shown
    is outlined. **Hide** folds the list into a row of tabs over the
    worktree, which then has the whole width; **Show the list** brings it
    back. The browser remembers it, for every project.
  - **Narrower** the worktree shown stands open at the top (Detail, below)
    and the others are full rows under it, without its own.
  - The rows are in four groups under their headings: **Needs you** (its
    agent needs permission, asks a question or waits for a reply, or its
    request needs you or ended without a report: what the header counts),
    **Failed**, **Running** (up or partial) and **Stopped**, each sorted by the column
    picked. A row that changes group resends the list. A running
    worktree's name has a filled dot, a stopped one's a ring.
  - **Color** (D310): each worktree has one, from its ID; the base
    worktree's is grey. Of two whose IDs pick the same one, the lower ID has it
    and the other borrows the next free one (D335), which can change when a
    worktree is added or removed. It is the ground of the row's
    name and of the open worktree's head, and a pale tint while the
    worktree is stopped. There are twelve, so only a thirteenth
    worktree shares one.
    The color only helps you find a worktree again: its state is always
    in words. Its shade comes from the preset (D332; Appearance).
  - **Columns:** the name over the branch (cut short, the full name as
    its tooltip; `≡ 15/22` in a gh stack); its state (`Running`,
    `2/3 running`, `Failed`, `Stopped`), what its agent does or waits on,
    and "restart to apply" when
    its running containers were created from older units than the rendered
    ones (`overview`'s `stale`, after a settings change, say); the PR
    (number, checks, each check's newest run only, D251, so a run a
    concurrency group cancelled doesn't show red; state, review; `no
    PR`); the tests (the last run of the `test` task, D158: `✓ passed 5m
    ago`, `✗ failed 2h ago`, `— never`, with `stale` when HEAD has moved
    since that run; its exit code, time and commit are the tooltip; `—`
    alone when the project has no `test` task); and the tokens its agent
    used in the range of the usage chart below.
  - **Buttons:** **App** (with a menu of the worktree's other links; not
    while it is stopped); **Shell**; **Agent**, filled and
    **Reply** while it waits on you; a **stop** icon, or a start one in
    its place while it is stopped (stop asks first when its agent is working); and **⋯**: Run tests, Restart,
    the PR page, `Down…` and `Remove…`. Shell and Agent show the worktree
    and open its terminal there. When it is a request that needs you, Reply
    opens the Requests tab with the answer box focused instead (D317).
- **Agent usage** (under the list, D162, D187): "Agent usage · <N>
  days: <total>" and a **7 / 14 / 30** switch, then one bar per day
  stacked by worktree. It counts new tokens (input and cache writes) and
  output; cache reads, cheap rereads, are left out. The 12 worktrees
  with the most in the range have their own color, the list's (D310; the
  solid one, stopped or not), the rest share one light grey
  "others" segment, and the removed ones a paler "removed" one, never
  linked (D333). The tooltips of both list their worktrees. A legend name
  links to its worktree's Agent tab, and pointing at it or focusing it makes
  its segments stand out. Each other segment links to its worktree's Agent tab; every
  segment's tooltip (SVG `<title>`) is its day, worktree and tokens.
  Under the bars, the first and last day, then a legend: color, name,
  total. It is `agent usage --all --days 30 --json`, read on its own
  (D225: every 30 s with a page open, and on Refresh PRs; not behind
  the PR poll's GitHub queries), each range cut from
  it; absent while the range has no usage. The range is the page's
  `?days=` (7, 14 or 30; 14 without one): a click on the switch changes
  it in place (the stream restarts) and this browser remembers it for
  every project, like the sort. The chart is SVG drawn by the page's
  template with attributes and classes only (the CSP allows no inline
  style).
- **Secrets to set** (above the detail, only while a secret `up` needs
  is unset: `secret ls`'s `up`, read once per page load with 5 s to
  answer; none when it can't be read): "Set these secrets to start
  <base>", one row per unset secret (name, services, delivery, a value
  field and Set value, the Settings page's `secret set` job: the value
  goes only to its stdin and the field clears once the job has started);
  an on-demand agent's comes last, marked "when it runs; not needed to
  start". Then **Start <base>**, off until the last secret `up` needs is
  set. Secret jobs are the project's, one at a time, so every Set value
  waits while one runs. Each secret set leaves the card; once none that
  `up` needs is left, the heading says "Ready to start <base>" and Start
  turns on. Start selects the base worktree, runs `up` there and
  says where its output is; the card goes when it ends ok. `up` refuses an unset
  secret, so a new project with such secrets opens with this card.
- **Detail** (the selected worktree, D170): a head, tabs and cards.
  - **Head,** in the worktree's color: the name, then `⎇ branch` (left
    out when the branch is the worktree's name) with the branch's
    committed changes counted with the local git, `(3/+200/−54)`: files,
    lines added, removed, against the branch under it in its stack or the
    base branch (D237; `overview`'s `diff`, so unpushed commits count and
    a branch with no PR has them too), the worktree's state, "restart to
    apply", the PR line (`PR #2141 ready · checks ✓ · approved
    (7/+120/−34)`, a link to the PR; the counts GitHub's for the PR as
    pushed, left out when all are 0), and the tests (`✓ tests passed 1h
    ago`). Beside it the actions (D309): **App** (the first app link; not
    while the worktree is stopped); **Restart** only while it
    says "restart to apply"; **Shell**, whose menu has nvim, **Run a
    task…** (the `:` palette), **Update nvim config** and **Open a desktop
    window**; **Agent**, or **Reply** while it waits on you; **Stop**, which
    asks first when its agent is working, or **Start** in its place while the
    worktree is stopped (a partial or failed one has both); and **⋯**:
    Restart, `Down…` and `Remove…` (see Actions). While the worktree is
    stopped the terminals stay (the agent, nvim and a shell start
    what they need). Under them, **Also open**: the project's and the
    packages' links and **Review app** (Links, below).
  - **Tabs:** Overview, Agent, Tests
    (with a `test` task), Database (with a data service), Whiteboard,
    Terminals and Jobs. Overview shows every card, each its own height; another tab only
    its own, full width.
    The Tests card is on the Overview only from 1600 px, once a run
    exists (D317).
    Its tab runs them: **Run tests** is `railswitch task test` as a job, with
    what the field holds as its arguments (a file, options), and the output of
    those runs is under it. Only a run without arguments is recorded (D158).
    While the worktree is stopped it is greyed, and says to start it (#255).
    Each worktree remembers its own tab while the browser tab is open
    (`sessionStorage`, read before the page is drawn; a reload or a project switch keeps it, closing the
    browser tab forgets it). A worktree not yet shown opens on Overview,
    as does one whose tab it lacks. A live update keeps it.
  - **Services** (Overview only; full width), headed with the running
    count (`2/9`: running of all): one aligned row per service: a glyph, the
    name and a plain state word, `running`, `starting`, `stopping`,
    `reloading`, `busy`, `failed`, `stopped`, `on demand` or `unknown`,
    in the glyph's color; the systemd state is the row's tooltip. Its
    actions are small icons that always show (D309), each with a tooltip
    and an accessible name: Start (▶ here), Stop (■), Restart (↻) and Logs
    (≣). **All logs**, by the heading, opens Dozzle. A tool (the browser, mail, nvim), the app, a
    worker or a data service starts and stops alone (D248): ▶ runs
    `railswitch start <service>` while it isn't running, ■ runs
    `railswitch stop <service>` while it is. ■ asks first when the stop
    takes more than the service: nvim's unsaved buffers, or for a data
    service the services that `Requires=` it and stop with it ("Stop db?
    rails, worker need it and stop with it."). A running agent's row has
    ■ too, which runs `railswitch agent stop <name>` after the Agent
    card's confirm; deps has neither. A tool set to `start = "on-demand"`
    reads `on demand`, not `stopped`, until it starts. While the service
    runs, ≣ Logs opens its container in Dozzle
    (`http://logs.localhost/show?name=<container>`) and, for a service
    with a unit of its own (a service agent too; not an on-demand agent
    or deps), ↻ Restart runs `railswitch restart <service>`, which
    restarts it alone (reloading its unit first when it is older than the
    rendered file, D241, so a settings or secret change since the last up
    takes); a service agent's asks first, as its session ends
    with it. A stopped service's container is gone (Quadlet runs it with
    `--rm`), and Dozzle with it, but its output stays in its unit's
    journal (`LogDriver=journald`, D64): its ≣ Logs starts a job running
    `railswitch logs <service>`, which prints the journal's last 1000
    lines (D248). Deps, a oneshot that logs to its unit's journal and so never
    to Dozzle, has ≣ Logs in every state, which starts a job running
    `railswitch logs deps`, shows the journal in Jobs (D186) and scrolls to it, when the job appears and when it ends (D211); while it runs, a small bar of its memory against its limit,
    amber from 80 %, red from 95 %, with memory, CPU and PIDs in its
    tooltip, D161.
    A stopped worktree's services fold into one line, "9 services,
    stopped", that opens the list.
  - **The open request** (Overview only, under Services, D317): its first
    line, and while it needs you what the agent said, a button per
    suggested answer that sends it, and **Write your own answer…**, which
    opens the Requests tab. The card holds no text box, since a live update
    redraws it.
  - **Stack** (Overview only; with a gh stack; full width, under
    Services): **PR page**; the worktree's own PR is in the head.
    When its branch is in a gh stack (`stack ls`, read with the PRs,
    and alone at once when the worktree's branch changes, see Actions),
    the stack, in gh stack view's words: `◆ Stack #10350` (linked to the
    stack on GitHub) · `Base: master` · `22 branches (8 merged)`, and
    `⚠ restack needed` when a branch needs a rebase; then a table (D207)
    of the open branches top first, a row each: the PR's number
    (linked), its checks glyph, `draft`/`ready`, its review such as
    `approved`, the branch's local counts in a column of their own, so
    they line up (`(1/+12/−3)`, committed changes against the branch
    under it, as the head's branch has them, D237; before `gh stack
    submit` too; when that branch was rewritten under it, against the
    commit it was stacked on, so they are its own changes, what its PR
    shows once restacked, D238), and the branch, with `◀ HEAD` on the current one (its
    row shaded: it is the worktree's PR line), `queued` and `⚠ restack`.
    The merged ones are folded under the table, top first too. Every other open
    branch's name checks it out here (see Actions).
  - **Agent** (D176; full width): one agent runs per worktree (D62).
    A row per configured agent (D207): its name, `running` with its
    state (idle, working, waiting for reply…) or `stopped`, and its
    buttons. The running one, its row green, has **Open terminal** (its
    terminal panel on the Agent tab, below, as the head's
    **Agent** button does) and **Stop** (after a confirm, `railswitch
    agent stop <name>` as a job, the name checked against the worktree's
    `agent ls`). A stopped one has **Switch** while another runs, which
    after a confirm stops the running agent and, when that job ends
    well, opens this one's terminal, which starts it; with none running
    it has **Start** (the first one filled), which opens its terminal.
    Agents are the services `agent-<name>`, on demand or not; with none
    listed, the agent the overview names, else the default. Each row's
    `⋯` holds **Run setup again** (D188): after a confirm, `railswitch
    agent setup --again <name>` as a job, the name checked against
    `agent ls`; its setup commands run at the agent's next start (an
    agent with none reports so). It doesn't change the agent's own
    version: **Update to latest** (D138) does, after a confirm, by
    running `railswitch agent update <name>` as a job, which rebuilds the
    agent's image so the release its Containerfile downloads is fetched
    again: with the build cache when the Containerfile `ADD`s its release
    record (claude does), so only the download reruns and only when there
    is a new release, else without the cache (D250). The image is the
    project's, so every worktree takes it; a running agent keeps the old
    version until it stops. The running agent's message is under
    the table, then a line on the requests that links to their tab, and how many
    agent config changes are unsaved, a link to the Settings tab. Above it, on
    the Agent tab only, **Usage · this worktree** (D187) with the same
    7 / 14 / 30 switch as the project chart: a table, rows Today and
    `<N> days`, columns New (input and cache writes), Output, Cache
    reads (muted) and Cost (`not reported` when the package reports
    none). Then the
    daily bars, new below and output above, on an axis rounded up to 1, 2, 2.5 or 5 times a power of
    ten, labelled at the top, the middle (one gridline) and 0, with the
    first, middle and last day under it, and a dashed usual-day line at
    `median_new_output` once the worktree has 3 earlier days of use
    among the 14 before today (until then, "Usual-day line appears with
    3 earlier days of use (<k> so far)."). Then a meter, "Share of the
    project, <N> days", `<p>% · <x> of <y>` of new tokens and output.
    The card shows no session context: no agent package reports its
    model's context window, so a meter of it would be a guess (D225).
    With no usage in the range, "No usage in <N> days" instead of the
    table, the bars and the share.
  - **Tests:** as the list says, with the exit code, time and commit,
    and **run tests**.
  - **Requests** (its own tab, D300, D260; only when the project has
    agents, titled "Requests · needs you" while one does or ended without
    a report, else "Requests · N waiting" while any wait): the worktree's
    requests (`docs/requests.md`) from `railswitch --json agent request
    ls`. **New request…** opens a dialog (`GET
    /p/<prefix>/<slug>/new-request`) with a text and an issue number
    field, and **Pause** or **Resume** holds the next one or lets it go.
    Then the open one with **Mark done** and **Cancel** (asked first; only
    where the agent can be interrupted, or isn't at work), and when it
    needs you the agent's summary, a button for each suggested answer, a
    box for your own and, without a report, **Send again**. Then the
    waiting in order, each with ↑, ↓, **Edit** and **Remove**; and the rest
    with their summaries, **Send again** and **Delete selected**. Each
    button is `POST /p/<prefix>/<slug>/requests/<verb>`, which runs
    `agent request
    add|edit|move|pause|resume|answer|done|cancel|again|rm` as a job. Opening a
    processed recording loads its player and timeline (`GET
    /p/<prefix>/<slug>/request-timeline?id=`, from `agent request show`;
    the video from `request-video?id=`, by exact name with range
    requests); a failed one, or one processing with no job on it, has
    **Process again** (`requests/process`). The tab reloads when
    `overview`'s `requests` changes or a recording's processing job
    starts or ends, but not over a text you are editing or a recording
    you are playing. A link to the worktree page ending `#requests` (or
    any tab's key) opens on that tab.
  - **Database** (its own tab, D208): the snapshots (D157), below, and
    the starting data: the workspace's `db-dumps/`, which a new worktree
    starts from (`railswitch --json db dump ls`): its files, their size
    and when the newest was written, or "There is none". **Use this
    worktree's data**, after a confirm, runs `railswitch db dump` as a
    job, which writes the worktree's databases and storage there.
    **Clear starting data** (shown when there is some), after a confirm,
    runs `railswitch db dump rm`: the files go, so a new worktree, and
    one after `down` then `up`, starts empty (D232). Like
    the Whiteboard tab, its content is read from
    `GET /p/{prefix}/{slug}/database-panel` each time the tab shows, not
    on each redraw of the detail (#222), and again when a job it started
    ends.
  - Tests and Database show on their own tabs, not on Overview: the
    head has the test result and the PR there.
  - Agent, Tests and Database come last, side by side: each has its own
    tab too.
  - **Jobs** (full width, below the cards; left out of Overview while
    there are none): see Jobs.
  - **Terminals**: only on its own tab (D205); see Terminals.
  - **Whiteboard** (only on its own tab, D218): the worktree's board, the
    one the Virtual Office's glass wall shows (D151). The tab reads it
    (`whiteboard show`) each time it is shown, not on live updates. It
    shows the board's picture for the theme: the light picture in the
    light theme, the dark one in the dark theme (a board saved before
    D218 has only the dark one, shown in both until its next save).
    **Edit** (**Draw** without a board) opens the editor on a page of its
    own, `/p/<prefix>/<slug>/whiteboard`: Excalidraw filling the window,
    in the dashboard's light or dark theme. **Save and close** writes the
    drawing and both pictures (`whiteboard write`) and goes back to the
    tab; **Discard changes** goes back without saving; leaving the page
    another way with changes asks first. Saving an empty board clears
    it, and a save is refused when the board was saved since the page
    opened it. **Clear** asks first, then runs `whiteboard rm`, refused
    the same way. **Download** gives the picture for the theme shown and
    the drawing (`<slug>-whiteboard.excalidraw`, which opens in any
    Excalidraw). `wt rm` deletes the board with the worktree, and the
    Remove dialog says so when there is one.
  - **Settings** (only on its own tab, D328): what this worktree sets apart
    from the project. **Environment** edits `[worktrees.<slug>.env]`, and
    with a service under **For** `[worktrees.<slug>.services.<id>.env]`.
    Under it are the project's variables: **Override** puts one in the add
    form to change here, and one the worktree sets itself reads "replaced
    here". **Versions** shows the versions pinned for the worktree and for
    the project; they are changed in the raw editor. The tab is read
    (`project show`) each time it shows. A change is staged and applied as
    on the Settings page, in the same bar: the project has one list of
    staged changes, so the bar on either page shows them all. Apply reads
    the tab again and leaves the page and its terminals as they are.
    `wt rm` keeps `[worktrees.<slug>]` and says so: a new worktree of that
    name gets it again.

### The other pages

Every page but the worktrees', the Orchestrator's and the Virtual
Office's has one layout (D318): its title, a line that says what the page
is for, then its rows or cards over the whole width. A longer
explanation is behind a disclosure, and running text is at most 75
characters wide. Jobs show under the page's content, only when there are
some; one that fails comes into view. Three pages have two columns from
801 px: Notes (the list beside the open note), the file editor (the file
beside its changes from the default) and New project (the form beside its
review). The PR page has two from 1100 px: what is said beside the checks
and files. On a phone each row of Branches and Tidy is its name with the
rest under it. Every text field looks the same, and a search field is
round.

## Settings

`/p/<prefix>/settings` (`Settings` in the header) edits the project's
`project.toml`. Changes are staged, not applied: a bar at the bottom
shows what each one does before anything is written.

**Sections** (D201, D315)

The title row names the project, its repository, base branch and prefix
(read-only: the prefix names every container, volume, network and
hostname), and has a **Project file** menu: **Edit project.toml** and
**Save as template**. Under it the page is a list of sections: Pack,
Firewall, Commands, Environment, Links, Tasks, Secrets and nvim. Each
heading says in a few words what the section holds ("web@1 and 2
options", "Enforce, 1 allowed host", "1 of 2 not set"), in yellow when it
needs you. Clicking a heading opens the section under it and closes the
one that was open; clicking it again closes it. From 1600 px the headings
stand on the left, without the arrow that says a row unfolds, and the
open section beside them. The page opens on the
section its address names (`#tasks`, `#firewall`; `#hooks` and
`#agent-setup` open Commands, `#tool-start` Pack), else the one last open
in this browser tab, else Pack. Each section starts with a one-line note;
the longer explanation is behind a disclosure. A staged change is marked
in its row; a blocked host you allowed, and an allowed host, variable or
link you removed, have **Undo** there too.

- **Template changed** (first, only while `overview`'s `template_update`
  is true): the template's ref and the recorded hash, and that nothing
  is applied (`railswitch template check` in the workspace shows the
  diff). **Accept** posts the template's sha256 as `railswitch --json
  template show <ref>` reads it when the page opens. The server reads
  `overview` and `template show` again and refuses (400, no job) a sha
  that isn't the template's now, or a project with no template change
  waiting; then it runs `railswitch template check --accept <sha>` as a
  project-level job. When the job ends ok the page reloads and the
  notice is gone.
- **Pack and options:** first the pack (D115), when `project show`'s
  `pack.choices` offers another (a local copy, a library's, another
  version: each with the same app service, and only one the project's
  options work with); then one row per slot and
  extra `[options]` key, each a select of its choices. Picking another
  stages it and marks the row; picking the current one again unstages
  it. Slots at `none` come last, dimmed. "Add another service" opens a
  form (a key and an option from `project show`'s `add_choices`) that
  stages a new extra key (D81); setting an extra key to `none` removes
  it. Under them, **Tool services** (`#tool-start`, D248, with
  `project show`'s `tools`): one row per tool service, a choice of
  **Starts with up** or **On demand**, staged as `service.start` when it
  changes. The preview lists the running worktrees, since the app's
  unit changes with it.
- **Firewall** (D119, docs/firewall.md): the mode ("Default (<what it
  is>)", Enforce, Log only, Off), then the blocked list, then **Allowed
  hosts**: one table of the `app`, `deps` and `agent` allow lists (host,
  the list it is for, Remove) with one add row (a host and the list);
  all staged like the other edits (`firewall.mode`,
  `firewall.allow.add`, `firewall.allow.remove`).
  The blocked list loads after the page from
  `GET /p/<prefix>/settings/blocked` (`railswitch --json fw show`) and
  its count shows on the Firewall heading ("2 to look at"): the hosts to
  decide on, and each container without a firewall. Such a container (no
  hook ran for it) is named first, in a box above the list. The list is
  titled "Blocked", "Would be blocked under enforce" or "Blocked, or would
  be under enforce" by the containers' modes. It has one group per allow
  list, which says whom that list lets out, and one row per host however
  many containers asked for it (D316), the most tried first. Under the
  host the row says what was blocked, "DNS lookup refused (<n> tries)" for
  a name a container's DNS filter refused (D195), "connection to <address>
  <proto>/<port>" for a rejected address, and in which containers
  ("b · web"). It has two buttons (D243). **Allow until restart** opens the
  host now, only in the containers it was seen in:
  `POST /p/<prefix>/<slug>/fw-allow/<service>` (`host`, `for=restart`) runs
  `railswitch fw allow <service> <host>` as a job, one container after
  another, and the list is read again after the last. Only a container
  under enforce that runs a worktree's service can be opened.
  **Allow permanently** stages `firewall.allow.add` (every container on
  that list gets it from its next start) and opens the host now too, where
  it can. Undo takes the staged edit back, not what is open. Ticking rows
  and pressing **Allow selected permanently** does the same for each.
  A row says what is already so: "Open now in b · web, until it restarts",
  or "On the app list already, but not open yet in …" for a container that
  started before the host was listed; that one has no Allow permanently.
  A host listed and open everywhere has no row.
  The `agent` group warns that an agent picks the names it looks up, and
  its **Allow until restart** is the stronger button. An address with no
  name has to be added by hand. What no list is for is folded under the
  groups: the project's own names (`*.<prefix>.localhost`), a data
  container's hosts, and the orchestrator's, which come from its agent's
  package. The dashboard offers no timed allow: a refused name can't be
  timed (the DNS filter would still refuse it), and `railswitch fw allow
  --for` keeps it for addresses. The route still takes `for=10m` and `1h`.
  Where the two lists aren't side by side, a link above the blocked one
  goes to the allowed hosts.
- **Commands** holds the hooks and the agent setup. **App hooks**
  (D126): a box per `[hooks]` list (`deps`, `start`, `create`),
  one command per line, in order; blank lines are dropped. Leaving a
  changed box stages `hooks.set` with the whole list (an empty box removes
  it); changing it back unstages it. The preview's restart list shows
  what a `deps` or `start` change restarts (`create` restarts nothing).
  **Agent setup** (D133, only with agents): a box per agent, its
  `[agents.<name>] setup` one command per line; leaving a changed box
  stages `agent.setup` with the whole list (empty removes it).
  **Default agent** (D215, only with two or more agents): a choice of
  the configured agents, the default agent selected (D140: the one
  `project.toml` marks `default = true`, else the only one whose package
  is the built-in default; "not set" when there is none). Choosing another stages
  `agent.default`, which marks it and unmarks the others. The default
  runs for `railswitch agent` without a name and gets the requests. A
  running agent keeps running: `up` starts the default agent, when it
  runs as a service, only in a worktree where no agent runs. The
  worktree's Agent card marks the default agent "default".
- **Environment:** the project's `[env]`, which every service but `deps`
  gets, and each service's own `[services.<id>.env]`, which wins there
  (D327). **For** in the table and the add form says which; the form
  offers every service, the default, and each service by name. Editing a value stages it when
  you leave the field; Remove stages its removal; the add form (name,
  value) stages a new one, shown as a highlighted row with Undo until
  Apply writes it. The card's note says nothing is saved before Apply.
- **Worktree links:** every link with Show, Label, Address and From
  (`project`, or the package that brings it). Unticking Show on a
  package's link stages adding it to `hide_links`; Remove is offered on the
  project's own `[[links]]` only. The add form needs both a label and an
  address. Use `{worktree.host}`, `{worktree.slug}` or `{branch}`; they
  are filled in per worktree.
- **Tasks** (`#tasks`, D156): `project show`'s `tasks`, one row each
  (D244): the name in bold with where it comes from beside it ("from
  the <pack> pack", "project", "project, replaces the <pack> pack's",
  "<pack> pack task, hidden"; `<pack>` is the pack's name from its ref,
  `local:acme-rails@1` is "acme-rails"), its button on the right,
  and under it the command and its New container and Terminal
  checkboxes. Editing a command stages `task.set` when you
  leave the field (a pack task you change becomes the project's; an
  emptied box stages nothing). A pack task has Hide (`task.set` with an
  empty value: `name = ""`); a project task has Remove, or "Use <pack>
  pack's command" when it replaces one (`task.unset`); a hidden pack task
  has Show (`task.unset`). Show and "Use <pack> pack's command" do the
  same: they drop the project's entry for the name. New container (`fresh_tasks`, D171) runs the
  task in a throwaway container of the app image, never the running app:
  ticking it stages `task.fresh.add`, clearing it `task.fresh.remove`;
  Hide and Remove clear it too, since a `fresh_tasks` name with no task is
  a render error. Terminal (`terminal_tasks`, D175) makes the `:`
  palette open the task in a terminal panel (Terminals, below) instead of
  a job or a window: `task.terminal.add` and `task.terminal.remove`, cleared
  by Hide and Remove the same way. The add form (name, command, New
  container, Terminal) stages `task.set`, then `task.fresh.add` and
  `task.terminal.add` when ticked (the task first: preview judges edits in
  order); the staged card names them. `?task=<name>` fills the add form's name and
  focuses its command: the palette's "new task" opens it.
- **Secrets:** above the list, what File and Env delivery mean (a file
  at `/run/secrets/<name>`, kept out of the environment; or an env
  variable, for an app that reads `ENV`). One row per declared secret
  (D244): the name in bold (`machine` beside a machine secret), under it
  "to <services> · file /run/secrets/<name>" or "env <VAR>", "· set
  <date>" or "· not set"; never the value. "Set value" and "Edit" open
  inside the row, one at a time; Cancel closes either and clears its
  form. Set value's Save runs `railswitch secret set <name>` as a job.
  Edit holds the services that receive it (its own ticked, then the
  project's others) and the delivery (File, or Env variable with its
  name; a signing key is a file only); Save runs `railswitch secret edit
  <name> --file|--env VAR --service <id>…`, which keeps the value.
  Beside Save and Cancel, "Remove secret" asks first, then runs `railswitch secret rm <name>`: the
  declaration and the value go (D241); if the job fails, reload to see
  what is left. "Add a secret"
  (name, the services that receive it, File or Env variable, value)
  runs `railswitch secret add <name> --service <id>… [--env VAR]`. The
  value goes only to the job's stdin; the field clears as soon as you
  press the button. Secrets act at once; they are not staged. An add
  whose value podman does not store leaves no declaration, so it can be
  sent again.
- **nvim** (`#nvim`, D246): with `project show`'s `nvim` set, two fields,
  Config repo (`[tools.nvim] config_repo`) and Branch or tag
  (`config_ref`), each staged as `nvim.set` when it changes; emptied, it
  stages the key's removal. Under them: the repo's host is allowed
  through nvim's firewall; **Update nvim config** in a worktree's
  Shell menu takes new commits; a changed repo reaches an existing
  config only after `railswitch nvim reset-config`. Without `[tools.nvim]`
  the section says the project has no nvim and links **Edit project.toml**;
  it doesn't turn nvim on or off.
- **Save as template** (in the Project file menu; it opens a dialog): a name (`[a-z][a-z0-9-]*`) and a version (a
  whole number from 1) run `railswitch template export --name <n>
  --version <N>` as a project-level job. It writes
  `~/.config/railswitch/templates/<n>.stack/`; the CLI refuses a version
  already saved. The server refuses (400, no job) another name or
  version.
- **Edit project.toml** (in the Project file menu) opens the raw editor (below),
  for everything else: services, routes, agents, image, tools, versions.

**Staged changes** (a yellow bar at the window's bottom, there only while
something is staged)

- Its title line has the number of changes, the strongest label among
  them, **Discard** (drops them all; it asks first when there is more
  than one) and **Apply N changes**. The number folds the list under it;
  on a phone the list starts folded. With an Install review in it the
  list doesn't fold, so the review is on screen when you tick it.
- The list has a row per edit: what changes (`cache: kv@1 → none`, `Env
  BIND: "0.0.0.0" → "127.0.0.1"`, `Link Admin: added`), its label and
  the reasons, and **Undo**.

  | Label | Means |
  |---|---|
  | No data affected (green) | nothing is lost and the app's env is the same |
  | Check before applying (yellow) | no data is lost, but an env variable the app gets is gone or changes |
  | Opens network access (yellow) | no data is lost, but containers can reach more: a host allowed, or enforce turned to log or off; the reasons say which containers (D316) |
  | Data not carried over (red) | a worktree's volume is no longer mounted (left behind) or starts empty; the reasons say which, and suggest `railswitch db dump` first when a database goes |
  | Blocked (red) | the edit can't be placed or the edited project doesn't load, validate, resolve or render; the error says why |

- Under the rows: Apply writes project.toml and renders the units;
  running worktrees keep their containers until restarted.
- "Restart the N affected running worktrees now" (off; shown only when a
  running worktree's units change) restarts them after the write, one at
  a time. With a firewall change staged the bar says that running
  containers keep their firewall until then, and that an on-demand agent
  isn't restarted.
- "Apply N changes" is off while any change is blocked. "See the
  project.toml diff" shows the whole change.
- **Install review:** when the edits install a library package
  (`settings preview`'s `install`, a `lock --review` document), the
  bar's list shows it under the rows with the Review update page's component
  (one card per package, every file as a diff from nothing, flagged
  lines marked). Apply then needs "I've read the N flagged items" ticked
  when N > 0, and posts the review's hash as `accept_install` with the
  tick. The server runs the preview again and refuses (400, no job) a
  hash that no longer matches, an `accept_install` when the edits no
  longer install anything, or a missing tick; the job then gets
  `--accept-install <hash>`. Without `--accept-install` the CLI installs
  no library package, so a form without it needs no second preview.
- Apply runs `railswitch settings apply --if-hash <hash>
  [--accept-install <hash>] [--restart]` as a project-level job, the
  edit list on its stdin. It writes all the
  edits or none. When it ends ok the list is cleared and the page
  reloads. If project.toml changed after the preview (edited by hand,
  say), the job is refused and nothing is written; the page previews the
  list again and says so.
- The staged list is kept in the browser's `sessionStorage`
  (`rs-staged-<prefix>`), so a reload keeps it; closing the tab drops it.
  Every change posts the whole list to `POST
  /p/<prefix>/settings/preview`, which runs `railswitch --json settings
  preview` (list on stdin) and answers the panel.

**Raw editor** (`/p/<prefix>/settings/file`): the whole `project.toml`
(from `railswitch --json project show`'s `file`) and its hash. Save runs
`railswitch project write --if-hash <hash>` as a project-level job with
the text on stdin: it checks the file loads and validates, writes it,
locks and renders, and puts the old file back if any step fails. If the
file changed since the page read it, nothing is written and the page
offers to reload the file; your text stays in the editor until you do.

Every settings action is a job of the project, so it waits for (and
blocks) the project's other jobs. Its output shows under the sections.

## Images

`/p/<prefix>/images` (`Images` in the header) shows what a worktree
builds. Every `RUN` line in these Containerfiles runs on this machine
during the build, outside the firewall.

- **Worktree:** a list of the worktrees; the base worktree is shown first,
  and picking another loads its chain (`?wt=<slug>`; an unknown slug is a
  404). The Containerfiles are the project's (`containerfiles/` in the
  workspace), so an edit applies to every worktree; the worktree picks
  only the tags shown, which carry runtime versions read from its branch,
  and the note under it says so.
- The project's warnings from `railswitch --json -w <slug> containerfile
  list`, then the **build chain** in build order: step, kind (`base`,
  `addon`, `agent-base`, `agent`, or `image` for a tool or an option's
  image; left out when the page is narrow, and each step stacks when it is narrower still), file, the image's tag with its
  `FROM` images under it, and Edit. A file whose default changed since it was
  ejected (`default_changed`) carries a **default changed** badge that
  opens its editor.
- **New addon:** a name (lower-case letters, digits and `-`) runs
  `railswitch containerfile new <name>` as a project-level job; when it
  ends ok the editor opens on the new file.

**Editor** (`/p/<prefix>/images/edit/<name>`): the file from `railswitch
--json containerfile show <name>` in a text area. "Load from file…" reads
a local file into it, in the browser only (1 MiB at most).

- **Changes from the default (<ref>):** the diff from the built-in default
  to the file (its eject header left out); "Same as the default." when
  there is none to show. A notice says when the default changed since the
  file was ejected. "Reset to default" (after a confirm) runs `railswitch
  containerfile eject <name> --force` as a job; it renders, so the
  running worktrees show "restart to apply". A file `containerfile new`
  made has no default and no panel.
- **Check** posts the text to `POST /p/<prefix>/images/check/<name>`,
  which runs `railswitch --json containerfile write <name> --if-hash <h>
  --dry-run` with the text on stdin: every worktree is rendered with it
  and nothing is written. The panel shows the contract errors, or "Check
  passed" with each image tag that changes, and "Rebuild and restart:
  <slugs>" (off) when running worktrees build a changed tag.
- **Save** is on only when "I've read this file. Every RUN line runs on
  this machine during the build, outside the firewall." is ticked and the
  last Check passed for the text as it is now; an edit after Check turns
  it off again and says so. It runs `railswitch containerfile write
  <name> --if-hash <h> [--restart]` as a project-level job, the text on
  its stdin. The server refuses a Save without the acknowledgement (400).
  When the job ends ok the editor reloads the file; when only its
  restart failed (exit 3) it reloads with "Saved. The rebuild and restart
  failed" above the job's output. If the file changed
  on disk since the page read it, nothing is written and the page offers
  Reload; your text stays until you reload.

## Tidy

`/p/<prefix>/tidy` (`Tidy` in the header, D160) lists what could go, from
`railswitch --json tidy`: each worktree whose PR is merged or closed or
that has been stopped over 14 days, each image of the project
no worktree uses (what `gc` would remove), and each local branch the
Branches page marks as could go (D229), with why and its size, and the
total. A worktree's size is its checkout's (a walk that stops after
200,000 entries shows "≥"); an image's is podman's, shared layers
included.

The page shows at once, with "Working out what could go…", and fetches
the list (`/p/<prefix>/tidy/items`) behind it (D211): the read asks for PR
states and sizes every image, which can take many seconds.

- A clean worktree whose PR is merged or closed, an unused image and a
  merged branch start ticked; a worktree that is only idle (the idle
  time can come from its last commit, a guess), a **dirty** worktree
  (uncommitted changes or untracked files) and an **unmerged** branch
  (its upstream gone or its PR closed, its commits on no other branch)
  you tick yourself. A branch shows no size.
- **Remove selected** asks first, naming each ticked item and what goes
  with it (D317), then runs one project-level job, `railswitch tidy --rm
  <id>...`, which reads the list again and removes only what is still on
  it: a worktree by `wt rm`'s path, an image by `podman rmi <name>`.
  Ticking a dirty worktree needs "Discard their changes" too (the server
  refuses it otherwise, 400), which adds `--force`: that worktree goes as
  `wt rm --force` takes it, with its nvim and agent homes; an unmerged
  branch needs it too. A branch is deleted from this machine only (`git
  branch -D`), never from origin: the Branches page does that. The server
  refuses an id that isn't one of this project's.

## Branches

`/p/<prefix>/branches` (`Branches` in the header, D227) lists the
project's local branches from `railswitch --json branch ls`, newest tip
first. Every worktree shares one repository, so the branches are the
project's. Like Tidy, the page shows at once and fetches the table
(`/p/<prefix>/branches/items`) behind it: the read asks GitHub for PRs.

- A bar: a filter box (by name), **Could go only** with its count, when
  origin was last fetched ("fetched 3 min ago"), **Fetch** (`railswitch
  branch fetch`: `git fetch --prune origin` as a job) and, when any
  branch is behind its upstream and not ahead, **Pull all behind (N)**.
- Fetching on its own (D228): while any page of the project is open, the
  dashboard runs `branch fetch` every 5 minutes, and the Branches page
  fetches before it reads when the last fetch from this dashboard is
  older (after the dashboard starts, too). These fetches are no jobs;
  one that fails shows above the table ("The last fetch, at 12:04,
  failed: …") until one goes well. Nothing is fetched while no page is
  open.
- A row per branch: a tick box (not for the base branch or one checked
  out anywhere); the name with `base`, `≡ stack #N` when it is in a gh
  stack and `unmerged`; the worktree it is checked out in (a link),
  "elsewhere" for a git worktree railswitch doesn't manage; its PR (a
  link, colored by state); its upstream (`↑ahead ↓behind`, `up to
  date`, `gone`, or `—` for none); how old its tip is; why it could go
  (upstream gone, PR merged or closed, merged into the base branch).
- Each row's `⋯`: **Pull** when it is behind and not ahead, after a
  confirm that says when a worktree's files change and when that
  worktree's agent is running; **Delete** after a confirm, **Delete
  (unmerged)** with `--force` for one that isn't merged.
- **Delete selected** runs one `railswitch branch rm <branch>...` job for
  the ticked branches; **Force** adds `--force` (unmerged ones too) and
  **Also on origin** adds `--remote`. Its confirm lists the branches and
  says what goes. The CLI judges each branch again (see
  [`branch ls`](json.md#branch-ls)); one it refuses stays, with why in
  the job's output.
- When a job ends, whatever its result, the table is read again. The
  server refuses a branch value that is empty, starts with `-`, has a
  space or a control character, `..` or `::` (400); the CLI checks each
  again.

## Library

`/p/<prefix>/library` (`Library` in the header) shows one of three
lists, picked by the buttons beside the title (D206): **Packages**,
**Templates** and **Libraries**. The filter keeps the rows whose text has
what you type, in whichever list shows. The **Add** menu has New pack, New
option and Import a package, which open their forms, and Add a library,
which goes to the form under Libraries. The list stays for the browser
tab's session; `#templates`, `#libraries` and `#import` in the address
open theirs. A row opens in place, or beside the list from 1600 px
(D315); clicking it again closes it.

Packages lists those of
`railswitch --json pack ls`: packs, options (with their slot) and agents,
each `built in`, `local` (the workspace's `packs/<name>/` and
`options/<name>/`) or `library <alias>` (a library package,
`<alias>:<name>@N`; from `pack ls`'s `library`, else the ref's prefix).
"In use" marks the refs the project uses
(`used` of `railswitch --json project show`). A library package is
read-only like a built-in (View; a write is refused, 422), can't be the
start of a New pack or New option, and its page says which library it
comes from, with the library's id and last fetch status.

**Import a package** (D114): a folder field and an optional name (`As`)
open `/p/<prefix>/library/import?dir=<path>&as=<name>`, which reads
`railswitch --json -C <workspace> pack import <dir> [--as <name>]` and
shows the package's status, its files with the review component and,
for a used package, "Restart after importing". **Import** needs the tick
when anything is flagged; it posts to `/p/<prefix>/library/import`,
which reads the review again and refuses (400, no job) a path that isn't
absolute and clean, a bad name, a hash that isn't the review's now, a
missing tick or nothing to import; then it runs `railswitch -C
<workspace> pack import <dir> [--as <name>] --accept <hash> [--restart]`
as a project job. An open package has **Export**: a new
folder's full path, posted to `/p/<prefix>/library/export`, which runs
`railswitch -C <workspace> pack export <ref> --to <dir>` as a job.

**Libraries** lists the machine's package libraries
from `railswitch --json library ls`: alias, status chip (`trusted`
green; `unknown-signer`, `rotation` yellow; anything else red; "not
fetched"), repository and branch, library id, and the last fetch (time,
serial, commit, package count). A failed read shows "Libraries
unavailable" and the rest of the page.

- **Fetch** posts the alias to `/machine/libraries/fetch`:
  `railswitch library fetch <alias>`.
- **Trust this key** (a fetch whose `pending.status` is
  `unknown-signer`) shows the fingerprint and "check it with the
  publisher"; after a browser confirm it posts the alias, the
  fingerprint and `kind=trust` to `/machine/libraries/trust`:
  `railswitch library trust <alias> --fingerprint <fp>`. When the
  library already trusts other keys (`known_library`) the box is red,
  says no trusted key vouched for this one, and needs the second
  confirmation "The publisher confirmed this new signer through another
  channel" (`new_signer=1`), which adds `--new-signer`.
- **Confirm rotation** (`pending.status` `rotation`) shows the trusted
  key and the new key it vouches for, and posts the new key's
  fingerprint with `kind=rotation`: `--rotation`.
- The server reads `library ls` again and refuses (400, no job) a
  fingerprint or kind that isn't what waits for that alias now, a
  library with nothing waiting, an unknown alias, and a `known_library`
  trust without the second confirmation.
- **Add library** (URL, alias, optional branch) posts to
  `/machine/libraries/add`: `railswitch library add <url> --alias <a>
  [--branch <b>]`. The server refuses (400) an empty URL, one over 2 KiB,
  starting with `-` or holding a line break; an alias that isn't
  `[a-z][a-z0-9-]{0,19}` or is `local`; a branch with a space or a
  leading `-`. The CLI checks the URL's transport.
- All three are machine-level jobs (`~machine`, like the Signers jobs),
  from your home directory; the Library page shows them in its jobs
  beside the project's, and reloads when one ends ok.

- Picking one (`?ref=<ref>`; an unknown ref is a 404) shows its
  `railswitch --json pack show <ref>`: kind, path, app, slot, runtimes,
  ports, pin, the env it gives, its README, and its files. A local
  package's files open in the editor (Edit); a built-in's open read-only
  (View). A package that doesn't load (no file list) offers its manifest.
- **Add file** (a local package) opens the editor on a new, empty file
  at the path typed: a top-level `Containerfile.<name>`, `deps.allow`,
  `README.md` or `<name>.sh`, or `entrypoints/<file>` or `initdb/<file>`.
- **New pack** and **New option**: a name, and either "blank" or a
  built-in to copy. A copy runs `railswitch pack eject <ref> --as <name>`;
  a blank pack `railswitch pack new <name>`; a blank option `railswitch
  pack new --option <slot> <name>` with the slot picked. When the job
  ends ok the new package's manifest opens in the editor.

**Templates** lists `railswitch --json template ls`: ref, description
and source (`machine`, or `library <alias>`). A row whose ref isn't
`<name>@N` or `<alias>:<name>@N` is left out. A failed read shows
"Templates unavailable" and the rest of the page. Picking one
(`?template=<ref>`; an unlisted ref is a 404) shows its `railswitch
--json template show <ref>`: name and version, the packages it uses, its
content hash, secret names, Containerfiles, one row per question (the
prompt, the `project.toml` path it sets, the default), its `stack.toml`
and README. A template is read-only here; save one from a project's
Settings.

**Package file editor** (`/p/<prefix>/library/<ref>/<path>`): the file
from `railswitch --json pack file show <ref> <path>` in the same editor as
the Images page, without the default panel.

- A built-in's file is read-only: no Save, Check or Delete, and the
  server refuses a write to it (422).
- Save needs "I've read this file. A package's RUN lines run on this
  machine during the build, outside the firewall, and its scripts run in
  the project's containers." for every file but `README.md`. It runs
  `railswitch pack file write <ref> <path> --if-hash <h> [--restart]` as a
  project-level job, the text on its stdin; a new file goes with
  `--if-hash ""` (the file must not exist yet).
- Save also needs a passing Check (`railswitch --json pack file write …
  --dry-run`, the text on stdin), as on the Images page: for any local
  package it says whether the package still loads; for one the project
  uses, also the changed tags and "Rebuild and restart".
- **Delete file** (after a confirm; not for the manifest, nor a file not
  saved yet) runs `railswitch pack file rm <ref> <path> --if-hash <h>` and
  goes back to the package.

The page refuses a ref or path of the wrong shape (404) before anything
runs; the CLI checks the exact list of files a package may have.

## Review update

`/p/<prefix>/review` (the banner's "Review update") shows a package
update waiting under `stack.lock` (a railswitch upgrade changed a
built-in, or a local package was edited outside the dashboard), from
`railswitch --json lock --review`. The project keeps running what it last
accepted until the update is accepted.

- One card per package: ref, kind, status (`changed`, `added`, `removed`,
  `first`), the old and new content hash (12 characters), and "Also
  locked in" the other projects that lock the same content. `first` says
  there is no stored copy of the old content: every file shows as added.
- Each changed file is a `<details>` with its status and flag count: a
  file with flags is open, the rest collapsed. Its unified diff marks
  each flagged line (the flag's line in the new file) in red, with the
  check's name as its title. Flags no diff line shows (a manifest flag,
  line 0, or a binary file's) are listed above the diff.
- **Accept** needs "I've read the N flagged items" ticked when N > 0, and
  offers "Restart after accepting" with the review's `restart`
  worktrees. It posts only the review's hash, the tick and the restart
  box, never file text. The server reads `lock --review` again and
  refuses (400, no job) a hash that no longer matches ("the update
  changed since you opened this page"), a missing tick while anything is
  flagged, or an empty review. Then it runs `railswitch lock --accept
  <hash> [--restart]` as a project-level job. When the job ends ok the
  page goes to the project page. When it exits 3 (accepted, restart
  failed) the page goes there too, with a notice.

## Welcome

`/` while no project is registered is the **welcome page** (D223), for
someone who has just installed railswitch. Once a project exists, `/`
opens a project as before, and the welcome page is gone; its checks stay
on the Machine page. It has three parts:

- **Your machine**: the machine checks (below), loaded after the page.
- **Start your first project**, two ways in:
  - **From a repository**: a URL field that opens `/new?repo=<url>`. The
    form comes filled in and reads the repository at once.
  - **From a template folder**: a path field that opens the template
    review, `/machine/templates/import?next=new&dir=<path>`. With
    `next=new` the review's way back is `/`, and once imported it goes on
    to `/new?template=<ref>` with that template picked. A template already
    here (`same`) links there instead. `next` takes no other value, so it
    can't send the page anywhere else.
  - The templates already on the machine, each a link to
    `/new?template=<ref>`.
- **What happens next**: what a prefix, a worktree, a pack and secrets
  are. Secrets come after Create: the project page's "Set these secrets to
  start" card asks for them.

While there are no projects the switcher's "No projects yet: start here"
links to `/`.

### Machine checks

`GET /machine/checks` is a fragment: `railswitch --json -C / doctor`, so
the host checks only, never a workspace's. It lists the failures first,
then the warnings, each with its detail and its fix in a box with
**Copy**; the passing checks fold into "N checks pass". A failure says
"N to fix before a project can start"; with none, "Ready". **Check
again** reads it anew. The dashboard never runs a fix: most need a
terminal, some root (`railswitch allow-ports`). Nothing waits on the
checks: they show while the rest of the page is usable. `doctor --json`
exits 0 with failures in the document (D223), so the dashboard can read
it; the text form still exits 1.

The welcome page and the Machine page load it into their **Your
machine** box after drawing (doctor takes a few seconds). The header's
Machine menu has **Checks**, which opens `/machine#checks`.

## Machine

`/machine` (`Settings` in the header's Machine menu; no project needed)
is a list of sections that open in place, as in [Settings](#settings)
(D318): Your machine, Browser extension, Recordings, Orchestrator config,
Library signers, Templates and Office set. Each heading says what the
section holds, in yellow when it needs you ("2 to fix before a project can
start"). The page opens on the section its address names
(`/machine#templates`), else the one last open in this browser tab, else
**Your machine**, the machine checks above. It has a
**Templates** section (D113): the templates from `railswitch --json
template ls`, and **Import from a folder**, a path field that opens
`/machine/templates/import?dir=<path>`. That page reads `railswitch
--json template import <dir>` and shows the template's status (new, or
which version it replaces), its warnings and its files with the review
component. **Import** needs "I've read the N flagged items" when
anything is flagged; it posts the folder and hash to
`/machine/templates/import`, which reads the review again and refuses
(400, no job) a path that isn't absolute and clean or holds a control
character, a hash that isn't the review's now, a missing tick, or a
template with nothing to import (`same`, `older`); then it runs
`railswitch template import <dir> --accept <hash>` as a machine job
(`~machine`), the path one argv element. New project's template picker
links here.

**Orchestrator config** names the folder of the saved orchestrator config
of each agent package, with the skills and other files in it, from
`railswitch --json orchestrator config ls` (D279).

It also has a **Library signers** section: the SSH keys trusted to sign each package library,
from `railswitch --json signer ls`. Its text says what a package library
is, that only someone else's library needs a signer, and what Distrust
and Revoke mean; the **Trust a signer's key** form below it says it is for
a publisher who hands over the public key, since Trust this key on the
Library page covers the usual case (#276). Each library lists its trusted keys
(fingerprint, key type, added date; never the key material, and no
comment: `signers.toml` keeps none) and its revoked fingerprints. Library
ids, key types and fingerprints are escaped like any other text.

- **Distrust** asks for confirmation in the browser, then posts the
  library and fingerprint to `/machine/signers/rm`, which runs
  `railswitch signer rm <library> <fingerprint>` as a job. The server
  answers 400, no job, for a library id that doesn't match
  `[a-z0-9][a-z0-9./_-]{0,199}` (or holds `..`) or a fingerprint that
  isn't `SHA256:` and 43 base64 characters. A distrusted key can be
  trusted again.
- **Revoke** asks for confirmation (the key is never trusted again for
  the library, and that can't be undone from the CLI), then posts to
  `/machine/signers/revoke`, which runs
  `railswitch signer revoke <library> <fingerprint>` as a job. Same 400
  checks as Distrust.
- **Add key** posts a library id and one pasted public key line to
  `/machine/signers/add`, which runs `railswitch signer add <library> -`
  with the key as the job's stdin, never argv. A key over 16 KiB, with
  more than one non-empty line or a control character is refused (400).
- These are machine-level jobs, keyed `~machine` (no valid prefix, so no
  project's jobs mix in); one runs at a time, and the page shows them
  below the sections.

It has a **Browser extension** section (D257, `docs/extension.md`):
how to install the extension (the release downloads, or `railswitch
extension path` for a build from source), and its token. **Show token**
fetches `GET /machine/extension-token` (made, 0600, when there is none)
and shows it with **Copy**; the page never holds it otherwise. **New
token**, after a confirm, posts `/machine/extension-token/new`, which
writes a new one, so the old one stops working at once.

Its **Recordings** section (D266, `docs/recordings.md`) has **Prepare
recordings**, which posts `/machine/recordings/prepare`: a machine job
running `railswitch machine transcribe`, which builds the transcription
image now, so the first recording doesn't wait for it, and does nothing
once it is built.

## Docs

Every page's header has **Docs ↗** (#205): the user guide
(`docs/guide/README.md`) on GitHub, in a new tab. It is the `main`
branch's, so it can describe features newer than the railswitch running.

## Reporting an issue

Every page's header, and the Virtual Office's HUD, has **Report issue ↗**
(D190). It opens `/issue` in a new tab, which redirects (303) to GitHub's
new-issue form for railswitch with the body filled in: *What happened*,
*What did you expect*, then the railswitch version and the page's route
pattern, such as `/p/{prefix}/settings`. The pattern comes from the page's
same-origin `Referer`; a path no `GET` route matches reads `unknown`. No
project prefix, worktree slug, log or `doctor` output goes in. You read and
edit everything on GitHub before you submit it.

## New project

`/new` creates a project. Open it from the switcher ("New project…", the
last entry) or from the welcome page. `?repo=<url>` fills in the
repository and reads it at once; `?template=<ref>` picks an installed
template (one not installed picks nothing). The page has two
panels: step 1 on the left, step 2 on the right. Nothing is created
until you press Create project.

**Step 1: Pack and options**

- **Repository**, **Base branch** (empty: the repository's default
  branch), **Project name** (empty: the folder's name), **Prefix**
  (lowercase letters and digits, 2–16, starting with a letter, unused on
  this machine) and **Workspace folder**. The folder starts as
  `~/workspace/<prefix>` and follows the prefix until you edit it.
- **Start from a template** (above Read the repository) offers the
  templates of `railswitch --json template ls`. Picking one posts it to
  `POST /new/template`, which reads `railswitch --json template show
  <ref>` and answers the Pack card for it: the template, its packages,
  and one field per question (`answer-<key>`), prefilled with its
  default; the Containerfiles it brings. Picking a template unticks the
  Tools and agents boxes (the template's own stand) and turns Read the
  repository off; picking "None" puts the empty Pack card back.
- **Read the repository** runs `railswitch --json project detect <repo>
  [--branch <b>]` while you wait (it fetches only the files the packages'
  detection rules name, up to 2 minutes; the dashboard stops a read that
  runs too long with SIGTERM, then SIGKILL 3 s later, so its temp dir is
  removed). git's error shows under Repository. An empty Base branch is filled with the branch it read.
- **Pack:** the pack it matched, with the files that matched, and a
  picker of every pack (`railswitch --json pack ls`). When no pack
  matched, the card says "No pack matched; pick one". Picking a pack
  reads the repository again with `--pack <ref>`, which resets the slots.
- One row per slot, labelled by where its package comes from: "Read from
  the repository · <evidence>" or "Pack default". "Change" opens the
  choices: the options of that slot that work with the pack (`works_with`
  `*` or the pack's name), and `none`. A changed row shows `→ <new>` and
  "Changed by you · the repository suggests <ref>" (or "the pack default
  is <ref>"). "Add service" adds an extra key (D81) with any option that
  works with the pack.
- **Tools and agents:** Neovim, and one box per agent package `pack ls`
  lists; the package with `default = true` starts ticked. With no box
  ticked the project gets no agent (`--agent none`), from a template
  too: a template never brings an editor or agents (D112).
- A slot changed away from what the repository suggests adds a warning:
  "<Slot>: you picked <X>, but the repository suggests <Y>."
- **Next: review** runs the dry run (step 2). It is off until a pack or
  template is chosen and the prefix and folder are filled in.

**Step 2: Review and create**

- `railswitch --json project new <dir> --repo <repo> --prefix <p> [--name
  <n>] [--branch <b>] --pack <ref> --option <key>=<ref>… [--tool nvim]
  (--agent <name>=<ref>… | --agent none) --dry-run`; from a template,
  `--template <ref> --answer <key>=<value>…` in place of `--pack` and
  `--option`, one `--answer` argv entry per question in the template's
  order. The server reads `template show <ref>` first and refuses (400,
  nothing run) an `answer-<key>` the template doesn't ask, an answer
  without a template, a value with a line break, and a malformed or
  `local:` template ref. A refusal (a prefix in
  use, an existing `project.toml`, an option that doesn't work with the
  pack) shows at the top, and Create project is off.
- From a template (the dry run's `template`): its ref and sha256, and
  each question with the answer the project gets, its key and, when it
  differs, the default.
- Each worktree gets: its routes, its containers with their roles, and
  the app's env names. Then the render warnings, the `project.toml` it
  writes (read-only) and the steps Create runs.
- Any change to step 1 after a review marks the review stale and turns
  Create project off until you press Next: review again.
- When the project installs a library package (the dry run's
  `install`), step 2 shows its Install review, as in Settings, and
  Create project needs "I've read the N flagged items" when N > 0.
  Create posts the review's hash as `accept_install`; the server runs the
  dry run again and refuses (400, no job) another hash or a missing
  tick, then adds `--accept-install <hash>`.
- "Start <slug> when it's created" (on) adds `--up`. A project with
  secrets is created but not started (`up` would refuse them): the
  project page opens with its Secrets to set card.
- **Create project** runs the same `project new` command without
  `--dry-run` as a project-level job of the new prefix, from your home
  directory; a second create of that prefix is refused while the first
  runs. Every value is its own argv entry: a repository URL with spaces
  or `;` is passed as typed. When the job ends ok the page opens
  `/p/<prefix>`. When it fails, the page asks `GET /new/registered?prefix=<p>`
  (a fresh `project ls`) whether the project exists; if it does (exit 3:
  created, but `up` failed), the page opens `/p/<prefix>` and says that
  `up` failed, with its output in the project's jobs. Otherwise the form
  keeps its values and the job's output below says what was left and the
  command that removes it.

The page refuses (400, nothing run) a repository, branch, name, prefix,
folder or pack that starts with `-` or holds a line break, a prefix that
breaks the rule above, and a folder that is neither absolute nor under
`~/`.

## Links

The app has a button of its own, on the worktree's row and in its head.
The rest are the head's **Also open** line and the menu beside the row's
App, in this order:

1. **App**, the button: `http://<worktree host>/`.
2. The project's own `[[links]]` from `project.toml`, in file order. They
   apply to every worktree:

   ```toml
   [[links]]
   label = "Flipper"
   url = "{worktree.host}/flipper"
   ```

3. The packages' links: the pack's, then each option's in slot order, then
   enabled tools', each in file order (VNC, mail previews, routes …).
4. **Review app**, when `pr ls` finds one (the PR's GitHub deployment).

The PR is a link in the head and in the row, and Dozzle is **All logs** by
the Services heading.

Placeholders `{worktree.host}`, `{worktree.slug}` and `{branch}` are
expanded; a URL without a scheme gets `http://`. A stopped worktree shows
none but Review app. All open in a new tab.

The overview's `links[].group` names where a link comes from: `app`,
`project` or `pack` (the pack's, options' and tools').

To hide package links you don't use, list their labels at the top level of
`project.toml` (above the first table):

```toml
hide_links = ["Routes", "Mailer previews"]
```

A label no pack, option or tool link of the project carries is an error
at render (`hide_links: no package link labelled …`), which catches typos.
Run `railswitch render` (or `up`) after editing `project.toml`.

## Sorting

Click a column head of the worktrees (Worktree, Agent or Pull request);
clicking the active one reverses it.

| Key | Order (ties by name) |
|---|---|
| name | the base worktree first, then by slug |
| pr | PR number, highest first; worktrees without a PR last |
| agent | permission, question, reply, your turn, working, idle, off |

The choice is remembered per project in the browser's `localStorage` and
sent as `?sort=`: `name`, `pr` or `agent`, with a leading `-` when
reversed (`?sort=-pr`). An unknown value is `name` (`running` among them:
the list's groups order by state, D170). The sort orders each group.

## Keys

| Key | Does |
|---|---|
| ↑ / ↓ | on the worktree page: move the selection; the URL follows. On a button, a link or an open menu, and on every other page, they scroll |
| `a` `s` `g` `t` | the worktree selected: open its app, a shell, its agent (or the question it waits on), run its tests (D317). Each presses its row's own button |
| Tab, first | **Skip to the worktree**: past the header and the list to the worktree's buttons |
| `P` | the project switcher: projects with worktree, running and ◆ counts; typing filters projects and every project's worktrees |
| `1`–`9` | in the switcher (filter empty): jump to that project |
| `:` | the command palette (any project page; the worktree list's hint says so) |
| Esc | close a dialog, a menu or a message |
| Enter | in the palette: run the highlighted line (a task in a terminal panel or as a job, as "in a terminal panel" says) |
| Shift+Enter | in the palette: run the task in a desktop window (`task --new-term`) |

## Terminals

**Shell** and **Agent**, on a worktree's row and in its head, open a live
terminal in the page (D149); nvim is in the head's Shell menu. Several can
be open at once, and one already open is shown again rather than opened
twice. A panel belongs to its worktree (D191): it shows only while that
worktree is shown, and switching to another worktree hides it without
ending it. A shell, nvim or a task shows on the **Terminals** tab (D205),
which opens with it and counts the worktree's open ones; no other tab
shows them. Removing a worktree closes its panels.

They share one panel there (D311): its header has a button for each, and
the one picked fills the panel while the others keep running. Closing one
shows the one opened before it.

While a terminal shows, the worktrees fold into a row of tabs above it
(D311; not from 1600 px, where the list stays beside it unless you hid
it, D313), each in its color with its name and a mark when it needs you; a
click shows that worktree; more tabs than fit scroll sideways. The filter and the usage
chart hide, so the terminal gets the window. The head keeps its size, so the
tabs under it don't move (D329); only on a phone does it shrink to one line. **Show the
list** goes back to the Overview tab; the terminal keeps running.

A terminal outlives the page (D205). Its program runs in the dashboard, not
in the browser tab, until you close its panel (**Close**) or it exits:
opening Settings, Tidy or another project, reloading, or closing the
browser tab leaves it running, and nothing asks first. The worktree page
shows the project's terminals again when it loads, each when its worktree
and tab are shown, with what it printed meanwhile (the last 1 MiB; a
full-screen program is made to draw again). A program that exited while
no page showed it keeps its last output and exit code for the next page,
once. Restarting the dashboard ends them all. One terminal has one page:
opened in a second browser tab, it leaves the first, which says so and
offers **Retry**.

The Virtual Office's desk and agent panels show these same terminals: a
shell, nvim or agent opened there is the one the worktree page shows, and
closing an office panel leaves it running. End it with **Close** on the
worktree page, or from **N of 8 open** in the header.

While a page is sent what a terminal printed before, it sends the program
nothing: the program's earlier questions to the terminal (its size, its
colors) are in that output, and a second answer would arrive as typing.

An agent's terminal (from the Agent card or button) shows the Agent
tab first and shows only there. There the worktree's agent terminal
takes the Agent card's place and the window's height below the tabs,
until it is closed; the card comes back then. Every worktree can have its
own agent terminal open at once. While the worktree's nvim runs and
`[tools.nvim]` sets `config_repo`, the Shell menu has **Update nvim
config**: it asks first (a restart drops unsaved buffers),
then runs `railswitch nvim update --restart` as a job shown in Jobs, which
pulls the shared config and restarts this worktree's nvim when the config
changed (D245, `docs/nvim.md`). The menu
ends with **Open a desktop window**, the `terminal` action below: a window on the
desktop, not in the page.

| Terminal | Runs | When its panel is closed |
|--------|------|-----------------------|
| **Agent**: the running agent, else the default; any other from its row on the Agent card | `railswitch agent <name>`. One agent runs per worktree (D62): with another one running, the panel shows its refusal | a service agent keeps running in its session (rejoin with the button or `railswitch agent`); an on-demand agent stops |
| **nvim** (when the worktree runs nvim) | `railswitch nvim` | nvim keeps running; only this UI goes |
| **Shell** | a login shell in the app container (`railswitch exec`, bash when the image has it, else `sh`) | the shell ends |
| a task from the `:` palette ("in a terminal panel", or marked ▣: `terminal_tasks`, D175) | `railswitch task <name> <args…>`, the name checked against the worktree's tasks and the args split like the job's (`tty/{slug}/task?task=<name>&args=<args>`) | the task is hung up, its container with it |

Each panel is a terminal like any other: keys arrive as you type (slash
suggestions, menus, arrows, Esc), the program follows the panel's size,
and the dashboard's colors apply. An nvim panel runs `railswitch nvim` with
`NVIM_BACKGROUND` set to `light` or `dark` by its background, for the
`nvim-attach` hook ([nvim.md](nvim.md#hooks)). The font is the first installed of Maple
Mono (its Nerd Font builds first, so icons and prompt glyphs draw) and
JetBrains Mono, else the system's monospace. Character widths follow Unicode 11
(xterm.js's unicode11 addon), as tmux and the programs in the container count
them: an emoji is two columns, so a redraw after one lands where it should.
A program's copy over OSC 52 (nvim's `osc52` clipboard provider, an
agent's copy command) goes to the browser's clipboard (xterm.js's clipboard
addon), as kitty allows by default; a request to read the clipboard gets an
empty answer, so a program in a container never sees what you copied
elsewhere. The browser allows the write on `railswitch.localhost` (a secure
context); Firefox only shortly after a key press in the page, so a copy a
program makes on its own may not arrive.
Links (D240): a URL in the output (xterm.js's web-links addon) and an OSC
8 hyperlink (`ls --hyperlink`, `gh`, an agent's) open in a new tab on
**Ctrl-click** (Cmd-click on macOS); a plain click goes to the program, as
before (tmux, nvim), and a Ctrl-click on a link doesn't (nvim would take it
as a jump to a tag). A URL wrapped over rows opens whole. Hovering one shows where it goes, since an OSC 8 link's
text can say anything. Only `http:` and `https:` URLs open; `javascript:`,
`data:`, `file:` and every other scheme stay text. An agent's tmux passes
OSC 8 through (`terminal-features ',*:hyperlinks'`, tmux 3.4 and later; an
older tmux shows the link's text only); an agent already running picks it
up when its container restarts.
When the program exits the panel closes (D216): a shell's, an agent's or
nvim's when it ended well (exit 0), and a shell's you pressed a key in
whatever its code; its button opens it again. A task's panel, an
agent's or nvim's that failed, and a shell's that failed before any key
(it could not start) stay and show `[exited N]` and **Reopen**, so what
they printed can be read. If the
dashboard restarts (a new railswitch
binary), **Reconnect**: the agent and nvim pick up where they were, a shell
starts afresh. railswitch's own refusals (another agent running, unset
secrets) print in the panel before `[exited 1]`. In a service agent's panel `Ctrl-\` detaches,
as in a terminal: the agent keeps running and the panel closes.
In an agent's panel Shift+Enter is sent as an extended key (CSI u), and the
agent's session server has tmux's `extended-keys` on, so the agent sees
Shift+Enter (a new line) rather than Enter; a host terminal attached with
`railswitch agent` gets the same when it supports extended keys.
kitty is not one: tmux asks the terminal for xterm's modifyOtherKeys, which
kitty ignores, so through the session kitty sends Shift+Enter as a plain
Enter. Map it in `kitty.conf` (`map shift+enter send_text all \x1b\r`);
the agent takes the ESC Enter as a new line.

A click on a tab takes the focus to the terminal it shows (#243), and so
does a click on a worktree in the list, once its page shows (#251): with
the Agent tab open, the agent's terminal. So does coming back to the page
(from Notes, say, or by a reload) on a tab that shows one. ↑↓ in the list leaves the
focus in the list.

The browser keeps `Ctrl-W`, `Ctrl-T`, `Ctrl-N` and `Ctrl-Tab` for itself.
A `Ctrl-W` meant for the shell closes the browser tab, and the terminal
keeps running: open the dashboard again and it is there.
**Maximize** (then **Restore**) makes the panel fill the window; Esc
stays in the terminal. To fill the screen as well, use the browser's own
fullscreen (F11), which Esc doesn't end. The dashboard doesn't use the
page fullscreen API: Esc always ends it in Firefox.

While any terminal runs, the header shows **N of 8 open** on every page: the
terminals running across the dashboard, every project's. It opens a list
of them, each with its project, its worktree (a link to its page) and what
it runs, and **End**, which ends its program as its panel's Close does. A
click anywhere else on a row goes to that terminal: its worktree's page,
on the Agent tab for an agent and the Terminals tab for any other. A page
showing that terminal says "this terminal was ended". A program that
exited with no page showing it is listed as exited until its worktree page
has shown its end.

Limits: 8 terminals running at once across the dashboard, hidden ones and
those no page shows included (the ninth says "8 terminals are running: end
one from the header's list");
a peer that stops answering pings for 10 s (a dead `ssh -L` tunnel) is
dropped, and its terminal keeps running for the next page. A page that
gets only the end of a long output is first sent the modes the program
set (alternate screen, mouse, bracketed paste); a program that set
anything else at its start and printed over 1 MiB since may need
restarting. Nothing a terminal carries is logged, and its kept output is
only in the dashboard's memory. The
terminal is
xterm.js drawn on a canvas, WebGL its fallback (the CSP blocks its DOM
renderer; the canvas draws crisper text than WebGL in Firefox-family
browsers): a browser with neither says so in the panel.

## Actions

Every action is a job (below).

- **start, restart, stop** run `railswitch up|restart|stop` in the
  worktree, as the worktree's state allows: a stopped worktree offers start; a
  running one restart and stop; a partial or failed one all three.
- **Agent config** (first on the worktree's Settings tab; D284, D286, D331)
  reads `agent ls` for the worktree and, per agent with `[config] paths`,
  `agent default changes <agent>`. It loads after the rest of the tab
  (`GET /p/<prefix>/<slug>/agent-default`), since comparing takes longer. Per
  agent it says whether the project uses the config for all projects or its
  own, and where that was last saved from. Then come the unsaved changes, each
  with a tick (set when `pick` is), **runs commands** or **replaces a newer
  version** where they apply, and its difference folded under it.
  **Save N changes** runs `agent default promote <agent> --hash=<hash>
  [--shared] --item=<item>… [--all]` with what is ticked, and is off while
  nothing is. **Save for** picks all projects (`--shared`) or this project
  only; a project with its own config has no such choice and saves to that.
  **Also update this project's other worktrees** is `--all`, not ticked at
  first, since it replaces what isn't saved in them. When the list changed
  since it was shown, the command refuses and the toast says so. The section
  reads its list again when any of its jobs ends.
  Under it, each asking first: **Replace with the saved config…** (`agent
  default apply <agent>`), **Update every worktree…** (`--all`) and, for a
  project with its own config, **Use the one for all projects…** (`agent
  default rm <agent>`), with **Compare** for the list against that one
  (`?shared=<agent>`), which has a Save of its own.
  Applying takes effect at the agent's next start: until then (`agent ls`'s
  `default_pending`) the section says so instead of listing changes, with
  **Stop <agent>** while it runs. An agent that never ran in the worktree has
  nothing to compare, and the section says that.
  The count, on the Settings tab and the Agent card, comes from `GET
  /p/<prefix>/<slug>/agent-default-unsaved`, which the page asks after the
  detail is shown and at most once a minute per worktree.
- **Snapshots** (the Database tab, shown when the worktree has a data
  service; D157; the down dialog's `snapshot` link opens them as a
  dialog) read `railswitch --json db snapshot ls`: each snapshot with when it was taken and its size,
  **restore** (asks first: what the databases and storage hold now is
  lost; `db snapshot restore --yes <name>`) and **delete** (asks first;
  `db snapshot rm <name>`), and **Take a snapshot** with an optional name
  (`db snapshot [<name>]`, a timestamp by default). The dashboard restores
  or deletes only a name the list it read holds. Take, restore and the
  starting data's **Use this worktree's data** need the database
  running: while the worktree is stopped they are greyed (#255), and the
  tab reads its content again when the worktree starts or stops.
- **Delivering requests** (D300, D306): when `overview`'s `requests.next`
  says that a worktree's requests can move on, the dashboard runs `agent
  request next` as a job (that is its label), once per agent status `ts`
  and list (a job of that worktree already running: at the next overview).
  They can when the open request's turn is over: its agent is `idle` or
  `done` for 5 s, or stopped. With none open and one waiting, not paused,
  they can when the agent is free: `idle`, or its turn over without a
  question to you, or its last request reported done or cancelled. An
  agent that is off is started this way only when a request was sent
  since, once. `next` checks the same again, marks the open request from
  the agent's report, and types the first waiting one through `agent
  prompt`. An agent working, or waiting on a permission or a question, is
  never typed into, and a delivery that fails leaves the request waiting.
  Each delivery shows in Jobs. `next`
  types one line before the text, the state now of the worktree's pull
  request (D213): "Pull request status: #123 open (draft), head `abc1234`.
  Checked 14:02." (open, draft, merged with when and by whom, closed, or no
  pull request for the branch). When `gh` fails or takes over 5 s the line
  says the state is unknown and to run `gh pr view`; the request is typed
  all the same. A project on no GitHub repo, or a line that would take
  the text past 4096 bytes, gets no line; nor does a text that starts with
  `/`, a command, which must come first (D276).
- **Open a desktop window** (at the end of the Shell menu) runs `railswitch
  term`: a new terminal tab or window on the host with your shell in the
  worktree's folder.
- **nvim** and **agent** (the cyberpunk office's desks) run `railswitch nvim
  --new-term` and `railswitch agent --new-term`.
- **Stack branch** (with a gh stack): a click on another open branch of
  the stack runs `railswitch stack switch <branch>` (`git switch
  --no-guess` through a private copy of the repository's git config: no
  hook, filter or fsmonitor a container wrote runs on the host); the
  dashboard refuses a branch the stack it last read doesn't hold. While
  the job runs, the branch shows `◐ switching…` and no branch is a link,
  so a second click can't start another switch. When
  the job ends ok the page marks the branch HEAD at once, reads that
  worktree's stack alone without GitHub's details (`-w <worktree> stack
  ls --no-detail`, keeping the checks and review it last read for the
  same PRs), and then the PRs and every stack in full behind it; when it
  fails, the branches are links again and its output is in Jobs. A
  checkout in a terminal does the same once the overview shows it. A
  stack read that began before the checkout, so it still saw the old
  HEAD, never replaces the stack shown (#256). An overview that still
  shows the old branch counts as one read before the switch for 10 s;
  after that it wins (a checkout elsewhere undid the switch). Everything else (`gh stack up`, `push`,
  `rebase`) you run with gh stack in the worktree.
- **Get its stack** (D230; the head's `⋯`, when the worktree's PR is
  open or draft, its branch is in no stack the dashboard read, and gh
  stack is installed): after a confirm, `railswitch -w <worktree> stack
  checkout <pr>` as a job, with the PR number the dashboard read (the
  server takes none from the form; 422 when there is none). For a PR to
  review that someone built in a stack, it fetches every branch of the
  stack and checks the PR's out; for a PR in no stack the job says so.
  When the job ends, the worktree's stack is read at once (its branch
  often stays the same), so the stack card shows and the item goes.
- **New worktree:** branch (required), name (optional) and "up after
  adding" (ticked by default) → `railswitch wt add [--name <n>] [--up]
  <branch>`.
- **down…** (every worktree, the base too): the dialog says what goes,
  its containers and its volumes (database, cache, storage), and what
  stays: the checkout, its branch and the project's shared volumes. With
  a data service it links `snapshots…` to keep the database first.
  Confirming → `railswitch -w <slug> down --yes` (the dialog is the
  confirmation). The next start begins with empty data, seeded from
  `db-dumps/`, and runs `[hooks] create` again.
- **rename…** (D336; not offered for the base worktree): a dialog asks for
  the new name → `wt rename <slug> <name>`, with `--up` when the worktree is
  not stopped, so it starts again. The page moves to the new address when the
  job ends.
- **remove…** (not offered for the base worktree; it reads "PR merged:
  remove…" once the worktree's PR is merged): the dialog reads `railswitch --json wt ls` for the dirty flag
  and lists what goes: the checkout, its containers and volumes, its nvim
  and agent homes. A clean worktree → `wt rm <slug>`. A dirty one needs
  "Discard changes" ticked and the worktree name typed →
  `wt rm --force <slug>`.
- **Refresh PRs** runs `pr ls` now instead of waiting for the next read
  (up to 5 min with no checks running and no push in the last 3 min,
  D235, D252).
- **PR page** (by the PR line, D152; `/p/<prefix>/<slug>/pr`) shows the
  worktree's PR from `railswitch --json pr show`: title, state, branches,
  labels, checks (each with its log), review and merge state, the
  description, reviews and comments (their Markdown made into headings,
  lists, code, quotes, bold, italics and http(s) links, never into markup),
  and the changed files. Its actions run as jobs on the PR number the page
  showed: **Ready for review** (a draft), **Rerun failed checks** (failed
  Actions runs), and, with a method the repo allows, **Merge now** and
  **Merge when ready** (`--auto`, when the repo allows auto-merge), or
  **Add to merge queue** when the base has one; merging asks first. The office's PR station and the desk panel
  open it.
  **Review threads** (the conversations on lines of the diff, unresolved
  first) show the end of their diff hunk and their comments; each has
  **Reply**, **Resolve** or **Unresolve**, and **Send to agent**, which
  makes the thread a request for the worktree's agent (`pr agent`,
  D300): the agent gets it once it is free, and is started when it is
  off. **Send all unresolved to the agent** makes one request of every
  open thread, as much as fits in one input (4096 bytes; the rest are
  counted and pointed to on GitHub). The page also adds a **Comment** to the
  conversation and submits a **Review** (comment only, request changes,
  approve). Typed text goes to `gh` on stdin, never in its arguments.
- **Command palette** (`:`, D155; `/p/<prefix>/<slug>/tasks`, or
  `/p/<prefix>/palette` on a page with no worktree selected): one list,
  filtered as you type, each line with its kind: what the selected
  worktree **opens** (its app, a shell, the request that needs you, its
  agent, nvim and its other links, D317), its
  **tasks** (`railswitch --json task ls`), its **actions** (the Actions
  buttons of its detail, posting to the same URLs), the project's
  **worktrees** and its **pages** (worktrees, images, tidy, library, settings,
  notes, office, machine settings). The filter is fuzzy: its letters in
  order, spaces ignored, so `pgset` finds "page settings"; the best match
  is first (letters that start words or run together), ties in the list's
  order. A typed kind word (`open`, `task`, `action`, `worktree`, `page`) filters
  to that kind. Tasks keep the
  "args" field, split like a shell (quotes and backslash, no expansion),
  and "in a terminal panel", ticked unless this browser last unticked it
  (kept in its local storage). Enter or a click runs the task as the box
  says: ticked, `railswitch task <name> <args…>` in a terminal panel in
  the page (Terminals, below; interactive tasks such as `console` need a
  terminal); unticked, the same as a job with its output under Jobs.
  Shift+Enter or Shift+click opens it in a desktop window instead
  (`railswitch task --new-term`). A task marked ▣ (`terminal_tasks`, D175)
  always gets a terminal: while it is highlighted the box shows ticked and
  can't be changed, and says why.
  Enter on an action starts its job;
  on a worktree or page it opens it. With a worktree selected, when no task
  is named exactly what the filter says, the list ends with "new task
  <filter>…" (Enter on it, the first line when nothing else matches, or a
  click): the Settings page's Tasks section with that name filled in.
- **Cancel** on a running job stops it.

## Jobs

- A job is a child `railswitch -C <workspace> [-w <slug>] <args>` in a
  `systemd-run --user --scope` named `railswitch-job-<id>.scope`, so
  restarting the dashboard doesn't kill a running `up`. It gets the session's display, SSH agent and terminal
  variables from `systemctl --user show-environment`, plus `NO_COLOR=1`,
  which keeps its log plain. A job that opens a terminal window (terminal,
  nvim, agent, a task in a window) gets no `NO_COLOR`: the window's
  programs inherit it, and lazygit there drew no color.
  Its stdin is `/dev/null`, except for the settings jobs: their edit
  list, secret value or project.toml text is written to the child's stdin
  and kept nowhere else (not the job's label, log, page or events).
- One job at a time per worktree; a project-level job (`wt add`) blocks the
  whole project. A second request answers "busy: <running job>". Adding a
  proposal's worktree waits only for other project-level jobs (D289). A
  recording's processing is a **side job** (D270): it neither waits for
  the worktree's other jobs nor holds them up, since it waits its turn
  on the machine itself and touches only the request's own files.
- A worktree's Jobs list shows its own jobs, the project-level ones and
  those of removed worktrees (so a `wt rm`'s output stays visible).
- Cancel sends SIGTERM to the job's process group, SIGKILL 3 s later.
- On the worktree page a job's output is a fold, open while it runs and
  after it fails or is cancelled; a job that ended ok shows it closed
  when the page loads (D170). Live updates keep each fold as it is, so a
  job you watched run keeps its output open after it ends, and one you
  open or close stays so. Other pages show
  every job's output open: there it is the result.
- A button that starts a job on the worktree page (start, stop, restart,
  a task, Logs…) shows "Running: <job>. You can keep working; its output
  is under Jobs." at the bottom right, until the jobs list shows the job
  ended; then "<job>: ok" (or failed, cancelled) replaces it (D211). A
  click hides it, and so does choosing another worktree, whose jobs list
  doesn't hold the job.
- States: running, ok, failed (with the exit code), cancelled.
- The hub keeps the last 5000 lines and 4 MiB per job (lines cut at 64 KiB,
  ANSI escapes stripped); the page shows the last 500 with "… N earlier
  lines". The full output is in
  `~/.local/share/railswitch/dashboard/jobs/<id>.log` (0600), truncated past
  8 MiB with "… output dropped".
- The last 20 jobs are kept; older finished ones and their logs are
  dropped. Logs from a previous dashboard run are deleted at start, except
  a log whose job is still running (its scope, by exact name, is active,
  D200): the new dashboard keeps capping it as it does its own jobs,
  without showing it, and deletes it when the job ends.

Messages (job started, a refusal) show bottom right for a few seconds,
above an open dialog too.

## Notifications

- Click `Notifications` in the header's Machine menu once to let the browser decide; the
  button disappears after that.
- A notification fires when a worktree's agent moves into needs
  permission, has a question, is waiting for your reply, or your turn, from
  any other state: title `<project> / <worktree> needs permission` (or
  `has a question`, `is waiting for your reply`, `your turn`), body the
  agent's message (200 characters). A request that needs you or ended
  without a report does too (`needs you`, `ended a turn without a report`),
  with its summary; the turn that ends while a request is in progress
  doesn't notify by itself. Clicking it focuses the tab and selects
  the worktree. One notification per transition; an agent that stays
  waiting doesn't repeat.
- The first poll of a project after the dashboard starts is the baseline:
  agents already waiting then don't notify (the strip and the header count
  show them).
- Notifications and the tab title count need an open dashboard tab; there
  are no desktop notifications without one.
- Polling: `railswitch --json overview` every 2 s for a project with a page open,
  every 10 s for the others (so their waiting agents reach the strip);
  `railswitch --json pr ls`, then `railswitch --json stack ls`, for a
  project with a page open (D235), or whose orchestrator runs and has a pull
  request to follow up (D326): when the page opens, then every 5 min,
  or every 60 s while a PR the page shows (a worktree's or a stack
  branch's) has checks running, the last read failed, or for 3 min
  after a push (D252: an overview whose `pushed` moved for a worktree
  other than the base, on the branch it was on, so a push from a
  terminal or a fetch that brought someone else's; the PRs are read
  5 s after it, once it stops moving, then every 60 s, so CI that has
  not registered its checks yet still shows as it starts) (every such
  project's PRs first, each shown as soon as `pr ls` answers, then the
  stacks); at once after a merge, auto-merge, mark ready, re-run or
  review the dashboard ran, and when an overview shows a worktree on another branch than
  the one before (D210: a `git switch` in a terminal; the stack shows the
  new branch as current meanwhile, and the head's PR line the new
  branch's PR as its stack last had it, else none, D236; a `pr ls` read
  before the switch is not shown);
  `railswitch --json stats` of the selected worktree every 10 s, by the
  page itself (`GET /p/<prefix>/<slug>/stats`) and only while its tab is
  visible: one `podman stats` per looking tab, not per worktree.
  A request for a prefix the project list lacks reads `project ls` again
  only when the list is 5 s old or older; until then it is a 404.

## Appearance

`Appearance` (the header's Machine menu, D334) has the theme, its colors and
the fonts. The page follows the system's light or dark setting. Each mode has
a preset ("Theme" in the dialog) and the colors changed from it.

- Presets: `wall` (the default, D312), `flexoki`, `catppuccin` (Latte and
  Mocha), `gruvbox`, `kanagawa` (Lotus and Wave), `rosepine` (Dawn and Main),
  `tokyonight` (Day and Night), `github`, `paper`, `solar`, `contrast`. Each
  has a light and a dark side; the two modes can use different ones. A theme's
  own color is darkened or lightened where it would be too faint as text.
  In each the cards stand apart from the ground they lie on, and every
  text color is at least 4.5:1 on both (D319).
- `bg` is the page's ground and `bg2` the parts set into a card; the cards
  are a paler `bg2` in light and `bg2` itself in dark.
- Editable tokens: `bg`, `bg2`, `text`, `muted`, `accent` and eight hues:
  `red`, `orange`, `yellow`, `green`, `cyan`, `blue`, `purple`, `magenta`.
  `sel` and `border` are fixed by the preset.
- The worktrees' colors (D332; Layout, Worktrees) are shades of the eight
  hues: twelve, and one for the base worktree. Each place keeps its hue in
  every preset, so a worktree does too. Changing a hue changes its worktrees.
  The text on them is the theme's own lightest or darkest color, moved toward
  white or black only as far as 4.5:1 needs.
- The dialog shows the current mode: the presets, each drawn in its worktree
  colors, and a field per token. What you pick shows on the page at once
  (`GET /theme.css?mode=…&base=…&<token>=…`) and is kept on **Save theme**;
  closing the dialog drops it. Another preset replaces the colors you changed,
  and asks first. Text below 4.5:1 against the background gets a warning;
  saving is still allowed. **Undo my color changes** sets the fields back to
  the preset's.
- **Fonts** (D217, D334): the page's, the code's and the terminals', each the
  name of a font installed on the computer the browser runs on (letters,
  digits, spaces, `-` and `_`). It goes before the usual font (Rubik;
  JetBrains Mono; Maple Mono, then JetBrains Mono, in terminals), and an empty
  box goes back to that. Terminals use it when opened from then on. They are
  kept in the browser (`localStorage`) as you enter them, not in
  `dashboard.toml`: another browser or computer has its own.
- The editor runs the CLI, which you can use directly:

  ```sh
  railswitch dashboard colors                       # both modes, warnings
  railswitch dashboard colors set --dark --base solar accent=#CB4B16
  railswitch dashboard colors reset --dark          # keeps solar
  ```

- They live in `~/.config/railswitch/dashboard.toml` (format in
  docs/json.md, `dashboard.toml`), so they survive a dashboard restart.
- The page loads them as `GET /theme.css` (CSS custom properties for both
  modes; the content policy forbids inline styles).

State colors: worktree up/partial/stopped/failed are green/yellow/muted/red;
PR draft/ready/merged/closed muted/green/purple/red; review
pending/approved/changes requested yellow/blue/red; checks
pass/pending/fail green/yellow/red; agents waiting on you use the accent,
working blue, your turn yellow, idle and off muted.

## Notes

`/p/<prefix>/notes` (`notes` in the header, D155) lists the agents' shared
notes (`notes/` in the workspace, `railswitch --json notes ls`), newest
first, and opens one. **Search** above the list narrows it as you type
(D219): 250 ms after the last key the list is `notes search -- <words>`,
the notes whose title (file name) or text holds every word, ignoring case,
still newest first, each with the line that matched under its title when
the words are in its text. The words stay in the URL (`?q=`), so a reload,
an opened note and Close keep them; an empty box shows every note again.
**Suggested** is never filtered. A note shows as a title made of its file name's words
(`agent_queue_design.md` is "Agent queue design": agents name notes in
snake case) and when it last changed; the file name shows under the title of an
open note; on a narrow window, where the note is under the lists, the
page scrolls to it. The title can be edited: Save then writes the text as a
new note under the name the new title makes (`?as=<title>`; refused when a
note has that name) and removes the old one, so a note that changed since
you opened it stays beside the new one, and the page says so. It opens one in an editor (`?n=<name>`, `notes show`). **Save**
posts the text to `/p/<prefix>/notes/write/<name>?if-hash=<hash>`, the
handler the office's Notes kiosk uses, which runs `notes write <name>
--if-hash <hash>` with the text on stdin: a note changed since you opened
it is refused, the CLI's message stays under the box, and your text stays
in it. **Delete** asks first, then runs `notes rm <name> --if-hash
<hash>`. **New note** takes a title and makes the file name from it in snake
case ("Agent queue design" is `agent_queue_design.md`; a file name
`[A-Za-z0-9][A-Za-z0-9._-]{0,99}.md` is taken as it is)
and opens an empty editor (`?new=<title>`) whose Save creates it
(`--if-hash ""`, refused when the name exists).

Agents can't write the notes (D199); they suggest them. **Suggested**
above the notes lists every worktree's suggestions (`notes inbox ls`),
with a count and whether each replaces a note. Opening one (`?w=<slug>&s=<name>`,
`notes inbox show`) shows its text, read-only, and the note it would
replace. **Accept** posts `op=accept`, the hash it was shown at and a
**Save as** name to `/p/<prefix>/notes/inbox/<slug>/<name>`, which runs
`notes inbox accept`: an agent's edit since is refused. **Reject** runs
`notes inbox reject`.

## Orchestrator

`/p/<prefix>/orchestrator` (`Orchestrator` in the header, beside
Worktrees; only in a project that has one) is the project's
[orchestrator](orchestrator.md) (D280): its agent's terminal on the left,
and on the right a card per proposal that waits, then the last ones that
ended. The header's **·N** counts the proposals that wait for you, failed
ones included.

- **The terminal** runs `railswitch orchestrator`, which starts it, at
  `GET /p/{prefix}/tty/orchestrator/agent`. It is one of the dashboard's
  terminals: it keeps running when you leave the page and counts among the
  eight (D205). **Stop** runs `orchestrator stop` as a side job.
- **The cards** are `proposal ls`, read again (`…/orchestrator/cards`) when
  the overview says a proposal changed. A card that waits for you stays as
  and where it is until you click it (D290): new ones come below it, and
  one whose proposal was replaced or withdrawn says so, with **Dismiss**.
  Approved ones are listed under **Under way**, below those that wait.
  The requests of the project's worktrees that need you, or ended without a
  report, have cards there as well (D307), drawn from the overview; the
  header's **·N** doesn't count them, **need input** does. Their buttons are
  the Requests tab's and post to `…/orchestrator/request/<slug>/<verb>`
  (`answer`, `done`, `cancel`, `again`), which runs the command at once, not
  as a job: a refusal shows on the card. What the agent asks next is a new
  card.
- **Start**, **Send**, **Open the issue** and **Try again** post the card's
  hash and fields to `…/orchestrator/approve`, which runs `proposal approve
  <id> --hash <h> --edit` with the fields on stdin; **Cancel** posts to
  `…/orchestrator/cancel`. Both run at once, not as jobs. A refusal shows
  on the card.
- **An approved proposal's steps** run as jobs named `proposal <id>: …`,
  each `proposal run <id>`, started from the overview read with or without
  a page open: adding a worktree beside the worktrees' jobs, one at a time
  in the order approved; starting it or giving it work as that worktree's
  job, listed with its output and Cancel on that worktree's page (the card
  links it); opening an issue as a side job (D289). A proposal approved
  with `railswitch proposal approve` runs the same way.

- **Orchestrator config…**, beside **Stop**, opens the list of what this
  project's orchestrator changed of its config (D279, D297), read from
  `orchestrator config changes` (`GET …/orchestrator/config`), as the
  worktree agent config's dialog shows it. **Save for all projects** runs
  `orchestrator config save --hash=<hash> --item=<item>…` with what is
  ticked, **Discard** (asks first) `orchestrator config discard`, both as
  side jobs. The count beside the link is
  `GET …/orchestrator/config-unsaved`, asked for at most once a minute.

- **Requests** lists, under the cards, what the browser extension sent to
  the orchestrator (D282), when there is any: the panel of a worktree's
  Requests tab, at `GET …/orchestrator/requests-panel`, with the same
  routes for its files, **Delete selected** and **Process again**. The
  dashboard types a queued one when the orchestrator is idle and processes
  a recorded one, both as for a worktree, with `-w orchestrator`.

A project with a worktree named `orchestrator` has no orchestrator, and
that address is the worktree's page (D288).

## Virtual Office

`Office` in the header opens `/p/<prefix>/virtual-office`, which
redirects to the active set's page, `/p/<prefix>/virtual-office/<set>/`
(D150, D153; D150's `/virtual-office/cyberpunk` redirects the same way):
the project as an office tower in 3D (three.js), an optional view beside
the 2D pages (D146). It is the starship's logic (D144) on the office kit
(docs/office-kit.md, D145), and costs nothing until you open it: the page
is static files in the binary, and the server only polls the project as for
any open page.

- **The lobby** is the project. Its wall screen lists every floor
  (worktree) with its state and its agent's; the directory in the middle is
  a two-faced board with a line per floor (number, name, state; a running
  one in green; click one to ride there), in one or two columns whose
  lines shrink to fit as floors are added; an android concierge stands
  at its desk; the big screen faces a lounge. **Pull requests**: a board on
  the left wall lists every open PR with its checks and review, and opens
  the worktrees' PRs as `pr ls` reads them, with Refresh PRs. **Your work:** the Issues kiosk and the PR board show
  the open issues assigned to you and the open PRs you wrote, are assigned
  or are asked to review (`issue ls`, `pr ls --all`: `me` is who gh signs in
  as), read when the lobby opens and every two minutes while it shows. Their
  panels switch between **Mine**, **Following** (GitHub logins you add
  there: this browser keeps the list) and **All**, and the boards follow.
  An issue's **▶ Start working** runs `wt add --issue <n> --agent` as a
  job: a worktree on a branch named after the issue (`issue-<n>-<title
  words>`), started, and the default agent (a service) started in its
  session with the issue as its first input; an issue that has a floor
  already offers that floor instead. Kiosks: **Issues**, **Notes** (the agents' shared notes,
  `notes/`: read, edit, add, delete through `notes ls|show|write|rm`, a
  save refused when the note changed since you opened it) and
  **Engineering** (links to Settings, Images, Library, Machine).
- **A floor** is a worktree; every floor has the same plan (24 × 16 m,
  D150): the elevator in the left wall opens onto a corridor that runs to
  the windows at the far end, with glass rooms on both sides, each door
  sliding open as you walk up (pets and androids stay in the corridor and
  the café nook). Each area hangs a neon sign over the corridor. Its hue
  (the starship's way: a hash of the worktree's name seeds the highlight
  color, a second neon a third of the wheel or more away, and the pet),
  ceiling gear and some furniture come from the name, so a floor always
  looks the same and floors look different.
  - Back side: the **server room** (glass, windowless) is a data hall: a
    rack per service, 1 m apart in two rows of seven facing each other across a 2 m aisle (a
    worktree with more than 14 services shows the first 14). Each rack's LEDs
    and accent bar show the service's state, its display names it, cables
    loop out of its sides and up into the ceiling's tray, and a hologram
    floats above it in the floor's second neon (the name, the state, bars
    that pulse while it runs). A rack opens the service's state, **Restart
    this service** (as the 2D page's restart, when it restarts alone), its
    logs in Dozzle, and the floor's **Start**, **Restart**, **Stop** (`up`,
    `restart`, `stop`). The **café** nook, open to the corridor: a ramen
    and a drinks vending machine under neon headers, their menus drawn
    live, the coffee counter, a bistro table, a clock that keeps your
    browser's time, and the pet's corner. The **lounge** (glass): the
    sofa facing the **big screen** on the back wall from 4.7 m (click the
    sofa to sit on it: seated eye height, facing the screen; any step
    stands up). The screen is sized for that seat: 16:9, 4.41 m wide, 50°
    of the view (the immersive end of THX's range), its middle a little
    above the seated eye.
    It shows the floor's summary until you click it and pick something to
    watch (see [The lounge's TV](#the-lounges-tv)).
  - Front side, by the windows: **work** (glass): **your desk**'s wall
    screen shows the branch, state, PR and links; the desk shows the
    worktree's links; **Shell** and **Neovim** open a live terminal in the
    panel (D149, as on the worktree page), **Terminal window** (`term`) and
    **Neovim window** (`nvim --new-term`) a window on this machine. **The
    agent's desk** and its wall screen open the agent panel, as the
    android does. The desk is a sit-stand one (D183): while the agent
    works, its android stands and types, the desk raised to standing height
    with its screens and the chair pushed back; otherwise it sits, the desk
    down. Waiting on you, it finishes rising or sitting, whichever is nearer, and stays so. Its eyes and ring show the
    agent's state (pulsing while it waits on you); it opens the agent's state and message and the agent
    itself in a live terminal (D149): a running service agent's session at
    once, else after **Connect** (connecting runs `up`), with **Open
    console window** beside it; with a package that counts them (claude@1),
    its desk screen, the agent panel and the floor's big screen show its
    session's tokens, and the lobby's big screen their sum. The **PR
    station** by the windows shows the floor's pull request: title, checks,
    review, review app. **The whiteboard** (a glass board 2.4 m wide by the
    wall, D151) opens Excalidraw over the whole page: draw, write, paste a
    picture. **Save and close** keeps the drawing with the worktree
    (`railswitch whiteboard`, with a picture on white for the worktree
    page's Whiteboard tab, D218), and the board then shows it, in
    Excalidraw's dark mode, until you change it or `wt rm` removes the worktree; an empty
    board clears it. **Discard changes** closes without saving. A save is
    refused when someone saved the board since you opened it: open it again.
    While the editor is open the office ignores its own keys (`T`, `V`,
    walking). Left out of the vendored editor: Mermaid import, the CJK
    hand-drawn font (such text uses a system font), and its WebAssembly
    font subsetting (an SVG export embeds whole fonts). The
    **meeting** room (glass) holds the **meeting table**, which shows the
    agents' usage (D221) as a chart of bars standing on it: new tokens and
    output per day, a row per worktree for the six busiest of the range. The
    plates above it choose the last **7**, **14** or **30 days**; a bar's
    tip gives its day and tokens. In the lobby each row has a color and a
    click on a bar goes to that floor; on a floor its own row is in the
    floor's color and the others grey. The page gets the numbers in its
    state (`usage`: `days` and, per worktree that still exists, `work` per
    day, from the `agent usage` read the 2D charts use). The **game room**
    (glass): two bartop arcades on their stands, a sofa facing them. A click
    on a cabinet plays it over the office (D154): the first is
    **Minesweeper** (click opens, right-click flags, the first click is
    always safe; **Size** cycles 9×9, 16×16 and 30×16), the second
    **Stackfall**, falling blocks (`←` `→` move, `↑` or `X` turns, `Z`
    turns back, `↓` drops a row, `Space` drops it all the way, `P` pauses;
    its best score stays in this browser). `R` starts over; `Esc` or
    **Close** ends the game, and the office's own keys wait until then.
- **The elevator** (in the left wall of every floor, or `T`) lists the
  lobby and every floor; its doors open as you walk up, and stepping in
  front of them opens the list. `Esc` closes a panel.
- **Two views:** the overview (drag turns the floor, the wheel zooms; the
  ceiling and the walls facing you are cut away, the glass walls at 1 m, so
  a click reaches what stands behind them) or first person (`V` or
  **walk**: `W` `A` `S` `D` or the arrows walk, `Shift` runs, drag looks, a
  click acts on what it hits or walks to that spot; furniture and walls stop
  you, and you can always walk out of one). Walking, a drag locks the
  pointer, so turning doesn't stop at the window's edge; the lock ends when
  the button comes up. Where the browser refuses it (some remote and
  virtual-machine sessions), the drag follows the pointer's position as
  before. **invert Y** flips the mouse's up and down in both views; the
  browser remembers it.
- **GPU:** the office draws at most 60 frames a second, and 10 while its
  window isn't focused (behind another window, on a second screen). A
  hidden tab draws none. Leaving the page (closing it, or following a
  link) releases its WebGL context; a page the browser brings back from
  its back/forward cache loads again. The browser's GPU process may keep
  the freed video memory pooled for a while after. **Low power** keeps
  the glow at 85% strength, drops the antialiasing, draws one pixel per
  CSS pixel, and caps the focused office at 30; the browser remembers it
  (D253).
- **Outside** the windows is a city at night, seen from high up: tower
  bands fading into smog, a red horizon, tall flickering ad signs, spinners
  between the towers (first person only).
- Every floor has one pet: a cat or a shiba that roams, a macaw that flies
  between two perches, a cat asleep on a crate, an aquarium, a jellyfish
  tank or a gecko; and androids that wander (one or two per floor, two in
  the lobby). They stop for you and give way to each other; two meeting
  head-on each turn off after a moment. Click them.
- **First person is a film set** (after Blade Runner's interiors and
  KitBash3D's cyberpunk sets), on a modest GPU: no shadows, no pass beyond
  bloom. Light from practicals, warm where people sit (café, lounge,
  desk lamp), cool where machines are and from the city through the
  windows, and a dim office reflected in every metal surface; haze; half-drawn blinds; cables underfoot and hanging from the ceiling; a server
  room tube that fails now and then; neon kept for signs (the walls' trim
  only hints at it); screens with scanlines; a slight step bob and darker
  lens corners. The overview drops the haze and the blinds and lights the
  floor evenly.

Typing to an agent from the page is the same power as the dashboard's
other buttons: a page that holds the cookie and passes the Origin check
can drive the agent, as it can start a job. Nothing else can (Security
model above). Text from the CLI (PR and issue titles, notes, the agent's
screen) is shown as text, never as markup.

The models are the office kit (`static/office/sets/cyberpunk/` and `modern/`, built by
`tools/office-kit/`), served as glTF with their textures as separate files:
the content policy (`default-src 'self'`) refuses the `blob:` URLs three.js
makes for textures embedded in a GLB. three.js is MIT
(`static/office/three.LICENSE.txt`), vendored with its GLTF loader and
bloom passes as one module by `internal/web/static/office/vendor.sh`.

### Sets

The office's art is a **set** (D153): one look's models plus its colors,
fog, lights and bloom. Two are built in: `cyberpunk`, the default, and
`modern` (D220), its light mode: the same pieces with white walls, grey
and graphite furniture, oak and aluminium, a daytime city outside, an
evenly lit room, and no neon: each floor's colors are muted paint, signs
are plain boards, the racks are silver-grey under plain cards with their
cabling managed (finger ducts, wire baskets, closed risers), and the café
has snack and drink machines. Others are installed on
the machine with `railswitch office set add <folder>` (built and checked
as in `docs/office-kit.md`), and the **Office set** card on the Machine
page picks the active one (an `office set use` job; `dashboard.toml`
`[office] set`). Any listed set has its page at
`/p/<prefix>/virtual-office/<set>/`, whatever is active.

- `GET /office/set.json[?name=<set>]` is the set a page draws, from
  `office set ls`: `{name, base, version, look, have}`, `base` being
  `/static/office/sets/<name>/` (built in) or `/office/sets/<name>/`
  (installed). A set that is gone, stale or broken gives `cyberpunk` with
  `fallback` (why), which the page shows as a banner.
- `GET /office/sets/{name}/{path...}` is an installed set's file, only one
  its `index.json` lists, read as bytes (a regular file, no symlink, at
  most 16 MiB) and never parsed; anything else is 404. This is the one
  place the dashboard reads files itself rather than through
  `railswitch --json`: `<data>/office/` is written only by
  `office set add` after its checks, no container mounts it, and a CLI
  run per file would be hundreds per page. Files are checked by
  `office set ls` (size and modification time against `index.json`),
  not per request.
- A piece the set lacks is a light grey box of the piece's size where the
  piece would stand; its tooltip says "missing in <set>".

### The lounge's TV

Clicking the lounge's big screen (D168) opens its panel: each source with
its playlist, looked up fresh, where a click plays a video; while one
plays, ⏮ ⏸/▶ ⏭, mute, ■ Stop and a seek bar. The only source so far is a
Jellyfin playlist, set up on the host:

```sh
railswitch office tv jellyfin set --url https://jellyfin.example.lan --playlist Lounge [--user sam]
railswitch office tv jellyfin key        # the API key (Jellyfin: Dashboard → API Keys), on stdin
railswitch office tv                     # what is set up
railswitch office tv jellyfin rm         # remove it and its key
```

`set` writes `dashboard.toml` `[office.tv.jellyfin]` (`url`, `playlist`,
`user`; a flag left out keeps its value), so it can be edited there too.
`url` is `http(s)://host[:port][/base path]`, nothing more: its origin
goes into the office page's Content-Security-Policy as `media-src` and
`connect-src`, the only origin the page may reach besides the dashboard.
`--user` names the Jellyfin user whose playlist it is; Jellyfin 10.9 and
later need it for a playlist that isn't public.

The playlist is looked up by its exact name each time the panel opens, so
a playlist edited in Jellyfin shows as edited. Its videos play in turn and
round again, in MP4 with stereo AAC. The page offers every video codec the
browser plays in MP4 (H.264, and HEVC, AV1 or VP9 where it can), so
Jellyfin copies the video when it can and transcodes only the rest, at up
to 1920 wide and 20 Mb/s. Jellyfin's per-user "video transcoding" switch
doesn't stop this: it only steers clients that ask how to play; a seek starts the stream again at that point
(`StartTimeTicks`), since a transcoded stream can't seek by range. Each
start carries a new `PlaySessionId`: Jellyfin names its transcode without
the start time and would serve an earlier one from the beginning.
The transcode a start replaces is stopped at once
(`DELETE /Videos/ActiveEncodings`, by the page's `DeviceId` and that
session), and so is the last one on ■ Stop or when the page closes;
Jellyfin would let it run on for 10 s or more. A seek waits for the bar to
rest half a second, so a few quick clicks start one transcode, not several.

The TV belongs to the page, not a floor: take the elevator and the same
video goes on, on that floor's lounge screen. Its sound falls off with
your distance from the screen, full out to 5 m (the sofa), then
(5 / distance)², and with the lounge's walls: it drops to a fifth over
the first 1.5 m outside them (about −20 dB in the corridor, −40 dB by
the elevator). So there is no volume control, only mute.

With `--user`, a video resumes where it stopped: the page tells Jellyfin
that user's position every 15 s, on pause, skip, stop and leaving the
page, and marks a video played when it ends
(`POST /UserItems/{id}/UserData`, Jellyfin 10.9 and later; older ones
ignore it), and the panel shows each video's state. Without a user it
remembers only for as long as the page is open. Jellyfin must send
`Access-Control-Allow-Origin` (it sends `*` by default; a reverse proxy
in front of it must not add a second one), or WebGL can't draw the frames.

The key is the one secret the office page holds: `office tv jellyfin key`
reads it from stdin (a no-echo prompt on a terminal) into
`<data>/dashboard/jellyfin-key` (0600, next to the dashboard's token),
`office tv --json` says only whether it is set, and `GET /office/tv.json`
(`{jellyfin: {url, playlist, user, key} | null}`) reads it from that file
for the page, which puts it in Jellyfin's URLs (`ApiKey` and `api_key`: a
`<video>` can't send a header). Give it a key you would let your browser
hold.

### Looking at pages in a browser

`make live` serves the dashboard on test fixtures at
`http://127.0.0.1:7799/p/ftest` (`internal/web/live_test.go`; another
address with `RS_LIVE_ADDR`) until stopped. Every request gets the
guard's Host, cookie and Origin, so a plain browser gets through. It
embeds the static files when built: rerun it after an edit. In the
office, `?cam=x,y,z&look=x,y,z` holds the camera there, whatever the
mode or the view the page remembered, e.g. the agent's desk:
`/p/ftest/virtual-office/cyberpunk/?cam=-9.55,1.95,5.75&look=-10.95,0.85,6.65#floor/b`.

## Commands

The commands the dashboard reads and runs. Their `--json` output is in
docs/json.md.

- `railswitch --json signer ls` (machine): each library's trusted keys and
  revoked fingerprints. `signer add <library> -` (key on stdin),
  `signer rm <library> <fingerprint>` and
  `signer revoke <library> <fingerprint>` run as jobs.
- `railswitch --json library ls` (machine): each library with its last
  fetch and the fetch waiting on its signer (`pending`). `library add
  <url> --alias <a> [--branch <b>]`, `library fetch <alias>` and `library
  trust <alias> --fingerprint <fp> [--rotation | --new-signer]` run as
  jobs: the Library page's Libraries section.
- `settings preview`'s and `project new --dry-run`'s `install` (a `lock
  --review` document, or null) and `--accept-install <hash>`: the Install
  review. `overview`'s `signer_warnings`: the banner.
- `railswitch [--json] overview` (project): every worktree with its
  state (`up`, `partial`, `stopped`, `failed`), services, agent and links.
  No git call and no health check; `status` has health.
- `railswitch --json agent usage --all --days 30` (project, every 30 s with a page open):
  the agents' usage history (D162). The dashboard's `overview` poll is
  what records it: every `overview` adds each agent's session counter's
  growth to the history.
- `railswitch [--json] pr ls` (project): each worktree's pull request via
  the host's `gh` (one GraphQL query per 20 worktree branches, D233, on the
  repo from `project.toml`, never a worktree's git config, run in `/`, away from any workspace's config files): number, title, url, state (`draft`, `open`,
  `merged`, `closed`), checks (`pass`, `pending`, `fail`, `none`), review
  (`approved`, `changes_requested`, `pending`, `none`). For several PRs on
  one branch an open or draft one wins, then the highest number; a merged
  or closed PR counts only while the worktree is still at its head commit,
  so a branch that moved on (`master`, say) shows none; a PR from a fork
  never matches (its head branch is the fork's). Fails with gh's
  message when gh is missing or not logged in; the page then shows "PRs
  unavailable".
- `railswitch --json branch ls` (project, the Branches page): the local
  branches (D227). `branch fetch` runs every 5 minutes while a page of
  the project is open, and before the Branches page reads when the last
  fetch from this dashboard is older (D228); it is no job, and a failure
  shows on the Branches page. `branch fetch`, `branch rm` and `branch
  pull` from the page's buttons run as jobs.
- `railswitch [--json] stack ls` (project): each worktree's gh stack, with
  the PRs and as often (`docs/json.md`); nothing without the gh-stack
  extension, and a failed read keeps the last stacks.
- `railswitch [--json] -w <worktree> stack ls --no-detail` (worktree):
  that worktree's stack alone, without GitHub's details, right after its
  branch changes; a failed read waits for the full one.
- `railswitch [--json] task ls` (worktree): the pack's `[tasks]` merged
  with the project's `[tasks]` in `project.toml`; a project task replaces a
  pack task of the same name and `""` hides one; no task may be named
  `ls`, `set`, `rm` or `restore`. Each row's `pack` is the pack's command
  for the name, when there is one:

  ```toml
  [tasks]
  test = "bin/rails test"
  lint = ""
  ```

- `railswitch task set <name> <command>`, `task rm <name>`, `task restore
  <name>` (project, D156): edit `project.toml`'s `[tasks]` with the line
  editor (its comments and other lines stay), then lock and render, as a
  settings apply does. `set` writes `name = "<command>"` (one argument:
  quote it). `rm` takes out the project's task, which brings back the
  pack's of that name if any, and for a pack task the project doesn't set
  writes `name = ""` to hide it. `restore` takes out that `""`. A name
  that isn't a task, a hidden one for `rm`, or one not hidden for
  `restore` is an error.
- `railswitch task [--new-term] <name> [args…]` (worktree): runs the task
  in the app image as `exec` does, as `sh -c '<command> "$@"' <name>
  <args…>`; stdin and the terminal pass through; the exit code is the
  task's. `--new-term` opens it in a new tab or window of the terminal
  railswitch runs in; failing that, a window of `$TERMINAL`, then the
  freedesktop default terminal through `xdg-terminal-exec`, then the first
  known terminal installed.
- `railswitch wt add [--name <n>] [--up] <branch>`: `--up` runs `up` in the
  new worktree. `--agent --prompt` also starts its default agent on the
  prompt on stdin (D277); the dashboard doesn't use it yet.
- `railswitch [--json] db snapshot ls` (worktree), `db snapshot
  [<name>]`, `db snapshot restore --yes <name>` and `db snapshot rm
  <name>`: the Database tab's snapshots (D157); `[--json] db dump ls`
  and `db dump rm` (workspace): its starting data, and clearing it.
- `railswitch agent request add [--issue <n>] [--follow-up]` and `agent request
  edit <id>` (text on stdin), `agent request move <id> <position>`,
  `follow-up <id>|checks on|off`, `rm
  <id>…`, `pause`, `resume` and `next` (worktree): its requests (D300),
  above; `overview`'s `requests` sums them up. `agent request answer <id>`
  (text on stdin), `done <id>`, `cancel <id>` and `again <id>`: its open or
  finished ones.
- `railswitch --json tidy` (project) and `tidy --rm [--force] <id>...`:
  the Tidy page.
- `railswitch [--json] pack ls`: the built-in packs, options (with slot
  and `works_with`) and agent packages, for the new page.
- `railswitch [--json] -w <slug> containerfile list`, `--json containerfile
  show <name>`, `containerfile write <name> --if-hash <h> [--dry-run]
  [--restart]` (text on stdin), `containerfile eject <name> --force`,
  `containerfile new <name>`: the Images page and its editor.
- `railswitch [--json] pack ls`, `--json pack show <ref>`, `--json pack file
  show <ref> <path>`, `pack file write <ref> <path> --if-hash <h>
  [--dry-run] [--restart]` (text on stdin), `pack file rm <ref> <path>
  --if-hash <h>`, `pack eject <ref> --as <name>`, `pack new <name>`, `pack
  new --option <slot> <name>`: the Library and its editor.
- `railswitch [--json] lock --review`, `lock --accept <hash>
  [--restart]`: the Review update page; `overview`'s `review_pending`
  shows its banner.
- `railswitch --json template ls` and `--json template show <ref>`
  (machine): the Library's Templates and the new page's Start from a
  template. `project new … --template <ref> --answer <key>=<value>…
  [--dry-run]` (the dry run's `template`): New project.
  `template export --name <n> --version <N>` and `template check
  --accept <sha>` (project) run as jobs: Settings. `overview`'s
  `template` and `template_update`: the banner and the Template changed
  notice.
- `railswitch dashboard`: prints the login link.
- `railswitch [--json] dashboard colors`,
  `dashboard colors set [--dark] [--base <preset>] [<token>=#rrggbb…]`,
  `dashboard colors reset [--dark]`: the colors, above.
- `railswitch dashboard serve`: the dashboard itself (the unit's
  `ExecStart`); not for running by hand.

## Events

`GET /events?p=<prefix>&w=<slug>&sort=<key>` (cookie required) is a
Server-Sent Events stream. On connect it sends the current fragments
(`header`, `projects`, `strip`, `msgbar`, `list`, `detail`, `jobs`);
afterwards only fragments that changed (a single list row by its own id
while the order and selection stay), and `: ping` every 15 s. A settings,
images, editor or review page connects with `&view=settings`: it gets no
`list` or `detail`, and its `jobs` are the project-level ones only. The
Library page connects with `&view=library`: the same, with the
machine-level jobs (`~machine`) among its `jobs`. The new page connects when
Create starts, with `&view=new` and the new prefix, which need not be
registered: it gets the `header`, `projects`, `strip` and `msgbar` of no
project and that prefix's project-level `jobs`. The Virtual Office
connects with `&view=office`: it gets one event,
`{"type":"office","id":"state","html":"<JSON>"}`, whenever the project's
state changes, `html` holding `{prefix, error, pr_error, worktrees[]{slug,
branch, base, stack, services, agent, links, pr}, jobs[]{id, slug, label,
state}, banner[]}` (the overview's and `pr ls`'s fields; arrays never
null). Each `data:` line is one JSON object:

```json
{"type":"html","id":"list","html":"<div id=\"list\" class=\"list\">…</div>"}
{"type":"job","id":"jobs","html":"…","job":{"id":"20261027-101500-3","slug":"feat-login","label":"up","state":"running"}}
{"type":"notify","title":"ftest / feat-login needs permission","body":"Bash: rm -rf tmp","url":"/p/ftest/feat-login","tag":"ftest/feat-login"}
```

- `html`: replace the element with that `id` by `html` (server-rendered).
- `job`: the same, for the `jobs` fragment, with the job that changed
  (`state`: `running`, `ok`, `failed`, `cancelled`).
- `notify`: an agent started waiting (Notifications above).
