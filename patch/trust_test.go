package patch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTrustPolicyIsTrusted(t *testing.T) {
	policy := newTrustPolicy([]string{"chainguard", "Auth0"}, "")

	tests := []struct {
		uses string
		want bool
	}{
		{"chainguard-dev/setup-chainctl@v1", false},
		{"chainguard/setup@v1", true},
		{"auth0/repo/.github/workflows/build.yml@v1", true},
		{"AUTH0/repo@main", true},
		{"auth0", false},
		{"actions/checkout@v4", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.uses, func(t *testing.T) {
			require.Equal(t, tt.want, policy.isTrusted(tt.uses))
		})
	}

	t.Run("empty policy trusts nothing", func(t *testing.T) {
		require.False(t, trustPolicy{}.isTrusted("actions/checkout@v4"))
	})
}

func TestTrustPolicyIsOwnOrg(t *testing.T) {
	policy := newTrustPolicy(nil, "Auth0")
	require.True(t, policy.isOwnOrg("auth0/repo/.github/workflows/build.yml@main"))
	require.False(t, policy.isOwnOrg("auth0-lab/repo@main"))
	require.False(t, policy.isOwnOrg("actions/checkout@v4"))
	require.False(t, newTrustPolicy(nil, "").isOwnOrg("auth0/repo@main"))
}
