package model

import (
	"context"
	"errors"
	"testing"

	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"

	tea "charm.land/bubbletea/v2"
)

type compactWorkspace struct {
	countingWorkspace
	compacted []string
	after     session.Session // What GetSession returns.
	err       error
}

func (w *compactWorkspace) AgentSummarize(_ context.Context, id string) error {
	w.compacted = append(w.compacted, id)
	return w.err
}
func (w *compactWorkspace) GetSession(context.Context, string) (session.Session, error) {
	return w.after, nil
}
func (w *compactWorkspace) Config() *config.Config { return &config.Config{} }
func (w *compactWorkspace) ListMessages(context.Context, string) ([]message.Message, error) {
	return nil, nil
}
func (w *compactWorkspace) MCPGetStates() map[string]mcp.ClientInfo { return nil }

func newCompactUI(t *testing.T, busy bool) (*UI, *compactWorkspace) {
	t.Helper()
	pinTTLs(t)
	m := newBusyUI(&countingWorkspace{ready: true})
	ws := &compactWorkspace{countingWorkspace: countingWorkspace{ready: true}}
	m.com.Workspace = ws
	warmCaches(m, busy)
	m.session.PromptTokens = 367048
	return m, ws
}

func TestSlashCompact(t *testing.T) {
	m, ws := newCompactUI(t, false)
	done := m.sendMessage("/compact")()
	require.Equal(t, []string{"s1"}, ws.compacted, "the command must not be sent to the model as a prompt")
	require.NotNil(t, m.compacting)

	// The summary arrives as a session event, before the call returns.
	after := *m.session
	after.SummaryMessageID, after.PromptTokens, after.CompletionTokens = "sum", 0, 4100
	msg := m.sessionContextChanged(after)()
	require.Contains(t, msg.(util.InfoMsg).Msg, "367,048 → 4,100")
	require.Nil(t, m.compacting)
	require.Nil(t, m.handleCompactFinished(done.(compactFinishedMsg)))
}

// Events travel separately from the call, so the call can return first. The
// result must be announced then too, and only once.
func TestSlashCompact_CallReturnsBeforeTheEvent(t *testing.T) {
	m, ws := newCompactUI(t, false)
	ws.after = session.Session{ID: "s1", SummaryMessageID: "sum", CompletionTokens: 4100}
	done := m.sendMessage("/compact")().(compactFinishedMsg)
	require.Contains(t, m.handleCompactFinished(done)().(util.InfoMsg).Msg, "367,048 → 4,100")
	require.Nil(t, m.sessionContextChanged(ws.after))
}

// While a run is going the summary would race it, and a second compaction
// would race the first.
func TestSlashCompact_RefusedWhileBusy(t *testing.T) {
	m, ws := newCompactUI(t, true)
	require.Equal(t, util.InfoTypeWarn, m.sendMessage("/compact")().(util.InfoMsg).Type)
	require.Nil(t, m.compacting)

	warmCaches(m, false)
	m.sendMessage("/compact")
	require.Equal(t, util.InfoTypeWarn, m.sendMessage("/compact")().(util.InfoMsg).Type)
	require.Empty(t, ws.compacted)
}

func TestSlashCompact_RefusesInstructionsAndNoSession(t *testing.T) {
	m, ws := newCompactUI(t, false)
	require.Equal(t, util.InfoTypeWarn, m.sendMessage("/compact keep the plan")().(util.InfoMsg).Type)
	m.session = nil
	require.Equal(t, util.InfoTypeWarn, m.sendMessage("/compact")().(util.InfoMsg).Type)
	require.Equal(t, util.InfoTypeWarn, m.sendMessage("/context")().(util.InfoMsg).Type)
	require.Empty(t, ws.compacted)
}

// A failed compaction has to be possible to retry.
func TestSlashCompact_FailureClears(t *testing.T) {
	m, ws := newCompactUI(t, false)
	ws.err = errors.New("no room")
	msg := m.sendMessage("/compact")().(compactFinishedMsg)
	require.Contains(t, m.handleCompactFinished(msg)().(util.InfoMsg).Msg, "no room")
	require.Nil(t, m.compacting)
}

func TestSlashContext_StaysLive(t *testing.T) {
	m, _ := newCompactUI(t, false)
	open := m.sendMessage("/context")
	require.NotNil(t, m.contextDialog())

	// Its clock keeps going under another dialog. A tick handed to the
	// front one instead would be lost and freeze the view.
	m.openQuitDialog()
	ticked := false
	for _, c := range open().(tea.BatchMsg) {
		if msg, ok := c().(dialog.ContextTickMsg); ok {
			ticked = true
			require.NotNil(t, m.updateContextDialog(msg))
		}
	}
	require.True(t, ticked)
}
