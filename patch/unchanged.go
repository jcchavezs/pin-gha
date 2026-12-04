package patch

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	iteratorexec "github.com/jcchavezs/gh-iterator/exec"
	"github.com/jcchavezs/gh-iterator/git"
)

// prStatus is the state of the existing PR for a branch relative to the changes to apply.
type prStatus int

const (
	// prNeedsPush means the changes must be pushed: there is no open PR or the
	// remote branch differs from the changes.
	prNeedsPush prStatus = iota
	// prUpToDate means the branch has the same content and an open PR with the expected body.
	prUpToDate
	// prBodyOutdated means the branch has the same content and an open PR with a different
	// body, so only the PR needs to be edited.
	prBodyOutdated
)

// prBodyMaxLen mirrors the truncation gh-iterator applies to the PR body it sends.
const prBodyMaxLen = 5000

// normalizeBody makes bodies comparable regardless of the line endings and
// surrounding whitespace GitHub may have stored them with.
func normalizeBody(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// sameBody reports whether the stored PR body equals the one that would be sent.
func sameBody(stored, expected string) bool {
	if len(expected) > prBodyMaxLen {
		expected = expected[:prBodyMaxLen]
	}
	return normalizeBody(stored) == normalizeBody(expected)
}

// existingPRStatus reports whether the branch already exists in origin with the same content for
// the given paths and has an open PR, and if so whether the PR body matches expectedBody.
// Any failure checking it returns prNeedsPush so the changes are pushed as usual.
func existingPRStatus(ctx context.Context, xr iteratorexec.Execer, branch string, paths []string, expectedBody string) prStatus {
	log := func(msg string, err error) {
		xr.Log(ctx, slog.LevelDebug, msg, "branch", branch, "error", err)
	}

	res, err := xr.Run(ctx, "git", "ls-remote", "--heads", "origin", "refs/heads/"+branch)
	if err != nil || res.ExitCode != 0 || strings.TrimSpace(res.Stdout) == "" {
		return prNeedsPush
	}

	err = git.RetryOnTransient(ctx, xr, git.RetryOptions{}, func() error {
		_, err := xr.RunX(ctx, "git", "fetch", "--no-tags", "--depth=1", "--filter=blob:none", "origin", branch)
		return err
	})
	if err != nil {
		log("Could not fetch the target branch to compare it", err)
		return prNeedsPush
	}

	for _, p := range paths {
		local, localErr := objectID(ctx, xr, "HEAD", p)
		remote, remoteErr := objectID(ctx, xr, "FETCH_HEAD", p)
		if localErr != nil || remoteErr != nil || local != remote {
			return prNeedsPush
		}
	}

	res, err = xr.Run(ctx, "gh", "pr", "view", branch, "--json", "state,body")
	if err != nil || res.ExitCode != 0 {
		return prNeedsPush
	}

	var pr struct {
		State string `json:"state"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &pr); err != nil {
		log("Could not read the PR state", err)
		return prNeedsPush
	}

	switch {
	case pr.State != "OPEN":
		return prNeedsPush
	case sameBody(pr.Body, expectedBody):
		return prUpToDate
	default:
		return prBodyOutdated
	}
}

// objectID returns the id of the tree or blob at the path in the revision.
func objectID(ctx context.Context, xr iteratorexec.Execer, rev, path string) (string, error) {
	out, err := xr.RunX(ctx, "git", "rev-parse", rev+":"+path)
	return strings.TrimSpace(out), err
}
