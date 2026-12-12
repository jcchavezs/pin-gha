package patch

import (
	"context"
	"errors"
	"log/slog"
)

const defaultTagetBranch = "pin-gha"

const defaultCommitMsg = "chore(sec|gha): uses pinned versions of github actions"

// PRDetails describes the pull request of a repository.
type PRDetails struct {
	URL string
	// Updated is true when the pull request already existed and it was updated instead of created.
	Updated bool
}

// DryRunDetails describes the changes that would have been pushed in a dry run.
type DryRunDetails struct {
	// Branch is the branch that would have been pushed.
	Branch string
	// Diff is the staged diff of the workflow files.
	Diff string
	// Files are the workflow files that would have changed.
	Files []string
}

type SkippedReason int

const (
	SkippedReasonUnknown SkippedReason = iota
	SkippedReasonEmptyRepository
	SkippedReasonAlreadyPinned
	SkippedReasonNoWorkflows
	SkippedReasonUnchangedPR
)

func (r SkippedReason) String() string {
	switch r {
	case SkippedReasonEmptyRepository:
		return "empty repository"
	case SkippedReasonAlreadyPinned:
		return "already pinned actions"
	case SkippedReasonNoWorkflows:
		return "no workflows found"
	case SkippedReasonUnchangedPR:
		return "an open PR already has these changes"
	default:
		return "unknown reason"
	}
}

// ErrCompositeRuntimesWithoutFailOnEOL is returned when IncludeCompositeRuntimes is set without FailOnEOLRuntime.
var ErrCompositeRuntimesWithoutFailOnEOL = errors.New("`--include-composite-runtimes` requires `--fail-on-eol-runtime`")

func (o PatchOptions) validate() error {
	if o.IncludeCompositeRuntimes && !o.FailOnEOLRuntime {
		return ErrCompositeRuntimesWithoutFailOnEOL
	}

	return nil
}

func (lo LocalPatchOptions) validate() error {
	if lo.IncludeCompositeRuntimes && !lo.FailOnEOLRuntime {
		return ErrCompositeRuntimesWithoutFailOnEOL
	}

	return nil
}

// PatchOptions controls the behaviour of the patching process.
type PatchOptions struct {
	// TargetBranch is the branch name used when creating/updating PRs.
	// Defaults to "pin-actions" when empty.
	TargetBranch string
	// PRBody is the content of the PR body.
	PRBody string
	// PRAsDraft indicates whether the created PR should be a draft.
	PRAsDraft bool
	// DryRun runs the pinning logic on the clone but skips fork, push and PR creation.
	DryRun bool
	// SignedOff adds a Signed-off-by trailer (git commit -s), needed by repositories requiring DCO.
	SignedOff bool
	// NeedsFork indicates whether to fork the repository when creating the PR.
	NeedsFork bool
	// TrustedOrgs is the list of GitHub organisations whose actions are left
	// untouched.
	TrustedOrgs []string
	// NoOwnOrgTrust disables trusting the organisation owning the repository. By
	// default the actions of that organisation using a branch (e.g. main,
	// release/v1) are left untouched while the ones using a tag are pinned.
	NoOwnOrgTrust bool
	// IncludeActionDefinitions also pins the actions used in action definition
	// files (action.yml/action.yaml in the repository root and in
	// .github/actions/*). Disabled by default.
	IncludeActionDefinitions bool
	// IncludeGHSAForks also processes the temporary repositories GitHub creates for
	// security advisories (<repo>-ghsa-xxxx-xxxx-xxxx) when running Owner. Disabled by default.
	IncludeGHSAForks bool
	// FailOnEOLRuntime fails when a pinned action declares an end of life runtime (e.g. node16)
	// instead of adding a TODO comment next to it.
	FailOnEOLRuntime bool
	// IncludeCompositeRuntimes also checks the runtimes of the actions used by composite actions
	// (recursively) when failing on end of life runtimes. It requires FailOnEOLRuntime.
	IncludeCompositeRuntimes bool
	// Workers is the number of repositories processed concurrently by Owner. Defaults to 10 when 0.
	// Lower it if GitHub resets the connections.
	Workers int
	// CommitMsg is the commit message used when committing the pinned actions.
	// Defaults to "chore(security): uses pinned versions of actions" when empty.
	CommitMsg string
	// LogHandler is a function that retrieves a slog.Handler from the context.
	LogHandler slog.Handler

	// OnRepositoryErr is a callback that will be called when an error occurs while processing a repository.
	// The error returned by this callback will be considered the final error for that repository, and it will be returned by the patching functions.
	// It also receives the errors happening before the repository is processed, e.g. cloning it. Returning nil skips the repository.
	// If this callback is not set, any error will be returned as-is.
	OnRepositoryErr func(context.Context, string, error) error

	// OnRepositorySkipped is a callback that will be called when a repository is skipped, with the reason for skipping.
	OnRepositorySkipped func(context.Context, string, SkippedReason)

	// OnPRCreated is a callback that will be called when a PR is created or, if it already
	// existed, updated (see PRDetails.Updated).
	OnPRCreated func(context.Context, string, PRDetails)

	// OnDryRunChanges is called, only in dry-run mode, for each repository that would have been changed.
	OnDryRunChanges func(context.Context, string, DryRunDetails)
}

const defaultPRBody = `This pull request updates the GitHub Actions workflow files to use pinned commit SHAs for all third-party actions, improving security and reproducibility.`

func (o PatchOptions) withDefaults() PatchOptions {
	if o.TargetBranch == "" {
		o.TargetBranch = defaultTagetBranch
	}
	if o.CommitMsg == "" {
		o.CommitMsg = defaultCommitMsg
	}

	if o.PRBody == "" {
		o.PRBody = defaultPRBody
	}

	if o.LogHandler == nil {
		o.LogHandler = slog.Default().Handler()
	}

	if o.OnRepositoryErr == nil {
		o.OnRepositoryErr = func(_ context.Context, _ string, err error) error { return err }
	}

	if o.OnRepositorySkipped == nil {
		o.OnRepositorySkipped = func(context.Context, string, SkippedReason) {}
	}

	if o.OnPRCreated == nil {
		o.OnPRCreated = func(context.Context, string, PRDetails) {}
	}

	if o.OnDryRunChanges == nil {
		o.OnDryRunChanges = func(context.Context, string, DryRunDetails) {}
	}

	return o
}

type LocalPatchOptions struct {
	// TrustedOrgs is the list of GitHub organisations whose actions are left
	// untouched.
	TrustedOrgs []string

	// IncludeActionDefinitions also pins the actions used in action definition
	// files (action.yml/action.yaml in the repository root and in
	// .github/actions/*). Disabled by default.
	IncludeActionDefinitions bool

	// FailOnEOLRuntime fails when a pinned action declares an end of life runtime (e.g. node16)
	// instead of adding a TODO comment next to it.
	FailOnEOLRuntime bool

	// IncludeCompositeRuntimes also checks the runtimes of the actions used by composite actions
	// (recursively) when failing on end of life runtimes. It requires FailOnEOLRuntime.
	IncludeCompositeRuntimes bool

	// LogHandler is a function that retrieves a slog.Handler from the context.
	LogHandler slog.Handler

	// OnFileChanged is called with the path (relative to the repository root)
	// of each workflow file that was modified.
	OnFileChanged func(context.Context, string)
}

func (lo LocalPatchOptions) withDefaults() LocalPatchOptions {
	if lo.LogHandler == nil {
		lo.LogHandler = slog.Default().Handler()
	}

	if lo.OnFileChanged == nil {
		lo.OnFileChanged = func(context.Context, string) {}
	}

	return lo
}
