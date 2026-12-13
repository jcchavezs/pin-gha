package patch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRuntime(t *testing.T) {
	for in, want := range map[string]string{
		"runs:\n  using: node16\n  main: dist/index.js\n": "node16",
		"runs:\n  using: composite\n  steps: []\n":        "composite",
		"runs:\n  using: 'docker'\n":                      "docker",
		"name: x\n":                                       "",
	} {
		got, err := parseRuntime([]byte(in))
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestParseActionInfo(t *testing.T) {
	info, err := ParseActionInfo([]byte("runs:\n  using: composite\n  steps:\n    - run: echo\n    - uses: a/b@v1\n"))
	require.NoError(t, err)
	require.Equal(t, ActionInfo{Runtime: "composite", Uses: []string{"a/b@v1"}}, info)
}

func TestActionDefinitionDir(t *testing.T) {
	require.Equal(t, "", actionDefinitionDir("actions/checkout"))
	require.Equal(t, "sub/dir", actionDefinitionDir("owner/repo/sub/dir"))
}
