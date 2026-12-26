package agent

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"testing"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/agent/notify"
)

// TestClaimHelperProcess is the other window, for the tests below: a separate
// process holding a session until its input is closed.
func TestClaimHelperProcess(t *testing.T) {
	dir, id := os.Getenv("CRUSH_TEST_CLAIM_DIR"), os.Getenv("CRUSH_TEST_CLAIM_ID")
	if dir == "" {
		t.Skip("only runs as a helper of other tests")
	}
	if _, err := claimSession(dir, id); err != nil {
		os.Stdout.WriteString("refused\n")
		return
	}
	os.Stdout.WriteString("claimed\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0) // without releasing, as a crash would
}

// otherWindow claims a session from another process and returns a function that
// ends that process.
func otherWindow(t *testing.T, dir, id string) (end func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestClaimHelperProcess$")
	cmd.Env = append(os.Environ(), "CRUSH_TEST_CLAIM_DIR="+dir, "CRUSH_TEST_CLAIM_ID="+id)
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	line, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "claimed\n", line)
	return func() {
		in.Close()
		_ = cmd.Wait()
	}
}

func claimTestAgent(env fakeEnv, model fantasy.LanguageModel, dataDir string, tools ...fantasy.AgentTool) *sessionAgent {
	a := testSessionAgent(env, model, model, "system", tools...).(*sessionAgent)
	a.dataDir = dataDir
	return a
}

// Two windows on one session both ran, and one committed and pushed the edit
// the other was halfway through.
func TestRunRefusedWhileAnotherWindowHasTheSession(t *testing.T) {
	env, dir := testEnv(t), t.TempDir()
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	a := claimTestAgent(env, &finishStreamModel{text: "done"}, dir)
	end := otherWindow(t, dir, sess.ID)

	var reported notify.RunComplete
	call := SessionAgentCall{
		SessionID: sess.ID, RunID: "r", Prompt: "commit and push",
		OnComplete: func(rc notify.RunComplete) { reported = rc },
	}
	_, err = a.Run(t.Context(), call)
	require.ErrorIs(t, err, ErrSessionInUse)
	require.Equal(t, ErrSessionInUse.Error(), reported.Error, "crush run would wait forever")
	require.False(t, a.IsSessionBusy(sess.ID), "the window would queue every later prompt")
	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	require.Empty(t, msgs, "the running window would answer a prompt it was not given")
	require.ErrorIs(t, a.Summarize(t.Context(), sess.ID, nil, nil), ErrSessionInUse)

	// The other window going away, even without releasing, frees the session.
	end()
	_, err = a.Run(t.Context(), call)
	require.NoError(t, err)
}

// A run that summarizes or takes up a queued prompt claims again what it
// holds. A plain file lock would refuse it, and every queued prompt with it.
func TestClaimCountsWithinOneProcess(t *testing.T) {
	dir := t.TempDir()
	first, err := claimSession(dir, "s")
	require.NoError(t, err)
	second, err := claimSession(dir, "s")
	require.NoError(t, err)

	first()
	first() // a second release must not give away the claim still held
	require.Equal(t, "refused\n", helperAnswer(t, dir, "s"))
	require.Equal(t, "claimed\n", helperAnswer(t, dir, "another"), "other sessions stay free")
	second()
	require.Equal(t, "claimed\n", helperAnswer(t, dir, "s"))
}

func helperAnswer(t *testing.T, dir, id string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestClaimHelperProcess$")
	cmd.Env = append(os.Environ(), "CRUSH_TEST_CLAIM_DIR="+dir, "CRUSH_TEST_CLAIM_ID="+id)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	_ = cmd.Wait()
	return line
}

// A finished run gives the session up, or the other window could never use it.
func TestRunReleasesTheSession(t *testing.T) {
	env, dir := testEnv(t), t.TempDir()
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	a := claimTestAgent(env, &finishStreamModel{text: "done"}, dir)
	_, err = a.Run(context.Background(), SessionAgentCall{SessionID: sess.ID, Prompt: "hello"})
	require.NoError(t, err)
	require.Equal(t, "claimed\n", helperAnswer(t, dir, sess.ID))
}
