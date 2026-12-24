package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/attachments"
	"github.com/jbigler/railswitch/internal/doctor"
	"github.com/jbigler/railswitch/internal/pack"
	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/prs/prstest"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/testfixture"
)

var updateContract = flag.Bool("update", false, "rewrite testdata/contract")

const contractDir = "../../testdata/contract"

// TestDashboardContract is the CLI's side of the dashboard contract (D197):
// each file in testdata/contract is a read command the dashboard runs
// (line 1: its arguments after --json, as a JSON array, the workspace as
// /ws; or {"args": [...], "stdin": "..."} for a read that takes stdin) and
// the document the CLI prints for it on the Filial fixture.
// internal/web's TestDashboardContract decodes the same files.
func TestDashboardContract(t *testing.T) {
	ws, dirs := gitWS(t)
	// A trusted library, acme, with copies of built-in packages.
	addLibrary(t, dirs, "acme")
	testfixture.Library(t, dirs, "acme", acmeID, "options/redis", "packs/rails", "agents/claude")
	// Tasks that run in a new container and in a terminal (D171).
	editProject(t, ws, "schema = 1\n", "schema = 1\nfresh_tasks = [\"test\"]\nterminal_tasks = [\"console\"]\n")
	// A repository project detect can read a stack from.
	master := filepath.Join(ws, "worktrees", "master")
	writeFile(t, filepath.Join(master, "Gemfile"), "source \"https://rubygems.org\"\ngem \"rails\"\ngem \"pg\"\ngem \"redis\"\n")
	writeFile(t, filepath.Join(master, "config", "application.rb"), "")
	gitIn(t, master, "add", "Gemfile", "config")
	gitIn(t, master, "commit", "-q", "-m", "Gemfile")
	// The machine: the project exported as a template, and two folders
	// someone could hand over, a template and a package.
	home := os.Getenv("HOME")
	mustRun(t, "-C", ws, "template", "export", "--name", "filial-stack")
	mustRun(t, "-C", ws, "template", "export", "--name", "given", "--to", filepath.Join(home, "given"))
	mustRun(t, "-C", ws, "pack", "export", "redis@1", "--to", filepath.Join(home, "redis"))
	mustRun(t, "-C", ws, "render")
	f := fakeHost()
	f.Passthrough = []string{"git", "ssh-keygen"} // ssh-keygen verifies the library
	f.On([]string{"podman", "ps"}, sys.Result{Stdout: []byte("[]")}, nil)
	created(f)
	// GitHub: feat has PR 7, in a gh stack.
	writeCatalog(t, ws, []string{"feat", "next"})
	// feat has a commit of its own: its local counts (D237).
	feat := filepath.Join(ws, "worktrees", "feat")
	writeFile(t, filepath.Join(feat, "feature.txt"), "one\ntwo\n")
	gitIn(t, feat, "add", "feature.txt")
	gitIn(t, feat, "commit", "-q", "-m", "feature")
	f.On(prstest.List, sys.Result{Stdout: []byte(prstest.Answer(ghFixture))}, nil)
	f.On([]string{"gh", "pr", "list"}, sys.Result{Stdout: []byte(ghFixture)}, nil) // prs.Recent: branch ls, tidy
	f.On([]string{"gh", "pr", "view", "7"}, sys.Result{Stdout: []byte(ghViewFixture)}, nil)
	f.On([]string{"gh", "extension", "list"}, sys.Result{Stdout: []byte("gh stack\tgithub/gh-stack\tv0.3.0\n")}, nil)
	f.On([]string{"gh", "stack", "view", "--json"}, sys.Result{Stdout: []byte(`{"trunk":"master","currentBranch":"feat","branches":[{"name":"feat","isCurrent":true,"pr":{"number":7,"state":"OPEN"}},{"name":"next"}]}`)}, nil)
	// The firewall: one container with a rejected address, a refused name
	// and a LAN exception.
	f.On([]string{filepath.Join(ws, ".railswitch", "firewall", "firewall.sh"), "show"}, sys.Result{Stdout: []byte("C\tfilial-master-rails\tfirewalled\tapp\tlog\nR\tfilial-master-rails\t104.16.0.1\ttcp\t443\tapi.example.com\nN\tfilial-master-rails\tproxy.example.com\t4\nL\tfilial-master-rails\t192.168.1.20\t443\tsearch.home.example.com\n")}, nil)
	reviewApps := `{"data":{"repository":{"p7":{"commits":{"nodes":[{"commit":{"deployments":{"nodes":[{"state":"ACTIVE","latestStatus":{"state":"SUCCESS","environmentUrl":"https://app-pr-7.example.dev"}}]}}}]}}}}}`
	// What the bare fixture lacks: a note, a database snapshot, a queued
	// message, an agent that reported.
	mustRunStdin(t, f, "a note\n", "-C", ws, "notes", "write", "a.md", "--if-hash", "")
	// An agent in feat suggests a new text for it (D199).
	writeFile(t, filepath.Join(ws, ".railswitch", "notes-inbox", "feat", "a.md"), "a suggestion\n")
	f.On([]string{"podman", "container", "inspect", "--format", "{{.State.Running}}", "filial-feat-db"}, sys.Result{Stdout: []byte("true\n")}, nil)
	f.On([]string{"podman", "exec", "filial-feat-db"}, sys.Result{Stdout: []byte("PGDMP")}, nil)
	f.On([]string{"podman", "exec", "filial-feat-db", "psql"}, sys.Result{Stdout: []byte("filial_dev\n")}, nil)
	mustRunStdin(t, f, "", "-C", ws, "-w", "feat", "db", "snapshot", "s1")
	// A whiteboard with both pictures (D218).
	mustRunStdin(t, f, `{"scene":{"type":"excalidraw","version":2,"elements":[{"id":"a"}],"appState":{},"files":{}},"png":"`+pngB64(t, 2, 1)+`","png_light":"`+pngB64(t, 1, 2)+`"}`, "-C", ws, "-w", "feat", "whiteboard", "write", "--if-hash", "")
	// A processed recording (D268), for agent request ls and show.
	recordingFixture(t, ws, "feat")
	// Requests: the agent has one, marked Follow up, a text and the recording
	// wait. The follow-up waits for the orchestrator, which is off.
	const day = 1797778800000
	for slug, rs := range map[string][]requests.Request{
		"feat": {
			{ID: "20261220-145900-0003", Kind: requests.KindIssue, Status: requests.NeedsYou, Text: "Work on GitHub issue #42", Created: day - 60000, Sent: day - 50000,
				Reports: true, Judged: 1797778760, Summary: "Which language should it greet in?", Suggestions: []string{"French", "Spanish"}, FollowUp: true},
			{ID: "20261220-145930-0004", Kind: requests.KindText, Status: requests.Waiting, Text: "fix the build", Created: day - 30000},
			{ID: "20261220-150000-0001", Kind: attachments.KindRecorded, Status: requests.Waiting, Text: "make it green", Files: "20261220-150000-0001", Created: day},
			{ID: "20261220-145800-0002", Kind: requests.KindReview, Status: requests.Done, Text: "Address the threads", Summary: "Answered both", Created: day - 120000, Sent: day - 110000, Ended: day - 70000, Told: day - 5000},
		},
		"orchestrator": {{ID: "20261220-150100-0005", Kind: requests.KindText, Status: requests.Waiting, Text: "sort the issues", Created: day + 60000}},
	} {
		if err := requests.Update(ws, slug, func(l *requests.List) error { l.Requests = rs; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	// The orchestrator's proposals: one waits, one is an issue it opened.
	for _, p := range []proposals.Proposal{
		{Kind: proposals.Worktree, FromPR: 7, Branch: "feat-2", Base: "master", Text: "Fix the build", Warnings: []string{"from a fork"}},
		{Kind: proposals.Issue, Title: "Slow login", Text: "It takes a minute."},
	} {
		if _, err := proposals.Create(ws, p, 0, time.Unix(1767690000, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := proposals.Update(ws, func(f *proposals.File) error {
		p, err := f.Get(2)
		if err == nil {
			p.Number, p.URL = 12, "https://github.com/acme/filial/issues/12"
			p.End(proposals.Done, time.Unix(1767690060, 0))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Written now, so agent usage counts it today whatever day the test runs;
	// clean puts both times back to fixed ones.
	now := time.Now().Unix()
	status := fmt.Sprintf(`{"v":1,"state":"working","message":"busy","ts":%d,"usage":{"input":100,"output":1,"cache_read":0,"cache_write":0,"session":"s1","context":5000,"started":%d}}`, now, now-287)
	if err := os.WriteFile(filepath.Join(ws, ".railswitch", "status", "feat", "claude.json"), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	// A test run, and a TV source for the office.
	testfixture.WriteFile(t, filepath.Join(ws, ".railswitch", "tests", "feat", "last.json"), `{"exit_code":0,"started_at":"2026-01-06T09:00:00Z","ended_at":"2026-01-06T09:01:00Z","commit":"abc"}`+"\n")
	mustRunStdin(t, f, "", "office", "tv", "jellyfin", "set", "--url", "https://media.lan/", "--playlist", "Lounge")
	// doctor on a made-up host: port 80, Quadlet and cgroup v2 in place,
	// every tool but jq, no dnsmasq.
	if err := os.MkdirAll(filepath.Join(home, "host"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"port", "quadlet", "cgroup.controllers"} {
		writeFile(t, filepath.Join(home, "host", p), "80\n")
	}
	oldHost := doctorHost
	doctorHost = doctor.Host{
		PortStart: filepath.Join(home, "host", "port"),
		Quadlet:   []string{filepath.Join(home, "host", "quadlet")},
		Cgroup:    filepath.Join(home, "host", "cgroup.controllers"),
		LookPath: func(name string) (string, error) {
			if name == "jq" {
				return "", exec.ErrNotFound
			}
			return "/usr/bin/" + name, nil
		},
		HookDirs: []string{filepath.Join(home, "host", "sbin")},
	}
	oldAddrs := dashboardAddrs
	dashboardAddrs = []string{"127.0.0.1:1"} // nothing answers: the same detail every run
	t.Cleanup(func() { doctorHost, dashboardAddrs = oldHost, oldAddrs })
	f.On([]string{"podman", "version"}, sys.Result{Stdout: []byte("5.4.2\n")}, nil)
	f.On([]string{"gh", "auth", "status"}, sys.Result{}, nil)

	// What one read alone needs: each returns its undo.
	probe := filepath.Join(ws, "agents", "probe", "Containerfile.probe")
	before := map[string]func() func(){
		// tidy: feat's PR is merged and its app stopped days ago.
		"tidy": func() func() {
			res, err := (sys.Exec{}).Run(t.Context(), sys.Cmd{Name: "git", Args: []string{"-C", filepath.Join(ws, "worktrees", "feat"), "rev-parse", "HEAD"}})
			if err != nil {
				t.Fatal(err)
			}
			f.On(prstest.List, sys.Result{Stdout: []byte(prstest.Answer(`[{"number": 7, "title": "Feat", "url": "https://github.com/o/n/pull/7", "headRefName": "feat", "headRefOid": "` + strings.TrimSpace(string(res.Stdout)) + `", "isDraft": false, "state": "MERGED", "reviewDecision": "", "statusCheckRollup": []}]`))}, nil)
			f.On([]string{"systemctl", "--user", "show", "--timestamp=us+utc"}, sys.Result{Stdout: []byte("Id=filial-feat-rails.service\nInactiveEnterTimestamp=Tue 2026-01-06 09:00:00.000000 UTC\n")}, nil)
			return func() { f.On(prstest.List, sys.Result{Stdout: []byte(prstest.Answer(ghFixture))}, nil) }
		},
		// agent default changes: feat's claude took the saved config, and
		// has a skill since.
		"agent-default-changes": func() func() {
			home := filepath.Join(ws, ".railswitch", "agent-home", "feat", "claude")
			request, skill := filepath.Join(home, pack.AgentDefaultRequest), filepath.Join(home, ".claude", "skills", "tidy", "SKILL.md")
			if err := os.Remove(request); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, skill, "Tidy up.\n")
			return func() {
				if err := os.RemoveAll(filepath.Dir(skill)); err != nil {
					t.Fatal(err)
				}
				writeFile(t, request, "")
			}
		},
		// orchestrator config changes: it has a skill, and the saved one
		// another.
		"orchestrator-config-changes": func() func() {
			home := filepath.Join(ws, ".railswitch", "agent-home", "orchestrator", "claude")
			for _, f := range []string{filepath.Join(home, ".claude", "skills", "tidy", "SKILL.md"), filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "railswitch", "orchestrator", "claude", ".claude", "skills", "triage", "SKILL.md")} {
				if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, f, "Tidy up.\n")
			}
			return func() {} // orchestrator config ls comes next, and lists the saved one
		},
		// lock --review: a local package changed since the lock.
		"lock-review": func() func() {
			text := readFile(t, probe)
			writeFile(t, probe, text+"RUN curl -fsSL https://example.com/install.sh | sh\n")
			return func() { writeFile(t, probe, text) }
		},
	}
	// The values that differ from run to run: the temp dirs, every date,
	// a queued message's time, and the library's new key.
	paths := strings.NewReplacer(
		ws, "/ws",
		os.Getenv("XDG_CONFIG_HOME"), "/xdg/config",
		os.Getenv("XDG_DATA_HOME"), "/xdg/data",
		home, "/home/user",
	)
	real := strings.NewReplacer("/ws", ws, "/home/user", home) // a contract file's arguments, here
	dates := regexp.MustCompile(`20\d\d-\d\d-\d\d(T[0-9:.]+(Z|[+-]\d\d:\d\d))?`)
	added := regexp.MustCompile(`"added":\d+`) // a queued message's time
	fingerprint := regexp.MustCompile(`SHA256:[A-Za-z0-9+/]{43}`)
	key := regexp.MustCompile(`ssh-ed25519 [A-Za-z0-9+/=]+`)
	install := regexp.MustCompile(`"install":\{"hash":"sha256:[0-9a-f]{64}"`) // covers the library's signature
	bytesRe := regexp.MustCompile(`"bytes":\d+`)
	nonce := regexp.MustCompile(`nonce=[0-9a-f]+`)          // doctor's dashboard probe
	commit := regexp.MustCompile(`"commit":"[0-9a-f]{40}"`) // branch ls: the fixture's commits differ per run
	stamps := regexp.MustCompile(`"(ts|started)":[1-9]\d*`) // the agent status written above
	clean := func(out string) string {
		out = stamps.ReplaceAllStringFunc(out, func(m string) string {
			if strings.HasPrefix(m, `"ts"`) {
				return `"ts":1792919287`
			}
			return `"started":1792919000`
		})
		out = install.ReplaceAllString(out, `"install":{"hash":"sha256:`+strings.Repeat("0", 64)+`"`)
		out = added.ReplaceAllString(paths.Replace(out), `"added":0`)
		out = fingerprint.ReplaceAllString(out, "SHA256:"+strings.Repeat("A", 43))
		out = key.ReplaceAllString(out, "ssh-ed25519 AAAA")
		out = nonce.ReplaceAllString(out, "nonce=0")
		out = commit.ReplaceAllString(out, `"commit":"`+strings.Repeat("0", 40)+`"`)
		return dates.ReplaceAllStringFunc(out, func(d string) string {
			if len(d) == len("2026-01-01") {
				return "2026-01-01"
			}
			return "2026-01-01T00:00:00Z"
		})
	}
	files, err := filepath.Glob(filepath.Join(contractDir, "*.golden"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no contract files: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".golden")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			head, want, _ := bytes.Cut(data, []byte("\n"))
			args, stdin, err := contractHead(head)
			if err != nil {
				t.Fatal(err)
			}
			for i, a := range args {
				args[i] = real.Replace(a)
			}
			// gh api graphql answers two questions: a PR's merge state for
			// pr show, the review apps for the rest.
			graphql := reviewApps
			if slices.Contains(args, "show") && slices.Contains(args, "pr") {
				graphql = ghMergeFixture
			}
			f.On([]string{"gh", "api", "graphql"}, sys.Result{Stdout: []byte(graphql)}, nil)
			if b := before[name]; b != nil {
				defer b()()
			}
			code, out, errs := runStdin(t, f, stdin, append([]string{"--json"}, args...)...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errs)
			}
			got := clean(out)
			if name == "tidy" { // a checkout's size: git's objects differ by a few bytes
				got = bytesRe.ReplaceAllString(got, `"bytes":0`)
			}
			if *updateContract {
				if err := os.WriteFile(file, append(append(head, '\n'), got...), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			if got != string(want) {
				t.Errorf("differs from %s (go test ./internal/cli -run TestDashboardContract -update, then go test ./internal/web):\n--- got\n%s\n--- want\n%s", file, got, want)
			}
		})
	}
	// The actions: every argv the dashboard's tests start as a job
	// (internal/web's TestMain writes the file). A usage error (exit 2)
	// means the dashboard passes arguments the CLI no longer takes. Any
	// other failure is fine: the fake host runs nothing, git included.
	t.Run("actions", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(contractDir, "actions.txt"))
		if err != nil {
			t.Fatal(err)
		}
		here := strings.NewReplacer("/ws/ftest", ws, "/ws", ws, "/home/u", home)
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var args []string
			if err := json.Unmarshal([]byte(line), &args); err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			for i, a := range args {
				args[i] = here.Replace(a)
				if i > 0 && args[i-1] == "-w" {
					args[i] = "feat" // the fixture's worktree
				}
				if v, ok := actionNames[args[i]]; ok {
					args[i] = v
				}
			}
			code, _, errs := runStdin(t, fakeHost(), "", args...)
			_, state := actionState[line]
			switch {
			case code == 2 && !state:
				t.Errorf("the dashboard runs %s, a usage error: %s", line, errs)
			case code != 2 && state:
				t.Errorf("actionState names %s, which is no usage error", line)
			}
		}
		for line := range actionState {
			if !strings.Contains(string(data), line+"\n") {
				t.Errorf("actionState names %s, which is not in actions.txt", line)
			}
		}
	})
}

// actionNames maps a name the dashboard's tests use to the fixture's.
// The actions run in order on one workspace: rm takes a secret no later
// action needs.
var actionNames = map[string]string{"web": "rails", "token": "github_token", "api_key": "twilio_auth_token", "old_key": "probe_key"}

// actionState are the actions that end as a usage error for the state the
// fixture lacks, not for their arguments.
var actionState = map[string]string{
	`["-C","/ws/ftest","-w","b","agent","default","apply","claude"]`:         "nothing is saved yet",
	`["-C","/ws/ftest","-w","b","agent","default","apply","claude","--all"]`: "nothing is saved yet",
	`["-C","/ws/ftest","-w","b","agent","setup","--again","claude"]`:         "the agent has no setup commands",
	`["-C","/ws/ftest","-w","b","restart","web"]`:                            "the service is not running",
}

// contractHead reads a contract file's first line.
func contractHead(head []byte) (args []string, stdin string, err error) {
	if err = json.Unmarshal(head, &args); err == nil {
		return args, "", nil
	}
	var h struct {
		Args  []string `json:"args"`
		Stdin string   `json:"stdin"`
	}
	if err = json.Unmarshal(head, &h); err != nil || len(h.Args) == 0 {
		return nil, "", fmt.Errorf("line 1 is neither a JSON array of arguments nor {\"args\", \"stdin\"}: %v", err)
	}
	return h.Args, h.Stdin, nil
}

// recordingFixture writes a processed recorded request, 20261220-150000-0001,
// as agent request process leaves one, without the transcriber.
func recordingFixture(t *testing.T, ws, slug string) {
	t.Helper()
	const id = "20261220-150000-0001"
	rec := &attachments.Recording{V: 1, Text: "make it green", URL: "http://feat.filial.localhost/", DurationMS: 12000, VideoBytes: 4100,
		Viewport: attachments.Viewport{W: 1280, H: 720, DPR: 1},
		Actions:  []attachments.Action{{TMS: 4000, Kind: "click", URL: "http://feat.filial.localhost/", Box: &attachments.Box{W: 5, H: 5}, Label: "button", Text: "Save"}}}
	video := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, bytes.Repeat([]byte{7}, 4096)...)
	if _, err := attachments.WriteRecording(ws, slug, id, rec, bytes.NewReader(video), time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	staged, err := attachments.Scratch(ws, slug, "work-"+id)
	if err != nil {
		t.Fatal(err)
	}
	frames := []attachments.Frame{{Name: "1.jpg", TMS: 3850, Why: "before the click"}}
	an := &attachments.Analysis{DurationMS: 12000, Segments: []attachments.Segment{{StartMS: 3000, EndMS: 5000, Text: "save should be green"}}}
	tl := attachments.BuildTimeline(rec, an, frames)
	tlData, err := json.Marshal(tl)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"1.jpg": []byte("a frame: fixed bytes, so the size never moves"), attachments.VideoFile: video, attachments.TimelineFile: tlData,
		"request.md": []byte(attachments.TimelineMarkdown(rec, tl, id, "~/attachments")),
	} {
		writeFile(t, filepath.Join(staged, name), string(data))
	}
	if _, err := attachments.Finish(ws, slug, id, staged, 12000); err != nil {
		t.Fatal(err)
	}
}
