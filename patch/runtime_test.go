package patch

import (
	"context"
	"errors"
	"log/slog"
	"strings"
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

func TestPatchFSEOLRuntimeAlreadyPinned(t *testing.T) {
	eol := func(context.Context, string, string) (string, error) { return "node12", nil }
	run := func(t *testing.T, content string, failOnEOL bool) (string, error) {
		t.Helper()
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, false, failOnEOL)
		return readWorkflowContent(t, fs), err
	}
	const todo = "TODO: runtime node12 is end of life, use a newer version"
	uses := "      - uses: hennejg/github-tag-action@" + mockHash

	t.Run("appends to the version comment", func(t *testing.T) {
		withMockRuntime(t, func(_ context.Context, action, hash string) (string, error) {
			require.Equal(t, "hennejg/github-tag-action", action)
			require.Equal(t, mockHash, hash)
			return "node12", nil
		})
		got, err := run(t, "jobs:\n  build:\n    steps:\n"+uses+" # v4.4.0\n      - run: ls\n", false)
		require.NoError(t, err)
		require.Equal(t, "jobs:\n  build:\n    steps:\n"+uses+" # v4.4.0, "+todo+"\n      - run: ls\n", got)
	})

	t.Run("creates the comment", func(t *testing.T) {
		withMockRuntime(t, eol)
		got, err := run(t, "jobs:\n  build:\n    steps:\n"+uses+"\n", false)
		require.NoError(t, err)
		require.Equal(t, "jobs:\n  build:\n    steps:\n"+uses+" # "+todo+"\n", got)
	})

	t.Run("quoted value", func(t *testing.T) {
		withMockRuntime(t, eol)
		got, err := run(t, "jobs:\n  build:\n    steps:\n      - uses: \"hennejg/github-tag-action@"+mockHash+"\" # v4.4.0\n", false)
		require.NoError(t, err)
		require.Contains(t, got, "\"hennejg/github-tag-action@"+mockHash+"\" # v4.4.0, "+todo+"\n")
	})

	t.Run("is idempotent and handles repeated uses", func(t *testing.T) {
		withMockRuntime(t, eol)
		content := "jobs:\n  a:\n    steps:\n" + uses + " # v4.4.0\n  b:\n    steps:\n" + uses + " # v4.4.0\n"
		first, err := run(t, content, false)
		require.NoError(t, err)
		require.Equal(t, 2, strings.Count(first, todo))
		second, err := run(t, first, false)
		require.NoError(t, err)
		require.Equal(t, first, second)
	})

	t.Run("fails when asked to", func(t *testing.T) {
		withMockRuntime(t, eol)
		content := "jobs:\n  build:\n    steps:\n" + uses + " # v4.4.0\n"
		got, err := run(t, content, true)
		var eolErr *EOLRuntimeError
		require.ErrorAs(t, err, &eolErr)
		require.Equal(t, "node12", eolErr.Runtime)
		require.Equal(t, content, got)
	})

	t.Run("supported runtime is untouched", func(t *testing.T) {
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "node24", nil })
		content := "jobs:\n  build:\n    steps:\n" + uses + " # v4.4.0\n"
		got, err := run(t, content, true)
		require.NoError(t, err)
		require.Equal(t, content, got)
	})
}
