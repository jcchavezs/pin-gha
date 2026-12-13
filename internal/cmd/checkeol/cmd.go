package checkeol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/jcchavezs/pin-gha/eol"
	"github.com/spf13/cobra"
	"github.com/thediveo/enumflag/v2"
)

type outputFormat int

const (
	formatText outputFormat = iota
	formatJSON
)

var outputFormatIDs = map[outputFormat][]string{
	formatText: {"text"},
	formatJSON: {"json"},
}

// repositoryReport is the JSON output of the repository subcommand.
type repositoryReport struct {
	Repository string        `json:"repository"`
	Findings   []eol.Finding `json:"findings"`
	Skipped    []eol.Skipped `json:"skipped"`
}

type repositoryError struct {
	Repository string `json:"repository"`
	Error      string `json:"error"`
}

// ownerReport is the JSON output of the owner subcommand. Only the repositories with findings
// or skipped actions are listed.
type ownerReport struct {
	Owner        string             `json:"owner"`
	Repositories []repositoryReport `json:"repositories"`
	Errors       []repositoryError  `json:"errors"`
}

// checks are the functions doing the actual checks, so tests can replace them.
type checks struct {
	repository func(ctx context.Context, repo string, opts eol.Options) (eol.Result, error)
	owner      func(ctx context.Context, owner string, opts eol.Options) error
}

// Cmd is the check-eol command.
var Cmd = newCmd(checks{repository: eol.CheckRepository, owner: eol.CheckOwner})

func newCmd(c checks) *cobra.Command {
	format := formatText
	allowSkipped := false

	cmd := &cobra.Command{
		Use:   "check-eol",
		Short: "Check the actions used by workflows for end of life runtimes",
		Long: fmt.Sprintf(`Check the actions used by the workflows of GitHub repositories for end of life runtimes (e.g. node16).
Local actions are looked up in .github/actions. Composite actions are followed up to %d levels.
The commands fail if any action declares an end of life runtime, or if an action could not be checked
(e.g. it could not be resolved or read) unless --allow-skipped is set.`, eol.MaxDepth),
	}

	cmd.PersistentFlags().Var(
		enumflag.New(&format, "string", outputFormatIDs, enumflag.EnumCaseInsensitive),
		"output-format",
		"Output format: text or json",
	)
	cmd.PersistentFlags().BoolVar(&allowSkipped, "allow-skipped", false, "Do not fail when actions could not be checked (they are still reported)")

	repositoryCmd := &cobra.Command{
		Use:   "repository <name>",
		Short: "Check the actions of a single GitHub repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true

			result, err := c.repository(cmd.Context(), args[0], eol.Options{})
			if err != nil {
				return err
			}

			report := repositoryReport{Repository: args[0], Findings: result.Findings, Skipped: result.Skipped}
			if err := printRepository(cmd.OutOrStdout(), format, report); err != nil {
				return err
			}

			return outcome(len(result.Findings), len(result.Skipped), 0, allowSkipped)
		},
	}

	var workers int
	ownerCmd := &cobra.Command{
		Use:   "owner <name>",
		Short: "Check the actions across all repositories of a GitHub user or organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true

			var (
				mu      sync.Mutex
				reports []repositoryReport
				errs    []repositoryError
			)
			err := c.owner(cmd.Context(), args[0], eol.Options{
				Workers: workers,
				OnRepositoryChecked: func(_ context.Context, repo string, result eol.Result) {
					if len(result.Findings) == 0 && len(result.Skipped) == 0 {
						return
					}

					mu.Lock()
					defer mu.Unlock()
					reports = append(reports, repositoryReport{Repository: repo, Findings: result.Findings, Skipped: result.Skipped})
				},
				OnRepositoryErr: func(_ context.Context, repo string, err error) error {
					// stdout is reserved for the report.
					cmd.PrintErrf("Error processing repository %q: %v\n", repo, err)

					mu.Lock()
					defer mu.Unlock()
					errs = append(errs, repositoryError{Repository: repo, Error: err.Error()})
					return nil
				},
			})
			if err != nil {
				return err
			}

			sort.Slice(reports, func(i, j int) bool { return reports[i].Repository < reports[j].Repository })
			sort.Slice(errs, func(i, j int) bool { return errs[i].Repository < errs[j].Repository })

			if err := printOwner(cmd.OutOrStdout(), format, ownerReport{Owner: args[0], Repositories: reports, Errors: errs}); err != nil {
				return err
			}

			var findings, skipped int
			for _, r := range reports {
				findings += len(r.Findings)
				skipped += len(r.Skipped)
			}

			return outcome(findings, skipped, len(errs), allowSkipped)
		},
	}
	ownerCmd.Flags().IntVar(&workers, "workers", 0, "Number of repositories checked concurrently (default 10), lower it if GitHub resets the connections")

	cmd.AddCommand(repositoryCmd, ownerCmd)

	return cmd
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printRepository(w io.Writer, format outputFormat, r repositoryReport) error {
	if format == formatJSON {
		r.Findings = nonNil(r.Findings)
		r.Skipped = nonNil(r.Skipped)
		return writeJSON(w, r)
	}

	return printText(w, "", r)
}

func printOwner(w io.Writer, format outputFormat, r ownerReport) error {
	if format == formatJSON {
		r.Repositories = nonNil(r.Repositories)
		r.Errors = nonNil(r.Errors)
		for i := range r.Repositories {
			r.Repositories[i].Findings = nonNil(r.Repositories[i].Findings)
			r.Repositories[i].Skipped = nonNil(r.Repositories[i].Skipped)
		}
		return writeJSON(w, r)
	}

	for _, repo := range r.Repositories {
		if err := printText(w, repo.Repository+": ", repo); err != nil {
			return err
		}
	}
	if len(r.Repositories) == 0 && len(r.Errors) == 0 {
		_, err := fmt.Fprintln(w, "No end of life runtimes found")
		return err
	}

	return nil
}

// printText prints the report, every line starting with prefix. Nothing is said about
// "no end of life runtimes" when actions were skipped, as they could hide some.
func printText(w io.Writer, prefix string, r repositoryReport) error {
	for _, f := range r.Findings {
		if _, err := fmt.Fprintf(w, "%s%s\n", prefix, f); err != nil {
			return err
		}
	}
	for _, s := range r.Skipped {
		if _, err := fmt.Fprintf(w, "%s%s\n", prefix, s); err != nil {
			return err
		}
	}
	if len(r.Findings) == 0 && len(r.Skipped) == 0 && prefix == "" {
		_, err := fmt.Fprintln(w, "No end of life runtimes found")
		return err
	}

	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}

	return s
}

// outcome returns the error making the command fail, if any.
func outcome(findings, skipped, failedRepositories int, allowSkipped bool) error {
	var reasons []string
	if findings > 0 {
		reasons = append(reasons, fmt.Sprintf("%d action(s) use an end of life runtime", findings))
	}
	if !allowSkipped && skipped > 0 {
		reasons = append(reasons, fmt.Sprintf("%d action(s) or workflow(s) could not be checked", skipped))
	}
	if !allowSkipped && failedRepositories > 0 {
		reasons = append(reasons, fmt.Sprintf("%d repositories could not be checked", failedRepositories))
	}

	if len(reasons) == 0 {
		return nil
	}

	return errors.New(strings.Join(reasons, "; "))
}
