# The worktree agent config

Status: built, on the command line: listing the unsaved changes and saving
only those you pick (D286, D292), one config for all projects or a
project's own (D284, D293), and skills, subagents, commands and plugins read
from the saved config (D285, D295, D296). Not built yet: the dashboard's
list. Building it makes the code match this page, then removes this line and
the last section. Until then the dashboard saves every change, for its
project only, and D135 describes how a worktree takes a config.

The **worktree agent config** is your saved setup for the agents in your
worktrees: skills, plugins, instructions, theme and settings. You set one
agent up the way you like, save it, and every worktree's agent has it.

It is one of three setups, and each agent uses only its own:

| Setup | Who uses it | Where it comes from |
|---|---|---|
| The repo's (`.claude/` in git) | Worktree agents in that repo | The repo |
| Worktree agent config | Worktree agents | You, saved from a worktree |
| Orchestrator config | Orchestrators | You (`docs/orchestrator.md`) |

What only one project needs usually belongs in its repo, so the rest is
yours, and you want it everywhere.

## Saving it

1. Change something in any worktree's agent: install a plugin, write a
   skill, pick a theme. It applies in that worktree only.
2. The Agent card shows **Unsaved config changes**.
3. **Worktree agent config…** lists what was added, changed or removed:
   skills, subagents, commands, plugins, hooks, instructions and
   settings, each with its difference and a tick. Hooks, plugins and
   anything else that runs commands are marked, since the agent can write
   these files as well as you can.
4. Untick what you don't want to share, then choose:
   - **Save for all projects**, the usual choice.
   - **Save for this project only**, for one that needs something
     different.

Saving is refused when a file changed after the list was shown; the list
is then shown again. **Discard** puts the worktree's agent back to the
saved config at its next start.

**Only what you changed is saved.** Add skill X in one worktree and save,
then skill Y in another that started before X existed: both are kept. When
the item you changed was also changed in the saved config since your
worktree's agent started, the list says you would replace a newer version.

## All projects, or one

A project uses its own config when it has one, **instead of** the one for
all projects. The two are never merged, so there is one place each skill
can come from.

- The first **Save for this project only** starts from the config the
  project uses then, plus what you ticked.
- A project with its own config stops getting updates from the shared one.
  The dialog says which one is in use, and **Use the shared config**
  drops the project's own after a confirm.
- Saving to the one your worktree doesn't use compares with that one. What
  it has and your worktree lacks is listed as removed, not ticked: your
  worktree may never have had it. The same goes for an agent with no record
  of what it started from.
- After **Use the shared config**, what only the project's own had is listed
  as unsaved in the worktrees that have it. The dropped config is kept until
  you drop another.

The default configs you had before this stay, each as its project's own,
until you save one for all projects and switch.

Projects accept updates of an agent's package at different times. What a
newer version counts as config stays in the shared one when a project with
an older version saves.

## What stays in sync

| | Skills, subagents, commands, plugins | Settings, theme, instructions, hooks |
|---|---|---|
| **In a worktree** | Read from the saved config, read-only | A copy |
| **After you save** | In every worktree, when its agent's container next starts | In new worktrees; in others when you apply it |

Saving is enough to share a new skill or plugin, and a plugin that is on
in the saved config is on in every worktree, unless you turned it off there.
For the second column, apply
the config to **This worktree** or **Every worktree**, as today.

A running agent keeps the version it started with, whole, until its
container stops (D294). Saved versions no container uses any more are
removed at the next save. A container that `up` started and in which no
agent has run yet restarts at the next `up` or agent start, so it takes the
newest.

**A worktree's own version wins.** To improve a shared skill, change it in
one worktree. The shared one is read-only there, so the agent first puts a
copy in its place, as its instructions say. That version is used there, and
only there, until you save it; then the worktree goes back to reading the
shared one. A skill of yours still wins over a repo skill of the same name,
as Claude Code has it.

**A shared skill goes only when you name it** (D295). One you delete in a
worktree is listed as removed, not ticked, and is back at the agent's next
start.

A worktree whose agent got its config before this has copies. Those that
match the saved ones become links at its next start; one that differs
counts as the worktree's own until you save it or apply the config.

**Plugins don't update themselves**: the saved config is read-only, and
railswitch turns Claude Code's own updates off. Update one in a worktree
(`claude plugin marketplace update <marketplace>`, then `claude plugin
update <plugin>`), then save. Installing a new one there starts with the
same marketplace update.

A plugin's files are part of it: the list shows them, so a changed script
shows even when the version is the same. When it was installed or updated
isn't a change.

## Plugins you already have

Before D296 plugins sat in two volumes that every worktree's agent could
write to: an agent could change the code another worktree's agent ran. Once
you accept the package's update, no agent mounts them. The next `up` copies
what the worktree's agent uses out of them into its home, so nothing has to
be installed again.

A config you saved before has the plugins' names, not their files. `up`
doesn't add them from the volumes, since any agent could have changed them
there: the list shows them as changed, with their files, and you save them
once. A new worktree of the project gets its own copies until then; another
project has to install them, as before. Once they are saved, every worktree
reads the saved ones and its copies go.

The volumes stay until you remove them: `railswitch gc --volumes` offers
them once no worktree of the project needs anything from them, and
`railswitch project rm --purge` removes them with the rest.

## Where it lives

- For all projects: `~/.config/railswitch/agent-config/<agent package>/`.
- For one project: `<workspace>/.railswitch/agent-default/<agent>/`, where
  it is today.

What each worktree's agent started from is recorded on the host, in
`<workspace>/.railswitch/agent-base/<worktree>/<agent>.json`, since the
agent can write its own home. An agent from before this has no record:
every difference is listed then.

Both hold the files the package's `[config] paths` lists, laid out as in
the agent's home, and are mounted read-only at
`/opt/railswitch/agent-default`. JSON files are compared and saved key by
key, and only the keys that are config: nearly all of a real `.claude.json`
is state (counters, caches, the account, the machine's ID). What the
package's entrypoint writes there itself is never listed or saved. The package says which of them are read
from there (`[config] shared`); its entrypoint puts them in place at each
start. For `claude@1` (D291, D296):

| In `~/.claude` | What the entrypoint puts there |
|---|---|
| `skills/<name>`, `agents/<file>`, `commands/<file>` | A link to the saved one, unless the worktree has its own |
| `plugins/cache/<marketplace>/<plugin>/<version>` | The same |
| `plugins/marketplaces/<marketplace>/` | A copy of the marketplace's catalog, with the files of the installed plugins that it names by a path, unless the worktree updated that marketplace |
| `plugins/known_marketplaces.json`, `plugins/installed_plugins.json` | The saved records, with the worktree's own added, before Claude Code starts |
| `settings.json`: `enabledPlugins`, `extraKnownMarketplaces` | The saved ones, except what the worktree changed |

A link whose saved item is gone is removed, with its record. In the saved
config the plugins' files are in `.claude/plugins/.cache` and
`.claude/plugins/.marketplaces`. Two folders Claude Code has for
this won't do. Skills in an administrator's (`/etc/claude-code`) win over
the worktree's own. Plugins in a seed (`CLAUDE_CODE_PLUGIN_SEED_DIR`) can't
be updated or added to from a worktree, and a new home's first session
lacks their skills.

## Commands

The commands keep their names:

- `railswitch agent default changes [<name>] [--shared]`: the worktree's
  unsaved config changes, with their hash; with `--shared` against the config
  for all projects, also when the project has its own.
- `railswitch agent default promote [<name>] [--shared] [--item
  <item>]… [--hash <hash>] [--all]`: saves them, for this project, or
  with `--shared` for all. `--item` saves only those named. `--all`, as
  today, also applies it to every other worktree.
- `railswitch agent default apply [<name>] [--all]`: as today.
- `railswitch agent default rm [<name>]`: drops the project's own config,
  so it uses the shared one.

## Security

- No agent can write what another agent reads. A change crosses from one
  worktree to the others only when you save it from a list that shows it.
- That list is the check. An agent can edit its own setup, so read the
  marked items before you save for all projects: they run in each one.
- What is read from an agent's home is hostile: regular files only, no
  symlinks followed, sizes and counts capped, as D135 has it. The list
  spells out characters you wouldn't see (`<U+E0072>`).

## To check while building

- That a first session with network leaves no unsaved change. Without it, it
  doesn't, with plugins too, and after a marketplace update.
- Two projects with a `local:` agent package of the same name for different
  agents: the config for all projects goes by package name, so they would
  share one. (Versions of one package may: D293.)
- `docs/dashboard.md`, the contract files, and the guide's "Your config for
  every worktree's agent".
