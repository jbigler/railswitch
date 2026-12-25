package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbigler/railswitch/internal/proposals"
	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/sys"
)

// tool calls one of the orchestrator's tools over MCP.
func (v *proposalEnv) tool(name, args string) (text string, isErr bool) {
	v.t.Helper()
	code, out, errs := runStdin(v.t, v.f, `{"id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`+"\n", "-C", v.ws, "orchestrator", "mcp")
	var r struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
	}
	if err := json.Unmarshal([]byte(out), &r); code != 0 || err != nil || len(r.Result.Content) != 1 {
		v.t.Fatalf("%s: exit %d %q %s", name, code, out, errs)
	}
	return r.Result.Content[0].Text, r.Result.IsError
}

func (v *proposalEnv) last() proposals.Proposal {
	v.t.Helper()
	f, err := proposals.Read(v.ws)
	if err != nil || len(f.Proposals) == 0 {
		v.t.Fatal("no proposal", err)
	}
	return f.Proposals[len(f.Proposals)-1]
}

// D272: every tool reads or proposes. A new one that does more has to be
// put here, and in docs/orchestrator.md, on purpose.
func TestOrchestratorTools(t *testing.T) {
	v := newProposalEnv(t)
	code, out, errs := runStdin(t, v.f, `{"id":1,"method":"initialize"}`+"\n"+`{"id":2,"method":"tools/list"}`+"\n", "-C", v.ws, "orchestrator", "mcp")
	lines := strings.Split(out, "\n")
	if code != 0 || len(lines) != 3 || !strings.Contains(lines[0], "the project filial") || !strings.Contains(lines[0], "(made from master)") {
		t.Fatalf("exit %d %s%s", code, out, errs)
	}
	if n := len(orchestratorHow); n > 1950 { // Claude Code cuts a server's instructions at 2 KB
		t.Errorf("the instructions are %d bytes", n)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Type                 string
					Properties           map[string]any
					Required             []string
					AdditionalProperties *bool
				}
				Annotations struct{ ReadOnlyHint bool }
			}
		}
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range list.Result.Tools {
		n := x.Name
		if !x.Annotations.ReadOnlyHint {
			n += "*"
		}
		got = append(got, n)
		if s := x.InputSchema; s.Type != "object" || s.AdditionalProperties == nil || *s.AdditionalProperties {
			t.Errorf("%s: schema %+v", x.Name, s)
		}
		for _, r := range x.InputSchema.Required {
			if x.InputSchema.Properties[r] == nil {
				t.Errorf("%s requires %s, which it doesn't describe", x.Name, r)
			}
		}
	}
	want := "overview agent_screen requests request issues issue pull_requests pull_request stacks proposals propose_worktree* propose_work* propose_issue* withdraw_proposal*"
	if strings.Join(got, " ") != want {
		t.Errorf("tools %s\nwant  %s", strings.Join(got, " "), want)
	}
	for _, args := range [][]string{{"mcp", "x"}, {"x"}, {"stop", "x"}, {"config"}, {"config", "x"}, {"config", "changes", "x"}} {
		if code, _, _ := runStdin(t, v.f, "", append([]string{"-C", v.ws, "orchestrator"}, args...)...); code != 2 {
			t.Errorf("%q: exit %d; want 2", args, code)
		}
	}
}

// The read tools give what the commands print, and no code of a PR's diff.
func TestOrchestratorReads(t *testing.T) {
	v := newProposalEnv(t)
	v.f.On([]string{"podman", "ps"}, sys.Result{Stdout: []byte("[]")}, nil)
	v.f.On([]string{"gh", "issue", "view", "42"}, sys.Result{Stdout: []byte(`{"number":42,"title":"T","url":"https://github.com/o/n/issues/42","state":"OPEN"}`)}, nil)
	v.f.On([]string{"gh", "pr", "view", "7"}, sys.Result{Stdout: []byte(`{"number":7,"title":"T","state":"OPEN","baseRefName":"master"}`)}, nil)
	v.f.On([]string{"gh", "api", "graphql"}, sys.Result{Stdout: []byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"id":"PRRT_a","path":"a.rb","comments":{"nodes":[{"body":"rename","diffHunk":"SECRET CODE"}]}}]}}}}}`)}, nil)
	v.agent("feat", `{"v":1,"state":"working","message":"","ts":1}`)
	for _, c := range []struct{ tool, args, want string }{
		{"overview", `{}`, `{"prefix":"filial"`},
		{"issue", `{"number":42}`, `{"number":42,"title":"T"`},
		{"pull_request", `{"number":7}`, `"body":"rename"`},
		{"proposals", `{}`, `{"proposals":[]}`},
		{"agent_screen", `{"worktree":"feat"}`, `{"agent":"probe","running":true`},
		{"requests", `{"worktree":"feat"}`, `"requests":[]`},
	} {
		text, isErr := v.tool(c.tool, c.args)
		if isErr || !strings.Contains(text, c.want) || strings.Contains(text, "SECRET CODE") {
			t.Errorf("%s: error %v, %s", c.tool, isErr, text)
		}
	}
	for _, c := range []struct{ tool, args, want string }{
		{"request", `{"worktree":"feat","id":"-x"}`, "is not a request's id"},
		{"request", `{"worktree":"nope","id":"20261224-101502-a3f9"}`, "no worktree nope"},
		{"request", `{"worktree":"feat","id":"20261224-101502-a3f9"}`, "has no request"},
		{"agent_screen", `{"worktree":"../x"}`, "is not a worktree's name"},
		{"agent_screen", `{"worktree":"nope"}`, "no worktree nope"},
		{"issue", `{"number":0}`, "is not an issue number"},
		{"overview", `{"x":1}`, "unknown field"},
	} {
		if text, isErr := v.tool(c.tool, c.args); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %s: error %v, %q; want %q", c.tool, c.args, isErr, text, c.want)
		}
	}
}

// D272, D275: proposing a worktree says what it starts from and warns; what
// can't work is told to the agent, not put on a card.
func TestProposeWorktree(t *testing.T) {
	v := newProposalEnv(t)
	pr := func(n, rest string) {
		v.f.On([]string{"gh", "pr", "view", n}, sys.Result{Stdout: []byte(`{"title":"T",` + rest + `}`)}, nil)
	}
	pr("7", `"state":"OPEN","headRefName":"footer","headRefOid":"0000","isCrossRepository":false`)
	pr("8", `"state":"OPEN","headRefName":"master","headRefOid":"0000","isCrossRepository":true`)
	pr("9", `"state":"MERGED","headRefName":"old","headRefOid":"0000","isCrossRepository":false`)
	v.f.On([]string{"gh", "issue", "view", "12"}, sys.Result{Stdout: []byte("Login times out\n")}, nil)
	gitIn(t, filepath.Join(v.ws, "worktrees", "master"), "branch", "footer")

	text, isErr := v.tool("propose_worktree", `{"branch":"fix-footer","prompt":"Fix it.\r\n"}`)
	if p := v.last(); isErr || text != "proposal 1 (new worktree on new branch fix-footer from master) waits for the user" || p.Base != "master" || p.Text != "Fix it." || p.State != "waiting" {
		t.Errorf("new branch: %q %+v", text, p)
	}
	v.tool("propose_worktree", `{"branch":"footer","prompt":"x"}`)
	if p := v.last(); p.ID != 2 || p.Base != "" || len(p.Warnings) != 0 {
		t.Errorf("existing branch: %+v", p)
	}
	text, _ = v.tool("propose_worktree", `{"pull_request":7,"prompt":"Review it","replaces":2}`)
	if p := v.last(); p.FromPR != 7 || p.Branch != "footer" || len(p.Warnings) != 1 || !strings.Contains(text, "Not the PR's latest") {
		t.Errorf("behind the PR: %q %+v", text, p)
	}
	if got := v.get(2); got.State != "replaced" || got.By != 3 {
		t.Errorf("replaced: %+v", got)
	}
	v.tool("propose_worktree", `{"pull_request":8,"prompt":"Review it"}`)
	if p := v.last(); p.Branch != "pr-8" || len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "From a fork") {
		t.Errorf("a fork: %+v", p)
	}
	v.tool("propose_worktree", `{"issue":12,"prompt":"Fix it"}`)
	if p := v.last(); p.FromIssue != 12 || p.Branch != "issue-12-login-times-out" || p.Base != "master" {
		t.Errorf("an issue: %+v", p)
	}
	id := v.last().ID
	for _, c := range []struct{ args, want string }{
		{`{"prompt":"x"}`, "exactly one"},
		{`{"issue":12,"branch":"a","prompt":"x"}`, "exactly one"},
		{`{"branch":"feat","prompt":"x"}`, "has worktree feat already"},
		{`{"branch":"--upload-pack=x","prompt":"x"}`, "not a branch name"},
		{`{"branch":"new","prompt":" "}`, "the prompt is empty"},
		{`{"branch":"new","prompt":"\u001b[2J"}`, "control character"},
		{`{"pull_request":9,"prompt":"x"}`, "PR #9 is merged"},
		{`{"branch":"new","prompt":"x","replaces":2}`, "it can't be replaced"},
	} {
		if text, isErr := v.tool("propose_worktree", c.args); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: error %v %q; want %q", c.args, isErr, text, c.want)
		}
	}
	if v.last().ID != id {
		t.Errorf("a refused proposal was kept: %+v", v.last())
	}
}

func TestProposeWorkAndIssue(t *testing.T) {
	v := newProposalEnv(t)
	v.agent("feat", `{"v":1,"state":"done","message":"A or B?","ts":70}`)
	v.tool("propose_work", `{"worktree":"feat","text":"Option B","answer":true}`)
	if p := v.last(); p.Answers != "A or B?" || p.Asked != 70 || len(p.Warnings) != 0 {
		t.Errorf("an answer: %+v", p)
	}
	v.tool("propose_work", `{"worktree":"feat","text":"Then the changelog"}`)
	if p := v.last(); p.Asked != 0 || len(p.Warnings) != 1 {
		t.Errorf("work while it asks: %+v", p)
	}
	// D307: what an open request needs can be answered too, without a "?".
	v.open("feat", requests.Request{ID: "20261224-101502-a3f9", Status: requests.NeedsYou, Reports: true, Judged: 75, Summary: "Which language?"})
	v.agent("feat", `{"v":1,"state":"done","message":"Tell me.","ts":75}`)
	v.tool("propose_work", `{"worktree":"feat","text":"French","answer":true}`)
	if p := v.last(); p.Answers != "Which language?" || p.Asked != 75 || len(p.Warnings) != 0 {
		t.Errorf("an answer to a request: %+v", p)
	}
	v.agent("feat", `{"v":1,"state":"working","message":"","ts":80}`)
	if text, isErr := v.tool("propose_work", `{"worktree":"feat","text":"B","answer":true}`); !isErr || !strings.Contains(text, "isn't waiting for an answer") {
		t.Errorf("answering nothing: %q", text)
	}
	if _, isErr := v.tool("propose_work", `{"worktree":"nope","text":"B"}`); !isErr {
		t.Error("work for a worktree that isn't there")
	}
	if text, isErr := v.tool("propose_work", `{"worktree":"feat","text":"B","answer":true,"follow_up":true}`); !isErr || !strings.Contains(text, "no follow_up") {
		t.Errorf("an answer with a follow-up: %q", text)
	}
	v.tool("propose_issue", `{"title":"Footer","description":"Broken"}`)
	p := v.last()
	if p.Kind != "issue" || p.Title != "Footer" || p.Text != "Broken" {
		t.Errorf("an issue: %+v", p)
	}
	if text, isErr := v.tool("withdraw_proposal", `{"id":3}`); isErr || v.get(3).State != "withdrawn" {
		t.Errorf("withdraw: %q %+v", text, v.get(3))
	}
	if text, isErr := v.tool("withdraw_proposal", `{"id":3}`); !isErr || !strings.Contains(text, "is withdrawn, not waiting") {
		t.Errorf("withdraw twice: %q", text)
	}
}
