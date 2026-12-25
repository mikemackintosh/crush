package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/charmbracelet/crush/internal/fsext"
	"mvdan.cc/sh/v3/interp"
)

// Sandbox limits what the commands of a [Shell] can reach.
type Sandbox struct {
	// WritePaths are the only places commands may write to. Empty means
	// anywhere. The limit covers child processes, so it needs help from the
	// operating system; where there is none, commands refuse to run rather
	// than run without the limit.
	WritePaths []string
	// StripEnv hides environment variables that look like credentials.
	StripEnv bool
}

type sandboxKey struct{}

// WithSandbox returns a context whose commands run inside sb.
func WithSandbox(ctx context.Context, sb Sandbox) context.Context {
	paths := make([]string, len(sb.WritePaths))
	for i, p := range sb.WritePaths {
		paths[i] = fsext.ResolvePath(p)
	}
	sb.WritePaths = paths
	return context.WithValue(ctx, sandboxKey{}, sb)
}

func sandboxFrom(ctx context.Context) Sandbox {
	sb, _ := ctx.Value(sandboxKey{}).(Sandbox)
	return sb
}

const sandboxExec = "/usr/bin/sandbox-exec"

var errNoWriteSandbox = errors.New("the allowed_paths sandbox setting is only supported on macOS; remove it to run commands")

// check reports whether this system can enforce the sandbox.
func (sb Sandbox) check() error {
	if len(sb.WritePaths) == 0 {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return errNoWriteSandbox
	}
	if _, err := os.Stat(sandboxExec); err != nil {
		return fmt.Errorf("cannot enforce allowed_paths: %w", err)
	}
	return nil
}

// wrap returns the program and arguments that run path inside the sandbox.
func (sb Sandbox) wrap(path string, args []string) (string, []string) {
	if len(sb.WritePaths) == 0 {
		return path, args
	}
	wrapped := []string{sandboxExec, "-p", sb.profile(), path}
	return sandboxExec, append(wrapped, args[1:]...)
}

// profile is written in the sandbox profile language. The last matching rule
// wins.
func (sb Sandbox) profile() string {
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	b.WriteString(`(allow file-write* (literal "/dev/null") (literal "/dev/zero") (literal "/dev/tty") (regex #"^/dev/fd/")`)
	for _, p := range sb.WritePaths {
		fmt.Fprintf(&b, "\n  (subpath \"%s\")", quote.Replace(p))
	}
	b.WriteString(")\n")
	return b.String()
}

// allowsWrite reports whether the shell itself may write to path.
func (sb Sandbox) allowsWrite(path string) bool {
	if len(sb.WritePaths) == 0 || strings.HasPrefix(path, "/dev/fd/") {
		return true
	}
	switch path {
	case "/dev/null", "/dev/tty", "/dev/stdout", "/dev/stderr":
		return true
	}
	real := fsext.ResolvePath(path)
	for _, dir := range sb.WritePaths {
		if fsext.HasPrefix(real, dir) {
			return true
		}
	}
	return false
}

// openHandler applies the sandbox to files the shell opens in this process,
// which is what redirections do.
func openHandler() interp.OpenHandlerFunc {
	next := interp.DefaultOpenHandler()
	return func(ctx context.Context, path string, flag int, perm os.FileMode) (io.ReadWriteCloser, error) {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
			full := path
			if !filepath.IsAbs(full) {
				full = filepath.Join(interp.HandlerCtx(ctx).Dir, full)
			}
			if !sandboxFrom(ctx).allowsWrite(full) {
				return nil, &os.PathError{Op: "open", Path: path, Err: errors.New("outside the sandbox's allowed_paths")}
			}
		}
		return next(ctx, path, flag, perm)
	}
}

var (
	secretName = regexp.MustCompile(`(?i)(^|_)(TOKEN|SECRET|PASSWORD|PASSWD|PASSPHRASE|CREDENTIALS?|API_?KEY|ACCESS_KEY|ACCESS_KEY_ID|PRIVATE_KEY|SECRET_KEY|ENCRYPTION_KEY)(_|$)|(TOKEN|SECRET|PASSWORD|APIKEY)$|_KEY$`)
	// secretURL matches a URL with a password in it, as in DATABASE_URL.
	secretURL = regexp.MustCompile(`://[^/\s:@]*:[^/\s@]+@`)
)

// withoutSecrets returns env without the variables whose name or value looks
// like a credential.
func withoutSecrets(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if secretName.MatchString(name) || secretURL.MatchString(value) {
			continue
		}
		kept = append(kept, kv)
	}
	return kept
}
