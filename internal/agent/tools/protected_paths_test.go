package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckSymlinkEscape_SafePath(t *testing.T) {
	dir := t.TempDir()
	subdir := filepath.Join(dir, "sub")
	require.NoError(t, os.MkdirAll(subdir, 0o755))

	file := filepath.Join(subdir, "test.go")
	require.NoError(t, os.WriteFile(file, []byte("package main"), 0o644))

	err := CheckSymlinkEscape(file, dir)
	require.NoError(t, err)
}

func TestCheckSymlinkEscape_EscapesViaSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	// Create a symlink inside dir that points outside.
	link := filepath.Join(dir, "escape")
	require.NoError(t, os.Symlink(outside, link))

	target := filepath.Join(link, "secret.txt")

	err := CheckSymlinkEscape(target, dir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "outside working directory")
}

func TestCheckSymlinkEscape_NonexistentFile(t *testing.T) {
	dir := t.TempDir()

	// File doesn't exist but parent is safe.
	file := filepath.Join(dir, "new_file.go")
	err := CheckSymlinkEscape(file, dir)
	require.NoError(t, err)
}

func TestCheckSymlinkEscape_NonexistentParentWithBadSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	// Symlink in dir points to outside.
	link := filepath.Join(dir, "badlink")
	require.NoError(t, os.Symlink(outside, link))

	// Trying to write through the bad symlink.
	file := filepath.Join(link, "file.txt")

	err := CheckSymlinkEscape(file, dir)
	require.Error(t, err)
}

func TestIsProtectedPath(t *testing.T) {
	require.True(t, IsProtectedPath("/home/user/project/.git/config"))
	require.True(t, IsProtectedPath("/home/user/project/.agents/skills/foo/SKILL.md"))
	require.True(t, IsProtectedPath("/home/user/project/.crush/data.db"))
	require.False(t, IsProtectedPath("/home/user/project/internal/main.go"))
	require.False(t, IsProtectedPath("/tmp/random/file.txt"))
}

func TestCheckSymlinkEscape_TargetsThatDoNotExistYet(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(outside, "missing"), filepath.Join(dir, "dangling")))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "linkdir")))

	require.Error(t, CheckSymlinkEscape(filepath.Join(dir, "dangling"), dir))
	require.Error(t, CheckSymlinkEscape(filepath.Join(dir, "linkdir", "new", "dir", "f"), dir))
	require.NoError(t, CheckSymlinkEscape(filepath.Join(dir, "new", "dir", "f"), dir))
	require.NoError(t, CheckSymlinkEscape(filepath.Join(dir, "..name"), dir))
}
