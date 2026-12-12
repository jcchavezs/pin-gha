package main

import (
	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/cobra"
	"github.com/thediveo/enumflag/v2"
)

var patchFlags struct {
	prBranch                 string
	prTitle                  string
	prBodyPath               string
	prCommitMsg              string
	prTrustedOrgs            []string
	prFork                   bool
	noOwnOrgTrust            bool
	dryRun                   bool
	signedOff                bool
	exitCode                 bool
	includeActions           bool
	failOnEOL                bool
	includeCompositeRuntimes bool
	workers                  int
	includeGHSAForks         bool
}

func init() {
	rootCmd.PersistentFlags().Var(
		enumflag.New(&loglevel, "string", LevelIds, enumflag.EnumCaseInsensitive),
		"log-level",
		"Sets the log level",
	)

	const failOnEOLUsage = "Fail when an action declares an end of life runtime (e.g. node16) instead of adding a TODO comment"
	for _, c := range []*cobra.Command{localRepositoryCmd, repositoryCmd, ownerCmd} {
		c.Flags().BoolVar(&patchFlags.failOnEOL, "fail-on-eol-runtime", false, failOnEOLUsage)
		c.Flags().BoolVar(&patchFlags.includeCompositeRuntimes, "include-composite-runtimes", false, "Also check the runtimes of the actions used by composite actions, requires --fail-on-eol-runtime")
	}

	rootCmd.AddCommand(repositoryCmd, ownerCmd, actionCmd, localRepositoryCmd, mcpCmd)

	localRepositoryCmd.Flags().BoolVar(&patchFlags.exitCode, "exit-code", false, "Exit with code 2 if any workflow file was changed (files are still updated in place)")

	localRepositoryCmd.Flags().BoolVar(&patchFlags.includeActions, "include-actions", false, "Also pin the actions used in action definitions (action.yml/action.yaml in the root and .github/actions/*)")
	repositoryCmd.Flags().BoolVar(&patchFlags.includeActions, "include-actions", false, "Also pin the actions used in action definitions (action.yml/action.yaml in the root and .github/actions/*)")
	ownerCmd.Flags().BoolVar(&patchFlags.includeActions, "include-actions", false, "Also pin the actions used in action definitions (action.yml/action.yaml in the root and .github/actions/*)")

	repositoryCmd.Flags().StringVar(&patchFlags.prBranch, "pr-branch", "pin-gh-actions", "Branch name used when creating or updating PRs")
	repositoryCmd.Flags().StringVar(&patchFlags.prBodyPath, "pr-body-path", "", "Path to a file whose content is used as the PR body (defaults to the built-in template)")
	repositoryCmd.Flags().StringSliceVar(&patchFlags.prTrustedOrgs, "trusted-org", nil, "Comma-separated list of GitHub organisations whose actions are left untouched, whatever their ref")
	repositoryCmd.Flags().BoolVar(&patchFlags.noOwnOrgTrust, "no-own-org-trust", false, "Pin the actions of the repository's own organisation using a branch too (by default they are left untouched)")
	repositoryCmd.Flags().StringVar(&patchFlags.prCommitMsg, "pr-commit-msg", "chore(security): uses pinned versions of actions", "Commit message used when committing the pinned actions")
	repositoryCmd.Flags().BoolVar(&patchFlags.prFork, "fork", false, "Whether to fork the repository when creating the PR")
	repositoryCmd.Flags().BoolVar(&patchFlags.dryRun, "dry-run", false, "Show the changes that would be made without pushing or creating PRs")
	repositoryCmd.Flags().BoolVar(&patchFlags.signedOff, "signed-off-commit", false, "Add a Signed-off-by trailer (git commit -s), for repositories requiring DCO")

	ownerCmd.Flags().StringVar(&patchFlags.prBranch, "pr-branch", "pin-gh-actions", "Branch name used when creating or updating PRs")
	ownerCmd.Flags().StringVar(&patchFlags.prBodyPath, "pr-body-path", "", "Path to a file whose content is used as the PR body (defaults to the built-in template)")
	ownerCmd.Flags().StringSliceVar(&patchFlags.prTrustedOrgs, "trusted-org", nil, "Comma-separated list of GitHub organisations whose actions are left untouched, whatever their ref")
	ownerCmd.Flags().BoolVar(&patchFlags.noOwnOrgTrust, "no-own-org-trust", false, "Pin the actions of the repository's own organisation using a branch too (by default they are left untouched)")
	ownerCmd.Flags().StringVar(&patchFlags.prCommitMsg, "pr-commit-msg", "chore(security): uses pinned versions of actions", "Commit message used when committing the pinned actions")
	ownerCmd.Flags().BoolVar(&patchFlags.prFork, "fork", false, "Whether to fork the repository when creating the PR")
	ownerCmd.Flags().IntVar(&patchFlags.workers, "workers", 0, "Number of repositories processed concurrently (default 10), lower it if GitHub resets the connections")
	ownerCmd.Flags().BoolVar(&patchFlags.includeGHSAForks, "include-ghsa-forks", false, "Also process the temporary repositories GitHub creates for security advisories (<repo>-ghsa-xxxx-xxxx-xxxx)")
	ownerCmd.Flags().BoolVar(&patchFlags.dryRun, "dry-run", false, "Show the changes that would be made without pushing or creating PRs")
	ownerCmd.Flags().BoolVar(&patchFlags.signedOff, "signed-off-commit", false, "Add a Signed-off-by trailer (git commit -s), for repositories requiring DCO")
}

// checkCompositeRuntimesFlag rejects --include-composite-runtimes without --fail-on-eol-runtime
// before any work starts, as the runtimes are only checked when failing on end of life ones.
func checkCompositeRuntimesFlag(*cobra.Command, []string) error {
	if patchFlags.includeCompositeRuntimes && !patchFlags.failOnEOL {
		return patch.ErrCompositeRuntimesWithoutFailOnEOL
	}

	return nil
}
