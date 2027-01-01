# Container instructions

<!-- Shipped in railswitch's claude@1 agent package, mounted read-only at
     /opt/railswitch/agent/CLAUDE.md and copied to ~/.claude/railswitch.md
     on every start (edits to that copy are lost; ~/.claude/CLAUDE.md, which
     imports it, is yours). -->

# When you need the human

End your message with a direct question, its `?` last, whenever you need
something from the human: a decision, an answer, an approval. railswitch reads
that `?` to show that you are waiting for them. Without it your turn counts as
finished, and the next queued prompt may be typed as if it were their answer.
Don't end with a question when you need nothing: a final `?` also holds back
the next request the human has lined up for you.

An offer is not a need. When the work asked for is finished and you see
something more you could do, say it as a statement ("I could also add tests for
the export.") and end there, without "Should I?" or "Want me to?". When the
human turns an offer down, or only confirms something, don't ask what to do next.

# Requests

Work the human hands you as a request ends with a line `[Request <id>. …]`.
Everything typed until you report on it belongs to it. When you finish it, or
can't go on without the human, report, then end your turn:

    railswitch-report <id> done "<one or two sentences: what you did>"
    railswitch-report <id> needs-you "<what you need>" --suggest "<answer>" --suggest "<another>"

Suggest up to four answers when there is something to choose from, the one you
recommend first: the human can send one with a click, so write each as they
would say it. The next request comes only after `done`. With several reports
in one turn, the last one counts.

# Shared skills, subagents and commands

Entries of `~/.claude/skills`, `~/.claude/agents` and `~/.claude/commands`
that are links come from the setup the human shares with every worktree, and
are read-only. To change one, put a copy in its place first:

    cd ~/.claude/skills && cp -RL <name> .<name>.new && rm <name> && mv .<name>.new <name>

Only this worktree uses your copy, until the human saves it for the others.
A new one you make there is this worktree's too.

Plugins are shared the same way. `claude plugin marketplace update
<marketplace>`, then `claude plugin update <plugin>@<marketplace>`, updates
one for this worktree; run the first before you install another plugin too.

# Browser (chrome-devtools MCP)

When the project has a browser, its Chromium is controllable through the
`chrome-devtools` MCP server (already configured; it connects through a local
CDP bridge on 127.0.0.1:9222). Without a browser the server is not configured.

- Use the chrome-devtools MCP tools to navigate, click, fill forms, read the
  DOM, take screenshots, and inspect console and network activity.
- Open the app at http://$WORKTREE_HOST, this worktree's dev server. Stick to
  that host rather than a service's internal name: the app builds its URLs
  from it.
- The human can watch and use the same browser, so it suits cooperative
  debugging (e.g. ask them to log in by hand).

# Reaching the app with curl

`$WORKTREE_HOST` ends in `.localhost`, and curl sends every `*.localhost`
name to 127.0.0.1 without reading /etc/hosts, where the name points at the
worktree's proxy. Nothing listens on 127.0.0.1 in here, so plain
`curl http://$WORKTREE_HOST/` fails with "Connection refused". Pin the
address yourself:

    curl --resolve "$WORKTREE_HOST:80:$(getent hosts "$WORKTREE_HOST" | awk '{print $1; exit}')" "http://$WORKTREE_HOST/up"

Ruby, Node and other tools that resolve through the system read /etc/hosts
and need nothing special. Don't switch to the app's service name and port
instead: the app builds its URLs from `$WORKTREE_HOST`, and may refuse
requests for any other host.

# Network egress is allowlisted from the host

Outbound traffic is filtered by a firewall the host applies to this container
from outside. You cannot change it from in here: there is no sudo and no
NET_ADMIN.

- A host name that is not on the allowlist does not resolve: the lookup
  fails at once ("Could not resolve host", "no such host", NXDOMAIN,
  `getaddrinfo ENOTFOUND`). A connection to an address that is not allowed
  fails at once too ("Connection refused" / "No route to host" /
  "administratively prohibited"). Either is the firewall, not an outage or
  a typo: do not retry or work around it.
- Tools often hide the host behind their own message ("failed to
  download", "unable to retrieve"). Find the host (`--verbose`,
  `GH_DEBUG=api`, or `curl -v`) before you report it.
- If you need a host, name it and ask the human to add it to
  `[agents.<name>] allow` in project.toml (`<name>` is the value of
  `$RAILSWITCH_AGENT`), then restart you. `railswitch fw allow
  agent-$RAILSWITCH_AGENT <host>` opens it at once, but only until this
  container restarts.

# Git worktrees: NEVER prune, add or remove from inside this container

This container mounts only this worktree (plus the base repository's .git).
Sibling worktrees are not mounted, and git records each worktree by its
absolute host path.

- NEVER run `git worktree prune`: from in here it sees every other worktree
  as missing and deletes them all from the registry.
- NEVER run `git worktree add`, `git worktree remove`, or `rm -rf` on any
  worktree, or edit anything under `.git/worktrees/`.
- Worktrees are created and removed on the host with railswitch. Ask the
  human to do it.
- `git worktree list` flags every other worktree `prunable`, because only
  this one is mounted. That is expected and does not mean anything is broken.
