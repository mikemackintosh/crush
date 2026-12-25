// Package checkpoint provides automatic file snapshots at each user prompt,
// enabling rewind/undo of code changes made during a session.
package checkpoint

import (
	"context"
	"database/sql"
	"fmt"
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
	FileCount int    // Number of files captured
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

	// RewindCode restores all files to their state at the given checkpoint.
	// Returns the number of files restored.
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
	files, err := s.history.ListLatestSessionFiles(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("listing session files: %w", err)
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

func (s *service) RewindCode(ctx context.Context, checkpointID string) (int, error) {
	cp, err := s.GetCheckpoint(ctx, checkpointID)
	if err != nil {
		return 0, err
	}

	snapshots, err := s.q.ListFileSnapshots(ctx, checkpointID)
	if err != nil {
		return 0, fmt.Errorf("list snapshots: %w", err)
	}

	restored := 0
	for _, snap := range snapshots {
		histFile, err := s.history.Get(ctx, snap.HistoryID)
		if err != nil {
			continue // File no longer exists in history, skip
		}

		_, err = s.history.CreateVersion(ctx, cp.SessionID, snap.Path, histFile.Content)
		if err != nil {
			continue
		}
		restored++
	}

	return restored, nil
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