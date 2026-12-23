package prs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jbigler/railswitch/internal/sys"
)

// Issue is one open issue of `railswitch issue ls` (docs/json.md, D144).
type Issue struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	Labels    []string `json:"labels"`    // label names
	Assignees []string `json:"assignees"` // logins
	Author    string   `json:"author"`    // login
	Updated   string   `json:"updated"`   // as gh gives it (RFC 3339)
}

// Issues runs `gh issue list` for repo's open issues, the 100 most
// recently created (gh's order), no prompts, 30 s timeout, in NeutralDir.
func Issues(ctx context.Context, r sys.Runner, repo string) ([]Issue, error) {
	res, err := r.Run(ctx, sys.Cmd{
		Name:    "gh",
		Args:    []string{"issue", "list", "--repo", repo, "--state", "open", "--limit", "100", "--json", "number,title,url,labels,assignees,updatedAt,author"},
		Dir:     NeutralDir,
		Env:     append(os.Environ(), "GH_PROMPT_DISABLED=1"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	type login struct {
		Login string `json:"login"`
	}
	var raw []struct {
		Number    int     `json:"number"`
		Title     string  `json:"title"`
		URL       string  `json:"url"`
		UpdatedAt string  `json:"updatedAt"`
		Author    login   `json:"author"`
		Assignees []login `json:"assignees"`
		Labels    []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(res.Stdout, &raw); err != nil {
		return nil, fmt.Errorf("gh issue list: %w", err)
	}
	out := []Issue{}
	for _, i := range raw {
		is := Issue{Number: i.Number, Title: i.Title, URL: i.URL, Author: i.Author.Login, Updated: i.UpdatedAt, Labels: []string{}, Assignees: []string{}}
		for _, l := range i.Labels {
			is.Labels = append(is.Labels, l.Name)
		}
		for _, a := range i.Assignees {
			is.Assignees = append(is.Assignees, a.Login)
		}
		out = append(out, is)
	}
	return out, nil
}

// IssueView is one issue as `railswitch issue show` gives it (D281,
// docs/json.md). Text fields are GitHub's, written by anyone: hostile until
// made Printable.
type IssueView struct {
	Issue
	State    string    `json:"state"` // "open", "closed"
	Body     string    `json:"body"`  // Markdown
	Created  string    `json:"created"`
	Comments []Comment `json:"comments"`
}

// ShowIssue reads issue n of repo with `gh issue view`.
func ShowIssue(ctx context.Context, r sys.Runner, repo string, n int) (*IssueView, error) {
	out, err := gh(ctx, r, "issue", "view", strconv.Itoa(n), "--repo", repo, "--json",
		"number,title,url,state,body,labels,assignees,author,createdAt,updatedAt,comments")
	if err != nil {
		return nil, fmt.Errorf("issue #%d: %w", n, err)
	}
	var raw struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		URL       string    `json:"url"`
		State     string    `json:"state"`
		Body      string    `json:"body"`
		CreatedAt string    `json:"createdAt"`
		UpdatedAt string    `json:"updatedAt"`
		Author    ghLogin   `json:"author"`
		Assignees []ghLogin `json:"assignees"`
		Labels    []struct {
			Name string `json:"name"`
		} `json:"labels"`
		Comments []struct {
			Author    ghLogin `json:"author"`
			Body      string  `json:"body"`
			CreatedAt string  `json:"createdAt"`
			URL       string  `json:"url"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("gh issue view: %w", err)
	}
	if strings.Contains(raw.URL, "/pull/") { // gh issue view answers for a PR's number too
		return nil, fmt.Errorf("#%d is a pull request, not an issue", n)
	}
	v := &IssueView{
		Issue: Issue{Number: raw.Number, Title: raw.Title, URL: raw.URL, Author: raw.Author.Login, Updated: raw.UpdatedAt, Labels: []string{}, Assignees: []string{}},
		State: strings.ToLower(raw.State), Body: raw.Body, Created: raw.CreatedAt, Comments: []Comment{},
	}
	if !webURL(v.URL) {
		v.URL = ""
	}
	for _, l := range raw.Labels {
		v.Labels = append(v.Labels, l.Name)
	}
	for _, a := range raw.Assignees {
		v.Assignees = append(v.Assignees, a.Login)
	}
	for _, c := range raw.Comments {
		u := c.URL
		if !webURL(u) {
			u = ""
		}
		v.Comments = append(v.Comments, Comment{Author: c.Author.Login, Body: c.Body, Created: c.CreatedAt, URL: u})
	}
	return v, nil
}

// GitHub's limits on an issue: its title's characters, its body's bytes.
const (
	maxIssueTitle = 256
	maxIssueBody  = 65536
)

// CheckIssue checks a new issue's title and description before GitHub is
// asked.
func CheckIssue(title, body string) error {
	switch {
	case strings.TrimSpace(title) == "":
		return errors.New("the issue has no title")
	case !utf8.ValidString(title) || !utf8.ValidString(body):
		return errors.New("the issue is not UTF-8")
	case strings.ContainsAny(title, "\r\n"):
		return errors.New("the issue's title is more than one line")
	case utf8.RuneCountInString(title) > maxIssueTitle:
		return fmt.Errorf("the issue's title is over %d characters", maxIssueTitle)
	case len(body) > maxIssueBody:
		return fmt.Errorf("the issue's description is over %d bytes", maxIssueBody)
	}
	return nil
}

// CreateIssue opens an issue in repo and returns its number and URL. It
// posts to the API because `gh issue create` takes the title in argv.
func CreateIssue(ctx context.Context, r sys.Runner, repo, title, body string) (int, string, error) {
	if err := CheckIssue(title, body); err != nil {
		return 0, "", err
	}
	in, err := json.Marshal(map[string]string{"title": title, "body": body})
	if err != nil {
		return 0, "", err
	}
	out, err := ghIn(ctx, r, in, "api", "--method", "POST", "repos/"+repo+"/issues", "--input", "-")
	if err != nil {
		return 0, "", fmt.Errorf("new issue: %w", err)
	}
	var raw struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
	}
	if err := json.Unmarshal(out, &raw); err != nil || raw.Number <= 0 {
		return 0, "", errors.New("new issue: GitHub's answer has no issue number; look on GitHub before you try again")
	}
	if !webURL(raw.URL) {
		raw.URL = ""
	}
	return raw.Number, raw.URL, nil
}
