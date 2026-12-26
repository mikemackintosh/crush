package session

import (
	"testing"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/stretchr/testify/require"
)

func promptWith(date, status string) string {
	return "You are Crush.\n\n<env>\nWorking directory: /p\nToday's date: " + date +
		"\n\nGit status (snapshot at conversation start - may be outdated):\n" + status + "\n</env>\n\nMore."
}

// Resuming a session has to send the same system prompt, or the provider
// reads the whole conversation again.
func TestPinEnvironment(t *testing.T) {
	t.Parallel()

	conn, err := db.Connect(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	sessions := NewService(db.New(conn), conn)

	first, later := promptWith("12/24/2026", "M a.go"), promptWith("12/25/2026", "M a.go\nM b.go")
	sess, err := sessions.Create(t.Context(), "one")
	require.NoError(t, err)

	got, err := sessions.PinEnvironment(t.Context(), sess, first)
	require.NoError(t, err)
	require.Equal(t, first, got)
	got, err = sessions.PinEnvironment(t.Context(), sess, later)
	require.NoError(t, err)
	require.Equal(t, first, got, "a resumed session sent a different system prompt")

	// Only the snapshot is held: a change to the instructions still arrives.
	got, err = sessions.PinEnvironment(t.Context(), sess, later+" New rule.")
	require.NoError(t, err)
	require.Equal(t, first+" New rule.", got)

	// Another session has its own.
	other, err := sessions.Create(t.Context(), "two")
	require.NoError(t, err)
	got, err = sessions.PinEnvironment(t.Context(), other, later)
	require.NoError(t, err)
	require.Equal(t, later, got)

	// A fork shares its source's conversation, so its snapshot too.
	fork, err := sessions.Create(t.Context(), "fork")
	require.NoError(t, err)
	require.NoError(t, sessions.SetForkedFrom(t.Context(), fork.ID, sess.ID))
	fork.ForkedFrom = sess.ID
	got, err = sessions.PinEnvironment(t.Context(), fork, later)
	require.NoError(t, err)
	require.Equal(t, first, got)

	// A summary starts the conversation over, with a snapshot of its own.
	sess.SummaryMessageID = "summary"
	for range 2 {
		got, err = sessions.PinEnvironment(t.Context(), sess, later)
		require.NoError(t, err)
		require.Equal(t, later, got)
	}

	// Nothing to hold, nothing changed.
	got, err = sessions.PinEnvironment(t.Context(), sess, "no block here")
	require.NoError(t, err)
	require.Equal(t, "no block here", got)

	require.NoError(t, sessions.Delete(t.Context(), other.ID))
}
