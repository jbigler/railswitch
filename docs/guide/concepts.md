# Concepts

## Workspace, worktrees, project

A **project** is one app repository on this machine. Its **workspace** is
a folder holding `project.toml` (how the project is set up), `stack.lock`
(exactly which package content it runs) and, under `worktrees/`, one
**worktree** per branch: `~/workspace/shop/worktrees/main`,
`~/workspace/shop/worktrees/feature-x`. Every worktree runs its own set of
containers.

```
shop/
  project.toml  stack.lock  .gitignore      the project's setup (the workspace's own git repo)
  containerfiles/  agents/  packs/  options/ files you edit, committed with it
  db-dumps/  notes/                          your data: dumps, the agents' shared notes
  .railswitch/                               railswitch's own files (env, agent homes, firewall)
  worktrees/
    main/  feature-x/                        the checkouts
```

Worktrees live apart from everything else, so a branch can be named
anything (`notes`, `packs`) without meeting one of the project's folders.

The project's **prefix** (`shop`) names everything it owns: containers
(`shop-main-rails`), volumes, networks and hostnames
(`main.shop.localhost`). Each worktree gets a number on the machine that
sets its ports (the database on 55432 plus that number, and so on), all
published on 127.0.0.1 only.

## Packs, options, slots

- A **pack** knows one framework: how to build its image, start its
  server, install its dependencies and check it's up. Rails is built in;
  other frameworks are local packs (`railswitch pack new`), and teams can
  publish packs in a library.
- An **option** fills a **slot** beside the app: `database`, `cache`,
  `storage`, `jobs`, `mail`, `browser`. Built in: PostgreSQL, MariaDB
  (for MySQL apps too), Redis, RustFS (S3 storage), Sidekiq, Playwright. Any other key adds one more
  service of that name: a second database, ClickHouse beside PostgreSQL.
- **Versions** pin what the images run (`postgres = "16"`). Runtimes such
  as Ruby and Node come from the app's own files (`.ruby-version`,
  `.nvmrc`, `.tool-versions`, `Gemfile.lock`, `package.json`), so every
  worktree runs what its branch says.

`project.toml` names them: `[stack] pack = "rails@1"`, `[options] database
= "postgres@1"`. A ref is `name@N` (built in), `local:name@N` (this
workspace's `packs/` or `options/`) or `alias:name@N` (a library's).

## The kinds of containers

| Kind | What it is | Example |
|---|---|---|
| app | the web app the pack runs | `shop-main-rails` |
| worker | the app's background jobs (the `jobs` slot) | `shop-main-worker` |
| deps | a short run before the app starts: installs exactly the lockfiles | `shop-main-deps` |
| data | databases, caches, storage; its data in a volume per worktree | `shop-main-db` |
| browser | a browser for system tests, with its own firewall | `shop-main-browser` |
| tool | your editor (Neovim), mail catchers | `shop-main-nvim` |
| agent | an AI coding agent, sandboxed | `shop-main-agent-claude` |

The app, worker and deps mount the worktree; data containers don't. A
data container gets 60 seconds to stop cleanly (a database writes out
what it holds) and 5 minutes to start, enough for a database to recover
after a stop that wasn't clean. Every
container runs with no privilege escalation and memory and process
limits; the app, worker, deps, tools and agents also drop every
capability. Each gets an egress firewall applied from outside it, except
the browser, which runs its own. Image builds are not containers of the
project: a Containerfile's `RUN` lines run on this machine, outside the
firewall, which is why a review flags every new download in one.

Caches (gems, npm, corepack) are shared by the project's worktrees, so a
new worktree doesn't download everything again. Data is per worktree: a
new worktree's database starts from the dumps in `<workspace>/db-dumps/`
if there are any (`railswitch db dump` writes them from a worktree you
like; `railswitch db dump rm` deletes them), else empty: `up` starts the new database alone, restores each
dump with the database option's own restore, and only then starts the
app, whose own setup (`db:prepare` for Rails) runs on the restored data.
If that restore fails, the app isn't started, and the next `up` (or `db
restore`) tries again. `railswitch db restore` puts the dumps back into a running
worktree's database at any time: each database that has a dump is
replaced, the others are left as they are (it asks first, naming each
one; `--from <dir>` for dumps from elsewhere, `--yes` without asking).
A dump runs with the database's full rights, so restore only dumps you
made or trust, and never point `--from` into a worktree an agent can
write to. Storage (RustFS's objects, one drive at `/data` in its volume,
`rustfs_data.tar.gz`) is restored
too: its volume is emptied and filled from the dump, which stops the
storage service and everything that needs it (the app) for the time it
takes; what was running is started again. Name the service to restore it
alone (`db restore storage`), or databases to leave storage as it is.

Snapshots are named dumps kept per worktree, for a branch with
destructive migrations or an agent that experiments: `railswitch db
snapshot [<name>]` dumps the databases and storage as `db dump` does, into
`<workspace>/.railswitch/snapshots/<worktree>/<name>/` (only you can read
it; no container mounts it), and `db snapshot restore <name>` resets the
worktree to it as `db restore --from` that dir would. A database created
since the snapshot is left as it is. `db snapshot ls` lists them with
their sizes, `db snapshot rm <name>` deletes one, and `wt rm` deletes the
worktree's; `down` keeps them. The new worktree's database still starts
from `db-dumps/`, never from a snapshot.

## What stays on your machine

The passwords and keys railswitch generates for a project's services (the
database password, the storage secret) are in
`<workspace>/.railswitch/generated.toml`, readable only by you and never
committed. Workspaces made before this kept them in `mise.local.toml`;
the next render moves them, unchanged, and deletes that file when
railswitch wrote it and nothing else is in it (otherwise it stays, with a
warning; railswitch no longer reads it). Workspaces moved this way can't
be read by an older railswitch. `project rm --purge` deletes these values
with the rest of `.railswitch/`, together with the volumes that used them.
railswitch needs no mise.

Nothing in a container sees your home directory, SSH keys, SSH agent or
git config file (only your git name and email are passed in). Secrets reach only the containers that declare them, through
podman's secret store. `project.toml` is yours: the dashboard and the CLI
edit it in place, keeping your comments.

## Changes you review

`stack.lock` records the content of every package the project runs. When
that content changes (a railswitch upgrade, a library update, a hand
edit), the project keeps running what you accepted and the dashboard shows
**Review update**: each file as a diff, with risky lines flagged. Nothing
new runs until you accept it. See [Customizing a project](customizing.md).

Next: [Agents](agents.md).
