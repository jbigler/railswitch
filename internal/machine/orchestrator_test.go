package machine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOrchestratorConfigs(t *testing.T) {
	config := t.TempDir()
	if got, err := OrchestratorConfigs(config); err != nil || len(got) != 0 {
		t.Errorf("no folder: %v, %v", got, err)
	}
	// The user keeps one of them elsewhere, in a git repository.
	real := t.TempDir()
	for _, f := range []string{"a/.x/skills/one/SKILL.md", "a/.x/skills/one/more.md", "a/.x/settings.json", ".b.lock", real + "/.git/HEAD", real + "/skills/two/SKILL.md"} {
		if !filepath.IsAbs(f) {
			f = filepath.Join(config, "orchestrator", f)
		}
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, filepath.Join(config, "orchestrator", "b")); err != nil {
		t.Fatal(err)
	}
	want := []OrchestratorConfig{
		{Package: "a", Path: filepath.Join(config, "orchestrator", "a"), Skills: []string{"one"}, Files: []string{".x/settings.json"}},
		{Package: "b", Path: filepath.Join(config, "orchestrator", "b"), Skills: []string{"two"}, Files: []string{}},
	}
	if got, err := OrchestratorConfigs(config); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
}
