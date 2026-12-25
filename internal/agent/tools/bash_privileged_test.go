package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/commandrules"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/stretchr/testify/require"
)

// The programs are stand-ins found through PATH. Nothing here may reach a
// real host or become root.
func TestBashPrivilegedCommands(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"ssh", "sudo"} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho fake-"+name+" \"$@\"\n"), 0o755))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "deploy.sh"), []byte("ssh spark uptime\n"), 0o755))

	perms := &recordingPermissionService{Broker: pubsub.NewBroker[permission.PermissionRequest](), allow: true}
	attribution := &config.Attribution{TrailerStyle: config.TrailerStyleNone}
	run := func(canAsk bool, command string) fantasy.ToolResponse {
		tool := NewBashTool(perms, dir, dir, attribution, "m", nil, canAsk)
		return runBashTool(t, tool, context.WithValue(t.Context(), SessionIDContextKey, "s"), BashParams{Command: command, Description: "x"})
	}

	require.Contains(t, run(true, "ssh spark uptime").Content, "fake-ssh spark uptime")
	require.Contains(t, run(true, "H=spark; ssh $H uptime").Content, "fake-ssh spark uptime")
	require.Contains(t, run(true, "sudo rm x").Content, "not allowed")
	require.Contains(t, run(true, "X=rm; sudo $X y").Content, "not allowed", "hidden from the text, caught when it runs")
	require.Contains(t, run(true, "S=ssh; $S spark uptime").Content, "not allowed", "the user was never told about ssh")

	// A script says nothing about ssh when it is approved.
	require.Contains(t, run(true, "./deploy.sh").Content, "not allowed")
	require.Contains(t, run(false, "ssh spark uptime").Content, "non-interactive")
	require.NoError(t, commandrules.Add(dir, commandrules.Inspect("ssh spark uptime").Rules))
	require.Contains(t, run(true, "./deploy.sh").Content, "fake-ssh spark uptime")
	require.Contains(t, run(false, "ssh spark uptime").Content, "fake-ssh spark uptime")
}

// An approval covers the call the user saw, however its program was named,
// and nothing reaches ssh or sudo through another command without one.
func TestPrivilegedBlockerWithWrappedCommands(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	project := t.TempDir()
	blocked := func(approved, command string) bool {
		blocks := append(blockFuncs(nil), privilegedBlocker(project, commandrules.Inspect(approved)))
		// An empty PATH and a missing program keep anything from running.
		sh := shell.NewShell(&shell.Options{WorkingDir: project, Env: []string{"PATH=" + project}, BlockFuncs: blocks})
		_, _, err := sh.Exec(t.Context(), command)
		return err != nil && strings.Contains(err.Error(), "not allowed for security reasons")
	}
	require.False(t, blocked("sudo -n whoami", "sudo -n whoami"))
	require.False(t, blocked("ssh box uptime", "ssh box uptime"))
	for _, command := range []string{
		"sudo -n whoami", "env sudo -n whoami", "sh -c 'ssh box uptime'", "echo box | xargs ssh",
	} {
		require.True(t, blocked("", command), command)
	}

	approved := privilegedBlocker(project, commandrules.Inspect("/usr/bin/sudo -n whoami"))
	require.False(t, approved([]string{"/usr/bin/sudo", "-n", "whoami"}))
}
