package checkpoint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	t        *testing.T
	svc      Service
	history  history.Service
	sessions session.Service
	session  string
	dir      string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	conn, err := db.Connect(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	q := db.New(conn)
	f := &fixture{
		t:        t,
		history:  history.NewService(q, conn),
		sessions: session.NewService(q, conn),
		dir:      t.TempDir(),
	}
	f.svc = NewService(q, f.history, conn)
	sess, err := f.sessions.Create(t.Context(), "test")
	require.NoError(t, err)
	f.session = sess.ID
	return f
}

func (f *fixture) path(name string) string { return filepath.Join(f.dir, name) }

// put writes a file behind history's back.
func (f *fixture) put(name, content string) {
	f.t.Helper()
	require.NoError(f.t, os.WriteFile(f.path(name), []byte(content), 0o644))
}

// edit changes a file the way the edit tools do.
func (f *fixture) edit(sessionID, name, content string) {
	f.t.Helper()
	ctx, path := f.t.Context(), f.path(name)
	old, _ := os.ReadFile(path)
	f.put(name, content)
	if _, err := f.history.GetByPathAndSession(ctx, path, sessionID); err != nil {
		_, err = f.history.Create(ctx, sessionID, path, string(old))
		require.NoError(f.t, err)
	}
	_, err := f.history.CreateVersion(ctx, sessionID, path, content)
	require.NoError(f.t, err)
}

func (f *fixture) checkpoint() {
	f.t.Helper()
	_, err := f.svc.CreateCheckpoint(f.t.Context(), f.session, "turn")
	require.NoError(f.t, err)
}

func (f *fixture) rewind(want int) {
	f.t.Helper()
	n, err := f.svc.RewindLast(f.t.Context(), f.session)
	require.NoError(f.t, err)
	require.Equal(f.t, want, n)
}

func (f *fixture) requireContent(name, want string) {
	f.t.Helper()
	got, err := os.ReadFile(f.path(name))
	require.NoError(f.t, err)
	require.Equal(f.t, want, string(got))
}

func TestRewind_RestoresFilesOnDisk(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.put("a.txt", "original")
	f.checkpoint()
	f.edit(f.session, "a.txt", "turn 1")
	f.checkpoint()
	f.edit(f.session, "a.txt", "turn 2")

	f.rewind(1)
	f.requireContent("a.txt", "turn 1")

	// There is nothing left to do the second time.
	f.rewind(0)
}

func TestRewind_FileFirstEditedAfterCheckpoint(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.put("existing.txt", "original")
	f.checkpoint()
	f.edit(f.session, "existing.txt", "edited")
	f.edit(f.session, "existing.txt", "edited again")
	f.edit(f.session, "created.txt", "new")

	f.rewind(2)
	f.requireContent("existing.txt", "original")
	require.NoFileExists(t, f.path("created.txt"))
}

// Changes made between turns by the user, a shell command or a language
// server are not in history, and must survive undoing a later turn.
func TestRewind_KeepsChangesHistoryDidNotSee(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.edit(f.session, "a.txt", "agent")
	f.edit(f.session, "gone.txt", "agent")
	f.put("a.txt", "agent, then user")
	require.NoError(t, os.Remove(f.path("gone.txt")))
	f.checkpoint()
	f.edit(f.session, "a.txt", "clobbered")
	f.edit(f.session, "gone.txt", "back")

	f.rewind(2)
	f.requireContent("a.txt", "agent, then user")
	require.NoFileExists(t, f.path("gone.txt"))
}

func TestRewind_IncludesSubAgentEdits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	child, err := f.sessions.CreateTaskSession(t.Context(), "child", f.session, "Coder Agent")
	require.NoError(t, err)
	f.put("a.txt", "original")
	f.checkpoint()
	f.edit(child.ID, "a.txt", "sub-agent")

	f.rewind(1)
	f.requireContent("a.txt", "original")
}

func TestRewind_LeavesOtherSessionsAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	other, err := f.sessions.Create(t.Context(), "other")
	require.NoError(t, err)
	f.checkpoint()
	f.edit(other.ID, "theirs.txt", "theirs")

	f.rewind(0)
	f.requireContent("theirs.txt", "theirs")
}

func TestRewind_KeepsWhatItReplaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.edit(f.session, "a.txt", "before")
	f.checkpoint()
	f.put("a.txt", "unrecorded")

	f.rewind(1)
	f.requireContent("a.txt", "before")
	versions, err := f.history.ListBySession(t.Context(), f.session)
	require.NoError(t, err)
	var contents []string
	for _, v := range versions {
		contents = append(contents, v.Content)
	}
	require.Contains(t, contents, "unrecorded")
}

// One file that cannot be restored is reported and does not stop the rest.
func TestRewind_ReportsFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.edit(f.session, "a.txt", "before")
	f.edit(f.session, "b.txt", "before")
	f.checkpoint()
	f.edit(f.session, "b.txt", "after")
	require.NoError(t, os.Remove(f.path("a.txt")))
	require.NoError(t, os.Mkdir(f.path("a.txt"), 0o755))

	n, err := f.svc.RewindLast(t.Context(), f.session)
	require.Error(t, err)
	require.Equal(t, 1, n)
	f.requireContent("b.txt", "before")
}

// A checkpoint needs the newest version of each file, whichever session of
// the tree wrote it, and nothing of other sessions.
func TestLatestVersionsOfSessionTree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	child, err := f.sessions.CreateTaskSession(ctx, "call", f.session, "child")
	require.NoError(t, err)
	other, err := f.sessions.Create(ctx, "other")
	require.NoError(t, err)

	f.edit(f.session, "a", "a1")
	f.edit(f.session, "a", "a2")
	f.edit(f.session, "b", "b1")
	f.edit(child.ID, "b", "b2 by child")
	f.edit(child.ID, "c", "c1 by child")
	f.edit(other.ID, "a", "a3 elsewhere")
	f.edit(other.ID, "d", "d1 elsewhere")

	files, err := f.history.ListLatestBySessionTree(ctx, f.session)
	require.NoError(t, err)
	got := map[string]string{}
	for _, file := range files {
		got[filepath.Base(file.Path)] = file.Content
	}
	require.Equal(t, map[string]string{"a": "a2", "b": "b2 by child", "c": "c1 by child"}, got)
	require.Len(t, files, 3)
}

func TestVersionNumbersCountUpAcrossSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	other, err := f.sessions.Create(t.Context(), "other")
	require.NoError(t, err)
	for want, sessionID := range []string{f.session, f.session, other.ID, f.session} {
		file, err := f.history.CreateVersion(t.Context(), sessionID, "/p", "x")
		require.NoError(t, err)
		require.EqualValues(t, want, file.Version)
	}
}
