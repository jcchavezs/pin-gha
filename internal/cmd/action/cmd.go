package action

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/cobra"
)

var Cmd = &cobra.Command{
	Use:   "action <name>@<version> | <name> <version>",
	Short: "Resolve the commit hash for a specific GitHub Action version",
	Args:  cobra.RangeArgs(1, 2),
	Example: `$ pin-gha action actions/checkout@v3
$ pin-gha action actions/checkout v3`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true

		name, version, err := parseArgs(args)
		if err != nil {
			return err
		}

		hash, resolvedVersion, err := patch.ResolveCommitHashForAction(cmd.Context(), name, version)
		if err != nil {
			return err
		}

		cmd.Printf("Requested version: %s\nResolved version: %s\nResolved SHA: %s\n", version, resolvedVersion, hash)

		runtime, err := patch.ResolveRuntimeForAction(cmd.Context(), name, hash)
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

func parseArgs(args []string) (name, version string, err error) {
	if len(args) == 2 {
		return args[0], args[1], nil
	}

	name, version, ok := strings.Cut(args[0], "@")
	if !ok || name == "" || version == "" {
		return "", "", fmt.Errorf("invalid action format, expected <name>@<version> or <name> <version>")
	}

	return name, version, nil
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
