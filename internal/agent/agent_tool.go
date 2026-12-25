package agent

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/config"
)

//go:embed templates/agent_tool.md
var agentToolDescription string

type AgentParams struct {
	Prompt    string `json:"prompt" description:"The task for the agent to perform"`
	AgentType string `json:"agent_type,omitempty" description:"Which agent configuration to use: 'task' (read-only search), 'coder' (full tools), or 'plan' (analysis only). Defaults to 'task'."`
}

const (
	AgentToolName = "agent"
)

// subAgentTypes lists the sub-agents parent may launch. Only the coder may
// launch another coder: planning is read-only, and a coder sub-agent would
// let it edit files and run commands after all.
func subAgentTypes(parent config.Agent) []string {
	types := []string{config.AgentTask, config.AgentPlan}
	if parent.ID == config.AgentCoder {
		types = append(types, config.AgentCoder)
	}
	return types
}

// agentTool builds the tool that launches sub-agents on behalf of parent.
// Sub-agents never get this tool themselves (see buildTools). They are built
// up front, so a sub-agent holding it would build its own without end.
func (c *coordinator) agentTool(ctx context.Context, parent config.Agent) (fantasy.AgentTool, error) {
	workingDir := prompt.WithWorkingDir(c.cfg.WorkingDir())
	prompts := map[string]func(...prompt.Option) (*prompt.Prompt, error){
		config.AgentTask:  taskPrompt,
		config.AgentPlan:  planPrompt,
		config.AgentCoder: coderPrompt,
	}

	types := subAgentTypes(parent)
	agents := make(map[string]SessionAgent, len(types))
	for _, name := range types {
		agentCfg, ok := c.cfg.Config().Agents[name]
		if !ok {
			return nil, fmt.Errorf("%s agent not configured", name)
		}
		systemPrompt, err := prompts[name](workingDir)
		if err != nil {
			return nil, err
		}
		agent, err := c.buildAgent(ctx, systemPrompt, agentCfg, true)
		if err != nil {
			return nil, fmt.Errorf("build %s agent: %w", name, err)
		}
		agents[name] = agent
	}

	description := agentToolDescription
	if !slices.Contains(types, config.AgentCoder) {
		description += "\n\nThe `coder` type is not available to you, because you must not modify anything."
	}

	return fantasy.NewParallelAgentTool(
		AgentToolName,
		description,
		func(ctx context.Context, params AgentParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if params.Prompt == "" {
				return fantasy.NewTextErrorResponse("prompt is required"), nil
			}

			sessionID := tools.GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session id missing from context")
			}

			agentMessageID := tools.GetMessageFromContext(ctx)
			if agentMessageID == "" {
				return fantasy.ToolResponse{}, errors.New("agent message id missing from context")
			}

			name := cmp.Or(params.AgentType, config.AgentTask)
			agent, ok := agents[name]
			if !ok {
				return fantasy.NewTextErrorResponse(fmt.Sprintf(
					"agent_type %q is not available; use one of: %s", name, strings.Join(types, ", "),
				)), nil
			}

			return c.runSubAgent(ctx, subAgentParams{
				Agent:          agent,
				SessionID:      sessionID,
				AgentMessageID: agentMessageID,
				ToolCallID:     call.ID,
				Prompt:         params.Prompt,
				SessionTitle:   c.cfg.Config().Agents[name].Name + " Agent",
			})
		},
	), nil
}
