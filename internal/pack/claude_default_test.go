package pack

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestClaudeApplyDefault: the default's items replace the home's (the old
// ones backed up), plugin records one by one, and .claude.json merges with
// the home's projects kept and the default's dropped.
func TestClaudeApplyDefault(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	def, home := t.TempDir(), t.TempDir()
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		t.Helper()
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write(filepath.Join(def, ".claude", "settings.json"), `{"theme":"dark"}`)
	write(filepath.Join(def, ".claude", "skills", "new", "SKILL.md"), "new")
	write(filepath.Join(def, ".claude", "plugins", "installed_plugins.json"), `{"plugins":{"p":[]}}`)
	write(filepath.Join(def, ".claude.json"), `{"theme":"x","hasCompletedOnboarding":true,"projects":{"/app":{"from":"default"}}}`)
	write(filepath.Join(home, ".claude", "settings.json"), `{"theme":"light"}`)
	write(filepath.Join(home, ".claude", "skills", "old", "SKILL.md"), "old")
	write(filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), `{"kept":true}`)
	write(filepath.Join(home, ".claude", "history.jsonl"), "kept")
	write(filepath.Join(home, ".claude.json"), `{"numStartups":3,"projects":{"/app":{"hasTrustDialogAccepted":true}}}`)

	out, err := exec.Command("sh", "builtin/agents/claude/apply-default.sh", def, home).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := read(filepath.Join(home, ".claude", "settings.json")); got != `{"theme":"dark"}` {
		t.Errorf("settings.json = %s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "old")); !os.IsNotExist(err) {
		t.Errorf("skills not replaced: %v", err)
	}
	if read(filepath.Join(home, ".claude", "skills", "new", "SKILL.md")) != "new" ||
		read(filepath.Join(home, ".claude", "plugins", "known_marketplaces.json")) != `{"kept":true}` ||
		read(filepath.Join(home, ".claude", "history.jsonl")) != "kept" {
		t.Error("an item the default lacks changed, or a new one is missing")
	}
	if read(filepath.Join(home, ".railswitch-default-backup", ".claude", "settings.json")) != `{"theme":"light"}` ||
		read(filepath.Join(home, ".railswitch-default-backup", ".claude", "skills", "old", "SKILL.md")) != "old" {
		t.Error("replaced items not backed up")
	}
	var cj map[string]any
	if err := json.Unmarshal([]byte(read(filepath.Join(home, ".claude.json"))), &cj); err != nil {
		t.Fatal(err)
	}
	proj, _ := cj["projects"].(map[string]any)["/app"].(map[string]any)
	if cj["theme"] != "x" || cj["hasCompletedOnboarding"] != true || cj["numStartups"] != float64(3) || proj["hasTrustDialogAccepted"] != true || proj["from"] != nil {
		t.Errorf(".claude.json = %v", cj)
	}
}

// TestClaudeMemory: railswitch's instructions go to railswitch.md, which
// CLAUDE.md imports once; the user's lines in CLAUDE.md survive later
// starts; a home from before keeps only its import lines.
func TestClaudeMemory(t *testing.T) {
	src := filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(src, []byte("# Container instructions\nuse the browser\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(dir string) {
		t.Helper()
		if out, err := exec.Command("sh", "builtin/agents/claude/memory.sh", src, dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	read := func(p string) string {
		t.Helper()
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	fresh := filepath.Join(t.TempDir(), ".claude")
	run(fresh)
	if got := read(filepath.Join(fresh, "CLAUDE.md")); got != "@railswitch.md\n" {
		t.Errorf("fresh CLAUDE.md = %q", got)
	}
	if read(filepath.Join(fresh, "railswitch.md")) != read(src) {
		t.Error("railswitch.md is not the package's")
	}
	// A tool adds its line (rtk init); the next start keeps it, once.
	if err := os.WriteFile(filepath.Join(fresh, "CLAUDE.md"), []byte("@railswitch.md\n@RTK.md\nmy note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(fresh)
	run(fresh)
	if got := read(filepath.Join(fresh, "CLAUDE.md")); got != "@railswitch.md\n@RTK.md\nmy note\n" {
		t.Errorf("CLAUDE.md after restarts = %q", got)
	}

	// An old home: CLAUDE.md is the old copy plus the import a setup just added.
	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "CLAUDE.md"), []byte("# Container instructions\nold text\n@RTK.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(old)
	if got := read(filepath.Join(old, "CLAUDE.md")); got != "@railswitch.md\n@RTK.md\n" {
		t.Errorf("migrated CLAUDE.md = %q", got)
	}

	// A new home that took a promoted default: its CLAUDE.md already
	// imports railswitch.md and is the user's, every line kept.
	promoted := t.TempDir()
	if err := os.WriteFile(filepath.Join(promoted, "CLAUDE.md"), []byte("@railswitch.md\n@RTK.md\nAlways run the linter.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(promoted)
	if got := read(filepath.Join(promoted, "CLAUDE.md")); got != "@railswitch.md\n@RTK.md\nAlways run the linter.\n" {
		t.Errorf("promoted CLAUDE.md = %q", got)
	}
}

// TestClaudeOrchestrator (D278): in the orchestrator's container the
// entrypoint starts claude with the four tools, railswitch's MCP server alone
// and a mode that asks; anywhere else as before.
func TestClaudeOrchestrator(t *testing.T) {
	data, err := os.ReadFile("builtin/agents/claude/entrypoints/entrypoint-claude.sh")
	if err != nil {
		t.Fatal(err)
	}
	const start = "if [ -n \"${RAILSWITCH_ORCHESTRATOR:-}\" ]; then"
	i := strings.Index(string(data), start)
	if i < 0 {
		t.Fatal("no orchestrator branch")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(orchestrator string) []string {
		cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+string(data)[i:], "entrypoint")
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir, "RAILSWITCH_ORCHESTRATOR=" + orchestrator}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.Split(strings.TrimSpace(string(out)), "\n")
	}
	want := []string{"--permission-mode", "default", "--tools", "Skill,Read,Write,Edit", "--allowedTools", "mcp__railswitch",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{"railswitch":{"command":"/usr/local/bin/railswitch-mcp"}}}`}
	if got := run("1"); !slices.Equal(got, want) {
		t.Errorf("orchestrator: claude %q", got)
	}
	if got := run(""); !slices.Equal(got, []string{"--dangerously-skip-permissions"}) {
		t.Errorf("worktree agent: claude %q", got)
	}
}

// D285: the home reads the saved skills, subagents and commands through
// links, unless it has its own version of one.
func TestClaudeLinkShared(t *testing.T) {
	saved, home := t.TempDir(), t.TempDir()
	write := func(root, p, s string, mode os.FileMode) {
		t.Helper()
		f := filepath.Join(root, ".claude", p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []string{saved, home} {
		write(r, "skills/same/SKILL.md", "same", 0o644)
		write(r, "agents/same.md", "same", 0o644)
		write(r, "skills/runs/go.sh", "x", map[string]os.FileMode{saved: 0o644, home: 0o755}[r])
	}
	write(saved, "skills/new thing/SKILL.md", "new", 0o644)
	write(saved, "skills/mine/SKILL.md", "saved", 0o644)
	write(home, "skills/mine/SKILL.md", "changed here", 0o644)
	write(home, "skills/only/SKILL.md", "made here", 0o644)
	write(saved, "commands/c.md", "c", 0o644)
	at := func(p string) string { return filepath.Join(home, ".claude", p) }
	for l, to := range map[string]string{"skills/gone": filepath.Join(saved, ".claude/skills/gone"), "skills/elsewhere": "/nowhere"} {
		if err := os.Symlink(to, at(l)); err != nil {
			t.Fatal(err)
		}
	}
	run := func() {
		t.Helper()
		if out, err := exec.Command("sh", "builtin/agents/claude/link-shared.sh", saved, home).CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatalf("%v: %s", err, out)
		}
	}
	check := func(when string, links, own, none []string) {
		t.Helper()
		for _, p := range links {
			if to, _ := os.Readlink(at(p)); to != filepath.Join(saved, ".claude", p) {
				t.Errorf("%s: %s links to %q", when, p, to)
			}
		}
		for _, p := range own {
			if fi, err := os.Lstat(at(p)); err != nil || fi.Mode()&os.ModeSymlink != 0 {
				t.Errorf("%s: %s isn't the home's own: %v", when, p, err)
			}
		}
		for _, p := range none {
			if _, err := os.Lstat(at(p)); err == nil {
				t.Errorf("%s: %s is there", when, p)
			}
		}
	}
	links := []string{"skills/same", "agents/same.md", "skills/new thing", "commands/c.md"}
	own := []string{"skills/runs", "skills/mine", "skills/only"}
	run()
	check("first", links, own, []string{"skills/gone"})
	if to, _ := os.Readlink(at("skills/elsewhere")); to != "/nowhere" {
		t.Errorf("the user's own link: %q", to)
	}
	// The home's version is saved, and another is taken out.
	write(saved, "skills/mine/SKILL.md", "changed here", 0o644)
	if err := os.RemoveAll(filepath.Join(saved, ".claude", "skills", "new thing")); err != nil {
		t.Fatal(err)
	}
	run()
	check("after a save", []string{"skills/mine", "skills/same"}, []string{"skills/only"}, []string{"skills/new thing"})
	// Nothing saved, nothing there: no folder is made.
	home = t.TempDir()
	saved = t.TempDir()
	run()
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("made folders for nothing")
	}
}
