package patch

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// trustPolicy decides which actions are left untouched. There are three tiers:
//   - trusted organisations: left untouched whatever their ref is.
//   - the own organisation, the one owning the repository being patched: left
//     untouched when they use a branch, pinned when they use a tag.
//   - everything else is pinned.
type trustPolicy struct {
	// orgs are the GitHub organisations whose actions are left untouched.
	orgs []string
	// ownOrg is the organisation owning the repository being patched, empty
	// when it is unknown or must not be trusted.
	ownOrg string
}

func newTrustPolicy(trustedOrgs []string, ownOrg string) trustPolicy {
	return trustPolicy{orgs: trustedOrgs, ownOrg: ownOrg}
}

// isTrusted reports whether the action (e.g. "org/repo/path@v1") belongs to a
// trusted organisation.
func (p trustPolicy) isTrusted(uses string) bool {
	for _, org := range p.orgs {
		if belongsToOrg(uses, org) {
			return true
		}
	}

	return false
}

// isOwnOrg reports whether the action belongs to the own organisation.
func (p trustPolicy) isOwnOrg(uses string) bool {
	return p.ownOrg != "" && belongsToOrg(uses, p.ownOrg)
}

// belongsToOrg reports whether the action belongs to the organisation.
// Organisation names are case-insensitive in GitHub.
func belongsToOrg(uses, org string) bool {
	return len(uses) > len(org) && uses[len(org)] == '/' && strings.EqualFold(uses[:len(org)], org)
}

// isBranchRef is a package-level variable so tests can inject a mock without
// calling the GitHub API.
var isBranchRef = githubIsBranchRef

// githubIsBranchRef reports whether the ref of an action (e.g. "org/repo/path")
// is a branch. An empty ref is the default branch. A name that is both a tag and
// a branch is considered a tag, as GitHub resolves it.
func githubIsBranchRef(ctx context.Context, action, ref string) (bool, error) {
	if ref == "" {
		return true, nil
	}

	repo := actionRepository(action)
	isTag, err := refExists(ctx, repo, "tags", ref)
	if err != nil || isTag {
		return false, err
	}

	return refExists(ctx, repo, "heads", ref)
}

// refExists reports whether the repository has a ref of the given kind ("heads" or "tags").
func refExists(ctx context.Context, repo, kind, ref string) (bool, error) {
	// matching-refs returns the refs starting with the name, so we look for the exact one.
	var out []byte
	err := retryOnRateLimit(ctx, func() error {
		var err error
		out, err = exec.CommandContext(ctx, "gh", "api", "repos/"+repo+"/git/matching-refs/"+kind+"/"+ref, "--jq", ".[].ref").Output()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("listing %s of %s: %w: %s", kind, repo, err, strings.TrimSpace(string(exitErr.Stderr)))
			}
			return fmt.Errorf("listing %s of %s: %w", kind, repo, err)
		}

		return nil
	})
	if err != nil {
		return false, err
	}

	for _, line := range strings.Fields(string(out)) {
		if line == "refs/"+kind+"/"+ref {
			return true, nil
		}
	}

	return false, nil
}
