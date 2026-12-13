package main

import (
	"errors"
	"os"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/pin-gha/internal/cmd"
	"github.com/jcchavezs/pin-gha/internal/cmd/changeserror"
)

// exitCodeChanges is the exit code used by --exit-code when workflow files were
// changed. Errors exit with 1 so callers can tell the two apart.
const exitCodeChanges = 2

func main() {
	if err := cmd.RootCmd.Execute(); err != nil {
		var cerr *changeserror.Err
		if errors.As(err, &cerr) {
			cmd.RootCmd.PrintErrf("%v\n", cerr)
			os.Exit(exitCodeChanges)
		}

		if stderr, found := iteratorexec.StderrNotEmpty(iteratorexec.GetStderr(err)); found {
			cmd.RootCmd.PrintErr(stderr)
		}

		cmd.RootCmd.PrintErrf("Failed to execute command: %v\n", err)
		os.Exit(1)
	}
}
