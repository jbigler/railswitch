package cli

import (
	"context"
	"errors"
	"os"

	"github.com/jbigler/railswitch/internal/lifecycle"
	"github.com/jbigler/railswitch/internal/workspace"
)

// lifecycle loads the workspace and wires a lifecycle.L for the current
// worktree (-w <slug>, or the worktree the working directory is in).
func (e *env) lifecycle(ctx context.Context, cmd string) (*lifecycle.L, string, int) {
	l, code := e.projectLifecycle(ctx)
	if code != 0 {
		return nil, "", code
	}
	if l.WS.Slug == "" {
		return nil, "", e.usageErr("%s: not in a worktree; run it in <workspace>/worktrees/<worktree>/ or pass -w <worktree>", cmd)
	}
	return l, l.WS.Slug, 0
}

// projectLifecycle loads the workspace and wires a lifecycle.L for a
// project-wide command: no worktree needed.
func (e *env) projectLifecycle(ctx context.Context) (*lifecycle.L, int) {
	l, err := e.loadLifecycle(ctx)
	if err != nil {
		return nil, e.fail(err)
	}
	return l, 0
}

// loadLifecycle is projectLifecycle with the error to act on.
func (e *env) loadLifecycle(ctx context.Context) (*lifecycle.L, error) {
	w, err := workspace.Load(ctx, e.dir, e.slug)
	if err != nil {
		return nil, err
	}
	// -t only when both ends are a terminal: redirected output gets no tty mangling.
	tty := false
	if in, ok := e.stdin.(*os.File); ok && isTerminal(in) {
		if out, ok := e.stdout.(*os.File); ok && isTerminal(out) {
			tty = true
		}
	}
	return &lifecycle.L{R: e.run, WS: w, Out: e.stdout, Err: e.stderr, In: e.stdin, TTY: tty, LookPath: lookPath, ConfigDir: w.Dirs.Config, TraefikAPI: traefikAPI}, nil
}

// traefikAPI is the Traefik API up waits on for the app's route ("": the
// shared proxy's); tests point it elsewhere.
var traefikAPI string

// simple is a lifecycle command that takes no arguments.
func simple(name string, run func(*lifecycle.L, context.Context, string) error) command {
	return func(ctx context.Context, e *env, args []string) int {
		fs := e.flags(name)
		if code, ok := parse(fs, args); !ok {
			return code
		}
		if fs.NArg() != 0 {
			return e.usageErr("%s takes no arguments", name)
		}
		l, slug, code := e.lifecycle(ctx, name)
		if code != 0 {
			return code
		}
		if err := run(l, ctx, slug); err != nil {
			return e.fail(err)
		}
		return 0
	}
}

var cmdUp = simple("up", (*lifecycle.L).Up)

// railswitch stop [<service>]: stop the worktree's stack, or with a
// service name only that tool service (D248).
func cmdStop(ctx context.Context, e *env, args []string) int {
	return serviceOrAll(ctx, e, args, "stop", (*lifecycle.L).StopService, (*lifecycle.L).Stop)
}

// railswitch start <service>: start one tool service of the worktree
// alone, an on-demand browser say (D248). The whole worktree is up.
func cmdStart(ctx context.Context, e *env, args []string) int {
	return serviceOrAll(ctx, e, args, "start", (*lifecycle.L).StartService, nil)
}

// serviceOrAll runs a command that takes one service, or (with all set)
// none for the whole worktree.
func serviceOrAll(ctx context.Context, e *env, args []string, name string, one func(*lifecycle.L, context.Context, string, string) error, all func(*lifecycle.L, context.Context, string) error) int {
	fs := e.flags(name)
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 1 || fs.NArg() == 0 && all == nil {
		return e.usageErr("usage: railswitch %s", synopses[name])
	}
	l, slug, code := e.lifecycle(ctx, name)
	if code != 0 {
		return code
	}
	var err error
	if fs.NArg() == 1 {
		err = one(l, ctx, slug, fs.Arg(0))
	} else {
		err = all(l, ctx, slug)
	}
	if err != nil {
		var u *lifecycle.UsageError
		if errors.As(err, &u) {
			return e.usageErr("%s", u.Msg)
		}
		return e.fail(err)
	}
	return 0
}

// railswitch restart [<service>]: restart the worktree's stack (stop,
// then up), or with a service name only that service's unit.
func cmdRestart(ctx context.Context, e *env, args []string) int {
	fs := e.flags("restart")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 1 {
		return e.usageErr("usage: railswitch restart [<service>]")
	}
	l, slug, code := e.lifecycle(ctx, "restart")
	if code != 0 {
		return code
	}
	var err error
	if fs.NArg() == 1 {
		err = l.RestartService(ctx, slug, fs.Arg(0))
	} else {
		err = l.Restart(ctx, slug)
	}
	if err != nil {
		var u *lifecycle.UsageError
		if errors.As(err, &u) {
			return e.usageErr("%s", u.Msg)
		}
		return e.fail(err)
	}
	return 0
}

// railswitch down [--yes]: stop the worktree, remove its containers and
// per-worktree volumes.
func cmdDown(ctx context.Context, e *env, args []string) int {
	fs := e.flags("down")
	yes := fs.Bool("yes", false, "delete the volumes without asking")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("usage: railswitch down [--yes]")
	}
	l, slug, code := e.lifecycle(ctx, "down")
	if code != 0 {
		return code
	}
	if err := l.Down(ctx, slug, *yes); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch status: each service's unit state and health.
func cmdStatus(ctx context.Context, e *env, args []string) int {
	fs := e.flags("status")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("status takes no arguments")
	}
	l, slug, code := e.lifecycle(ctx, "status")
	if code != 0 {
		return code
	}
	if err := l.Status(ctx, slug, e.json); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch stats [--all]: each service's CPU, memory and PIDs against
// its limits (D161), for the worktree or, with --all, every worktree.
func cmdStats(ctx context.Context, e *env, args []string) int {
	fs := e.flags("stats")
	all := fs.Bool("all", false, "every worktree of the project")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("stats takes no arguments")
	}
	var l *lifecycle.L
	slug, code := "", 0
	if *all {
		l, code = e.projectLifecycle(ctx)
	} else {
		l, slug, code = e.lifecycle(ctx, "stats")
	}
	if code != 0 {
		return code
	}
	if err := l.Stats(ctx, slug, e.json); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch logs [-f] [service]: a service's logs (default: the app).
func cmdLogs(ctx context.Context, e *env, args []string) int {
	fs := e.flags("logs")
	follow := fs.Bool("f", false, "follow")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 1 {
		return e.usageErr("usage: railswitch logs [-f] [service]")
	}
	l, slug, code := e.lifecycle(ctx, "logs")
	if code != 0 {
		return code
	}
	if err := l.Logs(ctx, slug, fs.Arg(0), *follow); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch exec [--fresh] -- <cmd>: run cmd in the app.
func cmdExec(ctx context.Context, e *env, args []string) int {
	fs := e.flags("exec")
	fresh := fs.Bool("fresh", false, "run in a new transient container, not the running app")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() == 0 {
		return e.usageErr("usage: railswitch exec [--fresh] -- <command> [args]")
	}
	l, slug, code := e.lifecycle(ctx, "exec")
	if code != 0 {
		return code
	}
	if err := l.Exec(ctx, slug, *fresh, fs.Args()); err != nil {
		return e.failCommand(err)
	}
	return 0
}

// railswitch build [--force] [--pull]: build the worktree's images.
func cmdBuild(ctx context.Context, e *env, args []string) int {
	fs := e.flags("build")
	force := fs.Bool("force", false, "rebuild images that exist")
	pull := fs.Bool("pull", false, "re-pull every FROM image, record the new digests and rebuild from the first changed one")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return e.usageErr("usage: railswitch build [--force] [--pull]")
	}
	l, slug, code := e.lifecycle(ctx, "build")
	if code != 0 {
		return code
	}
	if err := l.Build(ctx, slug, *force, *pull); err != nil {
		return e.fail(err)
	}
	return 0
}

// railswitch deps -- <cmd>: run cmd in a transient deps container, unfrozen
// (D35), e.g. `railswitch deps -- bundle add rack-attack`.
func cmdDeps(ctx context.Context, e *env, args []string) int {
	fs := e.flags("deps")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if fs.NArg() == 0 {
		return e.usageErr("usage: railswitch deps -- <command> [args]")
	}
	l, slug, code := e.lifecycle(ctx, "deps")
	if code != 0 {
		return code
	}
	if err := l.Deps(ctx, slug, fs.Args()); err != nil {
		return e.failCommand(err)
	}
	return 0
}

// failCommand is fail for exec and deps: the container command's own
// non-zero exit code becomes railswitch's, with nothing more printed.
func (e *env) failCommand(err error) int {
	var x *lifecycle.ExitError
	if errors.As(err, &x) {
		return x.Code
	}
	return e.fail(err)
}
