package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPServerListsTool(t *testing.T) {
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer().Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, res.Tools, 1)
	require.Equal(t, resolveActionToolName, res.Tools[0].Name)
}

func TestResolveActionRequiresInput(t *testing.T) {
	_, _, err := resolveActionHandler(context.Background(), nil, ResolveActionInput{})
	require.Error(t, err)
}

func TestRuntimeOutput(t *testing.T) {
	// Seed a fresh schedule in the cache directory so nothing is downloaded.
	cache := t.TempDir()
	t.Setenv("HOME", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	for _, dir := range []string{"Library/Caches/com.github.jcchavezs.pingha", "pin-gha"} {
		require.NoError(t, os.MkdirAll(filepath.Join(cache, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cache, dir, "schedule.json"), []byte(`{"v16":{"end":"2023-09-11"},"v99":{"end":"2999-01-01"}}`), 0o644))
	}

	ctx := context.Background()
	require.Equal(t, RuntimeOutput{Using: "node99", EndOfLifeDate: "2999-01-01"}, runtimeOutput(ctx, "node99", nil))
	require.Equal(t, RuntimeOutput{Using: "node16", EndOfLife: true, EndOfLifeDate: "2023-09-11"}, runtimeOutput(ctx, "node16", nil))
	require.Equal(t, RuntimeOutput{Using: "composite"}, runtimeOutput(ctx, "composite", nil))
	require.Equal(t, RuntimeOutput{}, runtimeOutput(ctx, "", errors.New("boom")))
}
