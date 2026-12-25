package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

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

// agentTool lets parent hand work to a sub-agent.
func (c *coordinator) agentTool(ctx context.Context, parent config.Agent) (fantasy.AgentTool, error) {
	// Pre-build agents for each supported type so we can select at call time.
	taskCfg, hasTask := c.cfg.Config().Agents[config.AgentTask]
	coderCfg, hasCoder := c.cfg.Config().Agents[config.AgentCoder]
	planCfg, hasPlan := c.cfg.Config().Agents[config.AgentPlan]
	// Only the coder may start a coder. Planning is read-only, and would not
	// be if it could delegate the edits.
	hasCoder = hasCoder && parent.ID == config.AgentCoder

	if !hasTask && !hasCoder && !hasPlan {
		return nil, errors.New("no agent configurations found")
	}

	taskPromptTpl, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	coderPromptTpl, err := coderPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	planPromptTpl, err := planPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}

	var taskAgent, coderAgent, planAgent SessionAgent
	if hasTask {
		taskAgent, err = c.buildAgent(ctx, taskPromptTpl, taskCfg, true)
		if err != nil {
			return nil, fmt.Errorf("build task agent: %w", err)
		}
	}
	if hasCoder {
		coderAgent, err = c.buildAgent(ctx, coderPromptTpl, coderCfg, true)
		if err != nil {
			return nil, fmt.Errorf("build coder agent: %w", err)
		}
	}
	if hasPlan {
		planAgent, err = c.buildAgent(ctx, planPromptTpl, planCfg, true)
		if err != nil {
			return nil, fmt.Errorf("build plan agent: %w", err)
		}
	}

	return fantasy.NewParallelAgentTool(
		AgentToolName,
		agentToolDescription,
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

			// Select agent based on agent_type parameter.
			var selectedAgent SessionAgent
			title := "New Agent Session"
			switch params.AgentType {
			case "coder":
				if coderAgent != nil {
					selectedAgent = coderAgent
					title = "Coder Agent"
				}
			case "plan":
				if planAgent != nil {
					selectedAgent = planAgent
					title = "Plan Agent"
				}
			default: // "task" or empty
				if taskAgent != nil {
					selectedAgent = taskAgent
					title = "Task Agent"
				} else if coderAgent != nil {
					selectedAgent = coderAgent
					title = "Coder Agent"
				} else if planAgent != nil {
					selectedAgent = planAgent
					title = "Plan Agent"
				}
			}

			if selectedAgent == nil {
				return fantasy.NewTextErrorResponse("no suitable agent configuration available"), nil
			}

			return c.runSubAgent(ctx, subAgentParams{
				Agent:          selectedAgent,
				SessionID:      sessionID,
				AgentMessageID: agentMessageID,
				ToolCallID:     call.ID,
				Prompt:         params.Prompt,
				SessionTitle:   title,
			})
		},
	), nil
}
