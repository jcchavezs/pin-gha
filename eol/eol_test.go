package eol

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jcchavezs/pin-gha/patch"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

func withMockActionInfos(t *testing.T, infos map[string]patch.ActionInfo) {
	t.Helper()
	orig := resolveActionInfo
	resolveActionInfo = func(_ context.Context, action, _ string) (patch.ActionInfo, error) {
		info, ok := infos[action]
		if !ok {
			return patch.ActionInfo{}, errors.New("not found")
		}
		return info, nil
	}
	t.Cleanup(func() { resolveActionInfo = orig })
}

func runCheck(t *testing.T, workflow string, infos map[string]patch.ActionInfo, files map[string]string) Result {
	t.Helper()
	withMockResolver(t, func(_ context.Context, _, _ string) (string, string, error) { return mockHash, "v1.0.0", nil })
	withMockActionInfos(t, infos)
	fs := afero.NewMemMapFs()
	setupWorkflow(t, fs, workflow)
	for p, c := range files {
		require.NoError(t, afero.WriteFile(fs, p, []byte(c), 0644))
	}
	result, err := checkEOLFS(t.Context(), slog.New(slog.DiscardHandler), fs)
	require.NoError(t, err)
	return result
}

func TestCheckEOL(t *testing.T) {
	const direct = "jobs:\n  b:\n    steps:\n      - uses: a/old@v3\n      - uses: a/new@v4\n      - uses: docker://alpine\n"

	t.Run("direct", func(t *testing.T) {
		result := runCheck(t, direct, map[string]patch.ActionInfo{
			"a/old": {Runtime: "node16"},
			"a/new": {Runtime: "node24"},
		}, nil)
		require.Empty(t, result.Skipped)
		require.Len(t, result.Findings, 1)
		f := result.Findings[0]
		require.Equal(t, "a/old@v3", f.Action)
		require.Equal(t, 4, f.Line)
		require.Equal(t, Runtime{Using: "node16", EndOfLife: true, EndOfLifeDate: "2023-09-11"}, f.Runtime)
		require.Empty(t, f.Chain)
	})

	t.Run("every use is reported", func(t *testing.T) {
		result := runCheck(t,
			"jobs:\n  a:\n    steps:\n      - uses: a/old@v3\n  b:\n    steps:\n      - uses: a/old@v3\n",
			map[string]patch.ActionInfo{"a/old": {Runtime: "node16"}}, nil)
		require.Len(t, result.Findings, 2)
		require.Equal(t, 4, result.Findings[0].Line)
		require.Equal(t, 7, result.Findings[1].Line)
	})

	t.Run("every path to an action is reported", func(t *testing.T) {
		result := runCheck(t,
			"jobs:\n  b:\n    steps:\n      - uses: a/comp@v1\n      - uses: ./.github/actions/setup\n",
			map[string]patch.ActionInfo{
				"a/comp": {Runtime: "composite", Uses: []string{"a/old@v3"}},
				"a/old":  {Runtime: "node12"},
			},
			map[string]string{".github/actions/setup/action.yml": "runs:\n  using: composite\n  steps:\n    - uses: a/old@v3\n"},
		)
		require.Empty(t, result.Skipped)
		require.Len(t, result.Findings, 2)
		require.Equal(t, []string{"a/comp@v1"}, result.Findings[0].Chain)
		require.Equal(t, 4, result.Findings[0].Line)
		require.Equal(t, []string{"./.github/actions/setup"}, result.Findings[1].Chain)
		require.Equal(t, 5, result.Findings[1].Line)
	})

	t.Run("composite cycles terminate", func(t *testing.T) {
		result := runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: a/x@v1\n", map[string]patch.ActionInfo{
			"a/x":   {Runtime: "composite", Uses: []string{"a/y@v1"}},
			"a/y":   {Runtime: "composite", Uses: []string{"a/x@v1", "a/old@v1"}},
			"a/old": {Runtime: "node16"},
		}, nil)
		require.Empty(t, result.Skipped)
		require.Len(t, result.Findings, 1)
		require.Equal(t, []string{"a/x@v1", "a/y@v1"}, result.Findings[0].Chain)
	})

	t.Run("unreadable actions are skipped, not cleared", func(t *testing.T) {
		result := runCheck(t, direct, map[string]patch.ActionInfo{"a/new": {Runtime: "node24"}}, nil)
		require.Empty(t, result.Findings)
		require.Len(t, result.Skipped, 1)
		require.Equal(t, "a/old@v3", result.Skipped[0].Action)
		require.Equal(t, 4, result.Skipped[0].Line)
		require.Contains(t, result.Skipped[0].Reason, "reading the action definition")
	})

	t.Run("missing local action is skipped", func(t *testing.T) {
		result := runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: ./tools/setup\n", nil, nil)
		require.Len(t, result.Skipped, 1)
		require.Equal(t, "./tools/setup", result.Skipped[0].Action)
	})

	t.Run("malformed workflow is skipped", func(t *testing.T) {
		result := runCheck(t, "jobs: [", nil, nil)
		require.Len(t, result.Skipped, 1)
		require.Equal(t, ".github/workflows/ci.yml", result.Skipped[0].File)
		require.Empty(t, result.Skipped[0].Action)
	})

	t.Run("limits the depth", func(t *testing.T) {
		infos := map[string]patch.ActionInfo{"a/old": {Runtime: "node16"}}
		for i := 1; i <= 4; i++ {
			infos[levelName(i)] = patch.ActionInfo{Runtime: "composite", Uses: []string{levelName(i+1) + "@v1"}}
		}
		// l1..l5 are five levels, the old action would be the sixth.
		infos[levelName(5)] = patch.ActionInfo{Runtime: "composite", Uses: []string{"a/old@v1"}}

		result := runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: a/l1@v1\n", infos, nil)
		require.Empty(t, result.Findings)
		require.Len(t, result.Skipped, 1)
		require.Contains(t, result.Skipped[0].Reason, "maximum depth")

		infos[levelName(4)] = patch.ActionInfo{Runtime: "composite", Uses: []string{"a/old@v1"}}
		result = runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: a/l1@v1\n", infos, nil)
		require.Empty(t, result.Skipped)
		require.Len(t, result.Findings, 1)
		require.Len(t, result.Findings[0].Chain, 4)
	})

	t.Run("a composite reached too deep is still checked when reached shallower", func(t *testing.T) {
		infos := map[string]patch.ActionInfo{
			"a/old":  {Runtime: "node16"},
			"a/deep": {Runtime: "composite", Uses: []string{"a/old@v1"}},
			"a/l1":   {Runtime: "composite", Uses: []string{"a/l2@v1"}},
			"a/l2":   {Runtime: "composite", Uses: []string{"a/l3@v1"}},
			"a/l3":   {Runtime: "composite", Uses: []string{"a/l4@v1"}},
			"a/l4":   {Runtime: "composite", Uses: []string{"a/deep@v1"}},
		}
		result := runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: a/l1@v1\n      - uses: a/deep@v1\n", infos, nil)
		require.Len(t, result.Findings, 1)
		require.Equal(t, 5, result.Findings[0].Line)
	})
}

func levelName(i int) string { return "a/l" + string(rune('0'+i)) }

func TestCommentVersion(t *testing.T) {
	sha := "@" + mockHash
	require.Equal(t, "v3.7.0", commentVersion("a/b"+sha, "# v3.7.0"))
	require.Equal(t, "v3.7.0", commentVersion("a/b"+sha, "# v3.7.0, TODO: use a release instead"))
	require.Equal(t, "", commentVersion("a/b"+sha, ""))
	require.Equal(t, "", commentVersion("a/b@v3", "# v3.7.0"))
}

func TestCheckEOLSuggestedVersion(t *testing.T) {
	result := runCheck(t, "jobs:\n  b:\n    steps:\n      - uses: a/old@"+mockHash+" # v3.7.0\n", map[string]patch.ActionInfo{"a/old": {Runtime: "node16"}}, nil)
	require.Len(t, result.Findings, 1)
	require.Equal(t, "v3.7.0", result.Findings[0].ActionSuggestedVersion)
}

const mockHash = "abcdef1234567890abcdef1234567890abcdef12"

func setupWorkflow(t *testing.T, fs afero.Fs, content string) {
	t.Helper()
	require.NoError(t, fs.MkdirAll(".github/workflows", 0755))
	require.NoError(t, afero.WriteFile(fs, ".github/workflows/ci.yml", []byte(content), 0644))
}

func withMockResolver(t *testing.T, fn func(_ context.Context, action, version string) (string, string, error)) {
	t.Helper()
	orig := resolveCommitHash
	resolveCommitHash = fn
	t.Cleanup(func() { resolveCommitHash = orig })
}

func TestMain(m *testing.M) {
	// Tests must not read action definitions from GitHub nor download the node.js release schedule.
	resolveActionInfo = func(context.Context, string, string) (patch.ActionInfo, error) {
		return patch.ActionInfo{Runtime: "node20"}, nil
	}
	isEOLRuntime = func(_ context.Context, runtime string) bool { return runtime == "node12" || runtime == "node16" }
	eolDate = func(_ context.Context, runtime string) (time.Time, bool) {
		if runtime == "node16" {
			return time.Date(2023, 9, 11, 0, 0, 0, 0, time.UTC), true
		}
		return time.Time{}, false
	}
	os.Exit(m.Run())
}
