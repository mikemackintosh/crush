package shell

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSandbox_WritePaths(t *testing.T) {
	t.Parallel()
	inside, outside := t.TempDir(), t.TempDir()
	ctx := WithSandbox(t.Context(), Sandbox{WritePaths: []string{inside}})
	run := func(command string) error {
		_, _, err := NewShell(&Options{WorkingDir: inside}).Exec(ctx, command)
		return err
	}
	if runtime.GOOS != "darwin" {
		require.ErrorIs(t, run("true"), errNoWriteSandbox, "must not run without the limit")
		return
	}
	require.NoError(t, os.WriteFile(filepath.Join(inside, "script.sh"), []byte("#!/bin/sh\necho x > \"$1\"\n"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(inside, "source"), []byte("echo x > \"$1\"\n"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(outside, "f"), filepath.Join(inside, "link")))

	for _, command := range []string{
		"echo x > f",
		"touch g && mkdir -p a/b && cp g a/b/",
		"./script.sh h",
		"echo x > /dev/null; ls /nope 2> /dev/null; true",
		"sh -c 'echo x 2>/dev/null >> f'",
	} {
		require.NoError(t, run(command), command)
	}
	target := filepath.Join(outside, "f")
	for _, command := range []string{
		"echo x > " + target,
		"echo x >> " + target,
		"touch " + target,
		"sh -c 'echo x > " + target + "'",
		"./script.sh " + target,
		"./source " + target,
		"echo x > link",
		"touch link",
		"cd " + outside + " && echo x > f",
	} {
		require.Error(t, run(command), command)
		require.NoFileExists(t, target, command)
	}
}

func TestSandbox_StripEnv(t *testing.T) {
	t.Parallel()
	sh := NewShell(&Options{WorkingDir: t.TempDir(), Env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=/home/me", "SSH_AUTH_SOCK=/tmp/agent", "KEYBOARD=us", "TOKENIZERS_PARALLELISM=false",
		"PROXY=http://localhost:8080", "OPENAI_API_KEY=leak", "GITHUB_TOKEN=leak", "AWS_ACCESS_KEY_ID=leak",
		"AWS_SECRET_ACCESS_KEY=leak", "DB_PASSWORD=leak", "npm_token=leak", "DATABASE_URL=postgres://me:leak@db/x",
	}})
	out, _, err := sh.Exec(WithSandbox(t.Context(), Sandbox{StripEnv: true}), "env")
	require.NoError(t, err)
	require.NotContains(t, out, "leak")
	for _, keep := range []string{"HOME=", "SSH_AUTH_SOCK=", "KEYBOARD=", "TOKENIZERS_PARALLELISM=", "PROXY="} {
		require.Contains(t, out, keep)
	}
}
