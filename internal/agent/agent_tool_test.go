package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

func newAgentToolCoordinator(t *testing.T) *coordinator {
	t.Helper()
	env := testEnv(t)
	crushJSON := `{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai",
    "base_url": "http://127.0.0.1:9/v1", "api_key": "test-key",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 8192, "default_max_tokens": 128}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}}
}`
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))
	cfg, err := config.Init(env.workingDir, "", false)
	require.NoError(t, err)
	cfg.SetupAgents()
	return &coordinator{
		cfg:         cfg,
		sessions:    env.sessions,
		messages:    env.messages,
		permissions: env.permissions,
		history:     env.history,
		filetracker: *env.filetracker,
	}
}

// A coder sub-agent with the agent tool builds another coder, and so on. Crush
// used gigabytes within seconds and never drew its first frame.
func TestSubAgentsCannotStartAgents(t *testing.T) {
	coord := newAgentToolCoordinator(t)
	built, err := coord.buildTools(t.Context(), coord.cfg.Config().Agents[config.AgentCoder], true)
	require.NoError(t, err)
	has := func(name string) bool {
		return slices.ContainsFunc(built, func(tool fantasy.AgentTool) bool { return tool.Info().Name == name })
	}
	require.False(t, has(AgentToolName))
	require.True(t, has(tools.EditToolName), "it is still a full coder otherwise")
}

// Plan mode promises not to change anything, so it must not be able to hand
// the changes to a coder.
func TestPlanCannotStartACoder(t *testing.T) {
	coord := newAgentToolCoordinator(t)
	tool, err := coord.agentTool(t.Context(), coord.cfg.Config().Agents[config.AgentPlan])
	require.NoError(t, err)
	require.NoError(t, coord.readyWg.Wait())

	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "s")
	ctx = context.WithValue(ctx, tools.MessageIDContextKey, "m")
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "c", Name: AgentToolName, Input: `{"prompt":"edit it","agent_type":"coder"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "no suitable agent")
}
