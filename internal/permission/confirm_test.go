package permission

import (
	"context"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/commandrules"
	"github.com/stretchr/testify/require"
)

func sshRequest(command string) CreatePermissionRequest {
	i := commandrules.Inspect(command)
	return CreatePermissionRequest{
		SessionID: "s", ToolCallID: "c", ToolName: "bash", Action: "execute", Path: "/tmp",
		Confirm: i.Gated(), Rules: i.Rules, Standalone: i.Standalone,
	}
}

// Privileged commands ask in every mode until the project has a rule, and
// stop asking once it does.
func TestConfirmAsksOncePerProject(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	s := NewPermissionService("/project", true, []string{"bash"})
	s.AutoApproveSession("s")
	asked := func(s Service, command string, answer func(PermissionRequest) bool) bool {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		events := s.Subscribe(ctx)
		done := make(chan bool, 1)
		go func() {
			ok, _ := s.Request(ctx, sshRequest(command))
			done <- ok
		}()
		select {
		case e := <-events:
			answer(e.Payload)
			<-done
			return true
		case ok := <-done:
			require.True(t, ok)
			return false
		}
	}

	require.True(t, asked(s, "ssh spark uptime", s.Grant), "YOLO does not cover ssh")
	require.True(t, asked(s, "ssh spark uptime", s.GrantPersistent), "a single yes is not remembered")
	require.False(t, asked(s, "ssh spark uptime -p", nil))
	require.True(t, asked(s, "ssh spark reboot", s.Deny))
	require.True(t, asked(s, "ssh $H uptime", s.GrantPersistent))
	require.True(t, asked(s, "ssh $H uptime", s.Deny), "nothing to remember, so nothing remembered")

	// In code mode the rule covers the ssh call, not what is next to it.
	s = NewPermissionService("/project", false, nil)
	require.False(t, asked(s, "ssh spark uptime", nil))
	require.True(t, asked(s, "ssh spark uptime; make deploy", s.Deny))

	other := NewPermissionService("/other", true, nil)
	require.True(t, asked(other, "ssh spark uptime", other.Deny))
}
