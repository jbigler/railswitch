package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/machine"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/testfixture"
)

const twilioBlock = "\n[secrets.twilio_auth_token]                # values live in podman secrets\nservices = [\"rails\"]\nenv      = \"TWILIO_AUTH_TOKEN\"\n"

// TestSecretRm: rm removes the declaration, renders, then the value.
func TestSecretRm(t *testing.T) {
	ws, _ := lockedWS(t)
	path := filepath.Join(ws, "project.toml")
	before := readFile(t, path)
	f := fakeHost()
	code, out, errs := runStdin(t, f, "", "-C", ws, "secret", "rm", "twilio_auth_token")
	if code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	if got, want := readFile(t, path), strings.Replace(before, twilioBlock, "", 1); got != want {
		t.Fatalf("project.toml:\n%s\nwant:\n%s", got, want)
	}
	calls, _ := secretCalls(f)
	if len(calls) != 2 || !slices.Equal(calls[1], []string{"podman", "secret", "rm", "filial_twilio_auth_token"}) {
		t.Fatalf("calls = %q", calls)
	}
	if !strings.Contains(out, "removed [secrets.twilio_auth_token]") || !strings.Contains(out, "removed podman secret filial_twilio_auth_token") {
		t.Fatalf("stdout: %s", out)
	}
	if code, _, errs := runStdin(t, fakeHost(), "", "-C", ws, "secret", "rm", "twilio_auth_token"); code != 2 || !strings.Contains(errs, "not declared") {
		t.Fatalf("second rm: exit %d: %s", code, errs)
	}
}

// TestSecretRmUnset: a secret never set has no value to remove.
func TestSecretRmUnset(t *testing.T) {
	ws, _ := lockedWS(t)
	f := fakeHost()
	unset(f, "filial_twilio_auth_token")
	if code, out, errs := runStdin(t, f, "", "-C", ws, "secret", "rm", "twilio_auth_token"); code != 0 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	if calls, _ := secretCalls(f); len(calls) != 1 || calls[0][2] != "exists" {
		t.Fatalf("calls = %q", calls)
	}
	if strings.Contains(readFile(t, filepath.Join(ws, "project.toml")), "twilio_auth_token") {
		t.Fatal("declaration stays")
	}
}

// TestSecretRmPodmanFails: the declaration is gone, and the error names
// the podman secret that still holds the value.
func TestSecretRmPodmanFails(t *testing.T) {
	ws, _ := lockedWS(t)
	f := fakeHost()
	f.On([]string{"podman", "secret", "rm"}, sys.Result{ExitCode: 125}, fmt.Errorf("podman: %w (exit 125)", sys.ErrExit))
	code, _, errs := runStdin(t, f, "", "-C", ws, "secret", "rm", "twilio_auth_token")
	if code != 1 || !strings.Contains(errs, "podman secret rm filial_twilio_auth_token") {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if strings.Contains(readFile(t, filepath.Join(ws, "project.toml")), "twilio_auth_token") {
		t.Fatal("declaration stays")
	}
}

// TestSecretRmRefused: an edit the line editor can't make changes nothing
// and removes no value.
func TestSecretRmRefused(t *testing.T) {
	ws, _ := lockedWS(t)
	editProject(t, ws, "[secrets.github_token]\nservices = [\"nvim\"]\n", "[secrets.github_token]\nservices = [\"nvim\"]\nx.y = 1\n")
	before := snapshot(t, ws)
	f := fakeHost()
	code, _, errs := runStdin(t, f, "", "-C", ws, "secret", "rm", "github_token")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	sameFiles(t, before, snapshot(t, ws))
	if calls, _ := secretCalls(f); len(calls) != 0 {
		t.Fatalf("calls = %q", calls)
	}
}

// TestSecretRmMachineShared: a machine secret another project declares
// keeps its value.
func TestSecretRmMachineShared(t *testing.T) {
	ws, dirs := lockedWS(t)
	const machineScope = "services = [\"nvim\"]\nscope = \"machine\"\n"
	editProject(t, ws, "services = [\"nvim\"]\n", machineScope)
	other := testfixture.Workspace(t, filialFixture)
	editProject(t, other, "prefix      = \"filial\"", "prefix      = \"other\"")
	editProject(t, other, "services = [\"nvim\"]\n", machineScope)
	reg, err := machine.Open(dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddProject("other", other, nil); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	reg.Close()
	f := fakeHost()
	code, out, errs := runStdin(t, f, "", "-C", ws, "secret", "rm", "github_token")
	if code != 0 || !strings.Contains(out, "kept podman secret railswitch_github_token: other still declare it") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	for _, c := range f.Calls {
		if slices.Equal(c[:min(3, len(c))], []string{"podman", "secret", "rm"}) {
			t.Fatalf("removed the value: %q", c)
		}
	}
}

func TestSecretEdit(t *testing.T) {
	ws, _ := lockedWS(t)
	path := filepath.Join(ws, "project.toml")
	before := readFile(t, path)
	f := fakeHost()
	code, out, errs := runStdin(t, f, "", "-C", ws, "secret", "edit", "twilio_auth_token", "--file")
	if code != 0 {
		t.Fatalf("--file: exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	if got, want := readFile(t, path), strings.Replace(before, "env      = \"TWILIO_AUTH_TOKEN\"\n", "", 1); got != want {
		t.Fatalf("project.toml:\n%s\nwant:\n%s", got, want)
	}
	if calls, _ := secretCalls(f); len(calls) != 0 {
		t.Fatalf("the value was touched: %q", calls)
	}
	code, out, errs = runStdin(t, fakeHost(), "", "-C", ws, "secret", "edit", "twilio_auth_token", "--env", "TWILIO_TOKEN", "--service", "rails", "--service", "deps")
	if code != 0 {
		t.Fatalf("--env: exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	if got, want := readFile(t, path), strings.Replace(before, "services = [\"rails\"]\nenv      = \"TWILIO_AUTH_TOKEN\"\n", "services = [\"rails\", \"deps\"]\nenv = \"TWILIO_TOKEN\"\n", 1); got != want {
		t.Fatalf("project.toml:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(out, "env TWILIO_TOKEN, to rails, deps") {
		t.Fatalf("stdout: %s", out)
	}

	// What already holds rewrites nothing, comments and layout included.
	editProject(t, ws, "services = [\"rails\", \"deps\"]\n", "services = [  # who\n  \"rails\",\n  \"deps\",\n]\n")
	kept := readFile(t, path)
	code, out, errs = runStdin(t, fakeHost(), "", "-C", ws, "secret", "edit", "twilio_auth_token", "--env", "TWILIO_TOKEN", "--service", "rails", "--service", "deps")
	if code != 0 || !strings.Contains(out, "nothing changed") || readFile(t, path) != kept {
		t.Fatalf("unchanged: exit %d\nstdout: %s\nstderr: %s\n%s", code, out, errs, readFile(t, path))
	}

	// Refusals change nothing.
	snap := snapshot(t, ws)
	for _, c := range []struct {
		code int
		args []string
		want string
	}{
		{1, []string{"--env", "DATABASE_URL"}, "DATABASE_URL"},
		{2, []string{"--env", "X", "--file"}, "exclusive"},
		{2, nil, "give --env"},
		{2, []string{"--service", "nope"}, "no service nope"},
	} {
		args := append([]string{"-C", ws, "secret", "edit", "twilio_auth_token"}, c.args...)
		if code, _, errs := runStdin(t, fakeHost(), "", args...); code != c.code || !strings.Contains(errs, c.want) {
			t.Errorf("%q: exit %d: %s", c.args, code, errs)
		}
	}
	sameFiles(t, snap, snapshot(t, ws))
}

// TestSecretEditAgentServices: an agent's service and a tool's take an
// edit, as the dashboard's form sends them.
func TestSecretEditAgentServices(t *testing.T) {
	ws, _ := lockedWS(t)
	path := filepath.Join(ws, "project.toml")
	for _, args := range [][]string{
		{"probe_key", "--env", "PROBE_KEY", "--service", "agent-probe"},
		{"github_token", "--file", "--service", "nvim", "--service", "agent-probe"},
	} {
		code, out, errs := runStdin(t, fakeHost(), "", append([]string{"-C", ws, "secret", "edit"}, args...)...)
		if code != 0 {
			t.Fatalf("%q: exit %d\nstdout: %s\nstderr: %s", args, code, out, errs)
		}
	}
	data := readFile(t, path)
	for _, want := range []string{"[secrets.probe_key]\nservices = [\"agent-probe\"]\nenv = \"PROBE_KEY\"\n", "[secrets.github_token]\nservices = [\"nvim\", \"agent-probe\"]\n"} {
		if !strings.Contains(data, want) {
			t.Errorf("project.toml lacks %q:\n%s", want, data)
		}
	}
}

func TestSecretClearUnset(t *testing.T) {
	ws, _ := lockedWS(t)
	f := fakeHost()
	unset(f, "filial_twilio_auth_token")
	code, out, errs := runStdin(t, f, "", "-C", ws, "secret", "clear", "twilio_auth_token")
	if code != 0 || !strings.Contains(out, "nothing to clear") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
	if calls, _ := secretCalls(f); len(calls) != 1 {
		t.Fatalf("calls = %q", calls)
	}
}
