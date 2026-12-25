package model

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// compaction remembers what a session looked like when its compaction
// started, so the end can be recognised and reported.
type compaction struct {
	sessionID string
	summaryID string
	tokens    int64
}

// compactFinishedMsg reports that the workspace call for a compaction
// returned, with the session as it is then. The session event carrying the
// summary may come before it, since the call also runs any prompts queued
// meanwhile, or after it, since events travel separately. Whichever is first
// announces the result.
type compactFinishedMsg struct {
	started *compaction
	session session.Session
	err     error
}

// compactSession replaces the current session's context with a summary.
// Shared by /compact, the palette and the context dialog.
func (m *UI) compactSession() tea.Cmd {
	if !m.hasSession() {
		return util.ReportWarn("Nothing to compact yet; send a message first")
	}
	if m.isAgentBusy() || m.compacting != nil {
		return util.ReportWarn("Agent is busy; wait for it or stop it with ctrl+c, then compact")
	}
	started := &compaction{
		sessionID: m.session.ID,
		summaryID: m.session.SummaryMessageID,
		tokens:    m.session.PromptTokens + m.session.CompletionTokens,
	}
	m.compacting = started
	if d := m.contextDialog(); d != nil {
		d.SetCompacting(true)
	}
	return func() tea.Msg {
		err := m.com.Workspace.AgentSummarize(context.Background(), started.sessionID)
		msg := compactFinishedMsg{started: started, err: err}
		if err == nil {
			msg.session, msg.err = m.com.Workspace.GetSession(context.Background(), started.sessionID)
		}
		return msg
	}
}

// handleCompactFinished ends a compaction the session event has not ended
// already, including one that failed or was stopped.
func (m *UI) handleCompactFinished(msg compactFinishedMsg) tea.Cmd {
	var cmd tea.Cmd
	if msg.err == nil {
		cmd = m.announceCompaction(msg.session)
	}
	if m.compacting == msg.started {
		m.compacting = nil
		if d := m.contextDialog(); d != nil {
			d.SetCompacting(false)
		}
	}
	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		return util.ReportError(msg.err)
	}
	return cmd
}

// sessionContextChanged keeps an open context dialog live and announces the
// end of a compaction.
func (m *UI) sessionContextChanged(sess session.Session) tea.Cmd {
	var cmds []tea.Cmd
	if d := m.contextDialog(); d != nil {
		cmds = append(cmds, d.Reload(sess))
	}
	return tea.Batch(append(cmds, m.announceCompaction(sess))...)
}

// announceCompaction reports the compaction in progress as done if sess has
// its summary.
func (m *UI) announceCompaction(sess session.Session) tea.Cmd {
	s := m.compacting
	if s == nil || s.sessionID != sess.ID || s.summaryID == sess.SummaryMessageID {
		return nil
	}
	m.compacting = nil
	if d := m.contextDialog(); d != nil {
		d.SetCompacting(false)
	}
	return util.ReportInfo(fmt.Sprintf("Compacted: %s → %s tokens",
		common.FormatCredits(int(s.tokens)), common.FormatCredits(int(sess.PromptTokens+sess.CompletionTokens))))
}

func (m *UI) contextDialog() *dialog.Context {
	d, _ := m.dialog.Dialog(dialog.ContextID).(*dialog.Context)
	return d
}

// openContextDialog shows what fills the current session's context window.
func (m *UI) openContextDialog() tea.Cmd {
	if !m.hasSession() {
		return util.ReportWarn("No context yet; send a message first")
	}
	if m.contextDialog() != nil {
		m.dialog.BringToFront(dialog.ContextID)
		return nil
	}
	d, cmd := dialog.NewContext(m.com, *m.session)
	d.SetCompacting(m.compacting != nil)
	m.dialog.OpenDialog(d)
	return cmd
}

// updateContextDialog delivers the dialog's own messages even when another
// dialog covers it, since one lost tick would freeze it for good.
func (m *UI) updateContextDialog(msg tea.Msg) tea.Cmd {
	d := m.contextDialog()
	if d == nil {
		return nil
	}
	if a, ok := d.HandleMsg(msg).(dialog.ActionCmd); ok {
		return a.Cmd
	}
	return nil
}
