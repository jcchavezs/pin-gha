package checkeol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jcchavezs/pin-gha/eol"
	"github.com/stretchr/testify/require"
)

var oldFinding = eol.Finding{
	File:    ".github/workflows/ci.yml",
	Line:    12,
	Action:  "actions/checkout@v3",
	Runtime: eol.Runtime{Using: "node16", EndOfLife: true, EndOfLifeDate: "2023-09-11"},
}

func run(t *testing.T, c checks, args ...string) (stdout string, err error) {
	t.Helper()
	cmd := newCmd(c)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func repositoryChecks(result eol.Result) checks {
	return checks{repository: func(context.Context, string, eol.Options) (eol.Result, error) { return result, nil }}
}

func TestRepository(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		out, err := run(t, repositoryChecks(eol.Result{Findings: []eol.Finding{oldFinding}}), "repository", "o/r")
		require.EqualError(t, err, "1 action(s) use an end of life runtime")
		require.Equal(t, ".github/workflows/ci.yml:12: actions/checkout@v3 uses the end of life runtime node16\n", out)
	})

	t.Run("nothing found", func(t *testing.T) {
		out, err := run(t, repositoryChecks(eol.Result{}), "repository", "o/r")
		require.NoError(t, err)
		require.Equal(t, "No end of life runtimes found\n", out)
	})

	t.Run("json", func(t *testing.T) {
		out, err := run(t, repositoryChecks(eol.Result{Findings: []eol.Finding{oldFinding}}), "repository", "o/r", "--output-format=json")
		require.Error(t, err)

		var got map[string]any
		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.Equal(t, "o/r", got["repository"])
		require.Equal(t, []any{}, got["skipped"])
		f := got["findings"].([]any)[0].(map[string]any)
		require.EqualValues(t, 12, f["line"])
		require.Equal(t, map[string]any{"using": "node16", "end_of_life": true, "end_of_life_date": "2023-09-11"}, f["runtime"])
	})

	t.Run("json without findings has empty arrays", func(t *testing.T) {
		out, err := run(t, repositoryChecks(eol.Result{}), "repository", "o/r", "--output-format", "json")
		require.NoError(t, err)
		require.JSONEq(t, `{"repository":"o/r","findings":[],"skipped":[]}`, out)
	})

	t.Run("invalid output format", func(t *testing.T) {
		_, err := run(t, repositoryChecks(eol.Result{}), "repository", "o/r", "--output-format=xml")
		require.Error(t, err)
	})

	t.Run("skipped actions fail unless allowed", func(t *testing.T) {
		c := repositoryChecks(eol.Result{Skipped: []eol.Skipped{{File: "f.yml", Line: 3, Action: "a/b@v1", Reason: "boom"}}})

		out, err := run(t, c, "repository", "o/r")
		require.EqualError(t, err, "1 action(s) or workflow(s) could not be checked")
		require.Equal(t, "f.yml:3: a/b@v1 skipped: boom\n", out)

		_, err = run(t, c, "repository", "o/r", "--allow-skipped")
		require.NoError(t, err)
	})

	t.Run("check error", func(t *testing.T) {
		boom := errors.New("boom")
		_, err := run(t, checks{repository: func(context.Context, string, eol.Options) (eol.Result, error) { return eol.Result{}, boom }}, "repository", "o/r")
		require.ErrorIs(t, err, boom)
	})
}

func ownerChecks(results map[string]eol.Result, failed ...string) checks {
	return checks{owner: func(ctx context.Context, _ string, opts eol.Options) error {
		for repo, r := range results {
			opts.OnRepositoryChecked(ctx, repo, r)
		}
		for _, repo := range failed {
			if err := opts.OnRepositoryErr(ctx, repo, errors.New("clone failed")); err != nil {
				return err
			}
		}
		return nil
	}}
}

func TestOwner(t *testing.T) {
	results := map[string]eol.Result{
		"o/b": {Findings: []eol.Finding{oldFinding}},
		"o/a": {Findings: []eol.Finding{oldFinding}},
		"o/c": {},
	}

	t.Run("text sorted, only repositories with findings", func(t *testing.T) {
		out, err := run(t, ownerChecks(results), "owner", "o")
		require.EqualError(t, err, "2 action(s) use an end of life runtime")
		require.Equal(t, "o/a: .github/workflows/ci.yml:12: actions/checkout@v3 uses the end of life runtime node16\n"+
			"o/b: .github/workflows/ci.yml:12: actions/checkout@v3 uses the end of life runtime node16\n", out)
	})

	t.Run("json", func(t *testing.T) {
		out, _ := run(t, ownerChecks(results), "owner", "o", "--output-format=json")

		var got ownerReport
		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.Equal(t, "o", got.Owner)
		require.Len(t, got.Repositories, 2)
		require.Equal(t, "o/a", got.Repositories[0].Repository)
		require.Equal(t, "o/b", got.Repositories[1].Repository)
		require.Empty(t, got.Errors)
	})

	t.Run("nothing found", func(t *testing.T) {
		out, err := run(t, ownerChecks(map[string]eol.Result{"o/c": {}}), "owner", "o", "--output-format=json")
		require.NoError(t, err)
		require.JSONEq(t, `{"owner":"o","repositories":[],"errors":[]}`, out)
	})

	t.Run("failed repositories fail the command unless allowed", func(t *testing.T) {
		c := ownerChecks(nil, "o/broken")

		out, err := run(t, c, "owner", "o")
		require.EqualError(t, err, "1 repositories could not be checked")
		require.NotContains(t, out, "No end of life runtimes found")

		out, err = run(t, c, "owner", "o", "--output-format=json")
		require.Error(t, err)
		require.JSONEq(t, `{"owner":"o","repositories":[],"errors":[{"repository":"o/broken","error":"clone failed"}]}`, out)

		_, err = run(t, c, "owner", "o", "--allow-skipped")
		require.NoError(t, err)
	})
}
