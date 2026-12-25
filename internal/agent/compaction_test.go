package agent

import (
	"testing"

	"charm.land/catwalk/pkg/catwalk"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/stretchr/testify/require"
)

// The marker in the context view comes from here. It has to match where the
// agent really stops, including the reply it reserves for servers that count
// max_tokens against the window.
func TestAutoCompactAt(t *testing.T) {
	t.Parallel()
	cfg := func(typ catwalk.Type, maxTokens int64) *config.Config {
		return &config.Config{
			Options: &config.Options{},
			Agents:  map[string]config.Agent{config.AgentCoder: {Model: config.SelectedModelTypeLarge}},
			Models: map[config.SelectedModelType]config.SelectedModel{
				config.SelectedModelTypeLarge: {Provider: "p", Model: "m", MaxTokens: maxTokens},
			},
			Providers: csync.NewMapFrom(map[string]config.ProviderConfig{"p": {
				ID: "p", Type: typ, Models: []catwalk.Model{{ID: "m", ContextWindow: 400000, DefaultMaxTokens: 32768}},
			}}),
		}
	}
	require.Equal(t, int64(400000-32768-20000), AutoCompactAt(cfg(catwalk.TypeOpenAICompat, 0)))
	require.Equal(t, int64(400000-8000-20000), AutoCompactAt(cfg(catwalk.TypeOpenAICompat, 8000)))
	require.Equal(t, int64(400000-20000), AutoCompactAt(cfg(catwalk.TypeAnthropic, 0)))

	off := cfg(catwalk.TypeOpenAICompat, 0)
	off.Options.DisableAutoSummarize = true
	require.Zero(t, AutoCompactAt(off))
	require.Zero(t, AutoCompactAt(&config.Config{}))
}
