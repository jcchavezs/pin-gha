package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"

	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "pin-gha",
	Short: "Check and pin GitHub Actions to specific commit hashes",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		h := slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{
			Level: loglevel,
		})
		slog.SetDefault(slog.New(h))
		return nil
	},
	SilenceUsage:  false,
	SilenceErrors: true,
}

func getPRBodyFromPath(path string) (string, error) {
	var prBody string
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading PR body file: %w", err)
		}
		prBody = string(b)
	}

	return prBody, nil
}

var repositoryCmd = &cobra.Command{
	PreRunE: checkCompositeRuntimesFlag,
	Use:     "repository [<name>]",
	Short:   "Pin actions in a single GitHub repository",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		prBody, err := getPRBodyFromPath(patchFlags.prBodyPath)
		if err != nil {
			return fmt.Errorf("getting PR body: %w", err)
		}

		return patch.Repository(cmd.Context(), args[0], patch.PatchOptions{
			TargetBranch:             patchFlags.prBranch,
			PRBody:                   prBody,
			TrustedOrgs:              patchFlags.prTrustedOrgs,
			NoOwnOrgTrust:            patchFlags.noOwnOrgTrust,
			CommitMsg:                patchFlags.prCommitMsg,
			NeedsFork:                patchFlags.prFork,
			DryRun:                   patchFlags.dryRun,
			SignedOff:                patchFlags.signedOff,
			IncludeActionDefinitions: patchFlags.includeActions,
			FailOnEOLRuntime:         patchFlags.failOnEOL,
			IncludeCompositeRuntimes: patchFlags.includeCompositeRuntimes,
			OnDryRunChanges: func(ctx context.Context, repo string, d patch.DryRunDetails) {
				cmd.Printf("Dry run: repository %q would be updated (branch %q):\n%s\n", repo, d.Branch, d.Diff)
			},
			OnRepositorySkipped: func(ctx context.Context, repo string, reason patch.SkippedReason) {
				cmd.Printf("Repository %q skipped: %s\n", repo, reason.String())
			},
			OnPRCreated: func(ctx context.Context, repo string, p patch.PRDetails) {
				if p.Updated {
					cmd.Printf("PR updated for repository %q: %s\n", repo, p.URL)
					return
				}

				cmd.Printf("PR created for repository %q: %s\n", repo, p.URL)
			},
		})
	},
}

var ownerCmd = &cobra.Command{
	PreRunE: checkCompositeRuntimesFlag,
	Use:     "owner <name>",
	Short:   "Pin actions across all repositories of a GitHub user or organization",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		prBody, err := getPRBodyFromPath(patchFlags.prBodyPath)
		if err != nil {
			return fmt.Errorf("getting PR body: %w", err)
		}

		return patch.Owner(cmd.Context(), args[0], patch.PatchOptions{
			TargetBranch:             patchFlags.prBranch,
			PRBody:                   prBody,
			TrustedOrgs:              patchFlags.prTrustedOrgs,
			NoOwnOrgTrust:            patchFlags.noOwnOrgTrust,
			CommitMsg:                patchFlags.prCommitMsg,
			NeedsFork:                patchFlags.prFork,
			DryRun:                   patchFlags.dryRun,
			SignedOff:                patchFlags.signedOff,
			IncludeActionDefinitions: patchFlags.includeActions,
			FailOnEOLRuntime:         patchFlags.failOnEOL,
			IncludeCompositeRuntimes: patchFlags.includeCompositeRuntimes,
			Workers:                  patchFlags.workers,
			IncludeGHSAForks:         patchFlags.includeGHSAForks,
			OnDryRunChanges: func(ctx context.Context, repo string, d patch.DryRunDetails) {
				cmd.Printf("Dry run: repository %q would be updated (branch %q):\n%s\n", repo, d.Branch, d.Diff)
			},
			OnRepositoryErr: func(ctx context.Context, repo string, err error) error {
				if stderr, found := iteratorexec.StderrNotEmpty(iteratorexec.GetStderr(err)); found {
					cmd.PrintErr(stderr)
				}

				cmd.Printf("Error processing repository %q: %v\n", repo, err)
				return nil
			},
			OnRepositorySkipped: func(ctx context.Context, repo string, reason patch.SkippedReason) {
				cmd.Printf("Repository %q skipped: %s\n", repo, reason.String())
			},
			OnPRCreated: func(ctx context.Context, repo string, p patch.PRDetails) {
				if p.Updated {
					cmd.Printf("PR updated for repository %q: %s\n", repo, p.URL)
					return
				}

				cmd.Printf("PR created for repository %q: %s\n", repo, p.URL)
			},
		})
	},
}

var actionCmd = &cobra.Command{
	Use:   "action <name> <version>",
	Short: "Resolve the commit hash for a specific GitHub Action version",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		hash, resolvedVersion, err := patch.ResolveCommitHashForAction(cmd.Context(), args[0], args[1])
		if err != nil {
			return err
		}

		cmd.Printf("Requested version: %s\nResolved version: %s\nResolved SHA: %s\n", args[1], resolvedVersion, hash)

		runtime, err := patch.ResolveRuntimeForAction(cmd.Context(), args[0], hash)
		switch {
		case err != nil:
			cmd.PrintErrf("Could not determine the runtime: %v\n", err)
		case runtime == "":
			cmd.Println("Runtime: unknown")
		default:
			cmd.Printf("Runtime: %s%s\n", runtime, eolSuffix(cmd.Context(), runtime))
		}
		return nil
	},
}

var localRepositoryCmd = &cobra.Command{
	PreRunE: checkCompositeRuntimesFlag,
	Use:     "local-repository [<name>|<path>]",
	Short:   "Pin actions in a local repository",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		var changed []string
		err := patch.LocalRepository(cmd.Context(), args[0], patch.LocalPatchOptions{
			IncludeActionDefinitions: patchFlags.includeActions,
			FailOnEOLRuntime:         patchFlags.failOnEOL,
			IncludeCompositeRuntimes: patchFlags.includeCompositeRuntimes,
			OnFileChanged: func(_ context.Context, file string) {
				changed = append(changed, file)
				cmd.Printf("Pinned actions in %s\n", file)
			},
		})
		if err != nil {
			return err
		}

		if patchFlags.exitCode && len(changed) > 0 {
			return &changesError{files: changed}
		}

		return nil
	},
}

// exitCodeChanges is the exit code used by --exit-code when workflow files were
// changed. Errors exit with 1 so callers can tell the two apart.
const exitCodeChanges = 2

// changesError reports that workflow files were changed and --exit-code was set.
type changesError struct {
	files []string
}

func (e *changesError) Error() string {
	return fmt.Sprintf("%d workflow file(s) changed", len(e.files))
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		var cerr *changesError
		if errors.As(err, &cerr) {
			rootCmd.PrintErrf("%v\n", cerr)
			os.Exit(exitCodeChanges)
		}

		if stderr, found := iteratorexec.StderrNotEmpty(iteratorexec.GetStderr(err)); found {
			rootCmd.PrintErr(stderr)
		}

		rootCmd.PrintErrf("Failed to execute command: %v\n", err)
		os.Exit(1)
	}
}

// eolSuffix describes the end of life of a runtime, e.g. " (end of life since 2023-09-11)" or
// " (end of life on 2028-04-30)". It is empty if the end of life date is unknown.
func eolSuffix(ctx context.Context, runtime string) string {
	end, ok := patch.EOLDate(ctx, runtime)
	if !ok {
		return ""
	}

	if patch.IsEOLRuntime(ctx, runtime) {
		return fmt.Sprintf(" (end of life since %s)", end.Format(time.DateOnly))
	}

	return fmt.Sprintf(" (end of life on %s)", end.Format(time.DateOnly))
}
