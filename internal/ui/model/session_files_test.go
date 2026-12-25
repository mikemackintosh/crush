package model

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

// fileHistoryWorkspace serves a file history and counts how often it is read.
type fileHistoryWorkspace struct {
	workspace.Workspace
	files []history.File
	reads int
}

func (w *fileHistoryWorkspace) ListSessionHistory(context.Context, string) ([]history.File, error) {
	w.reads++
	return w.files, nil
}

func (w *fileHistoryWorkspace) LSPStart(context.Context, string) {}

func fileVersion(path string, n int64, content string) history.File {
	return history.File{ID: path + string(rune('0'+n)), SessionID: "s", Path: path, Version: n, Content: content, UpdatedAt: n}
}

// settle runs cmd and what it leads to, applying the file messages.
func settle(m *UI, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			settle(m, c)
		}
	case sessionFileCountedMsg:
		m.applyFileCounts(msg)
	case sessionFilesUpdatesMsg:
		m.mergeSessionFiles(msg.sessionFiles)
	}
}

func TestFileEventsUpdateOnlyTheirFile(t *testing.T) {
	t.Parallel()
	ws := &fileHistoryWorkspace{}
	m := &UI{com: &common.Common{Workspace: ws}, session: &session.Session{ID: "s"}}
	send := func(f history.File) tea.Cmd {
		ws.files = append(ws.files, f)
		return m.handleFileEvent(pubsub.Event[history.File]{Type: pubsub.CreatedEvent, Payload: f})
	}
	settle(m, send(fileVersion("a", 0, "1\n2\n")))
	settle(m, send(fileVersion("a", 1, "1\n2\n3\n")))
	settle(m, send(fileVersion("b", 0, "x\n")))
	settle(m, send(fileVersion("b", 1, "y\n")))
	settle(m, send(fileVersion("a", 2, "3\n4\n5\n")))
	require.Zero(t, ws.reads, "an edit must not read the whole history")

	// Incremental updates end up where a full load would.
	full, err := m.loadSessionFiles("s")
	require.NoError(t, err)
	require.ElementsMatch(t, full, m.sessionFiles)
	require.Equal(t, "a", m.sessionFiles[0].LatestVersion.Path, "latest change first")

	// Counts of an overtaken version arriving late are dropped.
	late := send(fileVersion("b", 2, "y\ny\n"))
	settle(m, send(fileVersion("b", 3, "y\ny\ny\n")))
	settle(m, late)
	require.Equal(t, 3, m.sessionFiles[0].Additions)

	// Another session's edits are not ours.
	foreign := fileVersion("z", 0, "")
	foreign.SessionID = "other"
	require.Nil(t, m.handleFileEvent(pubsub.Event[history.File]{Type: pubsub.CreatedEvent, Payload: foreign}))
}

func TestFileEventForUnknownHistoryLoadsIt(t *testing.T) {
	t.Parallel()
	ws := &fileHistoryWorkspace{files: []history.File{fileVersion("a", 0, "1\n"), fileVersion("a", 1, "1\n2\n")}}
	m := &UI{com: &common.Common{Workspace: ws}, session: &session.Session{ID: "s"}}
	load := m.handleFileEvent(pubsub.Event[history.File]{Type: pubsub.CreatedEvent, Payload: ws.files[1]})
	msg := load().(sessionFilesUpdatesMsg)
	require.Equal(t, 1, ws.reads)

	// A file created while that was loading is not lost.
	settle(m, m.handleFileEvent(pubsub.Event[history.File]{Type: pubsub.CreatedEvent, Payload: fileVersion("new", 0, "")}))
	m.mergeSessionFiles(msg.sessionFiles)
	require.Len(t, m.sessionFiles, 2)
	require.Equal(t, 1, m.sessionFiles[1].Additions)

	// Deleting a version falls back to what is stored.
	deleted := ws.files[1]
	ws.files = ws.files[:1]
	settle(m, m.handleFileEvent(pubsub.Event[history.File]{Type: pubsub.DeletedEvent, Payload: deleted}))
	require.EqualValues(t, 0, m.sessionFiles[m.sessionFileIndex("a")].LatestVersion.Version)
}
