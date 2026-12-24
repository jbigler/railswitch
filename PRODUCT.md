# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users
Developers of web applications, in any language or framework, on Linux with rootless podman. Their app runs on a collection of services, and they work on several git branches at once, often with an AI coding agent in each. Rails is the built-in pack, not the audience: the owner has also tested it with Clojure and Elixir (confirmed 2026-12-24). When they open the dashboard, the job is to jump into one worktree: pick a branch and get to its app, terminal, tests or agent quickly (confirmed by the user, 2026-12-24).

The first user is the project's owner, whose way of working decides: often over 12 worktrees at once, running and stopped, on a 2560x1440 screen. Others must be able to install and use it, but they don't drive the design (confirmed 2026-12-24).

## Product Purpose
railswitch runs a full development environment for each git branch: every worktree has the app's full set of services for development and testing (app server, database, cache, storage, browser) and its own hostname. Support for developing with AI agents is built in, and an editor is optional. The dashboard is its local browser page. It shows one project at a time, and runs `railswitch` commands for you.

## Positioning
Switching branches is switching worktrees: everything a branch needs is already running beside it.

## Operating Context
A local page at `http://railswitch.localhost:7700/`, kept open beside an editor, a terminal and the app's own browser tabs. Work ends in the app, a terminal, GitHub or Dozzle (logs).

## Capabilities and Constraints
- Pages: Worktrees, Orchestrator, Branches, Images, Tidy, Library, Settings, Notes, Virtual Office, Machine. `docs/dashboard.md` describes each.
- Server-rendered Go templates, one stylesheet and plain ES modules. No npm.
- The Content-Security-Policy allows no inline script or style. The page loads nothing from other hosts.
- The user sets the colours (`railswitch dashboard colors`), in light and dark; `/theme.css` carries them as CSS variables.
- At 800 px or less the page shows one column.
- Terms: `GLOSSARY.md`.
- Leave as they are unless the owner says otherwise (confirmed 2026-12-24): the climbing wall look (D309 to D318 in `docs/roadmap.md`), which later work refines and doesn't replace; a worktree's colour, which comes from the worktree and is the same everywhere, the usage chart included; the Virtual Office's 3D view and sets.
- The keys (`docs/dashboard.md`, Keys) may change; the owner didn't ask to keep them fixed.

## Brand Commitments
The name: RailSwitch in the page, `railswitch` for the command.

## Evidence on Hand
`make live` serves the dashboard on test fixtures at `http://127.0.0.1:7799/p/ftest`. There are no testimonials, user counts or benchmarks.

## Product Principles
- Pages, examples and words fit any web app; what is particular to a framework comes from its pack.
- Jumping into one worktree comes first; everything else on the page makes room for it.
- What is running, what is stopped and what needs you is clear at a glance, with over 12 worktrees.
- A wide screen's space shows something useful, not empty sides.
- Every page works the same way.

## Accessibility & Inclusion
WCAG 2.2 AA (confirmed 2026-12-24). New work is checked against it; existing gaps are fixed as pages are touched. The dashboard has not been audited against it, or tried with a screen reader. Keyboard use is built in.
