package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/stretchr/testify/require"
)

func newModeUI(t *testing.T, mode uiInputMode, busy bool) (*UI, *testWorkspace) {
	t.Helper()
	u, ws := newPlanUI(t, "sess-1")
	u.mode = mode
	ws.agentReady, ws.agentBusy = true, busy
	u.agentBusyCache.set(busy)
	return u, ws
}

// Shift+Tab during a run used to cancel it. It now changes permissions under
// the run, right away and without touching the agent.
func TestToggleInputMode_KeepsTheRunGoing(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModeCode, true)

	info := u.toggleInputMode()().(util.InfoMsg)
	require.Equal(t, uiInputModeAcceptEdits, u.mode, "in effect before any command runs")
	require.Equal(t, util.InfoTypeEdits, info.Type)
	require.True(t, ws.editsApproved["sess-1"])
	require.False(t, ws.autoApproved["sess-1"])

	info = u.toggleInputMode()().(util.InfoMsg)
	require.Equal(t, util.InfoTypeAuto, info.Type, "auto must not announce itself as yolo")
	require.Equal(t, uiInputModeAuto, u.mode)
	require.True(t, ws.autoApproved["sess-1"])
	require.False(t, ws.editsApproved["sess-1"])

	u.toggleInputMode()
	require.Equal(t, uiInputModeCode, u.mode)
	require.False(t, ws.autoApproved["sess-1"], "leaving auto brings the prompts back")

	require.Empty(t, ws.cancelCalls)
	require.Empty(t, ws.setMainCalledWith, "swapping the agent would orphan the run")
	require.False(t, u.modeSwitching)
}

// Edits and auto approve changes, so they have to run the agent that can make
// them. Both ran the read-only planner.
func TestApprovingModesUseTheCoder(t *testing.T) {
	t.Parallel()
	for _, mode := range []uiInputMode{uiInputModeAcceptEdits, uiInputModeAuto} {
		u, ws := newModeUI(t, uiInputModePlan, false)
		applyModeSwitchMsg(u, u.switchMode(pendingMode{mode: mode}))
		require.Equal(t, mode, u.mode)
		require.Equal(t, config.AgentCoder, ws.setMainCalledWith)
		require.Equal(t, mode == uiInputModeAuto, ws.autoApproved["sess-1"])
		require.Equal(t, mode == uiInputModeAcceptEdits, ws.editsApproved["sess-1"])
	}
}

// The planner cannot become the coder halfway through a run, so leaving plan
// mode waits. Until then the UI must keep saying plan, which is what runs.
func TestLeavingPlanWaitsForTheRun(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModePlan, true)

	info := u.toggleInputMode()().(util.InfoMsg)
	require.Contains(t, info.Msg, "Edit mode starts when this run finishes")
	require.Equal(t, uiInputModePlan, u.mode)
	require.Empty(t, ws.autoApproved)
	require.Nil(t, u.applyPendingMode(), "still running")

	ws.agentBusy = false
	u.agentBusyCache.set(false)
	applyModeSwitchMsg(u, u.applyPendingMode())
	require.Equal(t, uiInputModeAcceptEdits, u.mode)
	require.Equal(t, config.AgentCoder, ws.setMainCalledWith)
	require.Nil(t, u.pendingMode)
	require.Empty(t, ws.cancelCalls)
}

// Cycling on past a waiting change comes back round to where it started.
func TestPendingModeCanBeTakenBack(t *testing.T) {
	t.Parallel()
	u, _ := newModeUI(t, uiInputModePlan, true)
	u.toggleInputMode()
	u.toggleInputMode()
	u.toggleInputMode()
	require.Equal(t, uiInputModeCode, u.pendingMode.mode)
	u.toggleInputMode()
	require.Nil(t, u.pendingMode)
	require.Equal(t, uiInputModePlan, u.mode)
}

func TestYoloFromPlanWaitsForTheRun(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModePlan, true)
	u.switchPlanToYolo()
	require.False(t, ws.yolo)
	require.Empty(t, ws.cancelCalls)

	ws.agentBusy = false
	u.agentBusyCache.set(false)
	applyModeSwitchMsg(u, u.applyPendingMode())
	require.Equal(t, uiInputModeCode, u.mode)
	require.True(t, ws.yolo)
}

// The badge says auto, so the session it applies to must really be approved,
// and one it was never turned on for must not look approved.
func TestAutoModeFollowsTheSession(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModeCode, false)
	u.session = nil
	u.switchMode(pendingMode{mode: uiInputModeAuto})
	u.adoptNewSession(session.Session{ID: "new"})
	require.True(t, ws.autoApproved["new"])

	require.Nil(t, u.resetPlanModeState())
	require.Equal(t, uiInputModeCode, u.mode)
	require.False(t, ws.autoApproved["new"])
}

// The model refresh can be slow and must not hold the switch up.
func TestModeSwitchDoesNotWaitForTheModel(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModeCode, false)
	cmds := applyModeSwitchMsg(u, u.toggleInputMode())
	require.Equal(t, uiInputModePlan, u.mode)
	require.Zero(t, ws.updateCalls)
	for _, c := range cmds {
		c()
	}
	require.Equal(t, 1, ws.updateCalls)
}
