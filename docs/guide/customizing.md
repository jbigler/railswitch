# Customizing a project

Most changes happen on the project's **Settings** page. Each change is
staged first: the page shows what it does (a volume left behind, which
running worktrees restart, anything it blocks) before **Apply** writes
`project.toml`, locks and renders. Your comments in `project.toml` stay.

## Settings

The page has a section for each of these; click its heading to open it:

- **Pack:** the pack, and each slot's option, each a list to pick from;
  **Add another service** for one more (a second database). Switching a
  database to `none` leaves its volume behind, and the page says so.
  **Tool services** sets whether `up` starts the browser, mail and nvim
  ([Services you start yourself](#services-you-start-yourself)).
- **Firewall:** the mode, what was blocked (with a button to allow it)
  and the allowed hosts ([The firewall](firewall.md)).
- **Commands:** the commands railswitch runs inside the containers, one
  box per list, one command per line ([Hooks](#hooks)), and each agent's
  setup commands.
- **Environment:** variables for every service, or for the one you pick
  under **For**. They apply in every worktree.
- **Links** (shortcuts on each worktree's row, with `{worktree.host}`
  filled in) and **Tasks**.
- **Secrets:** set or replace a value; it's sent on stdin, never in a URL
  or a file.
- **nvim:** the editor's config repository and its branch or tag, when the
  project has nvim ([The editor](editor.md)).

**Edit project.toml**, in the **Project file** menu, opens the whole file in an
editor, for anything without a control. It's checked before it's saved.

Everything has a command too: `railswitch settings preview` and `settings
apply` take the same edits as JSON; `project show` and `project write`
read and write the whole file.

## One worktree's own settings

A worktree's **Settings** tab sets variables for that worktree alone, for
every service or for one. They win over the project's, which the tab lists
below: **Override** starts from one of them. Changes are staged and applied as
on the project's Settings page, and the worktree needs a restart to get them.
Removing the worktree leaves them in `project.toml`, so a new worktree of the
same name gets them again.

The tab shows the pinned versions too, but they are changed in the project file. To try another version of the database in one worktree, add
this there (**Edit project.toml**, in Settings' **Project file** menu), then
bring that worktree up again:

```toml
[worktrees.pg18-trial.versions]
postgres = "18"
```

It gets a new, separate database, filled from the project's starting data. Its
old one stays, and is back when you remove the lines. Don't make starting data
from that worktree (`db dump`): an older server may not read it.

## Services you start yourself

Every service runs from `up` until `stop`. Most also start and stop on
their own:

    railswitch stop rails
    railswitch start rails
    railswitch start browser

or ▶ and ■ on its row in the worktree's Services card. `railswitch stop`
with no service still stops the whole worktree.

- The browser, mail and nvim start and stop alone.
- The app (`rails`) and workers stop alone. Starting one also starts the
  database and the other services it needs, as `up` does.
- A database, cache or storage service starts alone, but stopping it also
  stops the app and workers, which can't run without it. The dashboard
  asks first and names them.
- Deps runs once before the app starts and isn't running afterwards, so
  there's nothing to stop; agents have `railswitch agent` and
  `agent stop` (■ on an agent's row runs it too).
- A stopped service's logs aren't lost: `railswitch logs <service>` (or ≣
  on its row) prints the last 1000 lines of its journal, since its
  container, and so Dozzle's view of it, is gone.
- `start` doesn't create a worktree's volumes. A new worktree, or one
  whose volumes `down` deleted, needs `up` first, which seeds them and
  restores the database dumps.

To keep a tool out of `up` altogether, say a browser only system tests
use, on a machine running several worktrees, pick **On demand** for it
under **Tool services** in the Settings page's Pack section, or write:

```toml
[services.browser]
start = "on-demand"   # "up" is the default
```

`up` then doesn't start it; `railswitch start browser` does, and `up`
leaves a running one running. System tests that drive the browser fail to
connect while it is stopped. The setting is for the whole project; the
next `up` of a running worktree restarts its app once, because the app no
longer waits for the browser.

## Hooks

Hooks are commands railswitch runs for you at fixed points, inside the
containers, never on your machine. They cover the project's own setup
steps that the pack doesn't already do (it installs the lockfiles' gems
and packages in `deps`, and the Rails pack's app runs `bin/rails
db:prepare` before its server).

Edit them in the Settings page's **Commands** section (one command per line), or
in `project.toml`:

```toml
[hooks]
deps   = ["gem list -i retest >/dev/null || gem install retest --no-document"]
start  = ["bin/rails db:test:prepare"]
create = ["bin/rails runner 'Admin.create_default!'"]
```

| List | Runs in | When |
|---|---|---|
| `deps` | deps (the one container that reaches the package registries) | after its installs, on every app start |
| `start` | the app | before its server, on every app start |
| `create` | the running app | once per new worktree, after its first `up` is ready, and again after a `down` |

- Each command runs in its own `sh -ec` in `/app`, the worktree, in
  order; one that fails stops the rest. A failing `deps` or `start` hook
  fails the app's start, with its output in the start error. Editing
  either restarts the app on the next `up`.
- `create` hooks run once the app passes its health check and Traefik
  routes it (a project whose app has no health check can't have them);
  if Traefik doesn't route it in time, the next `up` runs them. A
  failing one is run again by the next `up`, with the ones after it;
  those that succeeded aren't.
- `start` hooks count against the app's health start period (120 s for
  the Rails pack): a slow one can make the start time out. Keep them
  quick, or move a slow step to `create`.
- `deps` hooks install into the shared gem and package caches, so what
  they install is there for the app, `exec` and the editor too: a test
  watcher, `ruby-lsp`. Write them to check first, as above, so a start
  doesn't fetch every time.
- `create` hooks run only for worktrees added after you add them, and
  for a worktree after `railswitch down` (which deletes its data, so the
  next `up` sets it up again, a test database say); never for the ones you
  have as they are. `bin/rails db:test:prepare` is a good first one.
- They are in `project.toml`, so they're yours. A template carries its
  `[hooks]`, and its review flags each one.

These are not `railswitch hooks`, which checks the git hooks of your
repository.

To copy files git doesn't track (`.env.development.local`, a `tags` file)
into each new worktree, list them in `[project] seed_files`: `wt add`
copies each from the base worktree when the new one doesn't have it:

```toml
[project]
seed_files = ["tags", "config/master.key", ".env.development.local"]
```

Each is a regular file inside the worktree, at most 64 MiB, copied at mode
0600. A symlink, a file behind a symlinked folder that leaves the worktree,
or a larger file is skipped with a warning, and a file the base worktree
doesn't have is skipped silently.

## Git config

`<workspace>/git/config` is the project's git config, in git's own format:
aliases, `pull.rebase`, `rerere.enabled`, a diff tool. Every worktree uses
it, in every container that has the worktree (the app, deps, workers, the
editor and the agents), and an edit shows at once, with no restart.
railswitch creates the empty `git/` folder; you write `config`:

```ini
[alias]
	co = checkout
	lg = log --oneline --graph
[pull]
	rebase = true
```

Containers read it as git's system config (`GIT_CONFIG_SYSTEM`), read-only,
so a container's own `~/.gitconfig` and the repository's `.git/config`
still win over it, and a container can't change it. It is never your host's
`~/.gitconfig`, and your host's git doesn't read it. Agents can read it, so
keep tokens and credential helpers out of it: a secret with `git_host = "github.com"`
in `project.toml` ([agents](agents.md)) is the way to give a container git access. Commit
identity still comes from your host's `user.name` and `user.email` where a
service gets one.

## Images

The **Images** page lists the Containerfiles the project builds: the base
image, each option's addon, the editor's and each agent's. Each starts as
a copy of the package's default with a header saying where it came from.
Edit it in the browser; **Check** builds nothing but shows which images
change and which worktrees restart. When the package's default changes
later, the page shows the diff and you choose: keep yours, or reset.

## Your own packages

The **Library** page lists the built-in packages, the workspace's own
(`local:`) and those of your libraries.

- **New pack** or **New option** copies a built-in (`pack eject`) or
  starts blank (`pack new`) into the workspace's `packs/` or `options/`.
  Edit its files in the browser; a package the project uses is locked and
  rendered on save.
- A copy of a pack should keep its name (`local:rails@1`): options name
  the packs they work with.
- Then pick it in Settings.
- `pack import` (or **Import a package**) brings in a package someone
  handed you, as a new one or an update of yours; a folder at another
  version than the one the project uses is refused (import it under
  another name).

The package format: [docs/packs.md](../packs.md).

## Update reviews

`stack.lock` pins the content of every package the project runs. When a
package's content changes (a railswitch upgrade, a library update, an edit
outside railswitch), the project keeps running the copy you accepted, and
the project page shows **Package update waiting for review**. The review
shows each changed file as a diff and flags what matters: a new image, a
download run as a script, a firewall host, a host mount, a port, a
capability. Accept it (optionally restarting), or keep running the old
copy as long as you like.

```bash
railswitch lock --review
railswitch lock --accept <hash> [--restart]
```

## Cleaning up

Each rebuild leaves the previous images behind, and an update leaves the
copy it replaced.

```bash
railswitch gc --dry-run      # what it would remove
railswitch gc                # old images and unused stored package copies
railswitch gc --volumes      # also volumes no worktree mounts (lists them and asks: their data is lost)
```

A volume left behind is often data: the database of a worktree you
removed, or the old one after a PostgreSQL major upgrade
(`db-data-pg16`). Read the list before you answer.

It keeps everything any registered project's worktrees use now, running
or not, and everything of a project that doesn't load.

`railswitch tidy` suggests more: worktrees whose PR is merged or closed
or whose stack has been stopped over two weeks (`--days <n>`), and the
project's unused images, with their sizes. It removes nothing until you
name what goes:

```bash
railswitch tidy                          # the list, each with an id
railswitch tidy --rm wt:shop/feature-x   # removes it as wt rm does, if it is still on the list
```

A dirty worktree stays unless you add `--force`. The dashboard's `tidy`
page is the same list with checkboxes.

Removing a whole project removes its images too:

```bash
railswitch project rm shop            # worktrees, units, networks, images
railswitch project rm shop --purge    # also the shared volumes and <workspace>/.railswitch
```

The workspace folder and its git repositories are kept either way.

Next: [Sharing](sharing.md).
