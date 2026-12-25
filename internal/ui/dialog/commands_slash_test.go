package dialog

import (
	"testing"

	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

// Typing "/" in an empty prompt opens the palette, so "/compact" and enter
// runs whatever the palette ranks first for "compact".
func TestCommandsPaletteFindsContextCommands(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	for query, want := range map[string]Action{
		"compact":   ActionSummarize{SessionID: "s1"},
		"summarize": ActionSummarize{SessionID: "s1"},
		"context":   ActionOpenDialog{ContextID},
	} {
		c, err := NewCommands(&common.Common{Workspace: &contextWorkspace{}, Styles: &sty}, "s1", true, true, true, nil, nil)
		require.NoError(t, err)
		c.windowWidth = 200 // Every optional command present.
		c.setCommandItems(c.selected)
		c.list.SetFilter(query)
		c.list.SetSelected(0)
		item, ok := c.list.SelectedItem().(*CommandItem)
		require.True(t, ok, query)
		require.Equal(t, want, item.Action(), query)
	}
}
