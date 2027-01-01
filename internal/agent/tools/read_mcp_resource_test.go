package tools

import (
	"encoding/json"
	"testing"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"
)

func TestReadMCPResourceRedirectsBuiltinSkills(t *testing.T) {
	t.Parallel()

	const uri = "crush://skills/crush-config/SKILL.md"

	input, err := json.Marshal(ReadMCPResourceParams{MCPName: "crush", URI: uri})
	require.NoError(t, err)

	// Nil dependencies prove the redirect happens before the permission
	// prompt and the MCP lookup.
	tool := NewReadMCPResourceTool(nil, nil)
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{
		ID:    "call-1",
		Name:  ReadMCPResourceToolName,
		Input: string(input),
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, uri)
	require.Contains(t, resp.Content, "`"+ViewToolName+"` tool")
}
