package patch

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"time"

	iterator "github.com/jcchavezs/gh-iterator"
	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/gh-iterator/github"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v3"
)

type workflow struct {
	Name string `yaml:"name"`
	Jobs map[string]struct {
		Name string `yaml:"name"`
		// Uses is only present in jobs calling a reusable workflow.
		Uses  string `yaml:"uses"`
		Steps []struct {
			Name string `yaml:"name"`
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
	// Runs is only present in action definitions (action.yml/action.yaml).
	Runs struct {
		Steps []struct {
			Name string `yaml:"name"`
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	} `yaml:"runs"`
}

// requiredCommands are the external commands needed to patch remote repositories.
var requiredCommands = []string{"git", "gh"}

// checkRequiredCommands returns an error if any of the required commands is not in PATH.
func checkRequiredCommands() error {
	for _, c := range requiredCommands {
		if err := checkCommandExist(c); err != nil {
			return err
		}
	}
	return nil
}

func checkCommandExist(name string) error {
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("failed to find '%s' command, please install it and try again: %w", name, err)
	}
	return nil
}

// ghsaRepositoryRe matches the temporary private repositories GitHub creates for
// security advisories, named <repo>-ghsa-xxxx-xxxx-xxxx.
var ghsaRepositoryRe = regexp.MustCompile(`-ghsa-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4}$`)

func isGHSARepository(name string) bool {
	return ghsaRepositoryRe.MatchString(name)
}

// repositoryFilter decides which repositories of an owner are processed.
func repositoryFilter(opts PatchOptions, logger *slog.Logger) func(iterator.Repository) bool {
	return func(r iterator.Repository) bool {
		if !opts.IncludeGHSAForks && isGHSARepository(r.Name) {
			logger.Debug("skipping temporary advisory repository", "repository", r.Name)
			return false
		}

		return true
	}
}

// Owner processes all repositories of the given owner (user or organization).
func Owner(ctx context.Context, owner string, opts PatchOptions) error {
	if err := checkRequiredCommands(); err != nil {
		return err
	}

	opts = opts.withDefaults()

	_, err := iterator.RunForOwner(ctx, owner, iterator.SearchOptions{
		ArchiveCondition: iterator.OmitArchived,
		SizeCondition:    iterator.NotEmpty,
		Source:           iterator.OnlyNonForks,
		Page:             iterator.AllPages,
		FilterIn:         repositoryFilter(opts, slog.New(opts.LogHandler)),
	}, func(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer) error {
		if err := patchRepository(ctx, slog.New(opts.LogHandler), repository, xr, opts); err != nil {
			if err := opts.OnRepositoryErr(ctx, repository.Name, err); err != nil {
				return handledError{err}
			}
		}

		return nil
	}, iterator.Options{
		UseHTTPS:        true,
		NumberOfWorkers: opts.Workers,
		LogHandler:      opts.LogHandler,
		CloningSubset:   cloningSubset(opts),
		// covers the failures happening before the processor runs, e.g. cloning the repository.
		OnRepositoryErr: func(ctx context.Context, repository iterator.Repository, err error) error {
			if errors.As(err, &handledError{}) {
				return err
			}

			return opts.OnRepositoryErr(ctx, repository.Name, err)
		},
	})

	return err
}

// handledError marks an error that already went through PatchOptions.OnRepositoryErr so it
// is not passed to it a second time by the iterator.
type handledError struct{ err error }

func (e handledError) Error() string { return e.err.Error() }
func (e handledError) Unwrap() error { return e.err }

// Repository processes a single repository.
func Repository(ctx context.Context, repo string, opts PatchOptions) error {
	if err := checkRequiredCommands(); err != nil {
		return err
	}

	opts = opts.withDefaults()

	return iterator.RunForRepository(ctx, normalizeRepositoryName(repo), func(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer) error {
		if err := patchRepository(ctx, slog.New(opts.LogHandler), repository, xr, opts); err != nil {
			return opts.OnRepositoryErr(ctx, repository.Name, err)
		}

		return nil
	}, iterator.Options{
		UseHTTPS:      true,
		LogHandler:    opts.LogHandler,
		CloningSubset: cloningSubset(opts),
	})
}

// cloningSubset returns the paths that need to be cloned to patch a repository.
func cloningSubset(opts PatchOptions) []string {
	subset := []string{".github/workflows"}
	if opts.IncludeActionDefinitions {
		subset = append(subset, ".github/actions", "action.yml", "action.yaml")
	}
	return subset
}

func normalizeRepositoryName(repo string) string {
	return strings.TrimPrefix(repo, "https://github.com/")
}

// LocalRepository processes a local repository at the given path. This is used for testing and can also be used by users who want to apply the patch to a local repository without creating a PR.
func LocalRepository(ctx context.Context, repoPath string, opts LocalPatchOptions) error {
	opts = opts.withDefaults()
	changed, err := patchFS(ctx, slog.New(opts.LogHandler), afero.NewBasePathFs(afero.NewOsFs(), repoPath), newTrustPolicy(opts.TrustedOrgs, ""), opts.IncludeActionDefinitions, opts.FailOnEOLRuntime)
	for _, f := range changed {
		opts.OnFileChanged(ctx, f)
	}
	return err
}

// patchLocalRepositoryFS applies the patch to the workflow files of the given
// FS and returns the paths of the files whose content changed. This is used for
// testing.
func patchLocalRepositoryFS(ctx context.Context, logger *slog.Logger, fs afero.Fs, trustedOrgs []string) ([]string, error) {
	return patchFS(ctx, logger, fs, newTrustPolicy(trustedOrgs, ""), false, false)
}

// actionDefinitionPaths returns the action definition files (action.yml and
// action.yaml) in the root of the repository and in .github/actions/*.
func actionDefinitionPaths(fs afero.Fs) []string {
	dirs := []string{"."}
	if entries, err := afero.ReadDir(fs, path.Join(".github", "actions")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, path.Join(".github", "actions", e.Name()))
			}
		}
	}

	var paths []string
	for _, dir := range dirs {
		for _, name := range []string{"action.yml", "action.yaml"} {
			p := path.Join(dir, name)
			if ok, _ := afero.Exists(fs, p); ok {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// pinnableFiles returns the workflow files and, if includeActions is set, the action
// definition files of the FS.
func pinnableFiles(fs afero.Fs, includeActions bool) ([]string, error) {
	var filePaths []string
	files, err := afero.ReadDir(fs, path.Join(".github", "workflows"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	for _, file := range files {
		if file.IsDir() {
			continue
		}

		if !strings.HasSuffix(file.Name(), ".yml") && !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}

		filePaths = append(filePaths, path.Join(".github", "workflows", file.Name()))
	}

	if includeActions {
		filePaths = append(filePaths, actionDefinitionPaths(fs)...)
	}

	return filePaths, nil
}

// patchFS pins the actions used in the workflow files and, if includeActions is
// set, in the action definition files too. Actions declaring an end of life runtime
// get a TODO comment, or make it fail if failOnEOLRuntime is set.
func patchFS(ctx context.Context, logger *slog.Logger, fs afero.Fs, policy trustPolicy, includeActions, failOnEOLRuntime bool) ([]string, error) {
	var changed []string
	// branchRefs caches whether a "action@ref" of the own organisation is a branch.
	branchRefs := map[string]bool{}
	today := time.Now().Format("2006-01-02")
	filePaths, err := pinnableFiles(fs, includeActions)
	if err != nil {
		return nil, err
	}

	if len(filePaths) == 0 {
		logger.Debug("No files found")
	}

	for _, workflowPath := range filePaths {
		original, err := afero.ReadFile(fs, workflowPath)
		if err != nil {
			return changed, err
		}
		wfb := original

		wfLogger := logger.With("workflow", workflowPath)
		wf := workflow{}
		if err := yaml.Unmarshal(wfb, &wf); err != nil {
			return changed, fmt.Errorf("unmarshalling workflow %q: %v", workflowPath, err)
		}

		var allUses []string
		for _, job := range wf.Jobs {
			allUses = append(allUses, job.Uses)
			for _, step := range job.Steps {
				allUses = append(allUses, step.Uses)
			}
		}
		for _, step := range wf.Runs.Steps {
			allUses = append(allUses, step.Uses)
		}

		for _, use := range allUses {
			uses := strings.TrimSpace(use)
			if uses == "" {
				continue
			}

			if policy.isTrusted(uses) {
				wfLogger.Debug("Skipping trusted action", "uses", uses)
				continue
			}

			// "$/" references an action in the same repository at the running commit so there is nothing to pin.
			if strings.HasPrefix(uses, "./") || strings.HasPrefix(uses, "$/") {
				wfLogger.Debug("Skipping local action", "uses", uses)
				//if exists, _ := afero.Exists(fs, uses); exists {
				// local action
				continue
				//}
			}

			// Docker image actions are not pinned yet: https://github.com/jcchavezs/pin-gha/issues/29
			if strings.HasPrefix(uses, "docker://") {
				wfLogger.Debug("Skipping docker action", "uses", uses)
				continue
			}

			pkg, version, _ := strings.Cut(uses, "@")

			// The own organisation is trusted as long as it tracks a branch.
			if policy.isOwnOrg(uses) && len(version) != 40 {
				key := pkg + "@" + version
				isBranch, cached := branchRefs[key]
				if !cached {
					var err error
					if isBranch, err = isBranchRef(ctx, pkg, version); err != nil {
						return changed, fmt.Errorf("checking ref of %q: %v", uses, err)
					}
					branchRefs[key] = isBranch
				}

				if isBranch {
					wfLogger.Debug("Skipping own organisation action using a branch", "uses", uses)
					continue
				}
			}

			if version == "" {
				// GitHub runs the default branch when no version is given, so we pin its latest commit.
				wfLogger.Warn("No version specified for action, pinning the latest commit of the default branch", "uses", uses)
			}

			if len(version) == 40 { // commit hash length
				// Already pinned, so there is nothing to resolve but its runtime may be end of life.
				if runtime := eolRuntimeOf(ctx, wfLogger, pkg, version); runtime != "" {
					if failOnEOLRuntime {
						return changed, &EOLRuntimeError{Action: pkg, Version: version, Runtime: runtime}
					}

					wfb = annotateEOLRuntime(wfb, uses, runtime)
				}
				continue
			}

			var newUses string
			resolvedHash, resolvedVersion, err := resolveCommitHash(ctx, pkg, version)
			switch {
			case err == nil:
				if resolvedVersion == "master" || resolvedVersion == "main" {
					newUses = fmt.Sprintf("%s@%s # %s on %s, TODO: use a release instead", pkg, resolvedHash, resolvedVersion, today)
				} else if strings.Count(resolvedVersion, ".") < 2 {
					newUses = fmt.Sprintf("%s@%s # %s on %s, TODO: use a release instead", pkg, resolvedHash, resolvedVersion, today)
				} else {
					newUses = fmt.Sprintf("%s@%s # %s", pkg, resolvedHash, resolvedVersion)
				}

				if runtime := eolRuntimeOf(ctx, wfLogger, pkg, resolvedHash); runtime != "" {
					if failOnEOLRuntime {
						return changed, &EOLRuntimeError{Action: pkg, Version: resolvedVersion, Runtime: runtime}
					}

					newUses += fmt.Sprintf(", TODO: runtime %s is end of life, use a newer version", runtime)
				}
			case errors.Is(err, errUnresolvedVersion):
				newUses = fmt.Sprintf("%s@%s # TODO: use a release instead", pkg, version)
			default:
				return changed, fmt.Errorf("getting commit hash: %w", err)
			}

			wfb = replaceUses(wfb, uses, newUses)
		}

		if bytes.Equal(original, wfb) {
			continue
		}

		if err := afero.WriteFile(fs, workflowPath, wfb, 0644); err != nil {
			return changed, err
		}
		changed = append(changed, workflowPath)
	}

	return changed, nil
}

// replaceUses replaces only the occurrences of uses that are a whole value, so
// "actions/checkout@v4" does not match inside "actions/checkout@v4.1.0" or
// "other-actions/checkout@v4".
func replaceUses(content []byte, uses, newUses string) []byte {
	re := regexp.MustCompile(`(^|[\s"'])` + regexp.QuoteMeta(uses) + `($|[\s"'])`)
	// The comment goes after the closing quote, otherwise it becomes part of the value.
	value, comment, hasComment := strings.Cut(newUses, " # ")
	return re.ReplaceAllFunc(content, func(match []byte) []byte {
		sub := re.FindSubmatch(match)
		lead, trail := sub[1], sub[2]
		if hasComment && (string(trail) == `"` || string(trail) == "'") {
			return []byte(string(lead) + value + string(trail) + " # " + comment)
		}
		return []byte(string(lead) + newUses + string(trail))
	})
}

// annotateEOLRuntime adds the end of life TODO to the comment of the lines using an already
// pinned action, creating the comment if there is none. Lines already flagged are left as is.
func annotateEOLRuntime(content []byte, uses, runtime string) []byte {
	re := regexp.MustCompile(`(?m)((?:^|[\s"'])` + regexp.QuoteMeta(uses) + `["']?)([ \t]*#[^\r\n]*)?([ \t]*\r?)$`)
	todo := fmt.Sprintf("TODO: runtime %s is end of life, use a newer version", runtime)
	return re.ReplaceAllFunc(content, func(match []byte) []byte {
		sub := re.FindSubmatch(match)
		value, comment, trail := string(sub[1]), strings.TrimRight(string(sub[2]), " \t"), string(sub[3])
		switch {
		case strings.Contains(comment, "end of life"):
			return match
		case comment == "":
			return []byte(value + " # " + todo + trail)
		default:
			return []byte(value + comment + ", " + todo + trail)
		}
	})
}

const (
	forkRemoteName = "pin-gha_fork"
	prSignature    = "\n<!-- PR created with github.com/jcchavezs/pin-gha -->"
)

// ownOrg returns the organisation owning the repository (given as owner/name),
// or an empty string if it must not be trusted.
func ownOrg(repo string, opts PatchOptions) string {
	if opts.NoOwnOrgTrust {
		return ""
	}

	owner, _, found := strings.Cut(repo, "/")
	if !found {
		return ""
	}

	return owner
}

// patchRepository is the function that will be called for each repository by the iterator.
// It applies the patch and creates a PR if there are changes.
func patchRepository(ctx context.Context, logger *slog.Logger, repository iterator.Repository, xr iteratorexec.Execer, opts PatchOptions) error {
	repo := repository.Name
	rLogger := logger.With("repository", repo)

	if repository.IsEmpty() {
		rLogger.Info("The repository is empty, skipping")
		opts.OnRepositorySkipped(ctx, repo, SkippedReasonEmptyRepository)
		return nil
	}

	fs := xr.GenerateFS()
	if files, err := pinnableFiles(fs, opts.IncludeActionDefinitions); err != nil {
		return err
	} else if len(files) == 0 {
		rLogger.Info("The repository has no workflows, skipping")
		opts.OnRepositorySkipped(ctx, repo, SkippedReasonNoWorkflows)
		return nil
	}

	if _, err := patchFS(ctx, rLogger, fs, newTrustPolicy(opts.TrustedOrgs, ownOrg(repo, opts)), opts.IncludeActionDefinitions, opts.FailOnEOLRuntime); err != nil {
		return err
	}

	hasChanges, err := github.HasChanges(ctx, xr)
	if err != nil {
		return err
	} else if !hasChanges {
		rLogger.Info("The workflows are already pinned, skipping")
		opts.OnRepositorySkipped(ctx, repo, SkippedReasonAlreadyPinned)
		return nil
	}

	if err := github.CheckoutNewBranch(ctx, xr, opts.TargetBranch); err != nil {
		return err
	}

	addPaths := []string{".github/workflows"}
	if opts.IncludeActionDefinitions {
		addPaths = cloningSubset(opts)
	}
	var changedPaths []string
	for _, addPath := range addPaths {
		// git add fails on a pathspec that does not exist, e.g. a repository without .github/actions.
		if exists, _ := afero.Exists(fs, addPath); !exists {
			continue
		}

		changedPaths = append(changedPaths, addPath)

		if err := github.AddFiles(ctx, xr, addPath); err != nil {
			return err
		}
	}

	if opts.DryRun {
		details, err := stagedChanges(ctx, xr, opts.TargetBranch)
		if err != nil {
			return err
		}

		rLogger.Info("dry-run: skipping push and PR creation", "files", details.Files)
		opts.OnDryRunChanges(ctx, repo, details)
		return nil
	}

	commitFlags := []string{"--all"}
	if opts.SignedOff {
		commitFlags = append(commitFlags, "-s")
	}
	if err := github.Commit(ctx, xr, opts.CommitMsg, commitFlags...); err != nil {
		return err
	}

	prBody := opts.PRBody + prSignature

	// a fork has its own branch, which is not the one checked here.
	status := prNeedsPush
	if !opts.NeedsFork {
		status = existingPRStatus(ctx, xr, opts.TargetBranch, changedPaths, prBody)
	}

	if status == prUpToDate {
		rLogger.Info("An open PR already has these changes, skipping", "branch", opts.TargetBranch)
		opts.OnRepositorySkipped(ctx, repo, SkippedReasonUnchangedPR)
		return nil
	}

	head := opts.TargetBranch
	if status == prBodyOutdated {
		// the branch already has the changes, only the PR body needs to be edited.
		rLogger.Info("The open PR has the same changes but a different body, updating only the PR", "branch", opts.TargetBranch)
	} else {
		if opts.NeedsFork {
			logger.Debug("Forking repository and adding remote")

			headFn, err := github.ForkAndAddRemote(ctx, xr, forkRemoteName)
			if err != nil {
				return err
			}
			head = headFn(opts.TargetBranch)

			err = github.PushToRemote(ctx, xr, forkRemoteName, opts.TargetBranch, github.PushForce)
			if err != nil {
				return err
			}
		} else if err := github.Push(ctx, xr, opts.TargetBranch, github.PushForce); err != nil {
			return err
		}
	}

	prURL, isNewPR, err := github.CreatePRIfNotExist(ctx, xr, github.PROptions{
		Title: opts.CommitMsg,
		Body:  prBody,
		Head:  head,
		Draft: opts.PRAsDraft,
	})
	if err != nil {
		return err
	}

	if isNewPR {
		logger.Info("PR created", "url", prURL)
	} else {
		logger.Info("PR updated", "url", prURL)
	}

	opts.OnPRCreated(ctx, repo, PRDetails{
		URL:     prURL,
		Updated: !isNewPR,
	})

	return nil
}

func stagedChanges(ctx context.Context, xr iteratorexec.Execer, branch string) (DryRunDetails, error) {
	names, err := xr.RunX(ctx, "git", "diff", "--cached", "--name-only")
	if err != nil {
		return DryRunDetails{}, fmt.Errorf("listing staged files: %w", err)
	}

	diff, err := xr.RunX(ctx, "git", "diff", "--cached")
	if err != nil {
		return DryRunDetails{}, fmt.Errorf("getting staged diff: %w", err)
	}

	return DryRunDetails{
		Branch: branch,
		Diff:   diff,
		Files:  strings.Fields(names),
	}, nil
}

var errUnresolvedVersion = errors.New("unresolved version")

// resolveCommitHash is a package-level variable so tests can inject a mock
// without running real git commands.
var resolveCommitHash = cachedResolveCommitHash

// actionRepository returns the organization/repository of an action. If the
// action is not in the root of the repository the action name includes the
// path, which is not needed.
func actionRepository(action string) string {
	if strings.Count(action, "/") > 1 {
		pieces := strings.SplitN(action, "/", 3)
		return strings.Join(pieces[0:2], "/")
	}

	return action
}

// ResolveCommitHashForAction resolves the commit hash for a specific GitHub Action version.
// Return values are:
// - the commit hash
// - the resolved version (which may be different from the input version if it was a tag or branch)
// - an error if the version could not be resolved.
func ResolveCommitHashForAction(ctx context.Context, action, version string) (string, string, error) {
	actionRepo := actionRepository(action)

	var (
		hash            string
		resolvedVersion string
		err             error
	)
	err = retryOnRateLimit(ctx, func() error {
		return iterator.RunForRepository(ctx, actionRepo, func(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer) error {
			hash, resolvedVersion, err = resolveCommitHashInRepository(ctx, repository, xr, version)
			return err
		}, iterator.Options{
			UseHTTPS:      true,
			CloningSubset: []string{"README.md"},
			LogHandler:    slog.Default().Handler(),
		})
	})

	return hash, resolvedVersion, err
}

// resolveCommitHashInRepository resolves the version in the given repository, failing
// with errUnresolvedVersion if the repository is empty.
func resolveCommitHashInRepository(ctx context.Context, repository iterator.Repository, xr iteratorexec.Execer, version string) (string, string, error) {
	if repository.IsEmpty() {
		return "", "", errUnresolvedVersion
	}

	return resolveCommitHashForVersion(ctx, xr, version)
}

// resolveCommitHashForVersion contains the core git logic for resolving a version to a commit
// hash, given an already-cloned repository. Extracted so it can be tested without
// network access.
func resolveCommitHashForVersion(ctx context.Context, xr iteratorexec.Execer, version string) (string, string, error) {
	if _, err := xr.RunX(ctx, "git", "fetch", "--tags", "--no-recurse-submodules"); err != nil {
		return "", "", fmt.Errorf("fetching tags: %w", err)
	}

	// Without a version GitHub runs the default branch, so we resolve its latest commit.
	if version == "" {
		hash, _, err := getLastReachableCommit(ctx, xr, "HEAD")
		if err != nil {
			return "", "", err
		}

		branch, err := xr.RunX(ctx, "git", "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return "", "", fmt.Errorf("getting default branch: %w", err)
		}

		return hash, strings.TrimSpace(branch), nil
	}

	// If the version looks like a full semver (i.e. has three dot-separated parts), we try directly
	if strings.Count(version, ".") == 2 {
		// First try to resolve the version as a branch or tag name. This covers the common cases of "master", "main", "v1", "v1.2", etc.
		hash, resolvedVersion, err := getLastReachableCommit(ctx, xr, version)
		if errors.Is(err, errUnresolvedVersion) {
			return getRemoteBranchCommit(ctx, xr, version)
		}

		return hash, resolvedVersion, err
	}

	// Floating refs such as "v4" or "v1.2" usually exist as a tag or a branch, in which case we
	// keep the commit they point to today instead of guessing which release tag is the latest.
	for _, ref := range []string{"refs/tags/" + version, version} {
		hash, _, err := getLastReachableCommit(ctx, xr, ref)
		if errors.Is(err, errUnresolvedVersion) {
			continue
		} else if err != nil {
			return "", "", err
		}

		resolvedVersion, err := releaseTagAt(ctx, xr, hash, version)
		return hash, resolvedVersion, err
	}

	// The clone only has the default branch, so any other branch (e.g. "release/v1") has to be
	// looked up in the remote.
	hash, resolvedVersion, err := getRemoteBranchCommit(ctx, xr, version)
	if err == nil {
		return hash, resolvedVersion, nil
	} else if !errors.Is(err, errUnresolvedVersion) {
		return "", "", err
	}

	// Otherwise, we look for the highest release tag that starts with the version, e.g. "v1.2.0",
	// "v1.3.0" for "v1".
	tag, err := latestReleaseTag(ctx, xr, "", version)
	if err != nil {
		return "", "", err
	} else if tag == "" {
		return "", "", errUnresolvedVersion
	}

	hash, _, err = getLastReachableCommit(ctx, xr, "refs/tags/"+tag)
	return hash, tag, err
}

// getRemoteBranchCommit resolves the given branch name against the remote, as the clone only
// has the default branch, and returns its latest commit hash. It returns errUnresolvedVersion
// if the remote has no such branch.
func getRemoteBranchCommit(ctx context.Context, xr iteratorexec.Execer, branch string) (string, string, error) {
	res, err := xr.Run(ctx, "git", "ls-remote", "--heads", "origin", "refs/heads/"+branch)
	if err != nil {
		return "", "", fmt.Errorf("listing remote branches: %w", err)
	}

	if res.ExitCode == 0 {
		if fields := strings.Fields(res.Stdout); len(fields) >= 2 && fields[1] == "refs/heads/"+branch {
			return fields[0], branch, nil
		}
	}

	return "", "", errUnresolvedVersion
}

// releaseTagRe matches the release tags we pin to, that is full semver tags without pre-release
// or build metadata.
var releaseTagRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// releaseTagAt returns the highest release tag under the version prefix pointing at the commit,
// or the version itself if the commit has none.
func releaseTagAt(ctx context.Context, xr iteratorexec.Execer, hash, version string) (string, error) {
	tag, err := latestReleaseTag(ctx, xr, hash, version)
	if err != nil {
		return "", err
	} else if tag == "" {
		return version, nil
	}

	return tag, nil
}

// latestReleaseTag returns the highest release tag under the version prefix (e.g. "v1.*" for
// "v1"), optionally limited to the tags pointing at the commit. It returns an empty string if
// there is none.
func latestReleaseTag(ctx context.Context, xr iteratorexec.Execer, hash, version string) (string, error) {
	// The dot anchors the prefix so "v1" does not match "v10.0.0" or "v1-beta".
	args := []string{"tag", "--list", "--sort=-version:refname", version + ".*"}
	if hash != "" {
		args = append(args, "--points-at", hash)
	}

	res, err := xr.Run(ctx, "git", args...)
	if err != nil {
		return "", fmt.Errorf("listing tags: %w", err)
	} else if res.ExitCode != 0 {
		return "", nil
	}

	tags := strings.Fields(res.Stdout)
	xr.Log(ctx, slog.LevelDebug, "Found candidate versions", "versions", tags)
	for _, tag := range tags {
		if releaseTagRe.MatchString(tag) {
			return tag, nil
		}
	}

	return "", nil
}

// getLastReachableCommit tries to resolve the given version as a branch or tag name and returns the corresponding commit hash.
func getLastReachableCommit(ctx context.Context, xr iteratorexec.Execer, version string) (string, string, error) {
	res, err := xr.Run(ctx, "git", "rev-list", "-n", "1", version)
	if err != nil {
		return "", "", fmt.Errorf("getting commit for tag: %w", err)
	}

	if res.ExitCode == 0 {
		return strings.TrimSpace(res.Stdout), version, nil
	}

	return "", "", errUnresolvedVersion
}
