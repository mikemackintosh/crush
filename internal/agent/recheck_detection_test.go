package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/message"
)

func bashStep(t *testing.T, command string) fantasy.StepResult {
	t.Helper()
	input, err := json.Marshal(map[string]string{"command": command, "description": "Check"})
	require.NoError(t, err)
	return makeToolStep("bash", string(input), command)
}

// The commands of a real run that was asked to commit when there was nothing to
// commit. No two are alike, so the check for repeated calls never fired.
var recordedLoop = []string{
	`git status`,
	`git log --oneline -3`,
	`git status --short`,
	`git log --oneline -1 && echo "---" && git status`,
	`git log --oneline -5`,
	`git log --oneline origin/main..HEAD 2>/dev/null || echo "No unpushed commits"`,
	`git branch -vv`,
	`git log --oneline fork/main..HEAD | wc -l`,
	`git remote -v`,
	`echo "Current branch:" && git branch --show-current && git rev-parse --abbrev-ref HEAD`,
}

func TestOnlyRechecksRepository(t *testing.T) {
	t.Parallel()
	var steps []fantasy.StepResult
	stoppedAt := 0
	for i, command := range recordedLoop {
		steps = append(steps, bashStep(t, command))
		require.False(t, hasRepeatedToolCalls(steps, loopDetectionWindowSize, loopDetectionMaxRepeats))
		if onlyRechecksRepository(steps, maxRepositoryRechecks) && stoppedAt == 0 {
			stoppedAt = i + 1
		}
	}
	require.Equal(t, maxRepositoryRechecks, stoppedAt)

	for name, step := range map[string]fantasy.StepResult{
		"a commit":        bashStep(t, `git commit -m "x"`),
		"reading a file":  makeToolStep("view", `{"file_path":"a.go"}`, "x"),
		"a text response": makeEmptyStep(),
	} {
		mixed := append(append([]fantasy.StepResult{}, steps[:4]...), step)
		require.False(t, onlyRechecksRepository(mixed, maxRepositoryRechecks), name)
	}
}

// Work mistaken for a recheck would stop the agent in the middle of it.
func TestIsRepositoryCheck(t *testing.T) {
	t.Parallel()
	for _, command := range recordedLoop {
		require.True(t, isRepositoryCheck(command), command)
	}
	for _, command := range []string{
		``, `echo hi`, `git`, `git push`, `git fetch`, `git add . && git status`,
		`git branch -D old`, `git branch new`, `git remote add x y`, `git show HEAD`,
		`git diff internal/a.go`, `git log -p`, `git log -- internal/a.go`, `git log -S needle`,
		`git status > out.txt`, `git status; go build ./...`, `echo $(rm x) && git status`,
		`git status && "$TOOL"`, `ssh host git status`, `git status (`,
	} {
		require.False(t, isRepositoryCheck(command), command)
	}
}

// recheckingModel asks git the same thing in new words for as long as it is let.
type recheckingModel struct {
	finishStreamModel
	calls int
}

func (m *recheckingModel) Stream(context.Context, fantasy.Call) (fantasy.StreamResponse, error) {
	m.calls++
	if m.calls > 20 {
		return m.finishStreamModel.Stream(context.Background(), fantasy.Call{})
	}
	id, input := fmt.Sprintf("call%d", m.calls), fmt.Sprintf(`{"command":"git log --oneline -%d"}`, m.calls)
	return func(yield func(fantasy.StreamPart) bool) {
		_ = yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolCall, ID: id, ToolCallName: "bash", ToolCallInput: input}) &&
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonToolCalls})
	}, nil
}

// Stopped without a word, a turn ends on a tool result and looks finished.
func TestRunSaysWhyItStopped(t *testing.T) {
	env := testEnv(t)
	sess, err := env.sessions.Create(t.Context(), "s")
	require.NoError(t, err)
	bash := fantasy.NewAgentTool("bash", "runs a command",
		func(context.Context, struct {
			Command string `json:"command"`
		}, fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return fantasy.NewTextResponse("nothing to commit"), nil
		})
	model := &recheckingModel{finishStreamModel: finishStreamModel{text: "done"}}
	// The title is written by a model of its own, or it would use up these calls.
	a := testSessionAgent(env, model, &finishStreamModel{text: "title"}, "system", bash)
	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "commit and push"})
	require.NoError(t, err)

	msgs, err := env.messages.List(t.Context(), sess.ID)
	require.NoError(t, err)
	last := msgs[len(msgs)-1]
	require.Equal(t, message.Assistant, last.Role)
	require.Equal(t, recheckNote, last.Content().Text)
	require.True(t, last.IsFinished(), "the window would show it as still being written")
	results := 0
	for _, m := range msgs {
		results += len(m.ToolResults())
	}
	require.Equal(t, maxRepositoryRechecks, results)
	require.False(t, strings.Contains(last.Content().Text, "\n"))
}
