package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/stretchr/testify/require"
)

// newBuildCoordinator returns a coordinator that can build real agents, with
// a PreToolUse hook configured. No request is ever sent.
func newBuildCoordinator(t *testing.T) *coordinator {
	t.Helper()
	env := testEnv(t)
	crushJSON := `{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {"mock": {"id": "mock", "name": "Mock", "type": "openai",
    "base_url": "http://127.0.0.1:9/v1", "api_key": "test-key",
    "models": [{"id": "mock-model", "name": "Mock", "context_window": 8192, "default_max_tokens": 128}]}},
  "models": {"large": {"provider": "mock", "model": "mock-model"},
             "small": {"provider": "mock", "model": "mock-model"}},
  "hooks": {"PreToolUse": [{"command": "exit 0"}]}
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

func toolNamed(all []fantasy.AgentTool, name string) fantasy.AgentTool {
	for _, tool := range all {
		if tool.Info().Name == name {
			return tool
		}
	}
	return nil
}

// A coder sub-agent used to get the agent tool, which built another coder
// sub-agent, and so on until memory ran out.
func TestAgentTool_SubAgentsCannotLaunchSubAgents(t *testing.T) {
	c := newBuildCoordinator(t)
	for name, agentCfg := range c.cfg.Config().Agents {
		built, err := c.buildTools(t.Context(), agentCfg, true)
		require.NoError(t, err)
		require.Nil(t, toolNamed(built, AgentToolName), name)
	}

	built, err := c.buildTools(t.Context(), c.cfg.Config().Agents[config.AgentCoder], false)
	require.NoError(t, err)
	require.NotNil(t, toolNamed(built, AgentToolName))

	done := make(chan error, 1)
	go func() { done <- c.readyWg.Wait() }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("building the sub-agents never finished")
	}
}

func TestAgentTool_PlanCannotLaunchCoder(t *testing.T) {
	c := newBuildCoordinator(t)
	require.Contains(t, subAgentTypes(c.cfg.Config().Agents[config.AgentCoder]), config.AgentCoder)

	tool, err := c.agentTool(t.Context(), c.cfg.Config().Agents[config.AgentPlan])
	require.NoError(t, err)
	require.NoError(t, c.readyWg.Wait())

	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, "session")
	ctx = context.WithValue(ctx, tools.MessageIDContextKey, "message")
	resp, err := tool.Run(ctx, fantasy.ToolCall{
		ID: "call", Name: AgentToolName, Input: `{"prompt": "edit it", "agent_type": "coder"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "not available")
}

// A hook that guards bash or edits must hold when the work is delegated.
func TestBuildTools_CoderSubAgentIsHooked(t *testing.T) {
	c := newBuildCoordinator(t)
	agents := c.cfg.Config().Agents

	built, err := c.buildTools(t.Context(), agents[config.AgentCoder], true)
	require.NoError(t, err)
	require.IsType(t, &hookedTool{}, toolNamed(built, tools.BashToolName))
	require.IsType(t, &hookedTool{}, toolNamed(built, tools.EditToolName))

	built, err = c.buildTools(t.Context(), agents[config.AgentTask], true)
	require.NoError(t, err)
	require.NotEmpty(t, built)
	for _, tool := range built {
		_, hooked := tool.(*hookedTool)
		require.False(t, hooked, tool.Info().Name)
	}
}
