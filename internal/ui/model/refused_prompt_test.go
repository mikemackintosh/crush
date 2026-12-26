package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/message"
)

// Sending empties the editor, so a prompt refused because another window has the
// session was lost with its attachments.
func TestRefusedPromptReturnsToTheEditor(t *testing.T) {
	t.Parallel()
	u, _ := newAttachmentClickTestUI(t)
	u.attachments.Reset()
	u.textarea.SetValue("typed since")
	u.agentBusyCache.set(true)

	cmd := u.restoreRefusedPrompt(promptRefusedMsg{
		content:     "still not working",
		attachments: []message.Attachment{{FileName: "paste_1.png"}},
		err:         agent.ErrSessionInUse,
	})
	require.NotNil(t, cmd, "nothing would say why it was not sent")
	require.Equal(t, "still not working\ntyped since", u.textarea.Value())
	require.Len(t, u.attachments.List(), 1)
	require.False(t, u.agentBusyCache.fresh(time.Hour), "the window would go on showing a run that never began")
}
