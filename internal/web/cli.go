package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jbigler/railswitch/internal/requests"
	"github.com/jbigler/railswitch/internal/safefile"
)

// CLI runs `railswitch <args>` (argv[0] is the dashboard's own executable)
// and returns stdout; a non-zero exit is an error with the stderr tail.
// The dashboard reads everything through it, so scripts see exactly what
// the page sees.
type CLI interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
	// RunInput is Run with stdin written to the command (D86: settings
	// edits and secret values travel only this way, never in argv).
	RunInput(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
	// RunStream is RunInput with stdin read from r as the command reads
	// it: a recording's video is never held in memory (D265).
	RunStream(ctx context.Context, r io.Reader, args ...string) ([]byte, error)
}

// The JSON documents of the read commands, as docs/json.md has them; only
// the fields the page uses.

type projectRow struct {
	Prefix           string `json:"prefix"`
	Workspace        string `json:"workspace"`
	Worktrees        int    `json:"worktrees"`
	WorkspaceMissing bool   `json:"workspace_missing"`
}

type overview struct {
	Prefix         string          `json:"prefix"`
	Workspace      string          `json:"workspace"`
	ReviewPending  bool            `json:"review_pending"` // a package update waits for lock --review
	SignerWarnings []signerWarning `json:"signer_warnings"`
	Template       *templateStamp  `json:"template"`        // the template the project was made from; nil: none
	TemplateUpdate bool            `json:"template_update"` // that template changed since
	// DefaultsChanged: Containerfiles (<name>) ejected from a default that changed since.
	DefaultsChanged []string       `json:"defaults_changed"`
	Worktrees       []worktree     `json:"worktrees"`
	DefaultAgent    string         `json:"default_agent"` // the agent run when none is named; "": none
	RepoURL         string         `json:"repo_url"`      // the repository on GitHub; "": not on GitHub
	NvimUpdate      bool           `json:"nvim_update"`   // [tools.nvim] config_repo is set: nvim update can run
	Orchestrator    *orchestrator  `json:"orchestrator"`  // nil: the project has none
	Proposals       []proposalStep `json:"proposals"`     // what it proposed that hasn't ended
}

// signerWarning is a locked library package whose signer is no longer
// trusted for its library.
type signerWarning struct {
	Ref         string `json:"ref"`
	Library     string `json:"library"`
	Fingerprint string `json:"fingerprint"`
}

type worktree struct {
	Slug     string        `json:"slug"`
	ID       int           `json:"id"`
	Branch   string        `json:"branch"`
	Base     bool          `json:"base"`
	State    string        `json:"state"`
	Stale    bool          `json:"stale"`
	Services []service     `json:"services"`
	Agent    *agent        `json:"agent"`
	Links    []link        `json:"links"`
	Tests    *tests        `json:"tests"` // nil: the project has no test task
	Requests requestsState `json:"requests"`
	// Processing is its recorded requests waiting to be processed (D266).
	Processing []string  `json:"processing"`
	Diff       *diffStat `json:"diff"`   // its branch's committed changes against its base, local git (D237)
	Pushed     string    `json:"pushed"` // the commit origin/<branch> names locally (D252); "" none
}

// diffStat is a branch's committed changes against Base, counted with the
// local git (D237).
type diffStat struct {
	Files     int    `json:"files"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Base      string `json:"base"`
	Stacked   bool   `json:"stacked"`
}

// tests is a worktree's test task's last run (D158): State never, passed
// or failed; Stale when HEAD moved since.
type tests struct {
	State string   `json:"state"`
	Stale bool     `json:"stale"`
	Last  *testRun `json:"last"` // nil: never run
}

type testRun struct {
	ExitCode  int       `json:"exit_code"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	Commit    string    `json:"commit"` // HEAD at the start, read from git files a container can write
}

// requestsState is a worktree's requests in the overview (D300).
type requestsState struct {
	Waiting int          `json:"waiting"`
	Open    *openRequest `json:"open"`
	Paused  bool         `json:"paused"`
	Next    bool         `json:"next"` // agent request next would move them on
	// FollowUpChecks: the orchestrator is told when checks fail on its PR or its stack's (D326).
	FollowUpChecks bool `json:"follow_up_checks"`
	// FollowUp is the orchestrator's follow-up that waits (D322).
	FollowUp *struct {
		Requests int    `json:"requests"`
		Checks   int    `json:"checks"`
		Hold     string `json:"hold"`
	} `json:"follow_up"`
}

type openRequest struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Status      string   `json:"status"`
	Text        string   `json:"text"`
	Summary     string   `json:"summary"`
	Suggestions []string `json:"suggestions"`
	Reports     bool     `json:"reports"`
	Judged      int64    `json:"judged"`
	FollowUp    bool     `json:"follow_up"`
}

// asks reports whether r waits for the user.
func (r openRequest) asks() bool {
	return r.Status == requests.NeedsYou || r.Status == requests.NoReport
}

// Line is r's first line, for the worktree page.
func (r openRequest) Line() string { return firstLine(r.Text) }

// Said is what its agent said of it.
func (r openRequest) Said() string { return safefile.Printable(r.Summary) }

// Again reports whether its turn ended without a report.
func (r openRequest) Again() bool { return r.Status == requests.NoReport }

// Asks reports whether the open request waits for the user: Reply then
// opens the Requests tab, where its answer goes, not the terminal (D317).
func (r requestsState) Asks() bool { return r.Open != nil && r.Open.asks() }

// key changes whenever the Requests tab does.
func (r requestsState) key() string {
	k := fmt.Sprint(r.Waiting, r.Paused, r.FollowUpChecks)
	if r.Open != nil {
		k += fmt.Sprint(" ", r.Open.ID, r.Open.Status, r.Open.Judged, r.Open.Summary, r.Open.FollowUp)
	}
	if r.FollowUp != nil {
		k += fmt.Sprint(" ", *r.FollowUp)
	}
	return k
}

type service struct {
	Service     string   `json:"service"`
	Role        string   `json:"role"`
	State       string   `json:"state"`
	Container   string   `json:"container"`   // its container's name
	Restartable bool     `json:"restartable"` // `restart <service>` restarts it alone
	Startable   bool     `json:"startable"`   // `start`/`stop <service>` take it alone (D248)
	Start       string   `json:"start"`       // a tool's "up" or "on-demand"
	RequiredBy  []string `json:"required_by"` // what stops with it
}

type agent struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message"`
	Reply   bool   `json:"reply"`
	Running bool   `json:"running"`
	TS      int64  `json:"ts"`
}

type link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
	Group string `json:"group"`
}

type prRow struct {
	Slug   string `json:"slug"`
	Branch string `json:"branch"`
	PR     *pr    `json:"pr"`
}

type pr struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	State     string `json:"state"`
	Checks    string `json:"checks"`
	Review    string `json:"review"`
	ReviewApp string `json:"review_app"`    // its review app's URL (a GitHub deployment), "" for none
	Additions int    `json:"additions"`     // lines added, as GitHub counts them
	Deletions int    `json:"deletions"`     // lines removed
	Files     int    `json:"changed_files"` // files changed
}

// ghStackDoc is `stack ls`: each worktree's branch's gh-stack stack.
type ghStackDoc struct {
	Available bool         `json:"available"`
	Worktrees []ghStackRow `json:"worktrees"`
}

type ghStackRow struct {
	Slug   string   `json:"slug"`
	Branch string   `json:"branch"` // the worktree's branch when stack ls read it
	Stack  *ghStack `json:"stack"`
	Error  string   `json:"error"`
}

// readBranch is the branch row was read at: gh stack's current branch,
// else the worktree's; "" when unknown.
func (r *ghStackRow) readBranch() string {
	if r.Stack != nil && r.Stack.Current != "" {
		return r.Stack.Current
	}
	return r.Branch
}

type ghStack struct {
	Trunk    string          `json:"trunk"`
	Current  string          `json:"current"`
	Number   int             `json:"number"`   // GitHub's stack number; 0 before submit
	Branches []ghStackBranch `json:"branches"` // bottom to top
}

type ghStackBranch struct {
	Name        string     `json:"name"`
	Current     bool       `json:"current"`
	Merged      bool       `json:"merged"`
	Queued      bool       `json:"queued"`
	NeedsRebase bool       `json:"needs_rebase"`
	PR          *ghStackPR `json:"pr"`
	Local       *diffStat  `json:"local"` // against the branch under it, local git (D237)
}

// ghStackPR is a stack branch's PR: State open, draft, merged or queued;
// Checks and Review "" (Additions, Deletions and Files 0) when stack ls couldn't
// read them.
type ghStackPR struct {
	Number    int    `json:"number"`
	State     string `json:"state"`
	Checks    string `json:"checks"`
	Review    string `json:"review"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Files     int    `json:"changed_files"`
}

type task struct {
	Name     string `json:"name"`
	Command  string `json:"command"`
	Source   string `json:"source"`   // pack, project, or (project show only) hidden
	Pack     string `json:"pack"`     // the pack's command for the name, if any
	Fresh    bool   `json:"fresh"`    // fresh_tasks names it (D171)
	Terminal bool   `json:"terminal"` // terminal_tasks names it: a terminal panel, not a job (D175)
}

type wtRow struct {
	Slug  string `json:"slug"`
	Dir   string `json:"dir"`
	Dirty bool   `json:"dirty"`
}

type colorsMode struct {
	Base      string            `json:"base"`
	Overrides map[string]string `json:"overrides"`
	Colors    map[string]string `json:"colors"`
	Worktrees []struct {
		Fill    string `json:"fill"`
		Ink     string `json:"ink"`
		Soft    string `json:"soft"`
		SoftInk string `json:"soft_ink"`
	} `json:"worktrees"` // the base's first; empty: app.css's own (D332)
}

type colorsDoc struct {
	Light    colorsMode `json:"light"`
	Dark     colorsMode `json:"dark"`
	Warnings struct {
		Light []string `json:"light"`
		Dark  []string `json:"dark"`
	} `json:"warnings"`
}

// projectShow is `project show`: what the settings page edits. File is
// project.toml's text, for the raw editor.
type projectShow struct {
	Prefix     string             `json:"prefix"`
	Name       string             `json:"name"`
	Repo       string             `json:"repo"`
	BaseBranch string             `json:"base_branch"`
	Hash       string             `json:"hash"`
	Pack       packRow            `json:"pack"`
	Firewall   firewallShow       `json:"firewall"`
	Hooks      hooksShow          `json:"hooks"`
	Agents     []agentShow        `json:"agents"`
	Options    []optionRow        `json:"options"`
	Env        []envRow           `json:"env"`
	Versions   map[string]string  `json:"versions"`
	Worktrees  []worktreeOverride `json:"worktrees"`
	Links      []projectLink      `json:"links"`
	Tasks      []task             `json:"tasks"`
	AddChoices []string           `json:"add_choices"`
	Used       []string           `json:"used"` // the stack's pack, option and agent refs
	File       string             `json:"file"`
	Nvim       *nvimShow          `json:"nvim"`  // [tools.nvim]; nil: no nvim (D246)
	Tools      []toolShow         `json:"tools"` // the tool services and when each starts (D248)
}

// toolShow is a tool service and its start: "up" or "on-demand" (D248).
type toolShow struct {
	Service string `json:"service"`
	Start   string `json:"start"`
}

// nvimShow is [tools.nvim]: the config repo and its branch or tag.
type nvimShow struct {
	ConfigRepo string `json:"config_repo"`
	ConfigRef  string `json:"config_ref"`
}

// agentShow is one of project show's agents: its setup commands (D133).
type agentShow struct {
	Name    string   `json:"name"`
	Setup   []string `json:"setup"`
	Default bool     `json:"default"` // it is the default agent (D140)
}

// hooksShow is project show's hooks (D126): each list's commands.
type hooksShow struct {
	Deps   []string `json:"deps"`
	Start  []string `json:"start"`
	Create []string `json:"create"`
}

// firewallShow is project show's firewall (D119).
type firewallShow struct {
	Mode      string              `json:"mode"`
	Default   string              `json:"default"`
	Effective string              `json:"effective"`
	Allow     map[string][]string `json:"allow"`
}

// packRow is the stack's pack and the packs with its app service.
type packRow struct {
	Ref     string   `json:"ref"`
	Choices []string `json:"choices"`
}

// Name is the pack's name as the Tasks tab says it: its ref without the
// source or the version ("local:acme-rails@1" is "acme-rails").
func (p packRow) Name() string {
	n := p.Ref
	if i := strings.LastIndexAny(n, ":/"); i >= 0 {
		n = n[i+1:]
	}
	if i := strings.IndexByte(n, '@'); i >= 0 {
		n = n[:i]
	}
	if n == "" {
		return "app" // no ref: "the app pack"
	}
	return n
}

type optionRow struct {
	Key     string   `json:"key"`
	Slot    bool     `json:"slot"`
	Ref     string   `json:"ref"`
	Choices []string `json:"choices"`
}

type envRow struct {
	Service string `json:"service"` // "": [env], every service's but deps
	Name    string `json:"name"`
	Value   string `json:"value"`
}

// worktreeOverride is what one worktree sets apart from the project (D328).
type worktreeOverride struct {
	Slug     string            `json:"slug"`
	Versions map[string]string `json:"versions"`
	Env      []envRow          `json:"env"`
}

type projectLink struct {
	Label  string `json:"label"`
	URL    string `json:"url"`
	From   string `json:"from"` // "project", or the stack part that brings it
	Hidden bool   `json:"hidden"`
}

// previewDoc is `settings preview`: each staged edit's impact.
type previewDoc struct {
	Hash    string       `json:"hash"`
	Diff    string       `json:"diff"`
	Edits   []editResult `json:"edits"`
	Restart []string     `json:"restart"`
	Install *reviewDoc   `json:"install"` // the library packages the edits install; nil: none
}

type editResult struct {
	Index   int      `json:"index"`
	Impact  string   `json:"impact"` // none, check, network, data or blocked
	Reasons []string `json:"reasons"`
	Error   string   `json:"error"`
}

// secretRow is one `secret ls` row; it never holds a value.
type secretRow struct {
	Name     string   `json:"name"`
	Delivery string   `json:"delivery"`
	Set      bool     `json:"set"`
	Created  *string  `json:"created"`
	Services []string `json:"services"`
	Up       bool     `json:"up"`          // up refuses to start while it is unset
	Scope    string   `json:"scope"`       // "project" or "machine"
	Signing  bool     `json:"git_signing"` // a signing key: file delivery only
}

// detectDoc is `project detect`: the pack and options a repository
// suggests, each with its evidence. Pack nil: no pack matched.
type detectDoc struct {
	Branch  string        `json:"branch"`
	Pack    *packMatch    `json:"pack"`
	Options []optionMatch `json:"options"`
}

type packMatch struct {
	Ref      string   `json:"ref"`
	Evidence []string `json:"evidence"`
	Others   []string `json:"others"`
}

type optionMatch struct {
	Key      string   `json:"key"`
	Ref      string   `json:"ref"`
	Source   string   `json:"source"` // repo or default
	Evidence string   `json:"evidence"`
	Others   []string `json:"others"`
}

// catalogDoc is `pack ls`: what a new project chooses from. Library is a
// library package's alias, "" for the others.
type catalogDoc struct {
	Packs []struct {
		Ref     string `json:"ref"`
		Name    string `json:"name"`
		Library string `json:"library"`
	} `json:"packs"`
	Options []catalogOption `json:"options"`
	Agents  []struct {
		Ref     string `json:"ref"`
		Name    string `json:"name"`
		Default bool   `json:"default"`
		Library string `json:"library"`
	} `json:"agents"`
}

type catalogOption struct {
	Ref       string   `json:"ref"`
	Name      string   `json:"name"`
	Slot      string   `json:"slot"`
	WorksWith []string `json:"works_with"`
	Library   string   `json:"library"`
}

// dryRunDoc is `project new --dry-run`: the project.toml it would write
// and what its base worktree would get.
type dryRunDoc struct {
	ProjectTOML string `json:"project_toml"`
	Worktree    struct {
		Slug   string `json:"slug"`
		Routes []struct {
			Host    string `json:"host"`
			Service string `json:"service"`
		} `json:"routes"`
		Containers []struct {
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"containers"`
		Env []string `json:"env"`
	} `json:"worktree"`
	Warnings []string   `json:"warnings"`
	Steps    []string   `json:"steps"`
	Install  *reviewDoc `json:"install"` // the library packages it installs; nil: none
	Template *struct {
		Ref    string        `json:"ref"`
		SHA256 string        `json:"sha256"`
		Ask    []templateAsk `json:"ask"`
	} `json:"template"` // nil: not from a template
}

// libraryDoc is `library ls`: the machine's package libraries.
type libraryDoc struct {
	Libraries []libraryRow `json:"libraries"`
}

type libraryRow struct {
	Alias    string          `json:"alias"`
	URL      string          `json:"url"`
	Branch   string          `json:"branch"`
	ID       string          `json:"id"`
	Status   string          `json:"status"` // the last fetch's: trusted, unknown-signer, rotation, rolled-back, …
	Serial   int             `json:"serial"`
	Commit   string          `json:"commit"`
	Fetched  string          `json:"fetched"`
	Packages int             `json:"packages"`
	Pending  *libraryPending `json:"pending"`
}

// libraryPending is a fetch waiting for its signer to be trusted. For a
// rotation Fingerprint is the trusted key and NewFingerprint the key it
// vouches for. KnownLibrary: the library trusts other keys, and none
// vouched for this one.
type libraryPending struct {
	Fingerprint    string `json:"fingerprint"`
	NewFingerprint string `json:"new_fingerprint"`
	Status         string `json:"status"` // unknown-signer or rotation
	KnownLibrary   bool   `json:"known_library"`
}

// trustFingerprint is the key `library trust` takes for p: a rotation's
// new key, else the signing key.
func (p libraryPending) trustFingerprint() string {
	if p.Status == "rotation" {
		return p.NewFingerprint
	}
	return p.Fingerprint
}

func readCatalog(ctx context.Context, c CLI) (catalogDoc, error) {
	return readJSON[catalogDoc](ctx, c, "pack", "ls")
}

// readJSON runs `railswitch --json <args>` and decodes its document.
func readJSON[T any](ctx context.Context, c CLI, args ...string) (T, error) {
	var v T
	out, err := c.Run(ctx, append([]string{"--json"}, args...)...)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return v, fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}
	if decodeHook != nil {
		decodeHook(args, out, &v)
	}
	return v, nil
}

// decodeHook, which only the dashboard contract test sets (D197), sees
// each document readJSON, readPreview and readCheck decoded: its
// arguments, its bytes, a pointer to the value.
var decodeHook func(args []string, raw []byte, v any)

func readProjects(ctx context.Context, c CLI) ([]projectRow, error) {
	return readJSON[[]projectRow](ctx, c, "project", "ls")
}

func readOverview(ctx context.Context, c CLI, ws string) (overview, error) {
	return readJSON[overview](ctx, c, "-C", ws, "overview")
}

func readPRs(ctx context.Context, c CLI, ws string) ([]prRow, error) {
	return readJSON[[]prRow](ctx, c, "-C", ws, "pr", "ls")
}

// readBranches is `branch ls`: the project's local branches (D227).
func readBranches(ctx context.Context, c CLI, ws string) (branchDoc, error) {
	return readJSON[branchDoc](ctx, c, "-C", ws, "branch", "ls")
}

func readStacks(ctx context.Context, c CLI, ws string) (ghStackDoc, error) {
	return readJSON[ghStackDoc](ctx, c, "-C", ws, "stack", "ls")
}

// readStackQuick is worktree slug's stack alone, without GitHub's draft,
// checks and review: the quick read after a checkout (#254).
func readStackQuick(ctx context.Context, c CLI, ws, slug string) (ghStackDoc, error) {
	return readJSON[ghStackDoc](ctx, c, "-C", ws, "-w", slug, "stack", "ls", "--no-detail")
}

// agentRow is an `agent ls` row, as the agent default dialog needs it.
type agentRow struct {
	Name    string `json:"name"`
	Config  bool   `json:"config"`
	Running bool   `json:"running"`
	Default *struct {
		From     string    `json:"from"`
		Promoted time.Time `json:"promoted"`
		Project  string    `json:"project"` // set: it is the config for all projects (D284)
	} `json:"default"`
}

func readAgents(ctx context.Context, c CLI, ws, slug string) ([]agentRow, error) {
	return readJSON[[]agentRow](ctx, c, "-C", ws, "-w", slug, "agent", "ls")
}

// configChanges is what a worktree's agent config has that isn't saved
// (D286); the agent wrote what it holds.
type configChanges struct {
	Shared   bool `json:"shared"`  // against the config for all projects
	Used     bool `json:"used"`    // that is the one this project uses
	Pending  bool `json:"pending"` // the agent takes the saved one at its next start
	Recorded bool `json:"recorded"`
	Changes  []struct {
		ID     string `json:"id"`
		Change string `json:"change"`
		Runs   bool   `json:"runs"`
		Newer  bool   `json:"newer"`
		Pick   bool   `json:"pick"`
		Diff   string `json:"diff"`
	} `json:"changes"`
	Hash    string   `json:"hash"`
	Skipped []string `json:"skipped"`
}

func readConfigChanges(ctx context.Context, c CLI, ws, slug, agent string, shared bool) (configChanges, error) {
	args := []string{"-C", ws, "-w", slug, "agent", "default", "changes", agent}
	if shared {
		args = append(args, "--shared")
	}
	return readJSON[configChanges](ctx, c, args...)
}

func readTasks(ctx context.Context, c CLI, ws, slug string) ([]task, error) {
	return readJSON[[]task](ctx, c, "-C", ws, "-w", slug, "task", "ls")
}

func readWorktrees(ctx context.Context, c CLI, ws string) ([]wtRow, error) {
	return readJSON[[]wtRow](ctx, c, "-C", ws, "wt", "ls")
}

func readColors(ctx context.Context, c CLI) (colorsDoc, error) {
	return readJSON[colorsDoc](ctx, c, "dashboard", "colors")
}

func readProjectShow(ctx context.Context, c CLI, ws string) (projectShow, error) {
	return readJSON[projectShow](ctx, c, "-C", ws, "project", "show")
}

func readSecrets(ctx context.Context, c CLI, ws string) ([]secretRow, error) {
	return readJSON[[]secretRow](ctx, c, "-C", ws, "secret", "ls")
}

// readPreview runs `settings preview` with the edit list on stdin.
func readPreview(ctx context.Context, c CLI, ws string, edits []byte) (previewDoc, error) {
	var v previewDoc
	out, err := c.RunInput(ctx, edits, "--json", "-C", ws, "settings", "preview")
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return v, fmt.Errorf("settings preview: %w", err)
	}
	if decodeHook != nil {
		decodeHook([]string{"-C", ws, "settings", "preview"}, out, &v)
	}
	return v, nil
}

// buildChain is `containerfile list`: a worktree's image builds in order.
type buildChain struct {
	Steps    []buildStep `json:"steps"`
	Warnings []string    `json:"warnings"`
}

type buildStep struct {
	Name string   `json:"name"` // base, addon <n>, a tool, agent-base, agent <pkg>, or an option image
	File string   `json:"file"` // containerfiles/Containerfile.<name>
	Tag  string   `json:"tag"`
	From []string `json:"from"`
	// DefaultChanged: ejected from a default that changed since.
	DefaultChanged bool `json:"default_changed"`
}

// containerfileDoc is `containerfile show <name>`: the file, and the
// built-in default it was ejected from (nil: none).
type containerfileDoc struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Hash    string `json:"hash"`
	Default *struct {
		Ref string `json:"ref"`
	} `json:"default"`
	DefaultChanged bool   `json:"default_changed"`
	Diff           string `json:"diff"`
}

// checkDoc is a write's --dry-run (`containerfile write`, `pack file
// write`); Used is the package write's only.
type checkDoc struct {
	Hash    string      `json:"hash"`
	Used    bool        `json:"used"`
	Steps   []tagChange `json:"steps"`
	Restart []string    `json:"restart"`
	Errors  []string    `json:"errors"`
}

type tagChange struct {
	Worktree string `json:"worktree"`
	Name     string `json:"name"`
	OldTag   string `json:"old_tag"`
	NewTag   string `json:"new_tag"`
}

// packDoc is `pack show <ref>`: one package, with a local one's files.
type packDoc struct {
	Ref    string `json:"ref"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Path   string `json:"path"`
	App    *struct {
		Service string `json:"service"`
		Server  string `json:"server"`
		Port    int    `json:"port"`
		Health  string `json:"health"`
	} `json:"app"`
	Slot     string `json:"slot"`
	Service  string `json:"service"`
	Runtimes []struct {
		Name       string   `json:"name"`
		From       []string `json:"from"`
		Fallback   string   `json:"fallback"`
		DropSuffix string   `json:"drop_suffix"`
	} `json:"runtimes"`
	Ports []struct {
		Name      string `json:"name"`
		Base      int    `json:"base"`
		Container int    `json:"container"`
	} `json:"ports"`
	Pin *struct {
		Name    string `json:"name"`
		Default string `json:"default"`
	} `json:"pin"`
	Gives  []string `json:"gives"`
	Readme string   `json:"readme"`
	Files  []struct {
		Path       string `json:"path"`
		Size       int64  `json:"size"`
		Executable bool   `json:"executable"`
	} `json:"files"`
}

// packFileDoc is `pack file show <ref> <path>`.
type packFileDoc struct {
	Path string `json:"path"`
	Text string `json:"text"`
	Hash string `json:"hash"`
}

func readChain(ctx context.Context, c CLI, ws, slug string) (buildChain, error) {
	return readJSON[buildChain](ctx, c, "-C", ws, "-w", slug, "containerfile", "list")
}

func readContainerfile(ctx context.Context, c CLI, ws, name string) (containerfileDoc, error) {
	return readJSON[containerfileDoc](ctx, c, "-C", ws, "containerfile", "show", name)
}

// readCheck runs a write's --dry-run with text on stdin; args follow
// --json.
func readCheck(ctx context.Context, c CLI, text []byte, args ...string) (checkDoc, error) {
	var v checkDoc
	out, err := c.RunInput(ctx, text, append([]string{"--json"}, args...)...)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return v, fmt.Errorf("%s: %w", strings.Join(args, " "), err)
	}
	if decodeHook != nil {
		decodeHook(args, out, &v)
	}
	return v, nil
}
