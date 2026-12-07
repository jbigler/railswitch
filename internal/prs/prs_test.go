package prs

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbigler/railswitch/internal/sys"
	"github.com/jbigler/railswitch/internal/sys/systest"
)

func TestRepo(t *testing.T) {
	for _, u := range []string{
		"https://github.com/o/n",
		"https://github.com/o/n.git",
		"git@github.com:o/n.git",
		"git@github.com:o/n",
		"ssh://git@github.com/o/n",
		"ssh://git@github.com/o/n.git",
	} {
		got, err := Repo(u)
		if err != nil || got != "o/n" {
			t.Errorf("Repo(%q) = %q, %v; want o/n", u, got, err)
		}
	}
	u := "https://gitlab.com/o/n.git"
	_, err := Repo(u)
	if err == nil || err.Error() != u+" is not a GitHub repo" {
		t.Errorf("Repo(%q) err = %v", u, err)
	}
	for _, bad := range []string{"https://github.com/o", "https://github.com/o/n/x", "git@github.com:/n"} {
		if _, err := Repo(bad); err == nil {
			t.Errorf("Repo(%q) want error", bad)
		}
	}
}

// One query per distinct worktree branch, the branch as --head=<b> (never
// a separate argv word a "-…" name could turn into a flag).
func TestListArgv(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"gh"}, sys.Result{Stdout: []byte("[]")}, nil)
	if _, err := List(context.Background(), f, "o/n", []string{"main", "feat", "main", ""}); err != nil {
		t.Fatal(err)
	}
	if len(f.Cmds) != 2 {
		t.Fatalf("calls = %d; want one per distinct branch", len(f.Cmds))
	}
	for i, b := range []string{"main", "feat"} {
		c := f.Cmds[i]
		want := []string{"gh", "pr", "list", "--repo", "o/n", "--head=" + b, "--state", "all", "--limit", "20", "--json",
			"number,title,url,headRefName,headRefOid,isCrossRepository,isDraft,state,reviewDecision,statusCheckRollup,mergedAt,mergedBy,additions,deletions"}
		if !slices.Equal(f.Calls[i], want) {
			t.Errorf("argv = %q", f.Calls[i])
		}
		if c.Dir != NeutralDir || c.Timeout != 30*time.Second || !slices.Contains(c.Env, "GH_PROMPT_DISABLED=1") {
			t.Errorf("cmd = %+v", c)
		}
		if len(c.Env) != len(os.Environ())+1 {
			t.Errorf("env should be os.Environ() + GH_PROMPT_DISABLED")
		}
	}
}

func TestParse(t *testing.T) {
	data, err := os.ReadFile("testdata/gh-pr-list.json")
	if err != nil {
		t.Fatal(err)
	}
	f := &systest.Fake{}
	f.On([]string{"gh", "pr", "list"}, sys.Result{Stdout: data}, nil)
	got, err := List(context.Background(), f, "o/n", []string{"main"})
	if err != nil {
		t.Fatal(err)
	}
	want := []PR{
		{1, "Draft", "https://github.com/o/n/pull/1", "draft", "", "draft", "pass", "none", 0, 0, "", time.Time{}, ""},
		{2, "Approved", "https://github.com/o/n/pull/2", "approved", "", "open", "pass", "approved", 120, 34, "", time.Time{}, ""},
		{3, "Changes", "https://github.com/o/n/pull/3", "changes", "", "open", "fail", "changes_requested", 0, 0, "", time.Time{}, ""},
		{4, "Running", "https://github.com/o/n/pull/4", "running", "", "open", "pending", "pending", 0, 0, "", time.Time{}, ""},
		{5, "Status pending", "https://github.com/o/n/pull/5", "status", "", "open", "pending", "none", 0, 0, "", time.Time{}, ""},
		{6, "Merged", "https://github.com/o/n/pull/6", "merged", "", "merged", "pass", "approved", 0, 0, "", time.Date(2026, 11, 13, 9, 30, 0, 0, time.UTC), "ann"},
		{7, "Closed", "https://github.com/o/n/pull/7", "closed", "", "closed", "fail", "none", 0, 0, "", time.Time{}, ""},
		{8, "No checks", "https://github.com/o/n/pull/8", "nochecks", "", "open", "none", "none", 0, 0, "", time.Time{}, ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	// #9 is a fork's PR on its own "main": never the PR of our main.
	if p := ForBranch(got, "main", ""); p != nil {
		t.Errorf("fork PR matched main: %+v", p)
	}
}

func TestForBranch(t *testing.T) {
	prs := []PR{
		{Number: 10, Branch: "a", State: "merged", Head: "a10"},
		{Number: 12, Branch: "a", State: "open", Head: "a12"},
		{Number: 11, Branch: "a", State: "closed", Head: "a11"},
		{Number: 3, Branch: "b", State: "closed", Head: "b3"},
		{Number: 5, Branch: "b", State: "closed", Head: "b5"},
		{Number: 1, Branch: "c", State: "draft", Head: "c1"},
		{Number: 9, Branch: "c", State: "merged", Head: "c9"},
		{Number: 2, Branch: "master", State: "merged", Head: "m2"},
	}
	for _, c := range []struct {
		branch, head string
		want         int // 0: none
	}{
		{"a", "anything", 12}, // an open PR whatever the commit
		{"b", "b5", 5},        // a closed one only at its head
		{"b", "b3", 3},
		{"b", "", 0},           // head unknown: only open ones
		{"c", "c9", 1},         // draft before merged
		{"master", "later", 0}, // an old PR from a branch that moved on
		{"master", "m2", 2},
		{"zz", "x", 0},
	} {
		got := 0
		if p := ForBranch(prs, c.branch, c.head); p != nil {
			got = p.Number
		}
		if got != c.want {
			t.Errorf("ForBranch(%q, %q) = #%d, want #%d", c.branch, c.head, got, c.want)
		}
	}
}

func TestListError(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"gh"}, sys.Result{Stderr: []byte("gh: not logged in"), ExitCode: 1},
		fmt.Errorf("gh: %w (exit 1): gh: not logged in", sys.ErrExit))
	_, err := List(context.Background(), f, "o/n", []string{"main"})
	if err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("err = %v", err)
	}
}

// TestReviewApps: one GraphQL query for the open and draft PRs; each takes
// the newest active, successful deployment's http(s) URL; an inactive or
// failed one, or a javascript: URL, is no review app.
func TestReviewApps(t *testing.T) {
	f := &systest.Fake{}
	f.On([]string{"gh", "api", "graphql"}, sys.Result{Stdout: []byte(`{"data":{"repository":{
		"p1":{"commits":{"nodes":[{"commit":{"deployments":{"nodes":[
			{"state":"ACTIVE","latestStatus":{"state":"SUCCESS","environmentUrl":"https://old.example.dev"}},
			{"state":"ACTIVE","latestStatus":{"state":"SUCCESS","environmentUrl":"https://app-pr-1.example.dev"}}]}}}]}},
		"p2":{"commits":{"nodes":[{"commit":{"deployments":{"nodes":[
			{"state":"INACTIVE","latestStatus":{"state":"SUCCESS","environmentUrl":"https://gone.example.dev"}},
			{"state":"ACTIVE","latestStatus":{"state":"FAILURE","environmentUrl":"https://broken.example.dev"}}]}}}]}},
		"p3":{"commits":{"nodes":[{"commit":{"deployments":{"nodes":[
			{"state":"ACTIVE","latestStatus":{"state":"SUCCESS","environmentUrl":"javascript:alert(1)"}}]}}}]}}}}}`)}, nil)
	one, two, three := &PR{Number: 1, State: "open"}, &PR{Number: 2, State: "draft"}, &PR{Number: 3, State: "open"}
	merged := &PR{Number: 4, State: "merged"}
	if err := ReviewApps(context.Background(), f, "o/n", []*PR{one, two, three, merged, nil, one}); err != nil {
		t.Fatal(err)
	}
	if one.ReviewApp != "https://app-pr-1.example.dev" || two.ReviewApp != "" || three.ReviewApp != "" || merged.ReviewApp != "" {
		t.Errorf("review apps: %q %q %q %q", one.ReviewApp, two.ReviewApp, three.ReviewApp, merged.ReviewApp)
	}
	if len(f.Calls) != 1 {
		t.Fatalf("%d gh calls; want 1", len(f.Calls))
	}
	q := strings.Join(f.Calls[0], " ")
	for _, want := range []string{"owner=o", "name=n", "p1: pullRequest(number: 1)", "p3: pullRequest(number: 3)"} {
		if !strings.Contains(q, want) {
			t.Errorf("query lacks %q: %s", want, q)
		}
	}
	if strings.Contains(q, "number: 4") {
		t.Error("a merged PR was queried")
	}
}
