package eol

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	iterator "github.com/jcchavezs/gh-iterator"
	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/afero"
	yaml "gopkg.in/yaml.v3"
)

// MaxDepth is how many levels of composite actions are followed: the actions used by
// a workflow are level 1, the ones used by those (if composite) level 2 and so on.
const MaxDepth = 5

// Runtime describes the runtime of an action.
type Runtime struct {
	// Using is the `runs.using` of the action definition, e.g. node16.
	Using string `json:"using"`
	// EndOfLife is whether the runtime reached end of life.
	EndOfLife bool `json:"end_of_life"`
	// EndOfLifeDate is the date (YYYY-MM-DD) the runtime reached end of life, empty if unknown.
	EndOfLifeDate string `json:"end_of_life_date,omitempty"`
}

// Finding is an action declaring an end of life runtime.
type Finding struct {
	// File is the workflow where the chain starts.
	File string `json:"file"`
	// Line is the line in File of the `uses` that leads to Action: the action itself if the
	// workflow uses it directly, otherwise the first action of Chain.
	Line int `json:"line"`
	// Action is the action as referenced in its parent, e.g. actions/checkout@v3.
	Action string `json:"action"`
	// Runtime is the end of life runtime of Action.
	Runtime Runtime `json:"runtime"`
	// ActionSuggestedVersion is the version in the `# <version>` comment of the `uses` at Line
	// (Action itself or the first of Chain), when it is declared as <action>@<commit_sha> # <version>.
	ActionSuggestedVersion string `json:"action_suggested_version,omitempty"`
	// Chain is the composite actions leading to Action, outermost first. Empty if the
	// workflow uses Action directly.
	Chain []string `json:"chain,omitempty"`
}

// Skipped is something that could not be checked, so it is neither flagged nor cleared.
type Skipped struct {
	File string `json:"file"`
	// Line is the line in File of the `uses` leading to Action, 0 if the whole File was skipped.
	Line   int      `json:"line,omitempty"`
	Action string   `json:"action,omitempty"`
	Chain  []string `json:"chain,omitempty"`
	Reason string   `json:"reason"`
}

func (s Skipped) String() string {
	if s.Action == "" {
		return fmt.Sprintf("%s: skipped: %s", s.File, s.Reason)
	}

	return fmt.Sprintf("%s:%d: %s skipped: %s", s.File, s.Line, s.Action, s.Reason)
}

// Result is the outcome of checking a repository.
type Result struct {
	// Findings are the actions declaring an end of life runtime.
	Findings []Finding
	// Skipped are the workflows and actions that could not be checked.
	Skipped []Skipped
}

func (f Finding) String() string {
	via := ""
	if len(f.Chain) > 0 {
		via = " via " + strings.Join(f.Chain, " > ")
	}

	return fmt.Sprintf("%s:%d: %s uses the end of life runtime %s%s", f.File, f.Line, f.Action, f.Runtime.Using, via)
}

// Options are the options of CheckRepository and CheckOwner.
type Options struct {
	// LogHandler is the handler used for logging. Defaults to the default slog handler.
	LogHandler slog.Handler

	// Workers is the number of repositories checked concurrently by CheckOwner. Defaults to
	// the iterator default when 0.
	Workers int

	// OnRepositoryChecked is called by CheckOwner with the result of each repository it
	// checked. It can be called concurrently.
	OnRepositoryChecked func(ctx context.Context, repo string, result Result)

	// OnRepositoryErr is called by CheckOwner when checking a repository fails. Returning nil
	// continues with the next repository. Defaults to returning the error. It can be called
	// concurrently.
	OnRepositoryErr func(ctx context.Context, repo string, err error) error
}

var fullSHARe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// cloningSubset are the paths needed to check a repository. Local composite actions are
// followed too, but only the ones under .github/actions are cloned.
var cloningSubset = []string{".github/workflows", ".github/actions"}

// CheckRepository finds the actions used by the workflows of the GitHub repository (owner/name
// or URL) declaring an end of life runtime. Composite actions are followed up to MaxDepth
// levels. Actions whose runtime cannot be determined are not flagged.
func CheckRepository(ctx context.Context, repo string, opts Options) (Result, error) {
	if err := patch.CheckRequiredCommands(); err != nil {
		return Result{}, err
	}

	if opts.LogHandler == nil {
		opts.LogHandler = slog.Default().Handler()
	}

	var result Result
	err := iterator.RunForRepository(ctx, patch.NormalizeRepositoryName(repo), func(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer) error {
		var err error
		result, err = checkRepository(ctx, slog.New(opts.LogHandler), repository, xr)
		return err
	}, iterator.Options{
		UseHTTPS:      true,
		LogHandler:    opts.LogHandler,
		CloningSubset: cloningSubset,
	})

	return result, err
}

// CheckOwner does what CheckRepository does for all the repositories of a user or organization,
// reporting each one through Options.OnRepositoryChecked.
func CheckOwner(ctx context.Context, owner string, opts Options) error {
	if err := patch.CheckRequiredCommands(); err != nil {
		return err
	}

	if opts.LogHandler == nil {
		opts.LogHandler = slog.Default().Handler()
	}
	if opts.OnRepositoryChecked == nil {
		opts.OnRepositoryChecked = func(context.Context, string, Result) {}
	}
	if opts.OnRepositoryErr == nil {
		opts.OnRepositoryErr = func(_ context.Context, _ string, err error) error { return err }
	}

	logger := slog.New(opts.LogHandler)
	_, err := iterator.RunForOwner(ctx, owner, iterator.SearchOptions{
		ArchiveCondition: iterator.OmitArchived,
		SizeCondition:    iterator.NotEmpty,
		Source:           iterator.OnlyNonForks,
		Page:             iterator.AllPages,
		FilterIn:         func(r iterator.Repository) bool { return !patch.IsGHSARepository(r.Name) },
	}, func(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer) error {
		result, err := checkRepository(ctx, logger, repository, xr)
		if err != nil {
			return opts.OnRepositoryErr(ctx, repository.Name, err)
		}

		opts.OnRepositoryChecked(ctx, repository.Name, result)
		return nil
	}, iterator.Options{
		UseHTTPS:        true,
		NumberOfWorkers: opts.Workers,
		LogHandler:      opts.LogHandler,
		CloningSubset:   cloningSubset,
		// covers the failures happening before the processor runs, e.g. cloning the repository.
		OnRepositoryErr: func(ctx context.Context, repository iterator.Repository, err error) error {
			return opts.OnRepositoryErr(ctx, repository.Name, err)
		},
	})

	return err
}

func checkRepository(ctx context.Context, logger *slog.Logger, repository iterator.Repository, xr iteratorexec.Execer) (Result, error) {
	if repository.IsEmpty() {
		return Result{}, nil
	}

	return checkEOLFS(ctx, logger.With("repository", repository.Name), xr.GenerateFS())
}

// These are package-level variables so tests can inject mocks without GitHub or the Node.js schedule.
var (
	resolveCommitHash = patch.CachedResolveCommitHash
	isEOLRuntime      = patch.IsEOLRuntime
	eolDate           = patch.EOLDate
)

// resolveActionInfo is a package-level variable so tests can inject a mock without GitHub.
var resolveActionInfo = patch.ResolveActionInfo

type resolvedAction struct {
	info patch.ActionInfo
	// failure is why the action could not be read, empty if it could.
	failure string
}

type eolChecker struct {
	logger *slog.Logger
	fs     afero.Fs
	// resolved caches the definition of the actions by "action@hash", failures included, so an
	// action used many times is read once but still reported on every line using it.
	resolved map[string]resolvedAction
	result   Result
}

// frame is where a `uses` is within the chain of composite actions leading to it.
type frame struct {
	origin origin
	// chain are the composite actions leading to the `uses`, outermost first.
	chain []string
	// ancestors are the keys of the actions of chain, to detect cycles.
	ancestors []string
	depth     int
}

func checkEOLFS(ctx context.Context, logger *slog.Logger, fs afero.Fs) (Result, error) {
	files, err := workflowFiles(fs)
	if err != nil {
		return Result{}, err
	}

	c := &eolChecker{logger: logger, fs: fs, resolved: map[string]resolvedAction{}}
	for _, file := range files {
		content, err := afero.ReadFile(fs, file)
		if err != nil {
			return c.result, fmt.Errorf("reading workflow %q: %w", file, err)
		}

		var root yaml.Node
		if err := yaml.Unmarshal(content, &root); err != nil {
			logger.Warn("Could not parse the workflow, skipping it", "workflow", file, "error", err)
			c.result.Skipped = append(c.result.Skipped, Skipped{File: file, Reason: fmt.Sprintf("parsing workflow: %v", err)})
			continue
		}

		for _, use := range usesOf(&root) {
			if err := c.check(ctx, frame{origin: origin{file, use.line, use.version}, depth: 1}, use.value); err != nil {
				return c.result, err
			}
		}
	}

	return c.result, nil
}

type usesRef struct {
	value   string
	line    int
	version string
}

// origin is where a chain starts: the line of a `uses` in a workflow.
type origin struct {
	file    string
	line    int
	version string
}

// commentVersion returns the version of a `# <version>` comment (e.g. "# v3.7.0" or
// "# v3.7.0, TODO: ...") when uses is pinned to a commit, otherwise an empty string.
func commentVersion(uses, comment string) string {
	_, ref, _ := strings.Cut(uses, "@")
	if !fullSHARe.MatchString(ref) {
		return ""
	}

	fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(comment), "#"))
	if len(fields) == 0 {
		return ""
	}

	return strings.TrimRight(fields[0], ",")
}

// workflowFiles returns the workflow files of the FS.
func workflowFiles(fs afero.Fs) ([]string, error) {
	dir := path.Join(".github", "workflows")
	entries, err := afero.ReadDir(fs, dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".yml") || strings.HasSuffix(e.Name(), ".yaml")) {
			files = append(files, path.Join(dir, e.Name()))
		}
	}

	return files, nil
}

// usesOf returns the non empty `uses` values of a YAML document, in document order.
func usesOf(n *yaml.Node) []usesRef {
	var refs []usesRef
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				if k.Value == "uses" && v.Kind == yaml.ScalarNode {
					if u := strings.TrimSpace(v.Value); u != "" {
						refs = append(refs, usesRef{u, v.Line, commentVersion(u, v.LineComment)})
					}
					continue
				}
				walk(v)
			}
			return
		}

		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)

	return refs
}

func (c *eolChecker) skip(f frame, uses, reason string) {
	c.logger.Warn("Skipping action", "uses", uses, "reason", reason)
	c.result.Skipped = append(c.result.Skipped, Skipped{File: f.origin.file, Line: f.origin.line, Action: uses, Chain: f.chain, Reason: reason})
}

func (c *eolChecker) check(ctx context.Context, f frame, uses string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	// Docker image actions have no runtime to check.
	if strings.HasPrefix(uses, "docker://") {
		return nil
	}

	if strings.HasPrefix(uses, "./") {
		return c.checkLocal(ctx, f, uses)
	}

	pkg, version, _ := strings.Cut(uses, "@")
	// Reusable workflows are not actions, they have no runtime.
	if strings.Contains(pkg, "/.github/workflows/") {
		return nil
	}

	hash := version
	if !fullSHARe.MatchString(version) {
		var err error
		if hash, _, err = resolveCommitHash(ctx, pkg, version); err != nil {
			c.skip(f, uses, fmt.Sprintf("resolving the version: %v", err))
			return nil
		}
	}

	key := pkg + "@" + hash
	if slices.Contains(f.ancestors, key) {
		return nil
	}

	r, ok := c.resolved[key]
	if !ok {
		info, err := resolveActionInfo(ctx, pkg, hash)
		if err != nil {
			r.failure = fmt.Sprintf("reading the action definition: %v", err)
		} else {
			r.info = info
		}
		c.resolved[key] = r
	}

	if r.failure != "" {
		c.skip(f, uses, r.failure)
		return nil
	}

	if isEOLRuntime(ctx, r.info.Runtime) {
		finding := Finding{File: f.origin.file, Line: f.origin.line, ActionSuggestedVersion: f.origin.version, Chain: f.chain, Action: uses, Runtime: Runtime{Using: r.info.Runtime, EndOfLife: true}}
		if end, ok := eolDate(ctx, r.info.Runtime); ok {
			finding.Runtime.EndOfLifeDate = end.Format(time.DateOnly)
		}
		c.result.Findings = append(c.result.Findings, finding)
	}

	return c.descend(ctx, f, key, uses, r.info)
}

// checkLocal follows a local action (e.g. ./.github/actions/setup) of the repository.
func (c *eolChecker) checkLocal(ctx context.Context, f frame, uses string) error {
	dir := path.Clean(uses)
	key := "local:" + dir
	if slices.Contains(f.ancestors, key) {
		return nil
	}

	for _, name := range []string{"action.yml", "action.yaml"} {
		content, err := afero.ReadFile(c.fs, path.Join(dir, name))
		if err != nil {
			continue
		}

		info, err := patch.ParseActionInfo(content)
		if err != nil {
			c.skip(f, uses, fmt.Sprintf("parsing the local action definition: %v", err))
			return nil
		}

		return c.descend(ctx, f, key, uses, info)
	}

	c.skip(f, uses, "local action definition not found (only .github/actions is cloned)")
	return nil
}

// descend checks the actions used by a composite action.
func (c *eolChecker) descend(ctx context.Context, f frame, key, uses string, info patch.ActionInfo) error {
	if info.Runtime != "composite" || len(info.Uses) == 0 {
		return nil
	}

	if f.depth >= MaxDepth {
		c.skip(f, uses, fmt.Sprintf("not following the composite action, maximum depth of %d reached", MaxDepth))
		return nil
	}

	next := frame{
		origin:    f.origin,
		chain:     append(slices.Clone(f.chain), uses),
		ancestors: append(slices.Clone(f.ancestors), key),
		depth:     f.depth + 1,
	}
	for _, u := range info.Uses {
		if err := c.check(ctx, next, u); err != nil {
			return err
		}
	}

	return nil
}
