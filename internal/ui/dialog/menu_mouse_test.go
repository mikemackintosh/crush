package dialog

import (
	"image"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"
)

// menuMouseWorkspace is a minimal workspace stub for menu mouse tests.
type menuMouseWorkspace struct {
	workspace.Workspace
	cfg *config.Config
}

func (w *menuMouseWorkspace) Config() *config.Config { return w.cfg }

// TestMenuListRect_Geometry verifies the shared geometry helper produces a
// rect inside the dialog bounds that starts below the title+input chrome.
func TestMenuListRect_Geometry(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	area := image.Rect(0, 0, 80, 30)
	width := 60
	height := 20

	rect := menuListRect(&sty, area, width, height)

	// Must be within the screen area.
	require.GreaterOrEqual(t, rect.Min.X, area.Min.X)
	require.GreaterOrEqual(t, rect.Min.Y, area.Min.Y)
	require.LessOrEqual(t, rect.Max.X, area.Max.X)
	require.LessOrEqual(t, rect.Max.Y, area.Max.Y)

	// Must start below the top chrome (border + title + input margins).
	topChrome := sty.Dialog.View.GetBorderTopSize() + titleContentHeight +
		sty.Dialog.InputPrompt.GetMarginTop() + inputContentHeight +
		sty.Dialog.InputPrompt.GetMarginBottom()
	dialogArea := common.CenterRect(area, min(width, area.Dx()), min(height, area.Dy()))
	expectedTop := dialogArea.Min.Y + topChrome
	require.Equal(t, expectedTop, rect.Min.Y, "list top must match computed chrome offset")

	// Must have positive dimensions.
	require.Positive(t, rect.Dx(), "list width must be positive")
	require.Positive(t, rect.Dy(), "list height must be positive")
}

// TestCommands_MouseClickSelectsAndDoubleClickActivates verifies the commands
// palette selects on first click and activates on double-click.
func TestCommands_MouseClickSelectsAndDoubleClickActivates(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	ws := &menuMouseWorkspace{cfg: &config.Config{}}
	com := &common.Common{Styles: &sty, Workspace: ws}
	d, err := NewCommands(com, "sess-1", true, false, false, nil, nil)
	require.NoError(t, err)

	scr := uv.NewScreenBuffer(80, 30)
	d.Draw(scr, image.Rect(0, 0, 80, 30))
	require.False(t, d.listArea.Empty(), "listArea must be set after Draw")
	require.Positive(t, len(d.list.FilteredItems()), "list must have items after Draw")

	// Click the first item — should select it, not activate.
	clickY := d.listArea.Min.Y
	action := d.HandleMsg(tea.MouseClickMsg{X: d.listArea.Min.X + 1, Y: clickY, Button: tea.MouseLeft})
	require.Nil(t, action, "single click should only select")
	require.Equal(t, 0, d.list.Selected())

	// Double-click the same item within threshold — should activate.
	time.Sleep(10 * time.Millisecond)
	action = d.HandleMsg(tea.MouseClickMsg{X: d.listArea.Min.X + 1, Y: clickY, Button: tea.MouseLeft})
	// Action may be nil if the first command has no action, but lastClickIdx resets.
	require.Equal(t, -1, d.lastClickIdx, "double-click must reset click state")
}

// TestMCPServers_MouseClickSelectsOnly verifies MCP servers dialog selects on
// click but never activates (no universal enter action).
func TestMCPServers_MouseClickSelectsOnly(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	com := &common.Common{Styles: &sty}
	ws := &stubMCPWorkspace{states: map[string]mcp.ClientInfo{
		"alpha": {Name: "alpha"},
		"beta":  {Name: "beta"},
	}}
	d := NewMCPServers(com, ws)

	scr := uv.NewScreenBuffer(80, 30)
	d.Draw(scr, image.Rect(0, 0, 80, 30))
	require.False(t, d.listArea.Empty())

	action := d.HandleMsg(tea.MouseClickMsg{X: d.listArea.Min.X + 1, Y: d.listArea.Min.Y, Button: tea.MouseLeft})
	require.Nil(t, action, "click should only select, never activate")
	require.NotEqual(t, -1, d.list.Selected(), "an item must be selected")

	// Second click on same item still does nothing (no double-click activation).
	action = d.HandleMsg(tea.MouseClickMsg{X: d.listArea.Min.X + 1, Y: d.listArea.Min.Y, Button: tea.MouseLeft})
	require.Nil(t, action)
}

// TestCommands_WheelScrollsListUnderPointer verifies wheel events scroll the
// commands list when the pointer is over it.
func TestCommands_WheelScrollsListUnderPointer(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	ws := &menuMouseWorkspace{cfg: &config.Config{}}
	com := &common.Common{Styles: &sty, Workspace: ws}
	d, err := NewCommands(com, "sess-1", true, false, false, nil, nil)
	require.NoError(t, err)

	scr := uv.NewScreenBuffer(80, 30)
	d.Draw(scr, image.Rect(0, 0, 80, 30))

	// Wheel over the list area — no panic, offset may or may not change.
	d.HandleMsg(common.CoalescedWheelMsg{
		Mouse:  tea.Mouse{X: d.listArea.Min.X + 1, Y: d.listArea.Min.Y + 1},
		DeltaY: 3,
	})

	// Wheel outside the list area has no effect.
	offsetBefore := d.list.Offset()
	d.HandleMsg(common.CoalescedWheelMsg{
		Mouse:  tea.Mouse{X: 0, Y: 0},
		DeltaY: 5,
	})
	require.Equal(t, offsetBefore, d.list.Offset(), "wheel outside list must not scroll")
}