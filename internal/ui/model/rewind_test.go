package model

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

type rewindWorkspace struct {
	*testWorkspace
	rewinds int
}

func (w *rewindWorkspace) RewindLastCheckpoint(context.Context, string) (int, error) {
	w.rewinds++
	return 1, nil
}

func newRewindUI(t *testing.T, busy bool) (*UI, *rewindWorkspace) {
	t.Helper()
	u, base := newModeUI(t, uiInputModeCode, busy)
	ws := &rewindWorkspace{testWorkspace: base}
	u.com.Workspace = ws
	return u, ws
}

// runAll runs cmd and everything batched under it.
func runAll(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var all []tea.Msg
		for _, c := range batch {
			all = append(all, runAll(c)...)
		}
		return all
	}
	return []tea.Msg{msg}
}

func TestRewind_WaitsForTheRunToStop(t *testing.T) {
	t.Parallel()
	u, ws := newRewindUI(t, true)
	info := u.rewindLastCheckpoint()().(util.InfoMsg)
	require.Equal(t, util.InfoTypeWarn, info.Type)
	require.Zero(t, ws.rewinds)

	u, ws = newRewindUI(t, false)
	runAll(u.rewindLastCheckpoint())
	require.Equal(t, 1, ws.rewinds)
}

// Escape is pressed repeatedly to cancel runs and close things. That must
// not overwrite files.
func TestDoubleEscapeDoesNotRewind(t *testing.T) {
	t.Parallel()
	u, ws := newRewindUI(t, false)
	u.keyMap = DefaultKeyMap()
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	runAll(u.handleKeyPressMsg(esc))
	msgs := runAll(u.handleKeyPressMsg(esc))
	require.Zero(t, ws.rewinds)
	require.Contains(t, msgs, util.NewInfoMsg("Type /rewind to undo the last turn's file changes"))
}
