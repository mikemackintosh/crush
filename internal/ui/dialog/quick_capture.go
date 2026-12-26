package dialog

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/clipboard"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/attachments"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
)

// QuickCaptureID is the identifier for the quick capture dialog.
const QuickCaptureID = "quick_capture"

// QuickCapture represents a dialog for quickly capturing notes/items to RocketBox.
type QuickCapture struct {
	com         *common.Common
	editor      textarea.Model
	attachments *attachments.Attachments
	keyMap      struct {
		Submit    key.Binding
		Close     key.Binding
		Newline   key.Binding
		PasteImage key.Binding
	}
	help   help.Model
	width  int
	height int
}

var _ Dialog = (*QuickCapture)(nil)

// NewQuickCapture creates a new quick capture dialog.
func NewQuickCapture(com *common.Common) *QuickCapture {
	qc := &QuickCapture{
		com: com,
	}

	ta := textarea.New()
	ta.SetStyles(qc.com.Styles.Editor.Textarea) // Apply themed styles to fix dark background
	ta.Placeholder = "Type your note or paste text/screenshots..."
	ta.CharLimit = 0
	ta.SetWidth(80)
	ta.SetHeight(10)
	ta.DynamicHeight = true
	ta.MinHeight = 5
	ta.MaxHeight = 15
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.Focus() // Focus the textarea so it receives keyboard input
	qc.editor = ta

	qc.keyMap.Submit = key.NewBinding(
		key.WithKeys("ctrl+s"),
		key.WithHelp("ctrl+s", "submit"),
	)
	qc.keyMap.Close = CloseKey
	qc.keyMap.Newline = key.NewBinding(
		key.WithKeys("shift+enter", "alt+enter"),
		key.WithHelp("shift+enter", "newline"),
	)
	qc.keyMap.PasteImage = key.NewBinding(
		key.WithKeys("ctrl+v"),
		key.WithHelp("ctrl+v", "paste image"),
	)

	// Initialize attachments component with themed styles.
	qc.attachments = attachments.New(
		attachments.NewRenderer(
			com.Styles.Attachments.Normal,
			com.Styles.Attachments.Deleting,
			com.Styles.Attachments.Image,
			com.Styles.Attachments.Text,
			com.Styles.Attachments.Skill,
			com.Styles.Attachments.Remove,
		),
		attachments.Keymap{
			DeleteMode: key.NewBinding(key.WithKeys("delete")),
			DeleteAll:  key.NewBinding(key.WithKeys("ctrl+backspace")),
			Escape:     key.NewBinding(key.WithKeys("esc")),
		},
	)

	qc.help = help.New()
	qc.help.ShortSeparator = " · "

	return qc
}

// ID implements [Dialog].
func (*QuickCapture) ID() string {
	return QuickCaptureID
}

// HandleMsg implements [Dialog].
func (qc *QuickCapture) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, qc.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, qc.keyMap.Submit):
			text := strings.TrimSpace(qc.editor.Value())
			attList := qc.attachments.List()
			if text == "" && len(attList) == 0 {
				return nil
			}
			return ActionQuickCapture{
				Text:        text,
				Attachments: attList,
			}
		case key.Matches(msg, qc.keyMap.PasteImage):
			// Return command to paste image from clipboard.
			return ActionCmd{qc.pasteImageFromClipboard}
		case key.Matches(msg, qc.keyMap.Newline):
			var cmd tea.Cmd
			qc.editor, cmd = qc.editor.Update(msg)
			return ActionCmd{cmd}
		default:
			var cmd tea.Cmd
			qc.editor, cmd = qc.editor.Update(msg)
			if cmd != nil {
				return ActionCmd{cmd}
			}
			return nil
		}
	case tea.PasteMsg:
		var cmd tea.Cmd
		qc.editor, cmd = qc.editor.Update(msg)
		if cmd != nil {
			return ActionCmd{cmd}
		}
		return nil
	case message.Attachment:
		// Handle attachment added via paste or file picker.
		qc.attachments.Update(msg)
		return nil
	}
	return nil
}

// Draw implements [Dialog].
func (qc *QuickCapture) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := qc.com.Styles
	
	width := min(100, area.Dx()-20)
	qc.width = width
	qc.editor.SetWidth(width - 4)

	contentStyle := t.Dialog.View.Width(width).Padding(1, 2)
	
	title := common.DialogTitle(t, "Quick Capture", width-4, t.Dialog.TitleGradFromColor, t.Dialog.TitleGradToColor)
	title = t.Dialog.Title.Render(title)

	hint := t.Dialog.SecondaryText.Render("Press ctrl+s to submit, esc to cancel")

	parts := []string{
		title,
		"",
		qc.editor.View(),
	}

	attList := qc.attachments.List()
	if len(attList) > 0 {
		parts = append(parts, "")
		parts = append(parts, qc.attachments.Render(qc.width-4))
	}

	parts = append(parts, "", hint)

	content := lipgloss.JoinVertical(lipgloss.Left, parts...)
	rendered := contentStyle.Render(content)

	DrawCenter(scr, area, rendered)
	return nil
}

// ShortHelp implements [help.KeyMap].
func (qc *QuickCapture) ShortHelp() []key.Binding {
	return []key.Binding{
		qc.keyMap.Submit,
		qc.keyMap.Close,
	}
}

// FullHelp implements [help.KeyMap].
func (qc *QuickCapture) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{qc.keyMap.Submit, qc.keyMap.Close},
	}
}

// SetSize sets the dialog dimensions.
func (qc *QuickCapture) SetSize(width, height int) {
	qc.width = width
	qc.height = height
	qc.editor.SetWidth(width - 4)
}

// pasteImageFromClipboard reads image data from the system clipboard and returns an attachment message.
func (qc *QuickCapture) pasteImageFromClipboard() tea.Msg {
	imageData, err := clipboard.Read(clipboard.FormatImage)
	if err != nil || len(imageData) == 0 {
		return nil // No image in clipboard
	}

	name := fmt.Sprintf("paste_%d.png", len(qc.attachments.List())+1)
	
	return message.Attachment{
		FilePath: name,
		FileName: name,
		MimeType: "image/png",
		Content:  imageData,
	}
}