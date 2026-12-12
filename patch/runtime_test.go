package patch

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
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
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{})
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "- uses: actions/checkout@"+mockHash+" # v3.7.0, TODO: runtime node16 is end of life, use a newer version")
	})

	t.Run("fails when asked to", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "node16", nil })
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{failOnEOLRuntime: true})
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
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{failOnEOLRuntime: true})
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "@"+mockHash+" # v3.7.0\n")
	})

	t.Run("unknown runtime is not flagged", func(t *testing.T) {
		withMockResolver(t, resolver)
		withMockRuntime(t, func(context.Context, string, string) (string, error) { return "", errors.New("boom") })
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{failOnEOLRuntime: true})
		require.NoError(t, err)
		require.Contains(t, readWorkflowContent(t, fs), "@"+mockHash+" # v3.7.0\n")
	})
}

func TestParseDefinition(t *testing.T) {
	d, err := parseDefinition([]byte("runs:\n  using: composite\n  steps:\n    - run: echo\n    - uses: actions/checkout@v4\n    - uses: ./local\n"))
	require.NoError(t, err)
	require.Equal(t, actionDefinition{Runtime: "composite", Uses: []string{"actions/checkout@v4", "./local"}}, d)
}

// fakeActions is a set of action definitions keyed by "action@ref" where the hash of a ref is the ref itself
// when it is a hash, so tests can write the inner `uses` with tags and get a stable hash back.
type fakeActions map[string]actionDefinition

func fakeHash(action, ref string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(action+"@"+ref)))
}

func (f fakeActions) install(t *testing.T, readErr map[string]bool) {
	t.Helper()
	withMockResolver(t, func(_ context.Context, action, version string) (string, string, error) {
		if version == "unresolvable" {
			return "", "", errUnresolvedVersion
		}
		return fakeHash(action, version), version, nil
	})
	withMockRuntime(t, func(_ context.Context, action, hash string) (string, error) {
		for k, d := range f {
			a, ref, _ := strings.Cut(k, "@")
			if a == action && fakeHash(a, ref) == hash {
				if readErr[k] {
					return "", errors.New("boom")
				}
				return d.Runtime, nil
			}
		}
		return "", nil // no action definition
	})
	orig := resolveStepsUses
	resolveStepsUses = func(_ context.Context, action, hash string) ([]string, error) {
		for k, d := range f {
			a, ref, _ := strings.Cut(k, "@")
			if a == action && fakeHash(a, ref) == hash {
				return d.Uses, nil
			}
		}
		return nil, nil
	}
	t.Cleanup(func() { resolveStepsUses = orig })
}

func TestEOLRuntimeOfComposite(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	run := func(t *testing.T, f fakeActions, readErr map[string]bool, include bool) (string, []string) {
		t.Helper()
		f.install(t, readErr)
		return eolRuntimeOf(t.Context(), logger, "o/top", fakeHash("o/top", "v1"), include)
	}
	composite := func(uses ...string) actionDefinition {
		return actionDefinition{Runtime: "composite", Uses: uses}
	}

	t.Run("nested composite", func(t *testing.T) {
		f := fakeActions{
			"o/top@v1": composite("o/mid@v1"),
			"o/mid@v1": composite("o/ok@v1", "o/old@v1"),
			"o/ok@v1":  {Runtime: "node24"},
			"o/old@v1": {Runtime: "node16"},
		}
		rt, via := run(t, f, nil, true)
		require.Equal(t, "node16", rt)
		require.Equal(t, []string{"o/mid@v1", "o/old@v1"}, via)
	})

	t.Run("not followed without the option", func(t *testing.T) {
		f := fakeActions{"o/top@v1": composite("o/old@v1"), "o/old@v1": {Runtime: "node16"}}
		rt, via := run(t, f, nil, false)
		require.Empty(t, rt)
		require.Empty(t, via)
	})

	t.Run("hash refs are used as they are", func(t *testing.T) {
		h := fakeHash("o/old", "v1")
		f := fakeActions{"o/top@v1": composite("o/old@" + h), "o/old@v1": {Runtime: "node16"}}
		rt, _ := run(t, f, nil, true)
		require.Equal(t, "node16", rt)
	})

	t.Run("cycle", func(t *testing.T) {
		f := fakeActions{
			"o/top@v1": composite("o/a@v1"),
			"o/a@v1":   composite("o/b@v1"),
			"o/b@v1":   composite("o/a@v1", "o/top@v1"),
		}
		rt, _ := run(t, f, nil, true)
		require.Empty(t, rt)
	})

	t.Run("depth limit", func(t *testing.T) {
		build := func(levels int) fakeActions {
			f := fakeActions{}
			for i := 0; i < levels; i++ {
				name := fmt.Sprintf("o/c%d@v1", i)
				if i == 0 {
					name = "o/top@v1"
				}
				f[name] = composite(fmt.Sprintf("o/c%d@v1", i+1))
			}
			f[fmt.Sprintf("o/c%d@v1", levels)] = actionDefinition{Runtime: "node16"}
			return f
		}
		// The old action is at depth maxCompositeDepth: it is reached.
		rt, _ := run(t, build(maxCompositeDepth), nil, true)
		require.Equal(t, "node16", rt)
		// One level deeper is not followed.
		rt, _ = run(t, build(maxCompositeDepth+1), nil, true)
		require.Empty(t, rt)
	})

	t.Run("unreadable inner actions are ignored", func(t *testing.T) {
		f := fakeActions{
			"o/top@v1":    composite("o/unresolvable@unresolvable", "o/broken@v1", "o/missing@v1", "o/old@v1"),
			"o/broken@v1": {Runtime: "node16"},
			"o/old@v1":    {Runtime: "node16"},
		}
		rt, via := run(t, f, map[string]bool{"o/broken@v1": true}, true)
		require.Equal(t, "node16", rt)
		require.Equal(t, []string{"o/old@v1"}, via)

		f = fakeActions{"o/top@v1": composite("o/unresolvable@unresolvable", "o/broken@v1", "o/missing@v1"), "o/broken@v1": {Runtime: "node16"}}
		rt, _ = run(t, f, map[string]bool{"o/broken@v1": true}, true)
		require.Empty(t, rt)
	})

	t.Run("local, repository root and docker steps are skipped", func(t *testing.T) {
		f := fakeActions{"o/top@v1": composite("./local", "$/x@v1", "docker://node:16", "no-version")}
		rt, _ := run(t, f, nil, true)
		require.Empty(t, rt)
	})
}

func TestPatchFSEOLRuntimeInComposite(t *testing.T) {
	const content = "jobs:\n  build:\n    steps:\n      - uses: o/top@v1\n"
	f := fakeActions{
		"o/top@v1": {Runtime: "composite", Uses: []string{"o/old@v1"}},
		"o/old@v1": {Runtime: "node16"},
	}

	t.Run("fails with the chain", func(t *testing.T) {
		f.install(t, nil)
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{failOnEOLRuntime: true, includeCompositeRuntimes: true})
		var eolErr *EOLRuntimeError
		require.ErrorAs(t, err, &eolErr)
		require.Equal(t, []string{"o/old@v1"}, eolErr.Via)
		require.ErrorContains(t, err, "uses the end of life runtime node16 via composite action o/old@v1")
		require.Equal(t, content, readWorkflowContent(t, fs))
	})

	t.Run("passes without the option", func(t *testing.T) {
		f.install(t, nil)
		fs := afero.NewMemMapFs()
		setupWorkflow(t, fs, content)
		_, err := patchFS(t.Context(), slog.New(slog.DiscardHandler), fs, trustPolicy{}, fsOptions{failOnEOLRuntime: true})
		require.NoError(t, err)
	})
}

func TestIncludeCompositeRuntimesRequiresFailOnEOL(t *testing.T) {
	ctx := t.Context()
	require.ErrorIs(t, Repository(ctx, "o/r", PatchOptions{IncludeCompositeRuntimes: true}), ErrCompositeRuntimesWithoutFailOnEOL)
	require.ErrorIs(t, Owner(ctx, "o", PatchOptions{IncludeCompositeRuntimes: true}), ErrCompositeRuntimesWithoutFailOnEOL)
	require.ErrorIs(t, LocalRepository(ctx, t.TempDir(), LocalPatchOptions{IncludeCompositeRuntimes: true}), ErrCompositeRuntimesWithoutFailOnEOL)
	require.NoError(t, LocalRepository(ctx, t.TempDir(), LocalPatchOptions{IncludeCompositeRuntimes: true, FailOnEOLRuntime: true}))
}
