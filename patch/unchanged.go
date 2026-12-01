package patch

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/gh-iterator/git"
)

// hasUpToDatePR reports whether the branch already exists in origin with the same content for
// the given paths and has an open PR, in which case there is nothing to push or update.
// Any failure checking it returns false so the changes are pushed as usual.
func hasUpToDatePR(ctx context.Context, xr iteratorexec.Execer, branch string, paths []string) bool {
	log := func(msg string, err error) {
		xr.Log(ctx, slog.LevelDebug, msg, "branch", branch, "error", err)
	}

	res, err := xr.Run(ctx, "git", "ls-remote", "--heads", "origin", "refs/heads/"+branch)
	if err != nil || res.ExitCode != 0 || strings.TrimSpace(res.Stdout) == "" {
		return false
	}

	err = git.RetryOnTransient(ctx, xr, git.RetryOptions{}, func() error {
		_, err := xr.RunX(ctx, "git", "fetch", "--no-tags", "--depth=1", "--filter=blob:none", "origin", branch)
		return err
	})
	if err != nil {
		log("Could not fetch the target branch to compare it", err)
		return false
	}

	for _, p := range paths {
		local, localErr := objectID(ctx, xr, "HEAD", p)
		remote, remoteErr := objectID(ctx, xr, "FETCH_HEAD", p)
		if localErr != nil || remoteErr != nil || local != remote {
			return false
		}
	}

	res, err = xr.Run(ctx, "gh", "pr", "view", branch, "--json", "state")
	if err != nil || res.ExitCode != 0 {
		return false
	}

	var pr struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &pr); err != nil {
		log("Could not read the PR state", err)
		return false
	}

	return pr.State == "OPEN"
}

// objectID returns the id of the tree or blob at the path in the revision.
func objectID(ctx context.Context, xr iteratorexec.Execer, rev, path string) (string, error) {
	out, err := xr.RunX(ctx, "git", "rev-parse", rev+":"+path)
	return strings.TrimSpace(out), err
}
