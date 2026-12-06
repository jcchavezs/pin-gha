package main

import (
	"context"
	"errors"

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
	Action          string `json:"action" jsonschema:"The action that was resolved"`
	ProposedVersion string `json:"proposed_version" jsonschema:"The version that was requested"`
	ResolvedVersion string `json:"resolved_version" jsonschema:"The version the request resolved to (may differ, e.g. v4 to v4.2.2)"`
	SHA             string `json:"sha" jsonschema:"The full commit SHA"`
}

func resolveActionHandler(ctx context.Context, _ *mcp.CallToolRequest, in ResolveActionInput) (*mcp.CallToolResult, ResolveActionOutput, error) {
	if in.Action == "" || in.Version == "" {
		return nil, ResolveActionOutput{}, errors.New("both action and version are required")
	}

	sha, resolved, err := patch.ResolveCommitHashForAction(ctx, in.Action, in.Version)
	if err != nil {
		return nil, ResolveActionOutput{}, err
	}

	// A nil result lets the SDK marshal the output as both structured and text JSON content.
	return nil, ResolveActionOutput{
		Action:          in.Action,
		ProposedVersion: in.Version,
		ResolvedVersion: resolved,
		SHA:             sha,
	}, nil
}

func newMCPServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "pin-gha", Version: "v0.0.0"}, nil)
	openWorld := true
	mcp.AddTool(s, &mcp.Tool{
		Name:        resolveActionToolName,
		Description: "Resolve the commit SHA of a GitHub Action at a given version (tag, branch or commit). Returns JSON with the action, proposed version, resolved version and commit SHA.",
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
