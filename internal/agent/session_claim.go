package agent

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/charmbracelet/crush/internal/lock"
	"github.com/charmbracelet/crush/internal/session"
)

// sessionClaims records the sessions this process is running, by lock file.
//
// The busy check only sees runs in its own process. Two windows open on one
// session both passed it, and each run then answered the other's prompts: one
// committed and pushed the edit the other was halfway through.
//
// It is shared by every agent in the process, and counted, because a file lock
// also refuses its own process: a run that summarizes, or goes on to a queued
// prompt, claims a session it already holds.
var sessionClaims = struct {
	sync.Mutex
	held map[string]*sessionClaim
}{held: map[string]*sessionClaim{}}

type sessionClaim struct {
	count   int
	release func()
}

// claimSession reserves a session for this process until the returned function
// is called. It fails with ErrSessionInUse when another process has it. The
// system drops a claim when its process ends, so a crash leaves nothing behind.
func claimSession(dataDir, sessionID string) (func(), error) {
	if dataDir == "" {
		return func() {}, nil
	}
	dir := filepath.Join(dataDir, "session-locks")
	// Hashed, as a sub-agent's session ID holds text the provider chose.
	path := filepath.Join(dir, session.HashID(sessionID)+".lock")

	sessionClaims.Lock()
	defer sessionClaims.Unlock()
	claim, ok := sessionClaims.held[path]
	if !ok {
		release, err := openSessionLock(dir, path)
		if errors.Is(err, lock.ErrContended) {
			return nil, ErrSessionInUse
		}
		if err != nil {
			// Some network file systems have no locks. Working unguarded there,
			// as before, beats not working at all.
			slog.Warn("Could not check whether another Crush is using this session", "error", err)
			return func() {}, nil
		}
		claim = &sessionClaim{release: release}
		sessionClaims.held[path] = claim
	}
	claim.count++

	return sync.OnceFunc(func() {
		sessionClaims.Lock()
		defer sessionClaims.Unlock()
		if claim.count--; claim.count == 0 {
			delete(sessionClaims.held, path)
			claim.release()
		}
	}), nil
}

func openSessionLock(dir, path string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create session lock directory: %w", err)
	}
	return lock.TryFile(path)
}
