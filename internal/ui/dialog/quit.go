package dialog

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
)

// QuitID is the identifier for the quit dialog.
const QuitID = "quit"

// Quit represents a confirmation dialog for quitting the application.
type Quit struct {
	com        *common.Common
	selectedNo bool // true if "No" button is selected
	keyMap     struct {
		LeftRight,
		EnterSpace,
		Yes,
		No,
		Tab,
		Close,
		Quit key.Binding
	}

	// Mouse hit detection state.
	buttonCompositor *lipgloss.Compositor
	buttonOpts       []common.ButtonOpts
	buttonSpacing    string
}

var _ Dialog = (*Quit)(nil)

// NewQuit creates a new quit confirmation dialog.
func NewQuit(com *common.Common) *Quit {
	q := &Quit{
		com:        com,
		selectedNo: true,
	}
	q.keyMap.LeftRight = key.NewBinding(
		key.WithKeys("left", "right"),
		key.WithHelp("←/→", "switch options"),
	)
	q.keyMap.EnterSpace = key.NewBinding(
		key.WithKeys("enter", " "),
		key.WithHelp("enter/space", "confirm"),
	)
	q.keyMap.Yes = key.NewBinding(
		key.WithKeys("y", "Y", "ctrl+c"),
		key.WithHelp("y/Y/ctrl+c", "yes"),
	)
	q.keyMap.No = key.NewBinding(
		key.WithKeys("n", "N"),
		key.WithHelp("n/N", "no"),
	)
	q.keyMap.Tab = key.NewBinding(
		key.WithKeys("tab"),
		key.WithHelp("tab", "switch options"),
	)
	q.keyMap.Close = CloseKey
	q.keyMap.Quit = key.NewBinding(
		key.WithKeys("ctrl+c"),
		key.WithHelp("ctrl+c", "quit"),
	)
	return q
}

// ID implements [Model].
func (*Quit) ID() string {
	return QuitID
}

// HandleMsg implements [Model].
func (q *Quit) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return q.handleMouseClick(msg)
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, q.keyMap.Quit):
			return ActionQuit{}
		case key.Matches(msg, q.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, q.keyMap.LeftRight, q.keyMap.Tab):
			q.selectedNo = !q.selectedNo
		case key.Matches(msg, q.keyMap.EnterSpace):
			if !q.selectedNo {
				return ActionQuit{}
			}
			return ActionClose{}
		case key.Matches(msg, q.keyMap.Yes):
			return ActionQuit{}
		case key.Matches(msg, q.keyMap.No, q.keyMap.Close):
			return ActionClose{}
		}
	}

	return nil
}

// handleMouseClick checks if a click hit a button and responds immediately.
func (q *Quit) handleMouseClick(msg tea.MouseClickMsg) Action {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	idx := common.HitButtonIndex(q.buttonCompositor, msg.X, msg.Y)
	if idx < 0 || idx >= 2 {
		return nil
	}
	if idx == 0 {
		// "Yep!" clicked.
		return ActionQuit{}
	}
	// "Nope" clicked.
	return ActionClose{}
}

// Draw implements [Dialog].
func (q *Quit) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	const (
		question    = "Are you sure you want to quit?"
		hintLineOne = "To quit without confirmation"
		hintLineTwo = "press ctrl+c twice."
	)
	var (
		baseStyle = q.com.Styles.Dialog.Quit.Content
		hintStyle = q.com.Styles.Dialog.Quit.Hint
	)
	buttonOpts := []common.ButtonOpts{
		{Text: "Yep!", Selected: !q.selectedNo, Padding: 3},
		{Text: "Nope", Selected: q.selectedNo, Padding: 3},
	}
	spacing := " "
	buttons := common.ButtonGroup(q.com.Styles, buttonOpts, spacing)
	content := baseStyle.Render(
		lipgloss.JoinVertical(
			lipgloss.Center,
			question,
			"",
			buttons,
			"",
			hintStyle.Render(hintLineOne),
			hintStyle.Render(hintLineTwo),
		),
	)

	frameStyle := q.com.Styles.Dialog.Quit.Frame
	maxWidth := area.Dx() - frameStyle.GetHorizontalBorderSize()
	if maxWidth < lipgloss.Width(content) {
		frameStyle = frameStyle.Padding(1, 0)
	}
	view := frameStyle.Render(content)

	// Compute absolute position of buttons for click detection.
	viewHeight := lipgloss.Height(view)
	viewWidth := lipgloss.Width(view)
	viewX := (area.Dx() - viewWidth) / 2
	viewY := (area.Dy() - viewHeight) / 2

	// Buttons are on line 3 (question + blank + buttons).
	// Add frame padding.
	frameTop := frameStyle.GetVerticalFrameSize() / 2
	buttonY := viewY + frameTop + 2 // question line + blank line

	// Buttons are centered within the content.
	buttonsRenderedWidth := lipgloss.Width(buttons)
	contentStartX := viewX + frameStyle.GetHorizontalFrameSize()
	buttonX := contentStartX + (lipgloss.Width(content)-buttonsRenderedWidth)/2

	// Store compositor info and build hit detection compositor.
	q.buttonOpts = buttonOpts
	q.buttonSpacing = spacing
	q.buttonCompositor = common.ButtonHitCompositor(
		q.com.Styles, q.buttonOpts, q.buttonSpacing, buttonX, buttonY,
	)

	DrawCenter(scr, area, view)
	return nil
}

// ShortHelp implements [help.KeyMap].
func (q *Quit) ShortHelp() []key.Binding {
	return []key.Binding{
		q.keyMap.LeftRight,
		q.keyMap.EnterSpace,
	}
}

// FullHelp implements [help.KeyMap].
func (q *Quit) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{q.keyMap.LeftRight, q.keyMap.EnterSpace, q.keyMap.Yes, q.keyMap.No},
		{q.keyMap.Tab, q.keyMap.Close},
	}
}
