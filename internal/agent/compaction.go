package agent

import (
	"charm.land/fantasy/providers/openaicompat"
	"github.com/charmbracelet/crush/internal/agent/hyper"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/discover"
)

// AutoCompactAt returns how many tokens a session may hold before it is
// compacted automatically, or 0 when that never happens. It applies the same
// rule as the agent's stop condition, so a view can show where the line is
// without a second copy of the arithmetic drifting away from it.
func AutoCompactAt(cfg *config.Config) int64 {
	if cfg == nil || (cfg.Options != nil && cfg.Options.DisableAutoSummarize) {
		return 0
	}
	agentCfg := cfg.Agents[config.AgentCoder]
	model := cfg.GetModelByType(agentCfg.Model)
	if model == nil || model.ContextWindow <= 0 {
		return 0
	}
	var reply int64
	if p := cfg.GetProviderForModel(agentCfg.Model); p != nil {
		switch t := string(p.Type); {
		case t == openaicompat.Name, t == hyper.Name, discover.IsKnownCustomProvider(t):
			reply = model.DefaultMaxTokens
			if n := cfg.Models[agentCfg.Model].MaxTokens; n != 0 {
				reply = n
			}
		}
	}
	return model.ContextWindow - compactionThreshold(model.ContextWindow, reply)
}
