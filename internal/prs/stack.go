package prs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/safefile"
	"github.com/jbigler/railswitch/internal/sys"
)

// Stack is a worktree branch's stack as GitHub's gh-stack extension sees
// it (`gh stack view --json`): Branches bottom (next to the trunk) to top.
type Stack struct {
	Trunk    string        `json:"trunk"`
	Current  string        `json:"current"`
	Number   int           `json:"number"` // GitHub's stack number (StackNumber); 0 before gh stack submit
	Branches []StackBranch `json:"branches"`
}

// StackNumber is the GitHub stack number gh-stack recorded for the stack
// holding branch, from its catalog <gitDir>/gh-stack (gh stack view --json
// leaves it out); 0 when there is none.
func StackNumber(gitDir, branch string) int {
	return StackBranches(gitDir)[branch]
}

// maxCatalog bounds the branches StackBranches takes from the catalog.
const maxCatalog = 5000

// StackBranches is every branch gh-stack's catalog <gitDir>/gh-stack
// lists in a stack, with that stack's GitHub number (0 before gh stack
// submit); empty when there is no catalog. The catalog is in the
// container-writable .git: read as a hostile file, only names and numbers
// used.
func StackBranches(gitDir string) map[string]int {
	out := map[string]int{}
	cat, _ := readCatalog(gitDir)
	for _, s := range cat {
		for _, b := range s.branches {
			if n, ok := out[b]; !ok || n == 0 {
				out[b] = s.number
			}
		}
	}
	return out
}

// StackOf maps each branch gh-stack's catalog <gitDir>/gh-stack lists to
// the index of the one stack holding it, -1 for a branch in several. ok is
// false when the catalog is there but couldn't be read whole (too big, not
// JSON, more than maxCatalog branches): only an ok answer says a branch it
// lacks is in no stack (gh-stack reads the same catalog, through the
// shadow). No catalog is ok and empty: no stacks.
func StackOf(gitDir string) (map[string]int, bool) {
	cat, ok := readCatalog(gitDir)
	out := map[string]int{}
	for i, s := range cat {
		for _, b := range s.branches {
			if j, seen := out[b]; seen && j != i {
				out[b] = -1
			} else {
				out[b] = i
			}
		}
	}
	return out, ok
}

// StackMates is the branches of the one stack holding branch, as gh-stack's
// catalog has them, bottom to top, at most maxDetail; nil for a branch in
// none, or when that can't be told.
func StackMates(gitDir, branch string) []string {
	cat, _ := readCatalog(gitDir)
	of, ok := StackOf(gitDir)
	i, in := of[branch]
	if !ok || !in || i < 0 || i >= len(cat) {
		return nil
	}
	return cat[i].branches[:min(len(cat[i].branches), maxDetail)]
}

type catalogStack struct {
	number   int
	trunk    string
	branches []string // bottom (next to the trunk) to top
	bases    []string // by branch: the commit gh-stack last stacked it on, as the catalog has it (hostile: any text)
}

// StackBelow is where branch sits in gh-stack's catalog <gitDir>/gh-stack:
// the branches under it in its stack, bottom first, the stack's trunk,
// and recorded, the commit gh-stack last stacked branch on (its "base":
// the tip of the branch under it then; gh stack rebase moves it), as the
// catalog has it, unchecked: hostile text. in is false for a branch in no
// stack. ok is false when that can't be told: a catalog there but not
// read whole, or a branch in several stacks.
func StackBelow(gitDir, branch string) (below []string, trunk, recorded string, in, ok bool) {
	cat, ok := readCatalog(gitDir)
	if !ok {
		return nil, "", "", false, false
	}
	found := -1
	for i, s := range cat {
		if j := slices.Index(s.branches, branch); j >= 0 {
			if found >= 0 {
				return nil, "", "", false, false
			}
			found = i
			below, trunk, recorded = s.branches[:j], s.trunk, s.bases[j]
		}
	}
	return below, trunk, recorded, found >= 0, true
}

// readCatalog reads gh-stack's catalog as a hostile file; ok is false
// when it is there but not read whole.
func readCatalog(gitDir string) ([]catalogStack, bool) {
	path := filepath.Join(gitDir, "gh-stack")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	data, err := safefile.Read(path, safefile.Limit)
	if err != nil {
		return nil, false
	}
	var cat struct {
		Stacks []struct {
			Number int `json:"number"`
			Trunk  struct {
				Branch string `json:"branch"`
			} `json:"trunk"`
			Branches []struct {
				Branch string `json:"branch"`
				Base   string `json:"base"`
			} `json:"branches"`
		} `json:"stacks"`
	}
	if json.Unmarshal(data, &cat) != nil {
		return nil, false
	}
	var out []catalogStack
	n := 0
	for _, s := range cat.Stacks {
		cs := catalogStack{number: max(s.Number, 0), trunk: s.Trunk.Branch}
		for _, b := range s.Branches {
			if b.Branch == "" {
				continue
			}
			if n++; n > maxCatalog {
				return out, false
			}
			cs.branches = append(cs.branches, b.Branch)
			cs.bases = append(cs.bases, b.Base)
		}
		out = append(out, cs)
	}
	return out, true
}

// Has reports whether branch is one of s's branches.
func (s *Stack) Has(branch string) bool {
	return slices.ContainsFunc(s.Branches, func(b StackBranch) bool { return b.Name == branch })
}

// At is s as gh stack view shows it from a worktree on branch, one of its
// branches: the same stack with branch current. A copy: nothing is shared
// with s.
func (s *Stack) At(branch string) *Stack {
	c := *s
	c.Current = branch
	c.Branches = make([]StackBranch, len(s.Branches))
	for i, b := range s.Branches {
		b.Current = b.Name == branch
		if b.PR != nil {
			pr := *b.PR
			b.PR = &pr
		}
		c.Branches[i] = b
	}
	return &c
}

// StackBranch is one branch of a Stack; PR is nil before `gh stack submit`.
type StackBranch struct {
	Name        string   `json:"name"`
	Current     bool     `json:"current"`
	Merged      bool     `json:"merged"`
	Queued      bool     `json:"queued"`
	NeedsRebase bool     `json:"needs_rebase"`
	PR          *StackPR `json:"pr"`
	// Local is the branch's committed changes against the branch under it
	// (its base), counted with the local git (D237); nil when not counted
	// (merged, or no base or branch to count).
	Local *DiffStat `json:"local"`
}

// DiffStat is a branch's committed changes against Base (package
// diffstat counts them; it is here so a StackBranch can carry one).
type DiffStat struct {
	Files     int    `json:"files"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Base      string `json:"base"` // what it was counted against, as a branch name: "jb/a", "origin/master"
	// Stacked: counted against the commit gh-stack last stacked the branch
	// on, Base's tip then, not Base now: Base was rewritten since (the
	// branch needs a restack), and its tip now would count Base's old
	// commits as the branch's.
	Stacked bool `json:"stacked"`
}

// StackPR is a stack branch's pull request: State is "open", "merged" or
// "queued" (in a merge queue), as gh-stack reports it, or "draft" once
// Detail found it a draft; Checks, Review, Additions, Deletions and
// ChangedFiles are as
// PR's, ""/0 until Detail read them (and for a merged PR).
type StackPR struct {
	Number       int    `json:"number"`
	State        string `json:"state"`
	Checks       string `json:"checks"`
	Review       string `json:"review"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	ChangedFiles int    `json:"changed_files"`
}

// maxDetail bounds Detail's queries: the stacks come from gh-stack's
// catalog in the container-writable .git, which could list any number of
// branches; past this many, the rest show without draft, checks or review.
const maxDetail = 50

// Detail fills in draft, checks, review, line and file counts of each open PR
// of stacks from GitHub (List: each branch once, at most maxDetail
// branches).
func Detail(ctx context.Context, r sys.Runner, repo string, stacks []*Stack) error {
	var branches []string
	for _, s := range stacks {
		for _, b := range s.Branches {
			if b.PR != nil && b.PR.State == "open" && !slices.Contains(branches, b.Name) && len(branches) < maxDetail {
				branches = append(branches, b.Name)
			}
		}
	}
	if len(branches) == 0 {
		return nil
	}
	list, err := List(ctx, r, repo, branches)
	if err != nil {
		return err
	}
	for _, s := range stacks {
		for _, b := range s.Branches {
			if b.PR == nil || b.PR.State != "open" {
				continue
			}
			for _, p := range list {
				if p.Number == b.PR.Number && p.Branch == b.Name {
					if p.State == "draft" {
						b.PR.State = "draft"
					}
					b.PR.Checks, b.PR.Review = p.Checks, p.Review
					b.PR.Additions, b.PR.Deletions, b.PR.ChangedFiles = p.Additions, p.Deletions, p.ChangedFiles
				}
			}
		}
	}
	return nil
}

// StackAvailable reports whether gh has the gh-stack extension.
func StackAvailable(ctx context.Context, r sys.Runner) bool {
	res, err := r.Run(ctx, sys.Cmd{Name: "gh", Args: []string{"extension", "list"}, Dir: NeutralDir, Env: append(os.Environ(), "GH_PROMPT_DISABLED=1"), Timeout: 30 * time.Second})
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(res.Stdout)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "gh" && f[1] == "stack" {
			return true
		}
	}
	return false
}

// notInStackExit is gh-stack's exit code for a branch in no stack.
const notInStackExit = 2

// noStack is what gh stack view says for a branch outside any stack (the
// trunk included); every other failure is an error.
var noStack = []string{"is not part of a stack", "belongs to multiple stacks"}

// ViewStack runs `gh stack view --json` in worktree dir, with env: its
// branch's stack, nil when it is in none. env must keep git off the
// worktree's own common dir (gitshadow): gh-stack writes lock files there
// and runs git with its config, which a container can write.
func ViewStack(ctx context.Context, r sys.Runner, dir string, env []string) (*Stack, error) {
	res, err := r.Run(ctx, sys.Cmd{
		Name:    "gh",
		Args:    []string{"stack", "view", "--json"},
		Dir:     dir,
		Env:     append(env, "GH_PROMPT_DISABLED=1"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		// gh-stack exits 2 for a branch in no stack (ErrNotInStack); the
		// words are a fallback for another version.
		if errors.Is(err, sys.ErrExit) && res.ExitCode == notInStackExit {
			return nil, nil
		}
		msg := string(res.Stderr) + string(res.Stdout)
		for _, s := range noStack {
			if errors.Is(err, sys.ErrExit) && strings.Contains(msg, s) {
				return nil, nil
			}
		}
		return nil, fmt.Errorf("gh stack view: %w", err)
	}
	s, err := parseStack(res.Stdout)
	if err != nil {
		return nil, err
	}
	// On the trunk gh stack shows the stack above it, no branch current:
	// the trunk is under the stack, not in it.
	if !slices.ContainsFunc(s.Branches, func(b StackBranch) bool { return b.Current }) {
		return nil, nil
	}
	return s, nil
}

type ghStack struct {
	Trunk         string `json:"trunk"`
	CurrentBranch string `json:"currentBranch"`
	Branches      []struct {
		Name        string `json:"name"`
		IsCurrent   bool   `json:"isCurrent"`
		IsMerged    bool   `json:"isMerged"`
		IsQueued    bool   `json:"isQueued"`
		NeedsRebase bool   `json:"needsRebase"`
		PR          *struct {
			Number int    `json:"number"`
			State  string `json:"state"`
		} `json:"pr"`
	} `json:"branches"`
}

func parseStack(data []byte) (*Stack, error) {
	var g ghStack
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, fmt.Errorf("gh stack view: %w", err)
	}
	s := &Stack{Trunk: g.Trunk, Current: g.CurrentBranch, Branches: []StackBranch{}}
	for _, b := range g.Branches {
		sb := StackBranch{Name: b.Name, Current: b.IsCurrent, Merged: b.IsMerged, Queued: b.IsQueued, NeedsRebase: b.NeedsRebase}
		if b.PR != nil && b.PR.Number > 0 {
			sb.PR = &StackPR{Number: b.PR.Number, State: strings.ToLower(b.PR.State)}
		}
		s.Branches = append(s.Branches, sb)
	}
	return s, nil
}
