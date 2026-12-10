// Package prs reads a GitHub repository's pull requests through the host's
// gh CLI and reduces them to draft/open/merged/closed, check and review
// states.
package prs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/sys"
)

// PR is one pull request.
type PR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Branch string `json:"-"`
	Head   string `json:"-"`      // the PR's head commit
	State  string `json:"state"`  // "draft", "open", "merged", "closed"
	Checks string `json:"checks"` // "pass", "fail", "pending", "none"
	Review string `json:"review"` // "approved", "changes_requested", "pending", "none"
	// Additions and Deletions are the lines the PR adds and removes, and
	// ChangedFiles the files it changes, as GitHub counts them.
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	ChangedFiles int `json:"changed_files"`
	// ReviewApp is the URL of the PR's review app, "" for none: ReviewApps.
	ReviewApp string `json:"review_app"`
	// Merged and MergedBy are when a merged PR merged and who merged it
	// (GitHub's text: print it through safefile.Printable).
	Merged   time.Time `json:"-"`
	MergedBy string    `json:"-"`
}

// ReviewApps fills in ReviewApp of each open or draft PR of prs: the
// environment URL of the newest active GitHub deployment of the PR's head
// commit whose latest status is a success (how Fly, Heroku, Render and
// most hosts announce a review app), http(s) only. One GraphQL query for
// them all.
func ReviewApps(ctx context.Context, r sys.Runner, repo string, prs []*PR) error {
	owner, name, _ := strings.Cut(repo, "/")
	var q strings.Builder
	var live []*PR
	for _, p := range prs {
		if p == nil || !(p.State == "open" || p.State == "draft") || slices.Contains(live, p) {
			continue
		}
		live = append(live, p)
		fmt.Fprintf(&q, "p%d: pullRequest(number: %d) { commits(last: 1) { nodes { commit { deployments(last: 10) { nodes { state latestStatus { state environmentUrl } } } } } } }\n", p.Number, p.Number)
	}
	if len(live) == 0 {
		return nil
	}
	res, err := r.Run(ctx, sys.Cmd{
		Name: "gh",
		Args: []string{"api", "graphql", "-F", "owner=" + owner, "-F", "name=" + name,
			"-f", "query=query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) {\n" + q.String() + "} }"},
		Dir:     NeutralDir,
		Env:     append(os.Environ(), "GH_PROMPT_DISABLED=1"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return err
	}
	var doc struct {
		Data struct {
			Repository map[string]*struct {
				Commits struct {
					Nodes []struct {
						Commit struct {
							Deployments struct {
								Nodes []struct {
									State        string `json:"state"`
									LatestStatus *struct {
										State          string `json:"state"`
										EnvironmentURL string `json:"environmentUrl"`
									} `json:"latestStatus"`
								} `json:"nodes"`
							} `json:"deployments"`
						} `json:"commit"`
					} `json:"nodes"`
				} `json:"commits"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Stdout, &doc); err != nil {
		return fmt.Errorf("gh api graphql: %w", err)
	}
	for _, p := range live {
		pr := doc.Data.Repository[fmt.Sprintf("p%d", p.Number)]
		if pr == nil || len(pr.Commits.Nodes) == 0 {
			continue
		}
		ds := pr.Commits.Nodes[0].Commit.Deployments.Nodes
		for i := len(ds) - 1; i >= 0; i-- { // newest last
			d := ds[i]
			if d.State == "ACTIVE" && d.LatestStatus != nil && d.LatestStatus.State == "SUCCESS" && webURL(d.LatestStatus.EnvironmentURL) {
				p.ReviewApp = d.LatestStatus.EnvironmentURL
				break
			}
		}
	}
	return nil
}

// webURL reports whether s is an absolute http or https URL with a host:
// what a page may link to (never javascript: or data:).
func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// Repo returns "owner/name" for a GitHub remote URL (https, scp-style or
// ssh://), with any ".git" suffix stripped.
func Repo(url string) (string, error) {
	var path string
	found := false
	for _, p := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if rest, ok := strings.CutPrefix(url, p); ok {
			path, found = rest, true
			break
		}
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	owner, name, ok := strings.Cut(path, "/")
	if !found || !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("%s is not a GitHub repo", url)
	}
	return owner + "/" + name, nil
}

// ghCheck is one entry of a commit's statusCheckRollup: a CheckRun (an
// Actions job or another app's check) or a StatusContext. The workflow
// is WorkflowName in gh pr view's answer and CheckSuite in List's query.
type ghCheck struct {
	Typename     string        `json:"__typename"`
	Name         string        `json:"name"`
	Context      string        `json:"context"`
	Status       string        `json:"status"`
	Conclusion   string        `json:"conclusion"`
	State        string        `json:"state"`
	StartedAt    string        `json:"startedAt"`
	WorkflowName string        `json:"workflowName"`
	CheckSuite   *ghCheckSuite `json:"checkSuite"`
}

type ghCheckSuite struct {
	WorkflowRun *ghWorkflowRun `json:"workflowRun"`
}

type ghWorkflowRun struct {
	Event    string `json:"event"`
	Workflow struct {
		Name string `json:"name"`
	} `json:"workflow"`
}

// key names what c is a run of: a StatusContext's context, else a
// CheckRun's name, workflow and event (the event only where List read it).
func (c ghCheck) key() string {
	if c.Typename == "StatusContext" {
		return "s\x00" + c.Context
	}
	wf, ev := c.WorkflowName, ""
	if c.CheckSuite != nil && c.CheckSuite.WorkflowRun != nil {
		wf, ev = c.CheckSuite.WorkflowRun.Workflow.Name, c.CheckSuite.WorkflowRun.Event
	}
	return "c\x00" + c.Name + "\x00" + wf + "\x00" + ev
}

// started is when c started; false for one not started yet (queued),
// which is newer than every run that has.
func (c ghCheck) started() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, c.StartedAt)
	return t, err == nil
}

// superseded marks each check of cs that a newer run of the same check
// (key) replaces, as gh pr checks drops them (D251): a workflow run that
// a concurrency group cancelled, or a job run again, stays in the rollup,
// and GitHub's own rollup state counts it. Of two runs started at the
// same time, the later in cs is kept.
func superseded(cs []ghCheck) []bool {
	out := make([]bool, len(cs))
	newest := map[string]int{}
	for i, c := range cs {
		j, seen := newest[c.key()]
		if !seen {
			newest[c.key()] = i
			continue
		}
		ti, iok := c.started()
		tj, jok := cs[j].started()
		if jok && (!iok || !ti.Before(tj)) {
			out[j], newest[c.key()] = true, i
		} else {
			out[i] = true
		}
	}
	return out
}

type ghPR struct {
	Number         int       `json:"number"`
	Title          string    `json:"title"`
	URL            string    `json:"url"`
	HeadRefName    string    `json:"headRefName"`
	HeadRefOid     string    `json:"headRefOid"`
	IsCross        bool      `json:"isCrossRepository"`
	IsDraft        bool      `json:"isDraft"`
	State          string    `json:"state"`
	ReviewDecision string    `json:"reviewDecision"`
	Checks         []ghCheck `json:"statusCheckRollup"`
	MergedAt       time.Time `json:"mergedAt"`
	MergedBy       ghLogin   `json:"mergedBy"`
	Additions      int       `json:"additions"`
	Deletions      int       `json:"deletions"`
	ChangedFiles   int       `json:"changedFiles"`
}

// NeutralDir is where railswitch runs gh when it names the repo itself:
// never in a workspace, whose mise.local.toml (D17, before D132) a mise-shimmed gh would
// read as its own config and refuse as untrusted.
const NeutralDir = "/"

// listChunk is how many branches one List query asks about: GitHub ends
// a GraphQL query after 10 s, and one with every PR's checks of a busy
// repo outran it (HTTP 504).
const listChunk = 20

// listFields is what List reads of each PR: gh pr list's fields of the
// same names, the checks reduced to what checks needs (superseded runs
// included).
const listFields = `fragment pr on PullRequest { number title url headRefName headRefOid isCrossRepository isDraft state reviewDecision mergedAt mergedBy { login } additions deletions changedFiles
  commits(last: 1) { nodes { commit { statusCheckRollup { contexts(first: 100) { nodes { __typename ... on CheckRun { name status conclusion startedAt checkSuite { workflowRun { event workflow { name } } } } ... on StatusContext { context state } } } } } } } }`

// List reads the pull requests of each of branches in repo, up to 20 a
// branch, newest first, as `gh pr list --head=<branch> --state all` would:
// one `gh api graphql` query per listChunk branches (no prompts, 30 s
// timeout each) in NeutralDir, the query and the branch names on stdin,
// never in argv or in the query's text. Only worktree branches matter: a
// repo-wide list with checks outruns GitHub's time limit on a busy repo.
// PRs from forks are left out: their head branch names a branch of another
// repository, which a worktree's same-named branch is not.
func List(ctx context.Context, r sys.Runner, repo string, branches []string) ([]PR, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var want []string
	for _, b := range branches {
		if b != "" && !slices.Contains(want, b) {
			want = append(want, b)
		}
	}
	var out []PR
	for chunk := range slices.Chunk(want, listChunk) {
		raw, err := listQuery(ctx, r, owner, name, chunk)
		if err != nil {
			return nil, err
		}
		for _, p := range raw {
			if p.IsCross {
				continue
			}
			out = append(out, PR{
				Number:    p.Number,
				Title:     p.Title,
				URL:       p.URL,
				Branch:    p.HeadRefName,
				Head:      p.HeadRefOid,
				State:     state(p),
				Checks:    checks(p.Checks),
				Review:    review(p.ReviewDecision),
				Additions: p.Additions, Deletions: p.Deletions, ChangedFiles: p.ChangedFiles,
				Merged: p.MergedAt, MergedBy: p.MergedBy.Login,
			})
		}
	}
	return out, nil
}

// listQuery is one List query: branch i's PRs under alias b<i>.
func listQuery(ctx context.Context, r sys.Runner, owner, name string, branches []string) ([]ghPR, error) {
	vars := map[string]string{"owner": owner, "name": name}
	var decl, body strings.Builder
	for i, b := range branches {
		vars[fmt.Sprintf("h%d", i)] = b
		fmt.Fprintf(&decl, ", $h%d: String!", i)
		fmt.Fprintf(&body, "  b%d: pullRequests(headRefName: $h%d, states: [OPEN, CLOSED, MERGED], first: 20, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { ...pr } }\n", i, i)
	}
	q := "query($owner: String!, $name: String!" + decl.String() + ") { repository(owner: $owner, name: $name) {\n" + body.String() + "} }\n" + listFields
	in, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return nil, err
	}
	stdout, err := ghIn(ctx, r, in, "api", "graphql", "--input", "-")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data struct {
			Repository map[string]json.RawMessage `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(stdout, &doc); err != nil {
		return nil, fmt.Errorf("gh api graphql: %w", err)
	}
	if len(doc.Errors) > 0 {
		return nil, fmt.Errorf("gh api graphql: %s", doc.Errors[0].Message)
	}
	var out []ghPR
	for i := range branches {
		var c *struct {
			Nodes []ghNode `json:"nodes"`
		}
		if raw := doc.Data.Repository[fmt.Sprintf("b%d", i)]; raw != nil {
			if err := json.Unmarshal(raw, &c); err != nil {
				return nil, fmt.Errorf("gh api graphql: %w", err)
			}
		}
		if c == nil {
			continue
		}
		for _, n := range c.Nodes {
			// headRefName is an exact filter: a PR of another branch
			// never counts, whatever the answer holds.
			if n.HeadRefName == branches[i] {
				out = append(out, n.pr())
			}
		}
	}
	return out, nil
}

// ghNode is a PR as listFields reads it.
type ghNode struct {
	ghPR
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					Contexts struct {
						Nodes []ghCheck `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// pr is n with its head commit's checks where gh pr list has them.
func (n ghNode) pr() ghPR {
	p := n.ghPR
	p.Checks = nil
	if len(n.Commits.Nodes) > 0 {
		if r := n.Commits.Nodes[0].Commit.StatusCheckRollup; r != nil {
			p.Checks = r.Contexts.Nodes
		}
	}
	return p
}

func state(p ghPR) string {
	switch p.State {
	case "MERGED":
		return "merged"
	case "CLOSED":
		return "closed"
	}
	if p.IsDraft {
		return "draft"
	}
	return "open"
}

// checks reduces cs to "pass", "fail", "pending" or "none", leaving out
// the superseded runs.
func checks(cs []ghCheck) string {
	if len(cs) == 0 {
		return "none"
	}
	old := superseded(cs)
	pending := false
	for i, c := range cs {
		if old[i] {
			continue
		}
		if c.Typename == "StatusContext" {
			switch c.State {
			case "FAILURE", "ERROR":
				return "fail"
			case "PENDING", "EXPECTED":
				pending = true
			}
			continue
		}
		switch c.Conclusion {
		case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			return "fail"
		}
		if c.Status != "COMPLETED" {
			pending = true
		}
	}
	if pending {
		return "pending"
	}
	return "pass"
}

func review(d string) string {
	switch d {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes_requested"
	case "REVIEW_REQUIRED":
		return "pending"
	}
	return "none"
}

// ForBranch picks the PR for branch, whose commit is head: an open or
// draft one first, then the highest number. A merged or closed PR counts
// only while the branch is still at its head commit: a branch name reused
// later (a long-lived master someone once opened a PR from) has moved on.
// It returns nil when the branch has none.
func ForBranch(prs []PR, branch, head string) *PR {
	var best *PR
	for i := range prs {
		p := &prs[i]
		if p.Branch != branch || !live(p) && (head == "" || p.Head != head) {
			continue
		}
		if best == nil || live(p) && !live(best) || live(p) == live(best) && p.Number > best.Number {
			best = p
		}
	}
	return best
}

func live(p *PR) bool { return p.State == "open" || p.State == "draft" }
