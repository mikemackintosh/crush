// Package checkpoint provides automatic file snapshots at each user prompt,
// enabling rewind/undo of code changes made during a session.
package checkpoint

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/google/uuid"
)

// Checkpoint represents a snapshot of all tracked files at a point in time.
type Checkpoint struct {
	ID        string
	SessionID string
	Label     string // Human-readable label (e.g., truncated prompt)
	CreatedAt int64
	FileCount int // Number of files captured
}

// Service manages checkpoints and provides rewind operations.
type Service interface {
	pubsub.Subscriber[Checkpoint]

	// CreateCheckpoint captures the current state of all session-tracked files.
	// Called automatically before each agent turn processes a user prompt.
	CreateCheckpoint(ctx context.Context, sessionID, label string) (*Checkpoint, error)

	// ListCheckpoints returns all checkpoints for a session, newest first.
	ListCheckpoints(ctx context.Context, sessionID string) ([]Checkpoint, error)

	// GetCheckpoint returns a specific checkpoint by ID.
	GetCheckpoint(ctx context.Context, id string) (*Checkpoint, error)

	// RewindCode puts the files edited in the session, sub-agents included,
	// back on disk as they were at the given checkpoint. Files created since
	// are removed. Files that only a shell command touched are not tracked
	// and stay as they are.
	//
	// Returns the number of files that changed. An error for one file does
	// not stop the others.
	RewindCode(ctx context.Context, checkpointID string) (int, error)

	// RewindLast restores all files to the most recent checkpoint.
	RewindLast(ctx context.Context, sessionID string) (int, error)

	// DeleteCheckpointsAfter removes checkpoints created after the given checkpoint.
	DeleteCheckpointsAfter(ctx context.Context, sessionID, checkpointID string) error

	// LatestCheckpoint returns the most recent checkpoint for a session.
	LatestCheckpoint(ctx context.Context, sessionID string) (*Checkpoint, error)
}

type service struct {
	*pubsub.Broker[Checkpoint]
	q       *db.Queries
	history history.Service
	db      *sql.DB
}

func NewService(q *db.Queries, hist history.Service, database *sql.DB) Service {
	return &service{
		Broker:  pubsub.NewBroker[Checkpoint](),
		q:       q,
		history: hist,
		db:      database,
	}
}

func (s *service) CreateCheckpoint(ctx context.Context, sessionID, label string) (*Checkpoint, error) {
	// Before the transaction: recording a version opens one of its own.
	files, err := s.currentFiles(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	now := time.Now().Unix()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	qtx := s.q.WithTx(tx)

	cp, err := qtx.CreateCheckpoint(ctx, db.CreateCheckpointParams{
		ID:        uuid.New().String(),
		SessionID: sessionID,
		Label:     label,
		CreatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("create checkpoint: %w", err)
	}

	for _, f := range files {
		err := qtx.CreateFileSnapshot(ctx, db.CreateFileSnapshotParams{
			CheckpointID: cp.ID,
			Path:         f.Path,
			HistoryID:    f.ID,
			Version:      f.Version,
		})
		if err != nil {
			return nil, fmt.Errorf("create file snapshot for %s: %w", f.Path, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	result := &Checkpoint{
		ID:        cp.ID,
		SessionID: cp.SessionID,
		Label:     cp.Label,
		CreatedAt: cp.CreatedAt,
		FileCount: len(files),
	}

	s.Publish(pubsub.CreatedEvent, *result)
	return result, nil
}

func (s *service) ListCheckpoints(ctx context.Context, sessionID string) ([]Checkpoint, error) {
	rows, err := s.q.ListCheckpointsBySession(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list checkpoints: %w", err)
	}

	checkpoints := make([]Checkpoint, 0, len(rows))
	for _, r := range rows {
		count, _ := s.q.CountFileSnapshots(ctx, r.ID)
		checkpoints = append(checkpoints, Checkpoint{
			ID:        r.ID,
			SessionID: r.SessionID,
			Label:     r.Label,
			CreatedAt: r.CreatedAt,
			FileCount: int(count),
		})
	}
	return checkpoints, nil
}

func (s *service) GetCheckpoint(ctx context.Context, id string) (*Checkpoint, error) {
	r, err := s.q.GetCheckpoint(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get checkpoint: %w", err)
	}
	count, _ := s.q.CountFileSnapshots(ctx, id)
	return &Checkpoint{
		ID:        r.ID,
		SessionID: r.SessionID,
		Label:     r.Label,
		CreatedAt: r.CreatedAt,
		FileCount: int(count),
	}, nil
}

// absent is the history ID of a snapshot of a file that did not exist.
const absent = ""

// trackedFile is what history knows about one path in a session.
type trackedFile struct {
	first  history.File // The content before the session first touched it.
	latest history.File
}

// trackedFiles returns the files edited in a session and its sub-agents.
func (s *service) trackedFiles(ctx context.Context, sessionID string) (map[string]trackedFile, error) {
	versions, err := s.history.ListBySessionTree(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("listing session files: %w", err)
	}
	files := make(map[string]trackedFile)
	for _, v := range versions {
		f, ok := files[v.Path]
		if !ok {
			f.first = v
		}
		f.latest = v
		files[v.Path] = f
	}
	return files, nil
}

// currentFiles returns the version of each tracked file that matches what is
// on disk now, recording one where history is behind. It falls behind when a
// file is changed by the user, a shell command or a language server.
func (s *service) currentFiles(ctx context.Context, sessionID string) ([]history.File, error) {
	tracked, err := s.history.ListLatestBySessionTree(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("listing session files: %w", err)
	}
	files := make([]history.File, 0, len(tracked))
	for _, latest := range tracked {
		path := latest.Path
		content, exists, err := readFile(path)
		switch {
		case err != nil:
			// Failing here would leave no checkpoint, and a rewind would then go
			// back a turn too far. The last known version is the better guess.
			slog.Warn("Failed to read file for checkpoint", "path", path, "error", err)
		case !exists:
			latest = history.File{ID: absent, Path: path}
		case content != latest.Content:
			latest, err = s.history.CreateVersion(ctx, sessionID, path, content)
			if err != nil {
				return nil, fmt.Errorf("recording %s: %w", path, err)
			}
		}
		files = append(files, latest)
	}
	return files, nil
}

func (s *service) RewindCode(ctx context.Context, checkpointID string) (int, error) {
	cp, err := s.GetCheckpoint(ctx, checkpointID)
	if err != nil {
		return 0, err
	}
	snapshots, err := s.q.ListFileSnapshots(ctx, checkpointID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}
	tracked, err := s.trackedFiles(ctx, cp.SessionID)
	if err != nil {
		return 0, err
	}

	restored := 0
	var errs []error
	restore := func(path, content string, exists bool) {
		changed, err := s.restoreFile(ctx, cp.SessionID, path, content, exists, tracked[path].latest)
		if err != nil {
			errs = append(errs, err)
		}
		if changed {
			restored++
		}
	}

	inSnapshot := make(map[string]bool, len(snapshots))
	for _, snap := range snapshots {
		inSnapshot[snap.Path] = true
		if snap.HistoryID == absent {
			restore(snap.Path, "", false)
			continue
		}
		version, err := s.history.Get(ctx, snap.HistoryID)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading saved version of %s: %w", snap.Path, err))
			continue
		}
		restore(snap.Path, version.Content, true)
	}

	// The rest were first edited after the checkpoint, so their first version
	// is how they looked then. The edit tools record a file they create as
	// having been empty, which makes the two cases indistinguishable; an empty
	// original is taken to mean there was no file.
	for path, f := range tracked {
		if !inSnapshot[path] {
			restore(path, f.first.Content, f.first.Content != "")
		}
	}
	return restored, errors.Join(errs...)
}

// restoreFile makes the file at path hold content, or removes it if it should
// not exist, and reports whether that changed anything. What it replaces is
// kept in history.
func (s *service) restoreFile(ctx context.Context, sessionID, path, content string, exists bool, latest history.File) (bool, error) {
	onDisk, onDiskExists, err := readFile(path)
	if err != nil {
		return false, err
	}
	if exists == onDiskExists && content == onDisk {
		return false, nil
	}

	if onDiskExists && onDisk != latest.Content {
		if _, err := s.history.CreateVersion(ctx, sessionID, path, onDisk); err != nil {
			return false, fmt.Errorf("saving %s before rewinding it: %w", path, err)
		}
	}
	if exists {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, fmt.Errorf("restoring %s: %w", path, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return false, fmt.Errorf("restoring %s: %w", path, err)
		}
	} else if err := os.Remove(path); err != nil {
		return false, fmt.Errorf("removing %s: %w", path, err)
	}
	if _, err := s.history.CreateVersion(ctx, sessionID, path, content); err != nil {
		return true, fmt.Errorf("recording rewind of %s: %w", path, err)
	}
	return true, nil
}

// readFile returns the content of path and whether it exists.
func readFile(path string) (content string, exists bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

func (s *service) RewindLast(ctx context.Context, sessionID string) (int, error) {
	cp, err := s.LatestCheckpoint(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	return s.RewindCode(ctx, cp.ID)
}

func (s *service) DeleteCheckpointsAfter(ctx context.Context, sessionID, checkpointID string) error {
	return s.q.DeleteCheckpointsAfter(ctx, db.DeleteCheckpointsAfterParams{
		SessionID:   sessionID,
		SessionID_2: sessionID,
		ID:          checkpointID,
	})
}

func (s *service) LatestCheckpoint(ctx context.Context, sessionID string) (*Checkpoint, error) {
	r, err := s.q.GetLatestCheckpoint(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("no checkpoint found: %w", err)
	}
	count, _ := s.q.CountFileSnapshots(ctx, r.ID)
	return &Checkpoint{
		ID:        r.ID,
		SessionID: r.SessionID,
		Label:     r.Label,
		CreatedAt: r.CreatedAt,
		FileCount: int(count),
	}, nil
}
