package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/jcchavezs/pin-gha/patch"
)

// resolveActionToolName is the name of the MCP tool exposing ResolveCommitHashForAction.
const resolveActionToolName = "resolve_action_commit_sha"

// ResolveActionInput is the input of the resolve_action_commit_sha tool.
type ResolveActionInput struct {
	Action  string `json:"action" jsonschema:"GitHub Action name, e.g. actions/checkout or owner/repo/path"`
	Version string `json:"version" jsonschema:"Version to resolve: a tag, branch or commit, e.g. v4"`
}

// ResolveActionOutput is the structured (JSON) output of the resolve_action_commit_sha tool.
type ResolveActionOutput struct {
	Action           string        `json:"action" jsonschema:"The action that was resolved"`
	RequestedVersion string        `json:"requested_version" jsonschema:"The version that was requested"`
	ResolvedVersion  string        `json:"resolved_version" jsonschema:"The version the request resolved to (may differ, e.g. v4 to v4.2.2)"`
	ResolvedSHA      string        `json:"resolved_sha" jsonschema:"The full commit SHA the version resolved to"`
	Runtime          RuntimeOutput `json:"runtime" jsonschema:"The runtime declared by the action at that commit"`
}

// RuntimeOutput describes the runtime of an action.
type RuntimeOutput struct {
	Using         string `json:"using" jsonschema:"The runs.using of the action definition, e.g. node20, composite or docker. Empty if it could not be determined"`
	EndOfLife     bool   `json:"end_of_life" jsonschema:"Whether the runtime reached end of life (e.g. node16)"`
	EndOfLifeDate string `json:"end_of_life_date,omitempty" jsonschema:"The date (YYYY-MM-DD) the runtime reaches or reached end of life. Omitted if unknown, e.g. for composite or docker actions"`
}

// runtimeOutput builds the runtime output. Failing to determine the runtime is not fatal: the
// SHA is still valid, so the runtime is reported as unknown (empty).
func runtimeOutput(ctx context.Context, runtime string, err error) RuntimeOutput {
	if err != nil {
		slog.Warn("Could not determine the runtime", "error", err)
		return RuntimeOutput{}
	}

	out := RuntimeOutput{Using: runtime, EndOfLife: patch.IsEOLRuntime(ctx, runtime)}
	if end, ok := patch.EOLDate(ctx, runtime); ok {
		out.EndOfLifeDate = end.Format(time.DateOnly)
	}

	return out
}

func resolveActionHandler(ctx context.Context, _ *mcp.CallToolRequest, in ResolveActionInput) (*mcp.CallToolResult, ResolveActionOutput, error) {
	if in.Action == "" || in.Version == "" {
		return nil, ResolveActionOutput{}, errors.New("both action and version are required")
	}

	sha, resolved, err := patch.ResolveCommitHashForAction(ctx, in.Action, in.Version)
	if err != nil {
		return nil, ResolveActionOutput{}, err
	}

	runtime, err := patch.ResolveRuntimeForAction(ctx, in.Action, sha)

	// A nil result lets the SDK marshal the output as both structured and text JSON content.
	return nil, ResolveActionOutput{
		Action:           in.Action,
		RequestedVersion: in.Version,
		ResolvedVersion:  resolved,
		ResolvedSHA:      sha,
		Runtime:          runtimeOutput(ctx, runtime, err),
	}, nil
}

func newMCPServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "pin-gha", Version: "v0.0.0"}, nil)
	openWorld := true
	mcp.AddTool(s, &mcp.Tool{
		Name:        resolveActionToolName,
		Description: "Resolve the commit SHA of a GitHub Action at a given version (tag, branch or commit). Returns JSON with the action, requested version, resolved version, resolved SHA and runtime (using, end_of_life).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &openWorld},
	}, resolveActionHandler)
	return s
}

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run an MCP server over stdio exposing pin-gha tools",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		// stdout is the protocol channel; logs already go to stderr.
		return newMCPServer().Run(cmd.Context(), &mcp.StdioTransport{})
	},
}
