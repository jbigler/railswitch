# Packages: packs, options, tools and agents

A **package** is a directory with one manifest and its assets (D12):

| Kind | Manifest | Chosen in `project.toml` by |
|---|---|---|
| pack (the app's stack) | `pack.toml` | `[stack] pack = "<ref>"` |
| option (database, cache, storage, jobs, mail, browser) | `option.toml` | `[options] <slot> = "<ref>"`, or any other key for an extra service |
| tool (nvim) | `tool.toml` | `[tools.nvim]` |
| agent | `agent.toml` | `[agents.<name>] use = "<ref>"` |

Besides the manifest a package holds its Containerfiles (defaults that
`railswitch project new` ejects into `containerfiles/`, D32), `entrypoints/`,
`deps.allow` (hosts the deps service may reach), `initdb/` and an optional
`README.md`.

## Extra services

`[options]` takes keys besides the six slots (D81). Each runs its option as
a service named after the key, with the role the option's `slot` gives:

```toml
[options]
database  = "postgres@1"           # service db
analytics = "local:clickhouse@1"   # service analytics
```

An option fills one key per project, and two options may not give the same
env name. A service dropped from `[options]` (or set to `"none"`) is
stopped by the render that removes its unit, so its container never keeps
running on its volume. A second database of one engine is a database in its server: the
app creates it, and `db dump` dumps it. `postgres@1` creates `{db}` itself
at its first start (`POSTGRES_DB`), for apps that never create their own;
`[services.db.env] POSTGRES_DB = ""` turns that off.

## Refs

A ref is `<name>@<N>` for a package built into railswitch (`rails@1`,
`postgres@1`, `claude@1`), `local:<name>@<N>` for one the project
supplies, or `<alias>:<name>@<N>` for one a library repository publishes
(D105; [Library packages](#library-packages)). Names are lowercase
(`[a-z][a-z0-9-]*`); `N` is a positive integer; an alias is
`[a-z][a-z0-9-]{0,19}` and never `local`. Every place a ref goes takes all
three, except `from`, which takes no `local:` ref.

## Library packages

A library ref `acme:django@1` reads `packs/django/` (or `options/`,
`agents/`) of the library with alias `acme`, from its verified checkout
`~/.local/share/railswitch/libraries/acme/current/` (docs/libraries.md).
The package loads only when the checkout's signed `library.toml` lists
`django@1` of that kind with the sha256 the directory hashes to now: a file
changed, added, removed or replaced by a symlink after the fetch, by
anything, leaves the ref unresolved ("no longer matches its signed index:
fetch it again"). A library that was never fetched, or whose fetch is
still waiting for "Trust this key", resolves nothing. Loading reads the
files into memory once and hashes what it loads; it runs no `ssh-keygen`
(the checkout was verified when it was fetched, and lives outside every
container's reach).

`acme:redis@1` and the built-in `redis@1` are different refs, even byte for
byte. A library package is locked with `source = "library <id>"`, the
`commit` it was fetched at and `signer`, the fingerprint of the key that
signed its index.

## Local packages

A `local:` ref reads a directory of the workspace, in exactly the format of
the built-ins:

| Ref in | Directory |
|---|---|
| `[stack] pack = "local:<name>@<N>"` | `<workspace>/packs/<name>/` |
| `[options] <slot> = "local:<name>@<N>"` | `<workspace>/options/<name>/` |
| `[agents.<a>] use = "local:<name>@<N>"` | `<workspace>/agents/<name>/` |

- The manifest's `name` must be the directory's name, and its `version` must
  be the ref's `N`; otherwise the error names the file and both values.
- Only the packages a project's refs name are read, when a command first
  needs them. A half-written package under `packs/` breaks nothing until a
  ref points at it.
- A local package may share a built-in's name: `local:rails@1` and
  `rails@1` are different refs. Name-keyed links keep working on a copy (an
  option's `works_with = ["rails"]`, a pack's `[db_scheme] postgres = …`).
- Port bases and port names must not collide across the packages one
  project uses, built-in and local together: `ports: base 13000 is used by
  pack rails@1 and option local:o@1`.
- `packs/`, `options/` and `agents/` are tracked in the workspace repo (D38),
  so a local package travels with the project.

### Sharing a package (D114)

Make a package your own (`pack eject rails@1`, then edit
`packs/rails/`), then hand it to someone as a folder. Keep a pack's name
(`local:rails@1`, not `--as filial-rails`): options name the packs they
work with (`works_with = ["rails"]`), so a renamed pack loses them.

- `railswitch pack export <ref> --to <dir>`, in a workspace: the package
  as this project runs it (a locked one's accepted copy) as a new folder
  `dir`, outside the workspace's `packs/`, `options/` and `agents/`. A
  built-in or `local:` ref, or a library package this project uses and
  has installed (never one whose content no review accepted).
- `railswitch pack import <dir> [--as <name>] [--json]`, in their
  workspace: reviews the folder as `local:<name>@<N>` (name: `--as`, else
  the manifest's; the manifest's `name` line is set to it; `N`: its
  `version`). Every file is a diff from the workspace's local package of
  that name; a new one is shown as its changes from the closest built-in
  of its kind (the most identical files, a manifest's name line aside;
  `compared_with`), else every file added; flagged by the review checks;
  for a package the project uses, the worktrees it restarts. Nothing is
  written. The folder is hostile input: exactly one manifest
  (`pack.toml`, `option.toml` or `agent.toml`, which sets the kind), only
  paths `pack file write` accepts (so no `.git/` or `.DS_Store`: share the
  package's files only), regular files ≤ 1 MiB, at most 512 and 16 MiB in
  all, no symlink (the folder included); the manifest's top-level `name`
  must be one `name = "…"` line before any table; it must load.
- `--accept <sha256> [--restart]` writes it, once the folder still has
  the hash its review printed. A package the project doesn't use is
  written beside the old directory and renamed over it. One it uses is
  written through the same commit as `pack file write`: every file, the
  old ones it lacks removed, `stack.lock` locked at exactly the reviewed
  content, render; any failure puts it all back.
- Refused: a used package with an update waiting for review (review that
  first); a folder of another version than the one the project uses
  (import it `--as` another name, or move the project off it first); a
  name another kind already has (`options/<name>/` for a pack).
- From then on it is the workspace's own: edit it, or import a newer
  folder over it (shown as the diff from yours).

To start a teammate's new project on it: create the project from the
built-in (or from a template), import the package, then pick it in
Settings (a pack or an option), or for an agent run `agent add`. A
project builds its app image from its own ejected `Containerfile.base`,
not the pack's: if the shared pack changed its `Containerfile.base`,
reset the project's copy to the new default after switching (the Images
page's Reset to default, or `railswitch containerfile eject base
--force`). A template that names a `local:` package
can't start a project on a machine without it.

## Locking

`railswitch lock` writes `stack.lock`: every package the project uses with
its version, its source (`built in (railswitch <version>)`, `local`, or
`library <id>` with its `commit` and `signer`) and
the sha256 of its directory (D14: each regular file's path, length and
bytes, in sorted path order; a symlink or other special file is an error
naming it). Every lock write also stores a copy of each package it pins
in `~/.local/share/railswitch/locked/<sha256>/` (D96), outside every
workspace; a copy is checked against its hash on every read, and one that
no longer matches counts as missing. Loading a project also stores, best effort, any package
that still matches its lock entry but has no copy yet (a lock written
before the store), so its next update is reviewed as a diff.

The nvim tool (when `[tools.nvim]` is set) and the agent base image (when
the project has agents) are locked too (D107): `[tool.nvim]` and
`[base.agent]`, with a source and a sha256 but no version. They are
stored, run from the store and reviewed like packages (`kind` `tool` and
`base` in `lock --review`, refs `nvim` and `agent-base`), so a railswitch
upgrade that changes the built-in nvim tool or the agent base image waits
for review, and `containerfile eject nvim` or `agent-base` (and
`containerfile show`'s default) copies the accepted text. A `stack.lock`
written before 7c has neither entry: they ran built in and unlocked
before, so they keep running as built in (no pending review, `up` works)
and the next lock write (`railswitch lock`, a Settings save) adds them as
resolved. From then on a change to them waits for review.

### Updates wait for review (D97)

A package whose content changes under the ref the lock pins (a railswitch
upgrade changes a built-in; a local package edited in a text editor: an
edit, an added or removed file) is not accepted unseen. Until it is
reviewed the project keeps running the stored copy of what the lock
accepted, in `render`, `up` and every dry run, and `overview --json`
reports `review_pending`. Without a stored copy (a lock written before
7a), or for a ref that changed (a package added, removed or at another
version in `project.toml`, or a slot switched between a built-in and a
local copy of it, even a byte-identical one), `render` and `up` refuse:

```
railswitch: stack.lock is out of date for local:phoenix@1: an update is waiting for review: railswitch lock --review
```

- `railswitch lock --review [--json]` shows every changed file as a diff,
  risky lines flagged (the checks below), and the hash of the exact
  `stack.lock` an accept writes ([JSON](json.md#lock---review)).
- `railswitch lock --accept <hash> [--restart]` recomputes the review,
  refuses another hash ("the update changed since it was reviewed"), then
  locks, stores and renders, all or none; `--restart` restarts the running
  worktrees the update changes (exit 3: written, restart failed).
- `railswitch lock` writes the lock when there is none or nothing to
  review; otherwise it prints the review and exits 1 naming the accept
  command.
- Other writes never accept a waiting update: `settings apply`, `project
  write`, `agent add` and Containerfile writes keep a waiting package's
  entry (and refuse when it has no stored copy); `pack file write` accepts
  only the file it writes, reviewed in the editor: when any other file of
  that package changed since it was accepted, the write refuses ("other
  files of <ref> changed since it was accepted: review them first").
- Ejects copy what was accepted: `containerfile eject` (Reset to default
  in the editor), the default `containerfile show` compares against,
  `agent add`'s Containerfiles and `pack eject` of a built-in the project
  locks all read the stored accepted copy while an update waits.
- A package that leaves the lock is remembered in its `[[removed]]` list
  (kind, key, version, source, sha256; the newest 32, one per ref). When
  the ref comes back (an option turned off and on in Settings, a version
  changed and changed back), it is locked at what was accepted, not at its
  current content: a waiting update still waits, and `lock --review`
  shows it against the remembered copy.

The checks flag, and everything else is shown as a diff only (it runs
inside a firewalled container):

| Check | Flagged |
|---|---|
| `firewall` | a host added to `deps.allow`, `app.allow` (D119), an agent's or a tool's `allow`, an agent's `[orchestrator] allow`; an option's or tool's `firewall` profiles changed |
| `runs-here` | an added or changed `Containerfile.*` instruction (continuation lines and heredoc bodies joined, flagged at its first changed line; commented lines too) that pipes `curl`/`wget` into a shell or interpreter (`sh`, `bash`, `zsh`, `dash`, `ash`, `ksh`, `fish`, `python`, `python3`, `perl`, `ruby`, `node`, `php`; any case or spacing, through `sudo`/`env` or a path), runs one through `<(`, `$(` or backticks, `ADD http(s)://`, `--security=insecure`, `--network=host`; a manifest that does not load; any file that is not text (a NUL or invalid UTF-8 byte: it is still diffed and checked, the byte shown as `\xNN`); a template's `[hooks]` command added or changed (D126: they run without being asked) |
| `image` | a `Containerfile.*` `FROM` line added or changed; any `[image]` field that picks what a service runs changed: an option's `pull`, `use`, `build`, `tag`, `args` and `[pin] default`, a pack's `file`, `tag` and `args`, a tool's or agent's `file` |
| `host-mount` | a `[[mounts]]` entry added or changed whose source is an absolute path or a placeholder |
| `port` | a `[[ports]]` entry added, or its `base`, `container`, `share` or `same_port` changed; an option's `[[routes]]` entry (a host Traefik exposes) added, or its `host` or `port` changed |
| `privilege` | a `[unit] add_capability` added; a top-level `.sh` of a package with `add_capability` changed |

Manifests are compared field by field, so reordering or reformatting one
flags nothing. `railswitch project new --pack local:<name>@<N>` (and
`--option <slot>=local:<name>@<N>`) works when the package is already in
the workspace directory before `project new` runs.

## Version chains

A pack's `[runtimes.<name>]` and `[db_name]` are chains: `from` lists
sources, read in the worktree, first match wins; `fallback` is the value
when none matches. The value becomes the placeholder `{<name>}` (and
`{<name>.major}`, the part before the first `.` or `-`), used in image tags,
build args, volume names and env. `[worktrees.<slug>.versions]` overrides a
runtime or an option's pin for one worktree, for example to try another
PostgreSQL there:

```toml
[worktrees.pg18-trial.versions]
postgres = "18"
```

`postgres@1` names its volume by major version, so that worktree starts with a
new database, filled from `db-dumps/` when there are dumps (D122), and finds its
old one when the override goes. Don't run `db dump` there: its files also fill
new worktrees, whose older server may not read them. Use `db snapshot`.

| Source | Reads |
|---|---|
| `.ruby-version`, `.nvmrc`, `.node-version`, `.bun-version` | the first line (a leading `v` dropped for Node and bun) |
| `.tool-versions:<tool>` | the `<tool> <version>` line (asdf) |
| `mise.toml:<tool>`, `.mise.toml:<tool>` | `[tools] <tool> = "<v>"`, `{ version = "<v>" }` or `["<v>", …]` (first) |
| `.java-version` | the first line (jenv) |
| `Gemfile` | `ruby "<v>"` |
| `Gemfile.lock`, `Gemfile.lock:<gem>` | `RUBY VERSION`, or the resolved version of `<gem>` |
| `package.json`, `package.json:<engine>` | `engines.node`, or `engines.<engine>` |
| `package.json:packageManager.<tool>` | `"packageManager": "<tool>@<v>[+<hash>]"`; nothing when it names another tool |
| `package-lock.json:<package>` | the installed version of `<package>` |
| `uv.lock:<package>` | the locked version of `<package>` |
| `<path>/database.yml[:<env>.database]` | `development.database` (`[db_name]` only) |

A Java version (`.java-version`, `.tool-versions:java`, `mise.toml:java`)
loses its distribution prefix and its `+<build>` part:
`temurin-25.0.3+9.0.LTS` is `25.0.3`, `corretto-21.0.2.13.1` is
`21.0.2.13.1`. Which JDK image or distribution that becomes is the pack's
Containerfile's choice.

A source is a path relative to the worktree; the file name picks the
parser, so `config/database.yml` and `.config/mise.toml` work. Loading a
package refuses a source of any other form (`runtimes.bun.from[1]: "x.lock"
is not a known version source`). A file that is missing or has no value is
skipped; a file that is unreadable or holds an invalid value is skipped
with a warning.

A runtime may set `drop_suffix`, a regexp: the end of the value that
matches it is dropped, from a source or the fallback. The phoenix example
pack sets `drop_suffix = "-otp-[0-9]+"`, because asdf and mise write
`elixir 1.18.4-otp-28` and its image tag adds `-otp-<erlang major>` itself
(D178). A pattern that doesn't compile, or one on `[db_name]`, is a load
error.

`fallback` is optional for a runtime. With none and no matching source the
value is empty: the rails pack's `bun` is empty unless the app pins bun, and
its `Containerfile.base` installs bun only when `BUN_VERSION` is set.

### Optional placeholders

`{<name>?}` is `""` when `<name>` has no value in the package's scope, where
`{<name>}` would be an error. The nvim tool names its npm volume
`npm_global_node{node?}`, so it works with a pack that has no `node` runtime.
`{env.X?}` still needs `X` set.

### The receiving service

`{self}`, in an env value only, is the id of the service whose env holds
it, which is also its alias on the worktree's dev network. In an option's
`[gives]` or `[agent_gives]` it is the receiver, where `{service}` is the
giver. The playwright option gives `APP_HOST = "{self}"`, so the app's
system tests tell the browser to load `http://rails:<port>` and an agent's
tell it to load the agent's own alias (D249). The container's own
`$HOSTNAME`, its short ID, is no good there: podman makes it a DNS name on
every network the container joins, so the browser, which is on the proxy
network too for its VNC route, can get the app's proxy address, which it
can't reach. Outside env `{self}` has no value.

### CPU shares

`{cpus.tool}` is a tool container's `--cpus` cap: a quarter of the host's
CPUs, at least 1. The playwright option gives the app it as
`BROWSER_CPUS`, and the rails pack's `test:system` task runs that many
workers (`PARALLEL_WORKERS`, unless the project sets one): Rails' default
is one per host core, and they all share the one browser (D174).

### Env references

An env value may use `{env.X}`: X's value from the pack's `[env]`, an
option's `[gives]` or the project's `[env]` (highest wins), e.g. a
project's `CLICKHOUSE_DATABASE_URL = "{env.CLICKHOUSE_URL}/events"`. An
`{env.X}` that holds a generated password (`{env.DATABASE_URL}`) expands
only in env, never in names, labels or links, and `railswitch env` masks the
result. A project `[env]` value reaches every service but deps; put one that
carries a password in `[services.<app>.env]` to keep it in the app. A value
whose `{env.X}` has no value at all is left out.

## Option pins and pack runtimes

An option can pin the version of its image (`[pin] name`, `default`):
`postgres = "16"`, `playwright = "1.60.0"`. When the project's pack also
has a runtime of that name, the pack's chain finds the version in the app
(the rails pack reads `playwright` from `Gemfile.lock`, so the browser
matches the app's client). High to low:

1. `[worktrees.<slug>.versions] <name>`
2. `[versions] <name>`
3. the pack's `[runtimes.<name>]`
4. the pin's `default`

`railswitch project new` writes a chosen option's pin default to
`[versions]` (`postgres = "16"`), except one the pack has a runtime for,
which would otherwise beat the app's own file.

## Routes

Traefik routes a host to a container port. Every router's rule is
`Host(<host>) && (ClientIP(<project subnet>) || <host clause>)` (D50), and
a routed service joins the project's proxy network.

| Route | Host | Declared by |
|---|---|---|
| the app | `<slug>.<prefix>.localhost` → `[app] port` | the pack |
| an option's | e.g. `s3.<slug>.<prefix>.localhost` | `[[routes]]` in `option.toml` (`name`, `host`, `port`, `root_redirect`) |
| the project's own | `<name>.<slug>.<prefix>.localhost` | `[[routes]]` in `project.toml` |

A project route needs no pack change, e.g. Vite's dev server for
`vite_rails` hot reload:

```toml
[[routes]]
name    = "vite"     # a DNS label; the router is <prefix>-<slug>-vite
service = "rails"    # any long-running service of the project (not deps, not an agent)
port    = 3036       # the container port
```

An option route's `root_redirect` (a path) sends `GET` and `HEAD` of `/`
there, through a second router (`<router>-root`) that matches only those;
every other request to `/` reaches the service. The RustFS console logs
in with `POST /`, which a redirect of every method would send to its page.

Render refuses two routes of one project with the same name or host, and
a route named like another's root router (`s3-ui-root` next to rustfs)
(`routes: router "s3" is used by rails and storage`). `railswitch machine`
lists every route.

## Links and tasks

A pack, option or tool `[[links]]` (`label`, `url`), like a project's
`[[links]]` in `project.toml`, is a worktree link. Its `url` may use only
`{worktree.host}`, `{worktree.slug}` and `{branch}`; any other placeholder
is a load error naming the file. A URL without a `scheme://` gets
`http://` (`vnc.{worktree.host}` → `http://vnc.<slug>.<prefix>.localhost`).
A worktree's links, in order: App (`http://{worktree.host}/`), the
project's `[[links]]` in file order, then the packages': the pack's, the
options' in slot order, then the enabled tools', each in file order.

`project.toml` hides package links by label; a label that no pack, option
or tool link of the project carries is an error at render
(`hide_links: no package link labelled "Nope"`):

```toml
hide_links = ["Routes", "Mailer previews"]   # top level, before any table
```

A project's `[tasks]` adds to the pack's `[tasks]`: a project task
overrides the pack's of the same name, and `""` removes it. A task name
must be non-empty and one line, and not `ls` (that is `railswitch task
ls`), in the project's `[tasks]` and a pack's alike.

```toml
[tasks]
test    = "bin/rspec"     # overrides the pack's test
console = ""              # removes the pack's console
lint    = "bin/rubocop"   # a project task
```

A task runs in the worktree's running app container, or a new one when
the app is down. `project.toml`'s top-level `fresh_tasks` names tasks that
always run in a new, throwaway container of the app image (as `railswitch
exec --fresh`), so they never touch the running server: a watcher such as
retest. A name with no task is an error at render
(`fresh_tasks: no task named "nope"`).

`terminal_tasks` names tasks the dashboard runs in a terminal panel in
the page, not as a job: anything you watch or type into (D175). The two
lists are independent; a name with no task is an error the same way.

```toml
fresh_tasks = ["retest"]      # top level, before any table
terminal_tasks = ["retest"]

[tasks]
retest = "retest --rails"
```

## Commands

- `railswitch pack eject <ref> [--as <name>]` copies a built-in pack or
  option into `packs/<name>/` (or `options/<name>/`), the manifest's `name`
  set to `<name>` (default: the built-in's). The project keeps the built-in
  until its ref says `local:<name>@<N>`; then `railswitch lock --review` and
  `railswitch lock --accept <hash>`. An existing
  directory is never overwritten: a local package is yours to edit.
- `railswitch pack new <name>` writes `packs/<name>/` with a `pack.toml`
  listing every field (commented), a `Containerfile.base`, an
  `entrypoints/entrypoint-app.sh` and a `README.md`. Nothing reads it until a
  ref names it, so it can stay half-written. For a new project, whose
  workspace `project new` has not created yet, `pack new --dir <workspace>
  <name>` writes `<workspace>/packs/<name>/`; then `railswitch project new
  <workspace> --pack local:<name>@1 …`.
- `railswitch pack new --option <slot> <name>` writes `options/<name>/`
  with an `option.toml` that loads as it is (`name`, `version = 1`, the
  slot, `service = "<name>"`, `works_with = ["*"]` and a placeholder
  `[image] pull`; every other field listed, commented) and a `README.md`.
- `railswitch pack show <ref>` prints a pack's or option's summary (app,
  runtimes and their sources, ports, pin, gives) and its `README.md`;
  `--json` prints one document (`docs/json.md`), with a local package's
  files. Built-ins need no workspace.
- `railswitch pack file show <ref> <path>` prints one file of a package,
  local or built in. `railswitch pack file write <ref> <path> --if-hash <h>
  [--dry-run] [--restart]` replaces a local package's file with stdin
  (`--if-hash ""`: adds it), and `railswitch pack file rm <ref> <path>
  --if-hash <h>` removes one (never the manifest). The hash is the one
  `pack file show --json` gave; a file changed since is refused. The
  package must still load with the change. When the project uses the
  package, the write also locks and renders, and a failure puts the file
  and `stack.lock` back; `--restart` then restarts the running worktrees
  the change reaches (D91). These are the dashboard's Library page's
  commands.
- The files `pack file write` takes (D93): the manifest (`pack.toml` or
  `option.toml`), `Containerfile.<name>`, `deps.allow`, `README.md` and
  `<name>.sh` at the package's top, and `entrypoints/<file>` and
  `initdb/<file>`, where `<name>` and `<file>` match
  `[A-Za-z0-9][A-Za-z0-9._-]*`. Anything else, a symlinked file, or a
  symlinked package directory, `entrypoints/` or `initdb/` is refused.
  `.sh` files are written 0755, others 0644.
- `railswitch pack ls` lists every pack and option: each built-in at its
  newest version and, in a workspace, its local packages (a local package
  that doesn't load yet is listed if its manifest has a `version`).

## README.md

A package's `README.md` says what it expects of the app: the changes an app
must make to run under it (bind the dev server to `0.0.0.0`, read the
database from the env an option gives, …). `railswitch pack show` prints it.

## The rails pack: JavaScript

The rails deps service installs the app's JavaScript with the tool its
lockfile names, first match in this order (D69):

| Lockfile | Install |
|---|---|
| `package-lock.json` | `npm ci --no-audit --no-fund` |
| `bun.lock` or `bun.lockb` | `bun install --frozen-lockfile` |
| `yarn.lock` | `yarn install --immutable` (yarn 1: `--frozen-lockfile`) |
| `pnpm-lock.yaml` | `pnpm install --frozen-lockfile` |

- A `package.json` without a lockfile fails: create one with
  `railswitch deps -- npm install` (or `bun`, `yarn`, `pnpm install`).
- **bun** is in the image only when the app pins a version: the pack's
  `[runtimes.bun]` reads `.bun-version`, `.tool-versions:bun` and
  `package.json` `"packageManager": "bun@<version>"`, with no fallback, and
  `Containerfile.base` installs that release when `BUN_VERSION` is set. A
  `bun.lock` without a pinned version fails naming the fix. A project
  created before this keeps its ejected `containerfiles/Containerfile.base`
  without the bun step until `railswitch containerfile eject base --force`
  (or merging the step by hand).
- **yarn and pnpm** come through corepack (`corepack enable` in the image),
  at the version `package.json` `"packageManager"` names (yarn 1 without
  one). Corepack never writes `packageManager` into `package.json`
  (`COREPACK_ENABLE_AUTO_PIN=0`). Node 25 and later no longer ship
  corepack, so the image installs it from npm there. A project whose
  ejected `containerfiles/Containerfile.base` predates this fails naming
  the fix: `railswitch containerfile eject base --force`.
- The install is skipped when nothing changed since the last one: a stamp
  in `node_modules/` records the Node and tool versions and the lockfile.

Another pack that wants the same (an Ember pack on bun, say) declares its
own `[runtimes.bun]` and copies the install step and the lockfile switch;
there is no shared add-on package (user, 2026-10-27).

## Environment layers

A service's env is built from seven layers, lowest first. When two layers
set the same variable, the higher one wins.

| # | Layer | Where it comes from |
|---|---|---|
| 1 | pack | the pack's `[env]`; for deps, also `[deps] frozen_env` |
| 2 | option | options' `[gives]` (and `[deps_env]`, `[agent_gives]`), and an option's, tool's or agent's own `[env]` |
| 3 | project | `project.toml [env]`, plus `[agents.<n>] env` and the nvim config repo |
| 4 | service | `project.toml [services.<id>.env]`, then for one worktree `[worktrees.<slug>.env]`, then `[worktrees.<slug>.services.<id>.env]` (D328) |
| 5 | worktree | `WORKTREE_ID`, `WORKTREE_SLUG`, `WORKTREE_HOST` and published ports |
| 6 | secret | git wiring for secrets with `git_host` (D33) |
| 7 | share | `[share] env` and `[share] gives`, only while the worktree is shared (D46) |

`[worktrees.<slug>.env]` reaches the services the project's `[env]` does,
every one but deps, and `{env.<NAME>}` in that worktree sees it. The
orchestrator gets none of a worktree's env.

Which services get which layers (least privilege: the browser gets no data
credentials, deps no project env and no share env) is listed in the
comment on `envSpecs` in `internal/render/env.go`, the source of truth.

## Conventions every package keeps

- The app's worktree is mounted at `/app`; the working directory is `/app`.
- The image's last `USER` is `appuser`, uid and gid 1000 (`UserNS=keep-id`
  maps the host user onto it). Directories that volumes mount on exist and
  belong to `appuser`.
- Every `FROM` is fully qualified (`docker.io/library/…`); nothing is read
  from the build context.
- A project with agents builds the agent base on the pack's image with
  `apt`, so such a pack's image is Debian-based (`[image] os = "debian"`);
  an option's addon must match the pack's `os`.
- Entrypoints are mounted at `/usr/local/bin/<file name>`; a workspace file
  `entrypoints/<file name>` replaces the package's (D13).
- The app entrypoint passes a stop (SIGTERM, SIGINT) to everything its
  command started and then exits 0, so `stop` ends a stopped unit, not a
  failed one. As PID 1 a shell ignores SIGTERM: an entrypoint that ends in
  `exec "$@"` relies on the command handling it itself, which a `bin/dev`
  that runs foreman as a child does not. `rails@1`'s entrypoint does this.
- The image has a POSIX `sh`. `exec`, `task`, `deps`, an on-demand agent
  and nvim's in-container client run their command under a `sh` wrapper
  that watches a pipe railswitch holds (`--preserve-fds 1`). When
  railswitch ends (a closed terminal window, a cancelled job), the wrapper
  sends the command's process group SIGHUP, then SIGKILL after 3 s: podman
  would leave an exec session or a `run` running. Transient containers
  run with `--init` so that SIGHUP reaches a command that would be PID 1.
  An on-demand agent's package entrypoint runs inside the wrapper
  (`--entrypoint sh`), so it gets the agent's arguments alone.
- The dev server listens on `0.0.0.0` (a pack sets the env its framework
  reads, or its `README.md` says what the app must change).

## Manifest fields

### `pack.toml`

| Field | Meaning |
|---|---|
| `name`, `version` | the package name (its directory) and version (the `N` of `@N`) |
| `[app] service` | the app's service id (`[stack] app` overrides it) |
| `[app] server` | the dev server command |
| `[app] port` | the container port the app route sends `<slug>.<prefix>.localhost` to |
| `[app] install` | the deps command, run through `deps_entrypoint` |
| `[app] health`, `health_start_period` | the app's health command (empty: none) and its start grace |
| `[app] entrypoint`, `deps_entrypoint` | package files mounted as the app's and the deps service's entrypoint. A project's `[hooks] deps` (D126) replaces deps's entrypoint with railswitch's hook runner, which runs `deps_entrypoint` first: a pack without one, whose image has an `ENTRYPOINT`, loses that entrypoint for deps while the project has deps hooks. The app's entrypoint must exec its arguments (the server, behind the start hooks) |
| `[deps] frozen_env` | env on the deps service only (a frozen install); `railswitch deps` leaves it out |
| `[image] file`, `tag`, `os`, `args` | the base image's Containerfile (ejected to `containerfiles/`), tag part, OS family and build args |
| `[runtimes.<name>]` | a version chain (`from`, optional `fallback`, optional `drop_suffix`): `{<name>}` |
| `[db_name]` | the database name chain: `{db}`, and `{db_path}` (`/{db}`) that the database options end `DATABASE_URL` with |
| `[db_test_name]` | the test database name chain: `{db_test}` (rails: `config/database.yml:test.database`); with no fallback, `{db}` with `_development` or `_dev` made `_test` |
| `dump_skip = ["<pattern>", …]` | database names (`path.Match` patterns, placeholders expanded; one that can't be is dropped) that `db dump` leaves out and restores ignore: ones the framework makes itself. The rails pack sets `{db_test}`, `{db_test}-[0-9]*` and `{db_test}_[0-9]*` (the test database and its parallel workers' copies) |
| `db_url_name = false` | `{db_path}` is empty: `DATABASE_URL` names no database, for a framework that takes the name per environment from its own config. Rails applies `DATABASE_URL` to whichever environment runs, so with the name in it tests would use the development database; the rails pack sets this |
| `[env]` | the app's env (layer 1): only what the framework reads |
| `[db_scheme] <option> = "<scheme>"` | the `DATABASE_URL` scheme per database option |
| `[share] env` | env while the worktree is shared on the tailnet |
| `[[caches]]` | volumes shared by every worktree: `name`, `mount`, `chown`, `data` |
| `[[worktree_volumes]]` | one volume per worktree: `name`, `mount`, `chown`, `data` |
| `[[ports]]` | `name`, `env`, `base` (host port `base` + worktree ID), `container` or `same_port`, `share` |
| `[defaults] <slot> = "<ref>"` | the options `project new` picks |
| `[tasks]`, `[[links]]` | named commands and worktree links |
| `[unit]` | `exec`, `memory`, `pids_limit`, `shm_size`, `run_init`, `tty` (`--tty --interactive`), `interactive` (`--interactive` only: stdin stays open, no tty), `success_exit_status` |
| `[detect] files` | `project detect` suggests the pack for a repository that has every one of these files (D87); no files: never suggested |

### `option.toml`

| Field | Meaning |
|---|---|
| `name`, `version`, `slot`, `service` | the option, its slot and its service id |
| `works_with` | pack names it works with, or `"*"` |
| `needs`, `generated` | slots that must be filled; generated passwords it uses (`{generated.X}`) |
| `[pin]` | `name`, `default`: the image version (`[versions] <name>` overrides) |
| `[image]` | exactly one of `pull` (a registry ref), `use = "app"`, or `build` (a standalone Containerfile with `tag`, `args`) |
| `[app_addon]` | `file`, `os`: a Containerfile the app's base chain should add |
| `[health]` | `cmd`, `interval`, `timeout`, `retries`, `start_period` |
| `entrypoint`, `command`, `firewall` | its entrypoint file, command and firewall profile(s) |
| `[gives]`, `[deps_env]`, `[agent_gives]`, `[env]` | env it gives the app, the deps service, agents, and its own service |
| `[share] gives` | `[gives]` while shared |
| `[dump]` | `command`, `file`: how `railswitch db dump` dumps it; with `list` (a command printing one database name per line) both run once per name as `{dump.db}`, each to its own file. `postgres@1` dumps every non-template database but `postgres`. `prepare` (optional) and `restore` (D121) are how `railswitch db restore` puts a file back into the running server, once per file with `{dump.db}` the name the file is for: `prepare` empties the database (postgres: `dropdb --force`, `createdb`), `restore` reads the file on its stdin (`pg_restore`); both run in the option's container. With `list`, both must use `{dump.db}`; without it, neither may. Every command is expanded and every file opened (no symlink) before anything runs. `postgres@1`'s `prepare` uses `dropdb --force`: PostgreSQL 13 or later. `up` runs the same `prepare` and `restore` for every dump when the option's data volume is new (D122), before the app starts: an option needs no initdb script of its own to restore a new worktree's database. So `restore` needs `[health]` (up starts the database alone and waits for it). A marker (`.railswitch/restore-pending/<worktree>`) is kept until a restore finishes, so the next `up` retries after a failure or a crash; any successful `db restore` clears it (so `up` never restores over what you restored by hand), as do `wt rm` and removing it by hand, which starts the app without the dumps. Only the files `[dump] file` names are restored: an older `postgres@1` copy (ejected or local) that still mounts `initdb/restore-dump.sh` restores twice, and `.sql`/`.sql.gz` files that script read are not restored any more |
| `[[volumes]]` | `name`, `mount`, `chown`, `seed`, `data` |
| `[[mounts]]`, `[[ports]]`, `[[routes]]`, `[[links]]`, `[unit]` | as named |
| `[[detect]]` | `file`, `match`, `evidence`: `project detect` suggests the option when a line of `file` matches `match` (RE2, unanchored: start it with `^\s*` so a commented line doesn't count); any rule is enough; `evidence` is what the page shows (default `<file>: <match>`) |

### Detection rules

Rules belong to the packages (D87); core only runs them. A rule path
(`[detect] files`, `[[detect]] file`) is a clean relative path inside the
repository made of letters, digits, `.`, `_`, `+`, `-` and `/`: no `..`, no
leading `/`, no glob. `project detect` checks out only these paths. A path
that is a symlink, has a symlinked parent, or is over 1 MiB counts as
absent. `match` must compile. Load refuses a rule that breaks either.

| Package | Rule |
|---|---|
| `rails@1` | `Gemfile` and `config/application.rb` |
| `postgres@1` | `Gemfile`: `gem "pg"` |
| `redis@1` | `Gemfile`: `gem "redis"` |
| `rustfs@1` | `Gemfile`: `gem "aws-sdk-s3"` |
| `sidekiq@1` | `Gemfile`: `gem "sidekiq"` |
| `playwright@1` | `Gemfile`: `gem "capybara-playwright-driver"`, or a gem whose name starts with `playwright` |

```toml
[detect]                                     # pack.toml
files = ["Gemfile", "config/application.rb"]

[[detect]]                                   # option.toml
file = "Gemfile"
match = '''^\s*gem\s+['"]pg['"]'''
evidence = "Gemfile: pg"
```

Every volume table (`[[caches]]`, `[[worktree_volumes]]`, an option's
`[[volumes]]`, a tool's or agent's `[[shared]]`) takes `data = "persistent" |
"cache"` (default `persistent`). `cache` says the volume holds only content
the service rebuilds, so the settings preview does not report "Data not
carried over" when an option change leaves it behind. No built-in package
marks one today.

### `tool.toml` and `agent.toml`

Tools (`nvim`) and agents (`claude@1`, or `local:<name>@N` under
`agents/`) build on the base image; see `docs/nvim.md` and the agent
decisions (D30, D55, D62) in the roadmap. Their fields: `name`, `service` or
`version`/`run`/`default`, `[image] file`, `entrypoint`, `firewall` or
`allow`, `worktree`/`home`/`caches` (tools), `[[shared]]`, `[[mounts]]`,
`[env]`, `[[secrets]]` (agents), `[[ports]]`, `[[links]]`, `[unit]`.

An agent package that can run a project's orchestrator says so with the
hosts it needs then, which replace its `allow` there (D278,
[orchestrator.md](orchestrator.md)):

```toml
[orchestrator]
allow = ["api.anthropic.com"]
```

It needs an `entrypoint`, which must limit the agent when
`RAILSWITCH_ORCHESTRATOR` is set: no shell, a permission prompt before it
writes a file, and `/usr/local/bin/railswitch-mcp` as its only MCP server.
In that container the package gets its own `[[mounts]]` files and its
`[env]` without values that hold a placeholder, but no `[[shared]]` volume
and no `setup`. Its `[config]` works there too, without the entrypoint's
help: railswitch puts what is saved in the home before each start (D297).

An agent run as a service (D142) runs its `entrypoint`, then its `[unit]
exec` words (or the user's arguments), in a tmux session inside its
container, once per session: start-of-session work belongs in the
entrypoint, which must `exec` the agent last. Such an agent needs an
`entrypoint` or `[unit] exec`: the image's own `ENTRYPOINT` isn't run in a
session.

The session has no tmux prefix key: every key reaches the agent except
`Ctrl-\`, which detaches the terminal (`railswitch agent` returns to the
shell, the agent keeps running; `railswitch agent` joins it again). Closing
the terminal leaves the same way.

An agent's `[session]` names the keys that railswitch presses in its session,
as tmux names them: two for **Cancel** on a request (D305), and one before a
follow-up to the orchestrator (D324):

```toml
[session]
interrupt = "Escape"   # stops the agent's turn
clear = "C-c"          # then empties its input box; leave it out when nothing is left there
stash = "C-s"          # puts a half-typed text aside, and brings it back after the next prompt
```

Set `interrupt` only for an agent whose screen changes every second or so
while it works (a spinner, a clock): railswitch takes a screen that stays the
same for 3 seconds as an agent that stopped. Without it, a request can't be
cancelled while the agent works.

An agent's `[config] paths` (D135) are the files and directories of its
home, relative to it, that make up its configuration: `railswitch agent
default promote` copies them (directories and regular files, and a symlink
that leads to another file of its item), item by item, into the project's
own saved config for the agent,
`<workspace>/.railswitch/agent-default/<agent>/`, or with `--shared` into
the one for all projects, `~/.config/railswitch/agent-config/<package>/`
(D284). railswitch mounts the one the project uses read-only at
`/opt/railswitch/agent-default` in the agent's containers. A running
container keeps the version it started with (D294). Applying it is the
package's job: its entrypoint (required with `[config]`) finds
`~/.railswitch-apply-default` in a home that should take the default (a new
home, or one `agent default apply` named), puts the default in place and
removes the file. The built-in `claude@1` does it with its
`apply-default.sh`.

An item is an entry of a listed directory, a listed file, or a key of a
listed `.json` file. Six more `[config]` fields say what to make of them
(D286), each optional:

| Field | What it holds |
|---|---|
| `shared` | What every home has from the saved config at each start, unless it has its own (D285): a directory of `paths`, or the keys of a `.json` file (`"<path>"`, or `"<path>#<key>"` for those inside one key). For a directory the entrypoint puts each saved entry the home doesn't have in the home as a link to `/opt/railswitch/agent-default/<path>`, and removes such a link whose entry is gone. That link is how railswitch tells the saved one from the worktree's own. Keys it adds to the home's file. `claude@1` does it with its `link-shared.sh` |
| `[[config.folders]]` | Folders that belong to the items of a `.json` file, which name them by path (D296): a plugin's files. `file` is that file, `key` the key that holds the path, anywhere in an item, and `under` the folder of the home they are in; a path elsewhere is only text. They are listed, compared and saved with their item, and the saved config has them in `saved`. `only` (optional) names the one entry of such a folder that is saved. The entrypoint puts a saved one in the home as a link, as for `shared`, or with `only` as a copy with an empty file `.railswitch-saved` in it. `state` (optional) lists names in such a folder that are the agent's own notes, never saved. `was` (optional) names a `[[shared]]` volume that an older version of the package mounted at `under`: `up` copies what a home lacks out of it |
| `times` | Keys of `.json` items that hold a time (RFC 3339): not compared |
| `[config.keys]` | For a `.json` file of `paths`, the keys that are config: `"<key>"`, `"<key>.*"` for each key inside it on its own, `"*"` for every other one. The rest is never listed or saved. A file without an entry counts whole, key by key |
| `runs` | What runs commands: paths, or `"<path>#<key>[/<key>]"`. Marked in `agent default changes`, as is a directory with an executable file |
| `own` | What the entrypoint writes there itself, so that it never shows as the user's change: a line of a text file, a string in a `.json` file (its object is left out), or an item's ID |

Every agent container has the project's shared notes (D141) at `~/notes`,
read-only, its worktree's notes inbox (D199) at `~/notes-inbox`, writable,
and `/usr/local/bin/railswitch-notes`, which prints what an agent should
read at session start: the rule for using the notes, then their file names
(which say what each holds), newest first, then the suggestions from this
worktree not yet reviewed. An agent suggests a note by writing it to
`~/notes-inbox`; the user accepts it into `~/notes` or rejects it (`notes
inbox`, or the dashboard's Notes page). Delivering it is the package's job, as it knows how its agent reads
context: `claude@1` registers it as a SessionStart hook; a package whose
agent reads a context file can write its output into that file from its
entrypoint, between markers it rewrites at every start. An agent whose own
memory feature is on will keep using it as well: turn it off in the package
when the notes should be the agent's only memory.

Every worktree's agent also has `/usr/local/bin/railswitch-report`, with
which it reports on the request it was handed (D301, `docs/requests.md`). It
needs `jq` and `RAILSWITCH_STATUS_FILE`, and the line typed after a request
asks for it. A package can send its agent back when a turn ends without a
report: `~/attachments/open.json` holds the open request as `{"id": "…"}`
(`""` for none), and `${RAILSWITCH_STATUS_FILE%.json}.report.json` the last
report, with its `id` and `ts`. Send it back once per turn, and not when the
turn ends with subagents still running; keep the status `working` meanwhile.
`claude@1` does it in its status hook, on `Stop`.

An agent's `[memory] path` (D136) is the directory in its home where it
keeps its own memory files, relative to the home (not one of its
`[config] paths`). railswitch mounts the project's one folder for the
agent, `<workspace>/.railswitch/agent-memory/<agent>/` (0700, never
removed), there in every worktree, writable: what one worktree's agent
saves, the others read, and `wt rm` keeps it. No built-in package sets
one: `claude@1` turns its auto memory off and uses the shared notes.
