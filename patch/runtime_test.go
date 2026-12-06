package patch

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/spf13/afero"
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

func TestIsEOLRuntime(t *testing.T) {
	require.True(t, IsEOLRuntime("node12"))
	require.True(t, IsEOLRuntime("node16"))
	require.True(t, IsEOLRuntime(" Node16 "))
	require.False(t, IsEOLRuntime("node24"))
	require.False(t, IsEOLRuntime("composite"))
	require.False(t, IsEOLRuntime("docker"))
	require.False(t, IsEOLRuntime(""))
}

func TestActionDefinitionDir(t *testing.T) {
	require.Equal(t, "", actionDefinitionDir("actions/checkout"))
	require.Equal(t, "sub/dir", actionDefinitionDir("owner/repo/sub/dir"))
}

func withMockRuntime(t *testing.T, fn func(_ context.Context, action, hash string) (string, error)) {
	t.Helper()
	orig := resolveRuntime
	resolveRuntime = fn
	t.Cleanup(func() { resolveRuntime = orig })
}

func TestPatchFSEOLRuntime(t *testing.T) {
	const content = "jobs:\n  build:\n    steps:\n      - uses: actions/checkout@v3\n"
	resolver := func(_ context.Context, _, _ string) (string, string, error) { return mockHash, "v3.7.0", nil }

	t.Run("adds a TODO", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(_ context.Context, action, hash string) (string, error) {
			require.Equal(t, "actions/checkout", action)
			require.Equal(t, mockHash, hash)
			return "node16", nil
		})
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, false, false)
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "- uses: actions/checkout@"+mockHash+" # v3.7.0, TODO: runtime node16 is end of life, use a newer version")
	})

	t.Run("fails when asked to", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "node16", nil })
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, false, true)
		var eolErr *EOLRuntimeError
		require.ErrorAs(t, err, &eolErr)
		require.Equal(t, "node16", eolErr.Runtime)
		require.Equal(t, content, readWorkflowContent(t, fs))
	})

	t.Run("supported runtime is untouched", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "node24", nil })
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, false, true)
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "@"+mockHash+" # v3.7.0\n")
	})

	t.Run("unknown runtime is not flagged", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "", errors.New("boom") })
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, false, true)
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "@"+mockHash+" # v3.7.0\n")
	})
}
