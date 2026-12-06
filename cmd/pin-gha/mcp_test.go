package main

import (
	"context"
	"errors"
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
	require.Equal(t, RuntimeOutput{Using: "node20"}, runtimeOutput("node20", nil))
	require.Equal(t, RuntimeOutput{Using: "node16", EndOfLife: true}, runtimeOutput("node16", nil))
	require.Equal(t, RuntimeOutput{Using: "composite"}, runtimeOutput("composite", nil))
	require.Equal(t, RuntimeOutput{}, runtimeOutput("", errors.New("boom")))
}
