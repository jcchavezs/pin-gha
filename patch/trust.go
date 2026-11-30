package patch

import "strings"

// trustPolicy decides which actions are left untouched.
type trustPolicy struct {
	// orgs are the GitHub organisations whose actions are left untouched.
	orgs []string
}

func newTrustPolicy(trustedOrgs []string) trustPolicy {
	return trustPolicy{orgs: trustedOrgs}
}

// isTrusted reports whether the action (e.g. "org/repo/path@v1") belongs to a
// trusted organisation. Organisation names are case-insensitive in GitHub.
func (p trustPolicy) isTrusted(uses string) bool {
	for _, org := range p.orgs {
		if len(uses) > len(org) && uses[len(org)] == '/' && strings.EqualFold(uses[:len(org)], org) {
			return true
		}
	}

	return false
}
