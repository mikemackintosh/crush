package shell

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBlockedCommandsBehindOthers(t *testing.T) {
	t.Parallel()
	blocks := []BlockFunc{
		CommandsBlocker([]string{"rm", "curl"}),
		ArgumentsBlocker("npm", []string{"install"}, []string{"-g"}),
	}
	run := func(t *testing.T, command string) (string, error) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644))
		_, _, err := NewShell(&Options{WorkingDir: dir, BlockFuncs: blocks}).Exec(t.Context(), command)
		return filepath.Join(dir, "f"), err
	}
	for _, command := range []string{
		"rm f", "/bin/rm f", `\rm f`, "command rm f", "env rm f", "env -i -u X A=b rm f", "env -S 'rm f'",
		"/usr/bin/env rm f", "nice -n 5 rm f", "nice -n5 rm f", "nohup rm f", "time rm f",
		"timeout -s KILL 5 rm f", "sh -c 'rm f'", `bash -ec "cd . && 'rm' f"`, "sh -c 'echo $(rm f)'",
		"echo f | xargs rm", "echo f | xargs -n 1 -- rm", "echo f | xargs -0I{} sh -c 'rm {}'",
		"find . -name f -delete", "find . -name f -exec rm {} +", "find . -exec echo {} ';' -exec rm {} ';'",
		"env curl x", "env npm install -g x",
	} {
		file, err := run(t, command)
		require.ErrorContains(t, err, "not allowed", command)
		require.FileExists(t, file, command)
	}
	for _, command := range []string{
		"echo rm f", "echo f | xargs echo rm", "env A=rm true", "sh -c 'echo rm f'", "find . -name rm",
		"grep -c x f", "nice -n 5 echo rm",
	} {
		_, err := run(t, command)
		require.NoError(t, err, command)
	}
}

// Background jobs check their commands at the same time. Only the race
// detector can fail this test.
func TestCommandsInConcurrently(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { commandsIn([]string{"sh", "-c", "echo a 'b'"}) })
	}
	wg.Wait()
}
