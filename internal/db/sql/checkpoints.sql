-- name: CreateCheckpoint :one
INSERT INTO checkpoints (id, session_id, label, created_at)
VALUES (?, ?, ?, ?)
RETURNING *;

-- name: GetCheckpoint :one
SELECT * FROM checkpoints WHERE id = ? LIMIT 1;

-- name: ListCheckpointsBySession :many
SELECT * FROM checkpoints WHERE session_id = ? ORDER BY created_at DESC;

-- name: GetLatestCheckpoint :one
SELECT * FROM checkpoints WHERE session_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1;

-- name: DeleteCheckpointsAfter :exec
DELETE FROM checkpoints WHERE checkpoints.session_id = ? AND checkpoints.created_at > (
    SELECT c2.created_at FROM checkpoints c2 WHERE c2.session_id = ? AND c2.id = ?
);

-- name: DeleteSessionCheckpoints :exec
DELETE FROM checkpoints WHERE session_id = ?;

-- name: CreateFileSnapshot :exec
INSERT OR REPLACE INTO file_snapshots (checkpoint_id, path, history_id, version)
VALUES (?, ?, ?, ?);

-- name: ListFileSnapshots :many
SELECT * FROM file_snapshots WHERE checkpoint_id = ? ORDER BY path;

-- name: CountFileSnapshots :one
SELECT COUNT(*) FROM file_snapshots WHERE checkpoint_id = ?;

-- name: DeleteFileSnapshotsForCheckpoint :exec
DELETE FROM file_snapshots WHERE checkpoint_id = ?;