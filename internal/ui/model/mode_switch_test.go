package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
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
	require.Equal(t, uiInputModeCodeMode, u.mode, "in effect before any command runs")
	require.Equal(t, util.InfoTypeCodeMode, info.Type)
	require.True(t, ws.codeModeApproved["sess-1"])
	require.False(t, ws.autoApproved["sess-1"])

	info = u.toggleInputMode()().(util.InfoMsg)
	require.Equal(t, util.InfoTypeAuto, info.Type, "auto must not announce itself as yolo")
	require.Equal(t, uiInputModeAuto, u.mode)
	require.True(t, ws.autoApproved["sess-1"])
	require.False(t, ws.codeModeApproved["sess-1"])

	u.toggleInputMode()
	require.True(t, ws.yolo, "YOLO is part of the cycle")
	require.False(t, ws.autoApproved["sess-1"])

	u.toggleInputMode()
	require.Equal(t, uiInputModeCode, u.mode)
	require.False(t, ws.yolo, "leaving YOLO brings the prompts back")

	require.Empty(t, ws.cancelCalls)
	require.Empty(t, ws.setMainCalledWith, "swapping the agent would orphan the run")
	require.False(t, u.modeSwitching)
}

// Edits and auto approve changes, so they have to run the agent that can make
// them. Both ran the read-only planner.
func TestApprovingModesUseTheCoder(t *testing.T) {
	t.Parallel()
	for _, mode := range []uiInputMode{uiInputModeAcceptEdits, uiInputModeCodeMode, uiInputModeAuto} {
		u, ws := newModeUI(t, uiInputModePlan, false)
		applyModeSwitchMsg(u, u.switchMode(pendingMode{mode: mode}))
		require.Equal(t, mode, u.mode)
		require.Equal(t, config.AgentCoder, ws.setMainCalledWith)
		require.Equal(t, mode == uiInputModeAuto, ws.autoApproved["sess-1"])
		require.Equal(t, mode == uiInputModeAcceptEdits, ws.editsApproved["sess-1"])
		require.Equal(t, mode == uiInputModeCodeMode, ws.codeModeApproved["sess-1"])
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
	// Cycle from plan while busy: plan -> codeMode -> auto -> YOLO(code+yolo) -> code -> plan
	u.toggleInputMode()
	u.toggleInputMode()
	u.toggleInputMode()
	u.toggleInputMode()
	require.True(t, u.pendingMode.yolo)
	u.toggleInputMode()
	require.Equal(t, pendingMode{mode: uiInputModeCode}, *u.pendingMode)
	u.toggleInputMode()
	require.Nil(t, u.pendingMode)
	require.Equal(t, uiInputModePlan, u.mode)
}

func TestYoloFromPlanWaitsForTheRun(t *testing.T) {
	t.Parallel()
	u, ws := newModeUI(t, uiInputModePlan, true)
	u.toggleYolo()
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

// Ctrl+Y in edit or auto mode turned YOLO on under a badge that still named
// the old mode, so it looked as if nothing had happened.
func TestYoloReplacesTheOtherModes(t *testing.T) {
	t.Parallel()
	for _, mode := range []uiInputMode{uiInputModeCode, uiInputModeAcceptEdits, uiInputModeAuto} {
		u, ws := newModeUI(t, mode, true)
		u.toggleYolo()
		require.True(t, ws.yolo)
		require.Equal(t, uiInputModeCode, u.mode)
		require.Equal(t, " [yolo]", u.titleModeSuffix())
		require.Empty(t, ws.cancelCalls)

		u.toggleYolo()
		require.False(t, ws.yolo)
		require.Equal(t, uiInputModeCode, u.mode)
	}
}

// The terminal title carries the mode suffix, but View serves memoized
// frames for scroll-only updates. Without invalidation the title (and the
// status badge drawn from the same state) stayed stale until the frame TTL
// expired. Mode changes and YOLO toggles must dirty the frame cache.
func TestModeChangesInvalidateFrames(t *testing.T) {
	t.Parallel()

	u, _ := newModeUI(t, uiInputModeCode, false)
	u.frameDirty = false
	u.enterMode(uiInputModePlan)
	require.True(t, u.frameDirty, "enterMode must drop memoized frames")

	u.frameDirty = false
	u.toggleYoloMode()
	require.True(t, u.frameDirty, "toggleYoloMode must drop memoized frames")
}

// YOLO can also be turned on from outside, by another client of the server.
// The badge has to show it over a mode that approves less.
func TestBadgeShowsYoloOverEditsAndAuto(t *testing.T) {
	t.Parallel()
	sty := styles.CharmtonePantera()
	for _, mode := range []uiInputMode{uiInputModeCode, uiInputModeAcceptEdits, uiInputModeAuto} {
		s := &Status{com: &common.Common{Styles: &sty}}
		s.SetMode(mode, true)
		require.Contains(t, s.modeBadge(), "YOLO")
	}
}
