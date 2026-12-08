package config

import (
	"errors"
	"strings"
	"testing"
)

const base = commented + "\n[image]\nbase = \"containerfiles/Containerfile.base\"\n"

const withSecrets = base + `
# the token
[secrets.a]                # first
services = ["rails"]
env      = "A_KEY"         # as env

[secrets.b]
services = ["rails"]
scope = "machine"
git_host = "github.com"

[tools.nvim]
config_repo = "https://example.com/n.git"
`

func TestRemoveSecretText(t *testing.T) {
	got, err := RemoveSecretText("project.toml", withSecrets, "a")
	if err != nil {
		t.Fatal(err)
	}
	want := base + `
# the token

[secrets.b]
services = ["rails"]
scope = "machine"
git_host = "github.com"

[tools.nvim]
config_repo = "https://example.com/n.git"
`
	if got != want {
		t.Fatalf("remove a:\n%s\nwant:\n%s", got, want)
	}
	got, err = RemoveSecretText("project.toml", got, "b")
	if err != nil {
		t.Fatal(err)
	}
	want = base + `
# the token

[tools.nvim]
config_repo = "https://example.com/n.git"
`
	if got != want {
		t.Fatalf("remove b:\n%s\nwant:\n%s", got, want)
	}
	// The last table in the file.
	last := base + "\n[secrets.c]\nservices = [\"rails\"]\n"
	if got, err := RemoveSecretText("project.toml", last, "c"); err != nil || got != base {
		t.Fatalf("remove last: %v\n%q", err, got)
	}
	if _, err := RemoveSecretText("project.toml", withSecrets, "nope"); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared: %v", err)
	}
	dotted := base + "\n[secrets]\nc.services = [\"rails\"]\n"
	var blocked *BlockedError
	if _, err := RemoveSecretText("project.toml", dotted, "c"); !errors.As(err, &blocked) {
		t.Fatalf("dotted: %v", err)
	}
}

func TestEditSecretText(t *testing.T) {
	file := ""
	got, err := EditSecretText("project.toml", withSecrets, "a", &file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(withSecrets, "env      = \"A_KEY\"         # as env\n", "", 1); got != want {
		t.Fatalf("to file:\n%s\nwant:\n%s", got, want)
	}
	env := "B_TOKEN"
	got, err = EditSecretText("project.toml", withSecrets, "b", &env, []string{"rails", "nvim"})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(withSecrets, "services = [\"rails\"]\nscope = \"machine\"\ngit_host = \"github.com\"\n",
		"services = [\"rails\", \"nvim\"]\nscope = \"machine\"\ngit_host = \"github.com\"\nenv = \"B_TOKEN\"\n", 1)
	if got != want {
		t.Fatalf("to env:\n%s\nwant:\n%s", got, want)
	}
	env = "A_OTHER"
	got, err = EditSecretText("project.toml", withSecrets, "a", &env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(withSecrets, `env      = "A_KEY"`, `env      = "A_OTHER"`, 1); got != want {
		t.Fatalf("rename env:\n%s\nwant:\n%s", got, want)
	}
	if got, err := EditSecretText("project.toml", withSecrets, "a", nil, nil); err != nil || got != withSecrets {
		t.Fatalf("no change: %v", err)
	}
	if _, err := EditSecretText("project.toml", withSecrets, "nope", &env, nil); err == nil {
		t.Fatal("undeclared: want error")
	}
}
