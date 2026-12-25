package model

import (
	"slices"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// stopGrace is how long after stopping a run ctrl+c goes back to meaning
// quit. A run that ignores its cancellation still reads as busy, and without
// this ctrl+c would keep stopping it and never offer a way out.
const stopGrace = 3 * time.Second

// interruptAction is what ctrl+c does next.
type interruptAction int

const (
	interruptQuit interruptAction = iota
	interruptClearInput
	interruptClearQueue
	interruptStop
)

// nextInterrupt picks the ctrl+c action: the nearest thing to undo first,
// and quitting only when there is nothing left. The help line shows the same
// answer.
func (m *UI) nextInterrupt() interruptAction {
	// A dialog or question form covers the editor. Clearing text the user
	// cannot see would be a surprise.
	if m.dialog.HasDialogs() || m.activeInline != nil {
		return interruptQuit
	}
	switch {
	case m.textarea.Value() != "" || m.bangMode || len(m.attachments.List()) > 0:
		return interruptClearInput
	case m.promptQueue > 0 && m.hasSession() && m.agentReady:
		return interruptClearQueue
	case m.canStopRun() && time.Since(m.stoppedAt) > stopGrace:
		return interruptStop
	}
	return interruptQuit
}

// interrupt handles ctrl+c.
func (m *UI) interrupt() tea.Cmd {
	switch m.nextInterrupt() {
	case interruptClearInput:
		return m.clearInput()
	case interruptClearQueue:
		m.clearPromptQueue()
		return nil
	case interruptStop:
		return m.stopRun()
	default:
		return m.openQuitDialog()
	}
}

// quitBinding is the ctrl+c binding labelled with what it does right now.
func (m *UI) quitBinding() key.Binding {
	b := m.keyMap.Quit
	switch m.nextInterrupt() {
	case interruptClearInput:
		b.SetHelp("ctrl+c", "clear input")
	case interruptClearQueue:
		b.SetHelp("ctrl+c", "clear queue")
	case interruptStop:
		b.SetHelp("ctrl+c", "stop")
	}
	return b
}

// clearInput empties the editor. The text goes to the front of the prompt
// history, so the up arrow brings back a message cleared by mistake.
func (m *UI) clearInput() tea.Cmd {
	prevHeight := m.textarea.Height()
	if text := m.textarea.Value(); text != "" {
		if m.bangMode {
			text = "!" + text
		}
		if !slices.Contains(m.promptHistory.messages, text) {
			m.promptHistory.messages = slices.Insert(slices.Clone(m.promptHistory.messages), 0, text)
		}
	}
	if m.completionsOpen {
		m.closeCompletions()
	}
	m.textarea.Reset()
	m.attachments.Reset()
	m.bangMode = false
	m.bangWasEmpty = false
	m.setEditorPrompt(m.yoloModeCached())
	m.historyReset()
	return m.handleTextareaHeightChange(prevHeight)
}

// clearPromptQueue drops the prompts waiting behind the current run.
func (m *UI) clearPromptQueue() {
	m.com.Workspace.AgentClearQueue(m.session.ID)
	m.promptQueue = 0
	m.promptQueueItems = nil
	m.promptQueueCheckedAt = time.Now()
	// Bump the queue generation so a fetch started before this clear
	// cannot land and repopulate the pill we just emptied.
	m.invalidatePromptQueue()
	m.updateLayoutAndSize()
}

// canStopRun reports whether there is a run or shell command to stop. It
// reads only memoized state: AgentIsReady is an HTTP round-trip in
// client/server mode.
func (m *UI) canStopRun() bool {
	return m.bangCancel != nil || (m.isAgentBusy() && m.hasSession() && m.agentReady)
}

// stopRun cancels the running shell command and agent run at once.
func (m *UI) stopRun() tea.Cmd {
	m.isCanceling = false
	m.stoppedAt = time.Now()

	if m.bangCancel != nil {
		m.bangCancel()
		m.bangCancel = nil
	}
	if m.hasSession() && m.agentReady {
		m.com.Workspace.AgentCancel(m.session.ID)
	}
	// Stop the spinning todo indicator and drop the memoized busy state the
	// cancel just changed; the pill re-renders now from last-known state and
	// again when the off-thread refresh (and the agent's own events) land.
	m.todoIsSpinning = false
	m.invalidateBusyCaches()
	m.renderPills()
	return m.dispatchBusyRefresh()
}
