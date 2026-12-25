package dialog

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/anim"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"
)

const (
	// ContextID is the identifier for the context window dialog.
	ContextID = "context"

	contextMaxWidth  = 104
	contextMaxHeight = 32
	contextMiniBar   = 12
	// contextEase is the share of the remaining distance an animated value
	// covers per frame; about a second to settle at the UI's frame rate.
	contextEase = 0.2
	// contextMaxLines caps how much of an opened text is laid out.
	contextMaxLines = 2000
)

// ContextTickMsg advances the context dialog's animations by one frame. The
// dialog names itself so a tick left over from a closed one is ignored.
type ContextTickMsg struct{ owner *Context }

// ContextLoadedMsg carries a freshly measured context.
type ContextLoadedMsg struct {
	owner  *Context
	seq    int
	report *contextReport
	err    error
}

// Context shows what fills the context window, as a bar and list to drill
// into or as a timeline of how it filled up.
type Context struct {
	com     *common.Common
	help    help.Model
	spinner *anim.Anim

	sessionID string
	report    *contextReport
	err       error
	loadSeq   int

	path     []*contextNode // Opened containers, outermost first.
	leaf     *contextNode   // Opened text, if any.
	sel      int            // Selected child of the current container.
	scroll   int
	timeline bool
	column   int // Selected timeline column.

	armed      bool // Compact was pressed once.
	compacting bool

	// Animation state. Values ease toward their targets each frame.
	frame   int
	shown   map[string]float64
	pointer float64
	reveal  float64

	// Laid out by Draw, for hit testing and scrolling.
	barArea   image.Rectangle
	bodyArea  image.Rectangle
	tabArea   image.Rectangle
	barCells  []int
	columns   int
	leafLines int

	keyMap struct {
		UpDown, LeftRight, Up, Down, Left, Right key.Binding
		PageUp, PageDown, Home, End              key.Binding
		Open, Back, View, Compact, Close         key.Binding
	}
}

var _ Dialog = (*Context)(nil)

// NewContext creates the context dialog and the command that measures the
// session and starts the animation.
func NewContext(com *common.Common, sess session.Session) (*Context, tea.Cmd) {
	c := &Context{com: com, sessionID: sess.ID, shown: map[string]float64{}}
	c.help = help.New()
	c.help.Styles = com.Styles.DialogHelpStyles()
	c.setSpinner("Measuring")

	bind := func(help, desc string, keys ...string) key.Binding {
		return key.NewBinding(key.WithKeys(keys...), key.WithHelp(help, desc))
	}
	c.keyMap.UpDown = bind("↑/↓", "choose", "up", "down")
	c.keyMap.LeftRight = bind("←/→", "move", "left", "right")
	c.keyMap.Up = bind("↑", "up", "up", "k", "ctrl+p")
	c.keyMap.Down = bind("↓", "down", "down", "j", "ctrl+n")
	c.keyMap.Left = bind("←", "left", "left", "h")
	c.keyMap.Right = bind("→", "right", "right", "l")
	c.keyMap.PageUp = bind("pgup", "page up", "pgup")
	c.keyMap.PageDown = bind("pgdn", "page down", "pgdown")
	c.keyMap.Home = bind("home", "first", "home", "g")
	c.keyMap.End = bind("end", "last", "end", "G")
	c.keyMap.Open = bind("enter", "open", "enter", "space")
	c.keyMap.Back = bind("esc", "back", "esc", "alt+esc", "backspace")
	c.keyMap.View = bind("tab", "timeline", "tab")
	c.keyMap.Compact = bind("c", "compact", "c")
	c.keyMap.Close = CloseKey
	return c, tea.Batch(c.Reload(sess), c.tick())
}

// ID implements [Dialog].
func (c *Context) ID() string { return ContextID }

func (c *Context) setSpinner(label string) {
	t := c.com.Styles
	c.spinner = anim.New(anim.Settings{
		ID:          "context-" + label,
		Size:        15,
		Label:       label,
		LabelColor:  t.WorkingLabelColor,
		GradColorA:  t.WorkingGradFromColor,
		GradColorB:  t.WorkingGradToColor,
		CycleColors: true,
	})
}

// SetCompacting switches the bar to its compacting animation and back.
func (c *Context) SetCompacting(on bool) {
	if on && !c.compacting {
		c.setSpinner("Compacting")
	}
	c.compacting = on
	c.armed = false
}

// Reload measures the session again off the UI thread.
func (c *Context) Reload(sess session.Session) tea.Cmd {
	c.loadSeq++
	seq, com := c.loadSeq, c.com
	cfg := com.Config()
	var window int64
	if model := cfg.GetModelByType(cfg.Agents[config.AgentCoder].Model); model != nil {
		window = model.ContextWindow
	}
	compactAt := agent.AutoCompactAt(cfg)
	return func() tea.Msg {
		msgs, err := com.Workspace.ListMessages(context.Background(), sess.ID)
		if err != nil {
			return ContextLoadedMsg{owner: c, seq: seq, err: err}
		}
		text := contextSystemText(com.Workspace.MCPGetStates())
		return ContextLoadedMsg{owner: c, seq: seq, report: newContextReport(sess, msgs, window, compactAt, text)}
	}
}

func contextSystemText(states map[string]mcp.ClientInfo) string {
	var b strings.Builder
	b.WriteString("Sent with every request: the system prompt, your project's context files and the definition of every tool. " +
		"Measured as what is left of the total after the messages.")
	var names []string
	for name, s := range states {
		if s.State == mcp.StateConnected && s.Counts.Tools > 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return b.String()
	}
	slices.SortFunc(names, func(x, y string) int { return states[y].Counts.Tools - states[x].Counts.Tools })
	b.WriteString("\n\nConnected MCP servers add their tools here:\n")
	for _, name := range names {
		fmt.Fprintf(&b, "\n  %4d tools  %s", states[name].Counts.Tools, name)
	}
	b.WriteString("\n\nTurn off the ones you are not using with /mcp to get the room back.")
	return b.String()
}

func (c *Context) tick() tea.Cmd {
	return tea.Tick(anim.FrameInterval(), func(time.Time) tea.Msg { return ContextTickMsg{owner: c} })
}

// container is the node whose children are on screen.
func (c *Context) container() *contextNode {
	if n := len(c.path); n > 0 {
		return c.path[n-1]
	}
	if c.report == nil {
		return &contextNode{}
	}
	return c.report.root
}

func (c *Context) items() []*contextNode { return c.container().children }

// charting reports whether the timeline itself is on screen, as opposed to
// something opened from it.
func (c *Context) charting() bool { return c.timeline && len(c.path) == 0 && c.leaf == nil }

func (c *Context) selected() *contextNode {
	if items := c.items(); c.sel >= 0 && c.sel < len(items) {
		return items[c.sel]
	}
	return nil
}

func (c *Context) loaded(msg ContextLoadedMsg) {
	if msg.owner != c || msg.seq != c.loadSeq {
		return
	}
	c.err = msg.err
	if msg.err != nil {
		return
	}
	if c.report != nil && msg.report.summaryID != c.report.summaryID {
		// What was opened is gone; show the bar draining instead.
		c.SetCompacting(false)
		c.path, c.leaf, c.timeline, c.sel, c.scroll = nil, nil, false, 0, 0
	}
	var selKey string
	if s := c.selected(); s != nil {
		selKey = s.key
	}
	c.report = msg.report

	// Find the opened containers again. One picked off the timeline is a
	// snapshot with no counterpart in the report, so it stays as it was.
	if len(c.path) > 0 && c.path[0].key != contextPickKey {
		at := c.report.root
		for i, old := range c.path {
			j := slices.IndexFunc(at.children, func(n *contextNode) bool { return n.key == old.key })
			if j < 0 {
				c.path = c.path[:i]
				break
			}
			at = at.children[j]
			c.path[i] = at
		}
	}
	items := c.items()
	if i := slices.IndexFunc(items, func(n *contextNode) bool { return n.key == selKey }); i >= 0 {
		c.sel = i
	}
	c.sel = max(0, min(c.sel, len(items)-1))
}

// advance moves every animated value one frame closer to its target.
func (c *Context) advance() {
	c.frame++
	c.spinner.Advance()
	if c.report == nil {
		return
	}
	ease := func(from, to, snap float64) float64 {
		if math.Abs(to-from) < snap {
			return to
		}
		return from + (to-from)*contextEase
	}
	for _, n := range c.barNodes() {
		c.shown[n.key] = ease(c.shown[n.key], float64(n.tokens), 1)
	}
	c.shown["root"] = ease(c.shown["root"], float64(c.report.total), 1)
	if c.timeline {
		c.reveal = ease(c.reveal, 1, 0.005)
	}
	if first, last := slices.Index(c.barCells, c.sel), lastIndex(c.barCells, c.sel); first >= 0 {
		c.pointer = ease(c.pointer, float64(first+last)/2, 0.3)
	}
}

func lastIndex(s []int, v int) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == v {
			return i
		}
	}
	return -1
}

func (c *Context) move(by int) {
	c.choose(c.sel + by)
}

func (c *Context) choose(i int) {
	c.sel = max(0, min(i, len(c.items())-1))
	if h := c.bodyArea.Dy(); h > 0 {
		c.scroll = max(min(c.scroll, c.sel), c.sel-h+1)
	}
}

func (c *Context) scrollBy(n int) {
	size := len(c.items())
	if c.leaf != nil {
		size = c.leafLines
	}
	c.scroll = max(0, min(c.scroll+n, size-c.bodyArea.Dy()))
}

// open goes into the selection: a container's parts or a leaf's text.
func (c *Context) open() {
	if c.report == nil || c.leaf != nil {
		return
	}
	n := c.selected()
	if c.charting() {
		n = c.pick(c.column)
	}
	if n == nil {
		return
	}
	if len(n.children) == 0 {
		c.leaf, c.scroll = n, 0
		return
	}
	c.path = append(c.path, n)
	c.sel, c.scroll, c.pointer = 0, 0, 0
}

// back undoes one open and reports whether there was one.
func (c *Context) back() bool {
	switch {
	case c.leaf != nil:
		c.leaf, c.scroll = nil, 0
		c.choose(c.sel)
	case len(c.path) > 0:
		closed := c.path[len(c.path)-1]
		c.path = c.path[:len(c.path)-1]
		c.scroll = 0
		c.choose(slices.IndexFunc(c.items(), func(n *contextNode) bool { return n.key == closed.key }))
	default:
		return false
	}
	return true
}

func (c *Context) toggleView() {
	c.timeline = !c.timeline
	c.path, c.leaf, c.sel, c.scroll, c.reveal = nil, nil, 0, 0, 0
	c.column = math.MaxInt // The newest; Draw clamps it.
}

// HandleMsg implements [Dialog].
func (c *Context) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case ContextTickMsg:
		if msg.owner != c {
			return nil
		}
		c.advance()
		return ActionCmd{c.tick()}
	case ContextLoadedMsg:
		c.loaded(msg)
	case tea.KeyPressMsg:
		return c.handleKey(msg)
	case tea.MouseMotionMsg:
		c.hover(image.Pt(msg.X, msg.Y))
	case tea.MouseClickMsg:
		pt := image.Pt(msg.X, msg.Y)
		if msg.Button != tea.MouseLeft {
			return nil
		}
		c.armed = false
		if pt.In(c.tabArea) {
			c.toggleView()
		} else if c.hover(pt) {
			c.open()
		}
	case common.CoalescedWheelMsg:
		if c.charting() {
			c.column = max(0, min(c.column+int(msg.DeltaY), c.columns-1))
		} else {
			c.scrollBy(int(msg.DeltaY))
		}
	}
	return nil
}

func (c *Context) handleKey(msg tea.KeyPressMsg) Action {
	armed := c.armed
	c.armed = false
	k, page := &c.keyMap, max(1, c.bodyArea.Dy()-1)
	if key.Matches(msg, k.Back) {
		if armed || c.back() {
			return nil
		}
		return ActionClose{}
	}
	if c.report == nil {
		return nil
	}
	switch {
	case key.Matches(msg, k.Compact):
		if c.compacting {
			return nil
		}
		if armed {
			return ActionSummarize{SessionID: c.sessionID}
		}
		c.armed = true
		return nil
	case key.Matches(msg, k.View):
		c.toggleView()
		return nil
	case key.Matches(msg, k.Open):
		c.open()
		return nil
	}

	// What is left is movement, which means a column on the timeline, a
	// line in an opened text and an item everywhere else.
	step := 0
	switch {
	case key.Matches(msg, k.Up):
		step = -1
	case key.Matches(msg, k.Down):
		step = 1
	case key.Matches(msg, k.PageUp):
		step = -page
	case key.Matches(msg, k.PageDown):
		step = page
	case key.Matches(msg, k.Home):
		step = -math.MaxInt32
	case key.Matches(msg, k.End):
		step = math.MaxInt32
	case key.Matches(msg, k.Left, k.Right):
		step = 1
		if key.Matches(msg, k.Left) {
			step = -1
		}
		if c.leaf != nil {
			// Read the neighbour without going back to the list.
			c.move(step)
			c.leaf, c.scroll = c.selected(), 0
			if c.leaf != nil && len(c.leaf.children) > 0 {
				c.leaf = nil
			}
			return nil
		}
	}
	switch {
	case c.charting():
		c.column = max(0, min(c.column+step, c.columns-1))
	case c.leaf != nil:
		c.scrollBy(step)
	default:
		c.move(step)
	}
	return nil
}

// hover selects what is under the pointer and reports whether that is
// something that can be opened.
func (c *Context) hover(pt image.Point) bool {
	if c.report == nil || c.leaf != nil {
		return false
	}
	if c.charting() {
		if !pt.In(c.bodyArea) || c.columns == 0 {
			return false
		}
		c.column = (pt.X - c.bodyArea.Min.X) * c.columns / c.bodyArea.Dx()
		return true
	}
	i := -1
	if x := pt.X - c.barArea.Min.X; pt.In(c.barArea) && x < len(c.barCells) {
		i = c.barCells[x]
	} else if pt.In(c.bodyArea) {
		i = c.scroll + pt.Y - c.bodyArea.Min.Y
	}
	if i < 0 || i >= len(c.items()) {
		return false
	}
	c.choose(i)
	return true
}

// barNodes returns the nodes the bar stacks. At the top level that is every
// kind, present or not, so a kind that compaction emptied drains away
// instead of vanishing.
func (c *Context) barNodes() []*contextNode {
	if len(c.path) > 0 || c.report == nil {
		return c.items()
	}
	nodes := make([]*contextNode, 0, contextKindCount)
	present := c.report.root.children
	for k := range contextKindCount {
		if len(present) > 0 && present[0].kind == k {
			nodes, present = append(nodes, present[0]), present[1:]
			continue
		}
		nodes = append(nodes, &contextNode{key: fmt.Sprintf("kind:%d", k), kind: k})
	}
	return nodes
}

func (c *Context) barDomain() float64 {
	if len(c.path) > 0 {
		return float64(max(1, c.container().tokens))
	}
	return float64(max(1, c.report.window, c.report.total))
}

// contextBlend mixes two theme colors. t is 0 for a and 1 for b.
func contextBlend(a, b color.Color, t float64) color.Color {
	ca, okA := colorful.MakeColor(a)
	cb, okB := colorful.MakeColor(b)
	if !okA || !okB || t <= 0 {
		return a
	}
	return ca.BlendLab(cb, min(t, 1)).Clamped()
}

// nodeColor is the kind's color, shaded below the top level so neighbours of
// one kind can be told apart.
func (c *Context) nodeColor(n *contextNode, i int) color.Color {
	t := c.com.Styles.Dialog.Context
	base := t.Kinds[int(n.kind)%len(t.Kinds)]
	if len(c.path) == 0 {
		return base
	}
	return contextBlend(base, t.Shade, []float64{0, 0.3, 0.15, 0.42}[i%4])
}

// contextRun writes cells, styling neighbours of one color together.
type contextRun struct {
	b    strings.Builder
	text strings.Builder
	fg   color.Color
}

func (r *contextRun) add(glyph string, fg color.Color) {
	if fg != r.fg {
		r.flush()
		r.fg = fg
	}
	r.text.WriteString(glyph)
}

func (r *contextRun) flush() {
	if r.text.Len() > 0 {
		r.b.WriteString(lipgloss.NewStyle().Foreground(r.fg).Render(r.text.String()))
		r.text.Reset()
	}
}

func (r *contextRun) String() string {
	r.flush()
	return r.b.String()
}

var contextScramble = []rune("0123456789abcdefABCDEF~!@#$%^&*()+=_")

// renderBar draws the stacked bar in three rows. The selected segment stands
// taller than the rest and breathes, a sheen runs along the used part, and
// while compacting the content dissolves into the spinner's scramble.
func (c *Context) renderBar(width int) [3]string {
	t := c.com.Styles.Dialog.Context
	domain := c.barDomain()
	nodes, items := c.barNodes(), c.items()
	c.barCells = make([]int, width)
	colors := make([]color.Color, width)
	for x := range c.barCells {
		c.barCells[x] = -1
	}
	cum, used := 0.0, 0
	for i, n := range nodes {
		index := i
		if len(c.path) == 0 {
			index = slices.Index(items, n)
		}
		start := min(width, int(math.Round(cum/domain*float64(width))))
		cum += c.shown[n.key]
		end := min(width, int(math.Round(cum/domain*float64(width))))
		if index == c.sel && end == start && !c.timeline {
			end = min(width, start+1) // Too small to see, but selected.
		}
		for x := start; x < end; x++ {
			c.barCells[x], colors[x] = index, c.nodeColor(n, i)
		}
		used = max(used, end)
	}

	reserveAt := width
	if len(c.path) == 0 && c.report.compactAt > 0 {
		reserveAt = int(float64(c.report.compactAt) / domain * float64(width))
	}
	sheen := float64(c.frame%(used+30)) - 5
	breath := 0.14 + 0.1*math.Sin(float64(c.frame)/5)

	var rows [3]contextRun
	for x := range width {
		fg := colors[x]
		if fg == nil {
			glyph, st := "·", t.Free
			if x >= reserveAt {
				glyph, st = "╱", t.Reserve
			}
			rows[0].add(" ", nil)
			rows[1].add(glyph, st.GetForeground())
			rows[2].add(" ", nil)
			continue
		}
		lit := c.barCells[x] == c.sel && !c.charting() && c.barCells[x] >= 0
		glow := 0.0
		if lit {
			glow = breath
		}
		if d := math.Abs(float64(x) - sheen); d < 5 {
			glow += 0.3 * (1 - d/5)
		}
		fg = contextBlend(fg, t.Highlight, glow)
		for y, glyph := range []string{"▄", "█", "▀"} {
			if lit {
				glyph = "█"
			}
			if c.compacting {
				h := uint32(x*7919+y*104729+(c.frame/2)*7907) * 2654435761
				glyph = string(contextScramble[int(h>>16)%len(contextScramble)])
			}
			rows[y].add(glyph, fg)
		}
	}
	return [3]string{rows[0].String(), rows[1].String(), rows[2].String()}
}

// renderMarker labels the auto-compact line above the bar.
func (c *Context) renderMarker(width int) string {
	t := c.com.Styles.Dialog.Context
	if len(c.path) > 0 || c.report.compactAt <= 0 {
		return ""
	}
	x := min(width-1, int(float64(c.report.compactAt)/c.barDomain()*float64(width)))
	label := "auto-compacts at " + formatContextTokens(c.report.compactAt)
	if pad := x - lipgloss.Width(label) - 1; pad >= 0 {
		return strings.Repeat(" ", pad) + t.Marker.Render(label+" ▾")
	}
	return strings.Repeat(" ", x) + t.Marker.Render(ansi.Truncate("▾ "+label, width-x, "…"))
}

// contextMini draws a horizontal bar with eighth-cell precision.
func contextMini(share float64, width int) string {
	eighths := int(math.Round(max(0, min(share, 1)) * float64(width*8)))
	s := strings.Repeat("█", eighths/8)
	if r := eighths % 8; r > 0 {
		s += string([]rune(" ▏▎▍▌▋▊▉")[r])
	}
	return s + strings.Repeat(" ", width-lipgloss.Width(s))
}

func contextPercent(part, whole float64) string {
	p := 100 * part / max(1, whole)
	if part > 0 && p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

func (c *Context) renderRows(width, height int) string {
	t := c.com.Styles
	items := c.items()
	c.scroll = max(0, min(c.scroll, len(items)-height))
	if len(items) > height {
		width-- // Scrollbar.
	}
	largest := 1.0
	for _, n := range items {
		largest = max(largest, float64(n.tokens))
	}
	mini := contextMiniBar
	if width < 56 {
		mini = 0
	}
	labelWidth := max(4, width-mini-20)
	var lines []string
	for i := c.scroll; i < min(len(items), c.scroll+height); i++ {
		n := items[i]
		label := ansi.Truncate(n.label, labelWidth, "…")
		label += strings.Repeat(" ", max(0, labelWidth-lipgloss.Width(label)))
		bar := contextMini(c.shown[n.key]/largest, mini)
		nums := fmt.Sprintf(" %7s %4s", formatContextTokens(int64(c.shown[n.key])), contextPercent(float64(n.tokens), float64(c.container().tokens)))
		arrow := "  "
		if len(n.children) > 0 {
			arrow = " ›"
		}
		if i == c.sel {
			lines = append(lines, t.Dialog.SelectedItem.Padding(0).Render(" ▌ "+label+" "+bar+nums+arrow))
			continue
		}
		swatch := lipgloss.NewStyle().Foreground(c.nodeColor(n, i))
		lines = append(lines, " "+swatch.Render("▌")+" "+t.Dialog.NormalItem.Padding(0).Render(label)+" "+
			swatch.Render(bar)+t.Dialog.Context.Text.Render(nums+arrow))
	}
	return joinScrollbar(t, contextFill(lines, height, width), height, len(items), height, c.scroll)
}

func (c *Context) renderLeaf(width, height int) string {
	t := c.com.Styles
	text := c.leaf.text
	// Laying out megabytes every frame would stall the UI, and nobody
	// reads that far here.
	if limit := contextMaxLines * 80; len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "\n… cut here; the rest is in the chat."
	}
	lines := strings.Split(ansi.Wrap(contextPrintable(text), max(1, width-3), ""), "\n")
	c.leafLines = len(lines)
	c.scroll = max(0, min(c.scroll, len(lines)-height))
	var out []string
	for _, l := range lines[c.scroll:min(len(lines), c.scroll+height)] {
		out = append(out, " "+t.Dialog.Context.Text.Render(l))
	}
	return joinScrollbar(t, contextFill(out, height, width-1), height, len(lines), height, c.scroll)
}

// contextFill pads lines to a block of exactly height rows.
func contextFill(lines []string, height, width int) string {
	for i := range lines {
		lines[i] += strings.Repeat(" ", max(0, width-lipgloss.Width(lines[i])))
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", max(0, width)))
	}
	return strings.Join(lines, "\n")
}

// contextPickKey marks a container made from a timeline column.
const contextPickKey = "pick"

// columnRange returns the pieces a timeline column stands for.
func (c *Context) columnRange(col int) (from, to int) {
	n := len(c.report.pieces)
	return col * n / c.columns, (col + 1) * n / c.columns
}

// pick turns a timeline column into a container of its pieces, or the piece
// itself when there is only one.
func (c *Context) pick(col int) *contextNode {
	if c.columns == 0 {
		return nil
	}
	from, to := c.columnRange(col)
	pieces := c.report.pieces[from:to]
	if len(pieces) == 0 {
		return nil
	}
	n := &contextNode{key: contextPickKey, label: fmt.Sprintf("Parts %d–%d", from+1, to), children: pieces}
	if len(pieces) == 1 {
		n.label = fmt.Sprintf("Part %d", from+1)
	}
	for _, p := range pieces {
		n.tokens += p.tokens
	}
	return n
}

// renderTimeline draws how the context filled up, oldest part on the left,
// as a stacked area in the bar's colors.
func (c *Context) renderTimeline(width, height int) string {
	t := c.com.Styles.Dialog.Context
	pieces := c.report.pieces
	c.columns = min(width, len(pieces))
	c.column = max(0, min(c.column, c.columns-1))

	// The system prompt is there from the start; the rest piles up.
	var sums [contextKindCount]float64
	for _, n := range c.report.root.children {
		if n.kind == contextSystem {
			sums[contextSystem] = float64(n.tokens)
		}
	}
	rows := make([]contextRun, height)
	next, visible := 0, int(math.Ceil(c.reveal*float64(width)))
	scale := float64(height) / float64(max(1, c.report.total))
	for x := range width {
		col := -1
		if c.columns > 0 {
			col = x * c.columns / width
			for _, to := c.columnRange(col); next < to; next++ {
				sums[pieces[next].kind] += float64(pieces[next].tokens)
			}
		}
		total := 0.0
		for _, s := range sums {
			total += s
		}
		top := total * scale
		for y := range height {
			level := float64(height - 1 - y) // Cells below this one.
			if x >= visible || top <= level {
				glyph := " "
				if col == c.column && x < visible {
					glyph = "┊"
				}
				rows[y].add(glyph, t.Free.GetForeground())
				continue
			}
			fill := min(1, top-level)
			at, kind := (level+fill/2)/scale, contextSystem
			for k, s := range sums {
				if s > 0 {
					kind = contextKind(k)
				}
				if at -= s; at <= 0 {
					break
				}
			}
			glyph := string([]rune("▁▂▃▄▅▆▇█")[max(0, min(7, int(math.Round(fill*8))-1))])
			fg := t.Kinds[int(kind)%len(t.Kinds)]
			if col == c.column {
				fg = contextBlend(fg, t.Highlight, 0.45+0.15*math.Sin(float64(c.frame)/5))
			}
			rows[y].add(glyph, fg)
		}
	}
	lines := make([]string, height)
	for y := range rows {
		lines[y] = " " + rows[y].String()
	}
	return strings.Join(lines, "\n")
}

// note is the line under the list: the one thing worth saying right now.
func (c *Context) note(width int) string {
	t := c.com.Styles.Dialog.Context
	switch {
	case c.compacting:
		return " " + c.spinner.Render()
	case c.armed:
		return " " + t.Warning.Render(ansi.Truncate(fmt.Sprintf("Press c again to replace these %s tokens with a summary. The chat stays on screen.", formatContextTokens(c.report.total)), width, "…"))
	}
	var s string
	switch {
	case c.leaf != nil:
		s = formatContextTokens(c.leaf.tokens) + " tokens · " + c.leaf.label
	case c.charting():
		n := c.pick(c.column)
		if n == nil {
			s = "No messages yet."
			break
		}
		big := slices.MaxFunc(n.children, func(a, b *contextNode) int { return int(a.tokens - b.tokens) })
		s = fmt.Sprintf("%s of %d · +%s · mostly %s: %s", n.label, len(c.report.pieces), formatContextTokens(n.tokens),
			strings.ToLower(contextKindLabels[big.kind]), big.label)
	case c.report.fresh:
		s = "Just compacted. The system prompt and tools are counted again with the next reply."
	case c.report.estimated:
		s = "The server reported no count, so every figure here is an estimate."
	default:
		s = "The total is the server's count. The split is estimated from text length."
	}
	return " " + t.Text.Render(ansi.Truncate(s, width, "…"))
}

func (c *Context) headline(width int) (line string, tabsAt int) {
	t := c.com.Styles
	ct := t.Dialog.Context
	var left string
	if len(c.path) == 0 {
		approx := ""
		if c.report.estimated {
			approx = "~"
		}
		left = ct.Number.Render(approx + formatContextTokens(int64(c.shown["root"])))
		rest := " tokens"
		if c.report.window > 0 {
			rest = fmt.Sprintf(" of %s tokens · %s full", formatContextTokens(c.report.window), contextPercent(c.shown["root"], float64(c.report.window)))
		}
		left += ct.Text.Render(rest)
	} else {
		n := c.container()
		left = ct.Number.Render(formatContextTokens(n.tokens)) +
			ct.Text.Render(fmt.Sprintf(" tokens · %s of the context", contextPercent(float64(n.tokens), float64(c.report.total))))
	}
	on, off := t.Dialog.SelectedItem, t.Dialog.NormalItem
	if c.timeline {
		on, off = off, on
	}
	tabs := on.Render("Breakdown") + off.Render("Timeline")
	gap := width - lipgloss.Width(left) - lipgloss.Width(tabs)
	if gap < 1 {
		return " " + ansi.Truncate(left, width, "…"), -1
	}
	return " " + left + strings.Repeat(" ", gap) + tabs, 1 + lipgloss.Width(left) + gap
}

// Draw implements [Dialog].
func (c *Context) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := c.com.Styles
	view := t.Dialog.View
	width := max(0, min(contextMaxWidth, area.Dx()-2))
	inner := max(1, width-view.GetHorizontalFrameSize())
	content := max(1, inner-2) // One blank cell on each side.
	chrome := view.GetVerticalFrameSize() + t.Dialog.Title.GetVerticalFrameSize() + titleContentHeight +
		t.Dialog.HelpView.GetVerticalFrameSize() + 1

	rc := NewRenderContext(t, width)
	rc.Title = "Context"
	for _, n := range c.path {
		rc.Title += " › " + n.label
	}
	if c.leaf != nil {
		rc.Title += " › " + c.leaf.label
	}
	rc.Title = ansi.Truncate(rc.Title, max(1, inner-t.Dialog.Title.GetHorizontalFrameSize()), "…")
	rc.Help = renderDialogHelp(t, &c.help, c, inner)

	c.barArea, c.bodyArea, c.tabArea = image.Rectangle{}, image.Rectangle{}, image.Rectangle{}
	if c.report == nil {
		body := " " + c.spinner.Render()
		if c.err != nil {
			body = " " + t.Dialog.Context.Warning.Render(ansi.Truncate("Could not read the session: "+contextOneLine(c.err.Error()), content, "…"))
		}
		rc.AddPart("\n" + body + "\n")
		DrawCenter(scr, area, rc.Render())
		return nil
	}

	// Headline, gap, marker, bar, pointer, body, gap, note, gap.
	const fixed = 1 + 1 + 1 + 3 + 1 + 1 + 1 + 1
	room := min(contextMaxHeight, area.Dy()) - chrome - fixed
	// A terminal too short for the bar keeps the list.
	showBar := room >= 3
	if !showBar {
		room += 6
	}
	bodyHeight := max(1, room)
	if !c.charting() && c.leaf == nil {
		// Lists take what they need, but never less than the top level
		// has, so opening a short one does not shrink the dialog.
		bodyHeight = min(bodyHeight, max(len(c.items()), len(c.report.root.children), 1))
	}

	head, tabsAt := c.headline(content)
	lines := []string{head}
	barRow := -1
	if showBar {
		bar := c.renderBar(content)
		lines = append(lines, "", " "+c.renderMarker(content))
		barRow = len(lines)
		lines = append(lines, " "+bar[0], " "+bar[1], " "+bar[2])
		pointer := ""
		if !c.charting() && slices.Contains(c.barCells, c.sel) {
			pointer = strings.Repeat(" ", 1+int(math.Round(c.pointer))) + t.Dialog.Context.Pointer.Render("▲")
		}
		lines = append(lines, pointer)
	}
	bodyRow := len(lines)
	switch {
	case c.leaf != nil:
		lines = append(lines, c.renderLeaf(inner, bodyHeight))
	case c.timeline && len(c.path) == 0:
		lines = append(lines, c.renderTimeline(content, bodyHeight))
	default:
		lines = append(lines, c.renderRows(inner, bodyHeight))
	}
	lines = append(lines, "", c.note(content), "")
	rc.AddPart(strings.Join(lines, "\n"))

	out := rc.Render()
	w, h := lipgloss.Size(out)
	at := common.CenterRect(area, min(w, area.Dx()), min(h, area.Dy())).Min
	at.X += view.GetBorderLeftSize() + view.GetPaddingLeft()
	at.Y += view.GetBorderTopSize() + view.GetPaddingTop() + t.Dialog.Title.GetVerticalFrameSize() + titleContentHeight
	if tabsAt >= 0 {
		c.tabArea = image.Rect(at.X+tabsAt, at.Y, at.X+1+content, at.Y+1)
	}
	if barRow >= 0 {
		c.barArea = image.Rect(at.X+1, at.Y+barRow, at.X+1+content, at.Y+barRow+3)
	}
	c.bodyArea = image.Rect(at.X, at.Y+bodyRow, at.X+inner, at.Y+bodyRow+bodyHeight)
	if c.charting() {
		c.bodyArea.Min.X++
		c.bodyArea.Max.X--
	}
	DrawCenter(scr, area, out)
	return nil
}

// ShortHelp implements [help.KeyMap].
func (c *Context) ShortHelp() []key.Binding {
	k := c.keyMap
	back := k.Close
	if c.leaf != nil || len(c.path) > 0 {
		back = k.Back
	}
	if c.report == nil {
		return []key.Binding{back}
	}
	if c.timeline {
		k.View.SetHelp("tab", "breakdown")
	}
	switch {
	case c.leaf != nil:
		k.UpDown.SetHelp("↑/↓", "scroll")
		k.LeftRight.SetHelp("←/→", "previous/next")
		return []key.Binding{k.UpDown, k.LeftRight, k.View, k.Compact, back}
	case c.charting():
		return []key.Binding{k.LeftRight, k.Open, k.View, k.Compact, back}
	}
	return []key.Binding{k.UpDown, k.Open, k.View, k.Compact, back}
}

// FullHelp implements [help.KeyMap].
func (c *Context) FullHelp() [][]key.Binding { return [][]key.Binding{c.ShortHelp()} }
