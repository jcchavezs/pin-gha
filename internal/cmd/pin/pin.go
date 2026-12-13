package pin

import (
	"context"
	"fmt"
	"os"

	"github.com/jcchavezs/pin-gha/internal/cmd/changeserror"
	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/cobra"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
)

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

var Cmd = &cobra.Command{
	Use:   "pin",
	Short: "Pin GitHub Actions to specific commit hashes",
}

func init() {
	Cmd.AddCommand(repositoryCmd)
	Cmd.AddCommand(ownerCmd)
	Cmd.AddCommand(localRepositoryCmd)
}

var repositoryCmd = &cobra.Command{
	Use:   "repository <name>",
	Short: "Pin actions in a single GitHub repository",
	Args:  cobra.ExactArgs(1),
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
	Use:   "owner <name>",
	Short: "Pin actions across all repositories of a GitHub user or organization",
	Args:  cobra.ExactArgs(1),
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

var localRepositoryCmd = &cobra.Command{
	Use:   "local-repository [<name>|<path>]",
	Short: "Pin actions in a local repository",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		var changed []string
		err := patch.LocalRepository(cmd.Context(), args[0], patch.LocalPatchOptions{
			IncludeActionDefinitions: patchFlags.includeActions,
			FailOnEOLRuntime:         patchFlags.failOnEOL,
			OnFileChanged: func(_ context.Context, file string) {
				changed = append(changed, file)
				cmd.Printf("Pinned actions in %s\n", file)
			},
		})
		if err != nil {
			return err
		}

		if patchFlags.exitCode && len(changed) > 0 {
			return &changeserror.Err{Files: changed}
		}

		return nil
	},
}

// DeprecatedAliases returns hidden top-level copies of the pin subcommands, so
// invocations like `pin-gha local-repository .` keep working with a warning.
func DeprecatedAliases() []*cobra.Command {
	aliases := make([]*cobra.Command, 0, len(Cmd.Commands()))
	for _, c := range Cmd.Commands() {
		alias := &cobra.Command{
			Use:        c.Use,
			Args:       c.Args,
			RunE:       c.RunE,
			Deprecated: fmt.Sprintf("use `pin-gha pin %s` instead", c.Name()),
		}
		alias.Flags().AddFlagSet(c.Flags())
		aliases = append(aliases, alias)
	}

	return aliases
}
