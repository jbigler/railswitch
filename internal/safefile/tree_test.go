package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestTreeCopy: dirs and regular files come along; a symlink (to a file
// outside, or a dir) is skipped, and limits refuse.
func TestTreeCopy(t *testing.T) {
	src, dst, outside := t.TempDir(), t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600))
	must(os.MkdirAll(filepath.Join(src, ".claude", "skills", "x"), 0o755))
	must(os.WriteFile(filepath.Join(src, ".claude", "settings.json"), []byte("{}"), 0o600))
	must(os.WriteFile(filepath.Join(src, ".claude", "skills", "x", "run.sh"), []byte("#!/bin/sh"), 0o700))
	must(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(src, ".claude", "skills", "x", "leak")))
	must(os.Symlink(outside, filepath.Join(src, ".claude", "agents")))

	c := &TreeCopy{Files: 100, Bytes: 1 << 20}
	for _, rel := range []string{".claude/settings.json", ".claude/skills", ".claude/agents", ".claude/missing"} {
		must(c.Copy(src, rel, dst))
	}
	if data, err := os.ReadFile(filepath.Join(dst, ".claude", "settings.json")); err != nil || string(data) != "{}" {
		t.Errorf("settings.json: %q %v", data, err)
	}
	if fi, err := os.Stat(filepath.Join(dst, ".claude", "skills", "x", "run.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("run.sh: %v %v", fi, err)
	}
	for _, p := range []string{".claude/skills/x/leak", ".claude/agents"} {
		if _, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(p))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s copied: %v", p, err)
		}
	}
	if len(c.Skipped) != 2 {
		t.Errorf("Skipped = %v", c.Skipped)
	}

	small := &TreeCopy{Files: 100, Bytes: 1}
	if err := small.Copy(src, ".claude/settings.json", t.TempDir()); !errors.Is(err, ErrRefused) {
		t.Errorf("byte limit: %v", err)
	}
	few := &TreeCopy{Files: 2, Bytes: 1 << 20}
	if err := few.Copy(src, ".claude", t.TempDir()); !errors.Is(err, ErrRefused) {
		t.Errorf("file limit: %v", err)
	}
}

// A symlink comes along when it leads to something copied with it, and
// nowhere else, whatever other links it goes through.
func TestTreeCopyLinks(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, p := range []string{"it/bin/tool.js", "it/docs/A.md", "other/x"} {
		if err := errors.Join(os.MkdirAll(filepath.Join(src, filepath.Dir(p)), 0o755), os.WriteFile(filepath.Join(src, p), []byte(p), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{ // to its target; "" after: not copied
		"it/bin/tool": "tool.js", "it/d": "docs", "it/two": "bin/tool", "it/up": "docs/../bin/tool.js",
		"it/out": "../other/x", "it/abs": src + "/it/docs/A.md", "it/gone": "nothing", "it/loop": "loop",
		"it/viaout": "out", "it/etc": "../../../../../../../../etc/passwd", "it/docs/self": "../../it/docs/A.md",
	}
	for p, to := range links {
		if err := os.Symlink(to, filepath.Join(src, p)); err != nil {
			t.Fatal(err)
		}
	}
	c := &TreeCopy{Files: 100, Bytes: 1 << 20}
	if err := errors.Join(c.Copy(src, "other", dst), c.Copy(src, "it", dst)); err != nil {
		t.Fatal(err)
	}
	for p, to := range links {
		want := to
		if !slices.Contains([]string{"it/bin/tool", "it/d", "it/two", "it/up"}, p) {
			want = ""
		}
		if got, _ := os.Readlink(filepath.Join(dst, p)); got != want {
			t.Errorf("%s -> %q, want %q", p, got, want)
		}
		if skipped := slices.Contains(c.Skipped, p); skipped != (want == "") {
			t.Errorf("%s: skipped %t", p, skipped)
		}
	}
}
