package dialog

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

type contextWorkspace struct {
	workspace.Workspace
	msgs []message.Message
	err  error
}

func (w *contextWorkspace) ListMessages(context.Context, string) ([]message.Message, error) {
	return w.msgs, w.err
}
func (w *contextWorkspace) Config() *config.Config { return &config.Config{} }
func (w *contextWorkspace) MCPGetStates() map[string]mcp.ClientInfo {
	return map[string]mcp.ClientInfo{
		"rocketbox": {State: mcp.StateConnected, Counts: mcp.Counts{Tools: 84}},
		"off":       {State: mcp.StateDisabled, Counts: mcp.Counts{Tools: 9}},
	}
}

// contextMessages is a turn with one of everything, sized in tokens.
func contextMessages() []message.Message {
	text := func(tokens int) string { return strings.Repeat("abc ", tokens-1) + "abcd" }
	return []message.Message{
		{ID: "u1", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: text(100)}}},
		{ID: "a1", Role: message.Assistant, Parts: []message.ContentPart{
			message.ReasoningContent{Thinking: text(200)},
			message.TextContent{Text: text(50)},
			message.ToolCall{ID: "t1", Name: "bash", Input: `{"command":"go test ./..."}`},
			message.ToolCall{ID: "t2", Name: "view", Input: `{"file_path":"/tmp/x.go"}`},
			message.ToolCall{ID: "t3", Name: "bash", Input: `{"command":"ls"}`},
		}},
		{ID: "r1", Role: message.Tool, Parts: []message.ContentPart{
			message.ToolResult{ToolCallID: "t1", Content: text(3000)},
			message.ToolResult{ToolCallID: "t2", Content: text(1000)},
			message.ToolResult{ToolCallID: "t3", Content: text(500)},
			message.ToolResult{ToolCallID: "gone", Content: text(9000)},
		}},
	}
}

func contextKinds(r *contextReport) map[string]int64 {
	out := map[string]int64{}
	for _, n := range r.root.children {
		out[n.label] = n.tokens
	}
	return out
}

func TestContextReportSplitsTheCountedTotal(t *testing.T) {
	t.Parallel()
	r := newContextReport(session.Session{PromptTokens: 9000, CompletionTokens: 1000}, contextMessages(), 40000, 30000, "")
	kinds := contextKinds(r)
	require.Equal(t, int64(100), kinds["Your messages"])
	require.Equal(t, int64(200), kinds["Thinking"])
	require.Equal(t, int64(50), kinds["Replies"])
	require.Equal(t, int64(4500), kinds["Tool results"], "a result whose call is gone is not sent")

	// The view must add up to what the header shows, with the part nobody
	// can see from here put on the system prompt.
	var sum int64
	for _, n := range kinds {
		sum += n
	}
	require.Equal(t, int64(10000), sum)
	require.False(t, r.estimated)

	results := r.root.children[len(r.root.children)-1]
	require.Equal(t, "bash", results.children[0].label, "biggest tool first")
	require.Equal(t, int64(3500), results.children[0].tokens)
	require.Equal(t, "bash go test ./...", results.children[0].children[0].label)
}

// Text length can overshoot the real count. The parts then shrink to fit it;
// a negative system prompt or a total above the header's would be nonsense.
func TestContextReportFitsPartsToASmallerTotal(t *testing.T) {
	t.Parallel()
	r := newContextReport(session.Session{PromptTokens: 1000}, contextMessages(), 40000, 0, "")
	var sum int64
	for _, n := range r.root.children {
		require.Positive(t, n.tokens)
		sum += n.tokens
	}
	require.Equal(t, int64(1000), sum)
}

func TestContextReportWithoutACountIsAnEstimate(t *testing.T) {
	t.Parallel()
	r := newContextReport(session.Session{}, contextMessages(), 0, 0, "")
	require.True(t, r.estimated)
	require.NotContains(t, contextKinds(r), "System prompt & tools")
}

// After compaction only the summary and what follows is sent. Counting the
// messages still on screen would show a full window that is nearly empty.
func TestContextReportStartsAtTheSummary(t *testing.T) {
	t.Parallel()
	msgs := append(contextMessages(),
		message.Message{ID: "sum", Role: message.Assistant, Parts: []message.ContentPart{
			message.ReasoningContent{Thinking: strings.Repeat("x", 4000)}, message.TextContent{Text: strings.Repeat("y", 400)},
		}},
		message.Message{ID: "u2", Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "next"}}},
	)
	r := newContextReport(session.Session{SummaryMessageID: "sum"}, msgs, 0, 0, "")
	require.Equal(t, map[string]int64{"Summary of earlier chat": 100, "Your messages": 1}, contextKinds(r))
	require.NotEmpty(t, r.root.children[0].text, "the summary opens straight to its text")

	// Right after compacting only the summary is counted. What the text
	// estimate misses belongs to it, not to a system prompt.
	r = newContextReport(session.Session{SummaryMessageID: "sum", CompletionTokens: 900}, msgs[:4], 0, 0, "")
	require.True(t, r.fresh)
	require.Equal(t, map[string]int64{"Summary of earlier chat": 900}, contextKinds(r))
}

func newContextDialog(t *testing.T, sess session.Session, ws *contextWorkspace) *Context {
	t.Helper()
	sty := styles.CharmtonePantera()
	c, _ := NewContext(&common.Common{Workspace: ws, Styles: &sty}, sess)
	c.HandleMsg(c.Reload(sess)())
	if c.report != nil {
		c.report.window, c.report.compactAt = 40000, 30000
	}
	return c
}

var contextScreen = image.Rect(0, 0, 110, 40)

func settle(c *Context, area image.Rectangle) string {
	scr := uv.NewScreenBuffer(area.Dx(), area.Dy())
	for range 60 {
		c.Draw(scr, area)
		c.HandleMsg(ContextTickMsg{owner: c})
	}
	scr = uv.NewScreenBuffer(area.Dx(), area.Dy())
	c.Draw(scr, area)
	return ansi.Strip(scr.Render())
}

func pressContext(c *Context, keys ...string) Action {
	var a Action
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "end":
			msg = tea.KeyPressMsg{Code: tea.KeyEnd}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		default:
			msg.Code = rune(k[0])
		}
		a = c.HandleMsg(msg)
	}
	return a
}

func TestContextDrillsDownAndBack(t *testing.T) {
	t.Parallel()
	c := newContextDialog(t, session.Session{PromptTokens: 10000}, &contextWorkspace{msgs: contextMessages()})
	out := settle(c, contextScreen)
	require.Contains(t, out, "10.0k of 40.0k tokens · 25% full")
	require.Contains(t, out, "auto-compacts at 30.0k")

	pressContext(c, "end", "enter")
	require.Contains(t, settle(c, contextScreen), "Context › Tool results")
	pressContext(c, "enter", "down", "enter")
	out = settle(c, contextScreen)
	require.Contains(t, out, "› bash › bash ls")
	require.Contains(t, out, "abc abc abc", "an opened part shows its text")

	require.Nil(t, pressContext(c, "esc"))
	require.Nil(t, pressContext(c, "esc"))
	require.Nil(t, pressContext(c, "esc"))
	require.Equal(t, "Tool results", c.selected().label, "going back lands where it left")
	require.Equal(t, ActionClose{}, pressContext(c, "esc"))
}

// The bar, the list and the timeline are all pointing targets, and each has
// to land on what is drawn under the pointer.
func TestContextMouse(t *testing.T) {
	t.Parallel()
	c := newContextDialog(t, session.Session{PromptTokens: 10000}, &contextWorkspace{msgs: contextMessages()})
	out := strings.Split(settle(c, contextScreen), "\n")

	row := func(s string) int {
		for y, l := range out {
			if strings.Contains(l, s) {
				return y
			}
		}
		t.Fatalf("no %q on screen", s)
		return 0
	}
	c.HandleMsg(tea.MouseMotionMsg{X: 40, Y: row("▌ Thinking")})
	require.Equal(t, "Thinking", c.selected().label)

	last := lastIndex(c.barCells, len(c.items())-1)
	c.HandleMsg(tea.MouseMotionMsg{X: c.barArea.Min.X + last, Y: c.barArea.Min.Y})
	require.Equal(t, "Tool results", c.selected().label)
	c.HandleMsg(tea.MouseMotionMsg{X: c.barArea.Max.X - 1, Y: c.barArea.Min.Y})
	require.Equal(t, "Tool results", c.selected().label, "free room selects nothing")

	c.HandleMsg(tea.MouseClickMsg{X: 40, Y: row("▌ Tool results"), Button: tea.MouseLeft})
	require.Len(t, c.path, 1)

	c.HandleMsg(tea.MouseClickMsg{X: c.tabArea.Min.X + 1, Y: c.tabArea.Min.Y, Button: tea.MouseLeft})
	settle(c, contextScreen)
	require.True(t, c.charting())
	c.HandleMsg(tea.MouseMotionMsg{X: c.bodyArea.Min.X, Y: c.bodyArea.Min.Y})
	require.Zero(t, c.column)
	c.HandleMsg(tea.MouseMotionMsg{X: c.bodyArea.Max.X - 1, Y: c.bodyArea.Min.Y})
	require.Equal(t, c.columns-1, c.column)
}

func TestContextTimelineOpensAMoment(t *testing.T) {
	t.Parallel()
	c := newContextDialog(t, session.Session{PromptTokens: 10000}, &contextWorkspace{msgs: contextMessages()})
	settle(c, contextScreen)
	pressContext(c, "tab")
	require.Contains(t, settle(c, contextScreen), "Part 9 of 9 · +500 · mostly tool results: bash ls")
	pressContext(c, "left", "left", "enter")
	settle(c, contextScreen)
	require.Equal(t, "bash go test ./...", c.selected().label)

	// New messages must not close what was opened.
	c.HandleMsg(c.Reload(session.Session{PromptTokens: 12000})())
	require.Len(t, c.path, 1)
	pressContext(c, "esc")
	require.True(t, c.charting())
}

// Compacting throws context away, so one stray key must not do it.
func TestContextCompactAsksTwice(t *testing.T) {
	t.Parallel()
	c := newContextDialog(t, session.Session{ID: "s1", PromptTokens: 10000}, &contextWorkspace{msgs: contextMessages()})
	require.Nil(t, pressContext(c, "c"))
	require.Contains(t, settle(c, contextScreen), "Press c again")
	require.Nil(t, pressContext(c, "down", "c"), "any other key takes it back")
	require.Nil(t, pressContext(c, "esc"), "esc takes it back without closing")
	require.Nil(t, pressContext(c, "c"))
	require.Equal(t, ActionSummarize{SessionID: "s1"}, pressContext(c, "c"))
}

// The bar drains from the old size to the new one when the summary lands.
func TestContextDrainsAfterCompaction(t *testing.T) {
	t.Parallel()
	ws := &contextWorkspace{msgs: contextMessages()}
	c := newContextDialog(t, session.Session{PromptTokens: 10000}, ws)
	settle(c, contextScreen)
	pressContext(c, "end", "enter")
	c.SetCompacting(true)
	require.Contains(t, settle(c, contextScreen), "Compacting")
	require.Nil(t, pressContext(c, "c", "c"), "one compaction at a time")

	ws.msgs = append(ws.msgs, message.Message{ID: "sum", Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "short"}}})
	c.HandleMsg(c.Reload(session.Session{SummaryMessageID: "sum", CompletionTokens: 2})())
	require.False(t, c.compacting)
	require.Empty(t, c.path)
	c.advance()
	mid := c.shown["root"]
	require.Greater(t, mid, 2.0)
	require.Less(t, mid, 10000.0)
	require.Contains(t, settle(c, contextScreen), "│ 2 tokens")
	require.Zero(t, c.shown["kind:7"])
}

func TestContextIgnoresStaleMessages(t *testing.T) {
	t.Parallel()
	ws := &contextWorkspace{msgs: contextMessages()}
	c := newContextDialog(t, session.Session{PromptTokens: 10000}, ws)
	require.Nil(t, c.HandleMsg(ContextTickMsg{owner: &Context{}}), "a closed dialog's clock must not start a second one")

	older, newer := c.Reload(session.Session{PromptTokens: 5000}), c.Reload(session.Session{PromptTokens: 20000})
	c.HandleMsg(newer())
	c.HandleMsg(older())
	require.Equal(t, int64(20000), c.report.total)
}

func TestContextShowsALoadError(t *testing.T) {
	t.Parallel()
	c := newContextDialog(t, session.Session{}, &contextWorkspace{err: errors.New("disk gone")})
	require.Contains(t, settle(c, contextScreen), "disk gone")
	require.Equal(t, ActionClose{}, pressContext(c, "esc"))
}

// Every view, at every size a terminal can take, stays inside its frame and
// survives any key.
func TestContextFitsEverySize(t *testing.T) {
	t.Parallel()
	for _, w := range []int{1, 8, 24, 40, 57, 80, 200} {
		for _, h := range []int{1, 6, 12, 18, 24, 60} {
			for _, msgs := range [][]message.Message{nil, contextMessages()} {
				c := newContextDialog(t, session.Session{PromptTokens: 10000}, &contextWorkspace{msgs: msgs})
				area := image.Rect(0, 0, w, h)
				for _, keys := range [][]string{{}, {"end", "enter"}, {"enter"}, {"enter"}, {"right"}, {"left"}, {"tab"}, {"left"}, {"enter"}, {"enter"}} {
					pressContext(c, keys...)
					scr := uv.NewScreenBuffer(w, h)
					for range 3 {
						c.HandleMsg(ContextTickMsg{owner: c})
						c.Draw(scr, area)
					}
				}
				if w == 80 && h >= 24 {
					for _, l := range strings.Split(settle(c, area), "\n") {
						if l = strings.TrimSpace(l); strings.HasPrefix(l, "│") {
							require.True(t, strings.HasSuffix(l, "│"), "broken frame at %dx%d: %q", w, h, l)
						}
					}
				}
			}
		}
	}
}

// Message text reaches the screen here, escape sequences included.
func TestContextPrintable(t *testing.T) {
	t.Parallel()
	require.Equal(t, "red  x", contextPrintable("\x1b[31mred\x1b[0m\x07  \rx"))
	require.Equal(t, "a b", contextOneLine("a\n\tb"))
}

func TestFormatContextTokens(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{950: "950", 12345: "12.3k", 1_200_000: "1.2M"} {
		require.Equal(t, want, formatContextTokens(n), fmt.Sprint(n))
	}
}
