package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/filetracker"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

// Rewind writes history back to disk, so history has to hold the file as it
// was, not the Unix line endings the edit worked with.
func TestCommitFileChange_HistoryKeepsWindowsLineEndings(t *testing.T) {
	t.Parallel()
	conn, err := db.Connect(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	q := db.New(conn)
	files := history.NewService(q, conn)
	sess, err := session.NewService(q, conn).Create(t.Context(), "test")
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "a.txt")
	require.NoError(t, os.WriteFile(path, []byte("one\r\ntwo\r\n"), 0o644))
	edit := editContext{
		ctx:         context.WithValue(t.Context(), SessionIDContextKey, sess.ID),
		files:       files,
		filetracker: filetracker.NewService(q),
	}
	require.NoError(t, commitFileChange(edit, sess.ID, path, "one\ntwo\n", "one\r\n2\r\n", true))

	versions, err := files.ListBySession(t.Context(), sess.ID)
	require.NoError(t, err)
	require.Equal(t, "one\r\ntwo\r\n", versions[0].Content)
	require.Equal(t, "one\r\n2\r\n", versions[len(versions)-1].Content)
}
