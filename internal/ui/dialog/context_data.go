package dialog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/x/ansi"
)

// contextKind is one of the things that can take up room in the context
// window. The order is the order of the stacked bar, and indexes
// styles.Dialog.Context.Kinds.
type contextKind int

const (
	contextSystem contextKind = iota
	contextSummary
	contextUser
	contextFiles
	contextReplies
	contextThinking
	contextToolCalls
	contextToolResults
	contextKindCount
)

var contextKindLabels = [contextKindCount]string{
	"System prompt & tools",
	"Summary of earlier chat",
	"Your messages",
	"Attached files",
	"Replies",
	"Thinking",
	"Tool calls",
	"Tool results",
}

// contextImageTokens is a stand-in for an image, whose cost depends on the
// model and has nothing to do with its size in bytes.
const contextImageTokens = 1000

// contextNode is a slice of the context: a kind, a tool within a kind, or a
// single piece of a message. A node without children is opened as text.
type contextNode struct {
	// key identifies the node across reloads, so a selection and an
	// animation in flight survive new messages arriving.
	key      string
	label    string
	kind     contextKind
	tokens   int64
	text     string
	children []*contextNode
}

// contextReport is what fills one session's context window.
type contextReport struct {
	root *contextNode
	// pieces lists the single parts in conversation order.
	pieces    []*contextNode
	summaryID string
	total     int64
	window    int64
	compactAt int64
	// fresh is set between a compaction and the next reply, when only the
	// summary has been counted.
	fresh bool
	// estimated is set when even the total is a guess, because the
	// server never reported one.
	estimated bool
}

// contextTokens estimates a text's tokens the way the agent does when a
// server reports none.
func contextTokens(s string) int64 { return int64((len(s) + 3) / 4) }

// newContextReport splits a session's context into what fills it. Only the
// total is a real count. The split is estimated from text length, and the
// part the messages do not explain is the system prompt and tool
// definitions, which the UI never sees.
func newContextReport(sess session.Session, msgs []message.Message, window, compactAt int64, systemText string) *contextReport {
	r := &contextReport{
		window:    window,
		compactAt: compactAt,
		summaryID: sess.SummaryMessageID,
		total:     sess.PromptTokens + sess.CompletionTokens,
		estimated: sess.EstimatedUsage,
	}

	// A compacted session sends its summary and what came after it.
	if sess.SummaryMessageID != "" {
		if i := slices.IndexFunc(msgs, func(m message.Message) bool { return m.ID == sess.SummaryMessageID }); i >= 0 {
			msgs = msgs[i:]
		}
	}

	calls := map[string]message.ToolCall{}
	add := func(kind contextKind, key, label, text string, tokens int64) {
		if tokens > 0 {
			r.pieces = append(r.pieces, &contextNode{
				key: key, label: cmp.Or(contextOneLine(label), contextKindLabels[kind]), kind: kind, tokens: tokens, text: text,
			})
		}
	}
	tools := map[string]string{} // Piece key to tool name.
	for i := range msgs {
		m := &msgs[i]
		text := strings.TrimSpace(m.Content().Text)
		if m.ID == sess.SummaryMessageID {
			// Its thinking is not sent again, only the summary itself.
			add(contextSummary, m.ID, "Summary", text, contextTokens(text))
			continue
		}
		switch m.Role {
		case message.User:
			add(contextUser, m.ID, text, text, contextTokens(text))
			for j, sc := range m.ShellCommands() {
				out := fmt.Sprintf("$ %s\n%s", sc.Command, ansi.Strip(sc.Output))
				add(contextUser, fmt.Sprintf("%s:sh%d", m.ID, j), "$ "+sc.Command, out, contextTokens(out))
			}
			for j, b := range m.BinaryContent() {
				key := fmt.Sprintf("%s:f%d", m.ID, j)
				if strings.HasPrefix(b.MIMEType, "text/") {
					add(contextFiles, key, b.Path, string(b.Data), contextTokens(string(b.Data)))
				} else {
					add(contextFiles, key, b.Path, b.MIMEType, contextImageTokens)
				}
			}
		case message.Assistant:
			thinking := m.ReasoningContent().Thinking
			add(contextThinking, m.ID+":think", thinking, thinking, contextTokens(thinking))
			add(contextReplies, m.ID, text, text, contextTokens(text))
			for _, tc := range m.ToolCalls() {
				calls[tc.ID] = tc
				key := "call:" + tc.ID
				tools[key] = tc.Name
				add(contextToolCalls, key, contextCallLabel(tc), tc.Input, contextTokens(tc.Name)+contextTokens(tc.Input))
			}
		case message.Tool:
			for _, tr := range m.ToolResults() {
				tc, known := calls[tr.ToolCallID]
				if !known {
					continue // The agent drops results without a call.
				}
				key := "result:" + tr.ToolCallID
				tools[key] = tc.Name
				if tr.Data != "" && !tr.IsError {
					add(contextToolResults, key, contextCallLabel(tc), tr.MIMEType, contextImageTokens)
					continue
				}
				add(contextToolResults, key, contextCallLabel(tc), tr.Content, contextTokens(tr.Content))
			}
		}
	}

	var sum int64
	for _, p := range r.pieces {
		sum += p.tokens
	}
	switch {
	case r.total == 0:
		r.total, r.estimated = sum, true
	case sum > r.total:
		// The estimate ran high. Keep the counted total, which is also
		// what the header shows, and fit the parts to it.
		scaled := int64(0)
		for _, p := range r.pieces {
			p.tokens = p.tokens * r.total / sum
			scaled += p.tokens
		}
		sum = scaled
	case sess.SummaryMessageID != "" && sess.PromptTokens == 0 && len(r.pieces) > 0 && r.pieces[0].kind == contextSummary:
		// Until the next reply the count covers the summary alone, so
		// there is no system prompt in it to account for.
		r.fresh = true
		r.pieces[0].tokens += r.total - sum
		sum = r.total
	}

	kinds := make([]*contextNode, contextKindCount)
	for k := range contextKindCount {
		kinds[k] = &contextNode{key: fmt.Sprintf("kind:%d", k), label: contextKindLabels[k], kind: k}
	}
	kinds[contextSystem].tokens = r.total - sum
	kinds[contextSystem].text = systemText
	groups := map[string]*contextNode{}
	for _, p := range r.pieces {
		parent := kinds[p.kind]
		parent.tokens += p.tokens
		if tool := tools[p.key]; tool != "" {
			key := parent.key + ":" + tool
			g := groups[key]
			if g == nil {
				g = &contextNode{key: key, label: tool, kind: p.kind}
				groups[key] = g
				parent.children = append(parent.children, g)
			}
			g.tokens += p.tokens
			parent = g
		}
		parent.children = append(parent.children, p)
	}
	for _, g := range groups {
		sortContextNodes(g.children)
	}
	r.root = &contextNode{key: "root", label: "Context", tokens: r.total}
	for _, k := range kinds {
		if k.tokens <= 0 {
			continue
		}
		if k.kind == contextSummary && len(k.children) == 1 {
			k.text, k.children = k.children[0].text, nil
		}
		sortContextNodes(k.children)
		r.root.children = append(r.root.children, k)
	}
	return r
}

func sortContextNodes(nodes []*contextNode) {
	slices.SortStableFunc(nodes, func(a, b *contextNode) int { return cmp.Compare(b.tokens, a.tokens) })
}

// contextCallLabel names a tool call by the argument that tells calls apart.
func contextCallLabel(tc message.ToolCall) string {
	var args map[string]any
	if json.Unmarshal([]byte(tc.Input), &args) == nil {
		for _, k := range []string{"command", "file_path", "path", "pattern", "query", "url", "description", "prompt"} {
			if s, ok := args[k].(string); ok && s != "" {
				return tc.Name + " " + s
			}
		}
	}
	return tc.Name
}

// contextOneLine flattens s to one short printable line. Message text can
// hold escape sequences, which must not reach the terminal from a list row.
func contextOneLine(s string) string {
	const limit = 400 // Bytes looked at; far more than a row shows.
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "")
	}
	return strings.Join(strings.Fields(contextPrintable(s)), " ")
}

// contextPrintable drops escape sequences and control characters other than
// newlines, and expands tabs.
func contextPrintable(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}

// formatContextTokens shortens a count: 950, 12.3k, 1.2M.
func formatContextTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}
