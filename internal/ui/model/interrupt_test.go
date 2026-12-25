package model

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/stretchr/testify/require"
)

func pressCtrlC(m *UI) {
	m.handleKeyPressMsg(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
}

func quitOpen(m *UI) bool { return m.dialog.ContainsDialog(dialog.QuitID) }

// One press undoes one thing, nearest first, and the help line always names
// the next one. Quitting comes only when nothing is left.
func TestCtrlC_ClearsInputThenQueueThenStopsThenQuits(t *testing.T) {
	pinTTLs(t)
	ws := &countingWorkspace{ready: true, queued: []string{"next"}}
	m := newBusyUI(ws)
	warmCaches(m, true)
	m.promptQueue = 1
	m.promptQueueItems = []string{"next"}
	m.textarea.SetValue("half a thought")
	ws.resetCounters()

	require.Equal(t, "clear input", m.quitBinding().Help().Desc)
	pressCtrlC(m)
	require.Empty(t, m.textarea.Value())
	require.Zero(t, ws.clearQueueCalls)
	require.Zero(t, ws.cancelCalls)

	require.Equal(t, "clear queue", m.quitBinding().Help().Desc)
	pressCtrlC(m)
	require.Equal(t, 1, ws.clearQueueCalls)
	require.Zero(t, m.promptQueue)
	require.Zero(t, ws.cancelCalls)

	require.Equal(t, "stop", m.quitBinding().Help().Desc)
	pressCtrlC(m)
	require.Equal(t, 1, ws.cancelCalls, "one press stops the run")
	require.False(t, quitOpen(m))

	// The run still reads as busy here, as one that ignores its
	// cancellation would. Ctrl+c must offer the way out regardless.
	require.True(t, m.isAgentBusy())
	require.Equal(t, "quit", m.quitBinding().Help().Desc)
	pressCtrlC(m)
	require.True(t, quitOpen(m))
	require.Equal(t, 1, ws.cancelCalls)
	require.Zero(t, ws.syncProbes(), "a hot key must not make workspace calls")
}

func TestCtrlC_IdleAndEmptyQuits(t *testing.T) {
	pinTTLs(t)
	ws := &countingWorkspace{ready: true}
	m := newBusyUI(ws)
	warmCaches(m, false)
	pressCtrlC(m)
	require.True(t, quitOpen(m))
	require.Zero(t, ws.cancelCalls)
}

// Clearing is one key, so it has to be undoable.
func TestCtrlC_ClearedTextIsInHistory(t *testing.T) {
	pinTTLs(t)
	m := newBusyUI(&countingWorkspace{ready: true})
	warmCaches(m, false)
	m.promptHistory.messages = []string{"older"}
	m.historyReset()
	m.textarea.SetValue("typed by hand")
	pressCtrlC(m)
	require.True(t, m.historyPrev())
	require.Equal(t, "typed by hand", m.textarea.Value())

	// A recalled message is already there; clearing it adds no duplicate.
	pressCtrlC(m)
	require.Equal(t, []string{"typed by hand", "older"}, m.promptHistory.messages)

	m.textarea.SetValue("ls -la")
	m.bangMode = true
	pressCtrlC(m)
	require.False(t, m.bangMode)
	require.True(t, m.historyPrev())
	require.Equal(t, "ls -la", m.textarea.Value())
	require.True(t, m.bangMode, "a shell command must not come back as a prompt")
}

func TestCtrlC_ClearsAttachments(t *testing.T) {
	pinTTLs(t)
	m := newBusyUI(&countingWorkspace{ready: true})
	warmCaches(m, false)
	m.attachments.Update(message.Attachment{FileName: "shot.png", MimeType: "image/png"})
	require.Len(t, m.attachments.List(), 1)
	pressCtrlC(m)
	require.Empty(t, m.attachments.List())
	require.False(t, quitOpen(m))
}

// A shell command is stopped the same way, even before the agent is ready.
func TestCtrlC_StopsShellCommand(t *testing.T) {
	pinTTLs(t)
	ws := &countingWorkspace{}
	m := newBusyUI(ws)
	warmCaches(m, false)
	m.agentReady = false
	ctx, cancel := context.WithCancel(t.Context())
	m.bangCancel = cancel
	pressCtrlC(m)
	require.Error(t, ctx.Err())
	require.Nil(t, m.bangCancel)
	require.False(t, quitOpen(m))
	require.Zero(t, ws.cancelCalls)
}

// A new prompt sent right after a stop is a new run, and ctrl+c stops it.
func TestCtrlC_StopsARunStartedRightAfterAStop(t *testing.T) {
	pinTTLs(t)
	ws := &countingWorkspace{ready: true}
	m := newBusyUI(ws)
	warmCaches(m, true)
	pressCtrlC(m)
	require.WithinDuration(t, time.Now(), m.stoppedAt, time.Second)
	m.sendMessage("again")
	pressCtrlC(m)
	require.Equal(t, 2, ws.cancelCalls)
	require.False(t, quitOpen(m))
}

// With a dialog covering the editor, ctrl+c keeps its old meaning and leaves
// the hidden draft alone.
func TestCtrlC_InADialogKeepsTheDraft(t *testing.T) {
	pinTTLs(t)
	ws := &countingWorkspace{ready: true}
	m := newBusyUI(ws)
	warmCaches(m, true)
	m.textarea.SetValue("draft")
	m.openQuitDialog()
	require.Equal(t, interruptQuit, m.nextInterrupt())
	pressCtrlC(m)
	require.Equal(t, "draft", m.textarea.Value())
	require.Zero(t, ws.cancelCalls)
}
