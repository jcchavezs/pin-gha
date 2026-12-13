package cmd

import (
	"log/slog"

	"github.com/jcchavezs/pin-gha/internal/cmd/action"
	"github.com/jcchavezs/pin-gha/internal/cmd/checkeol"
	"github.com/jcchavezs/pin-gha/internal/cmd/mcp"
	"github.com/jcchavezs/pin-gha/internal/cmd/pin"
	"github.com/spf13/cobra"
	"github.com/thediveo/enumflag/v2"
)

func init() {
	RootCmd.PersistentFlags().Var(
		enumflag.New(&loglevel, "string", LevelIds, enumflag.EnumCaseInsensitive),
		"log-level",
		"Sets the log level",
	)

	RootCmd.AddCommand(pin.Cmd)
	RootCmd.AddCommand(action.Cmd)
	RootCmd.AddCommand(checkeol.Cmd)
	RootCmd.AddCommand(mcp.Cmd)
	RootCmd.AddCommand(pin.DeprecatedAliases()...)
}

var RootCmd = &cobra.Command{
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
