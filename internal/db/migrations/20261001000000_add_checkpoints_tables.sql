-- +goose Up
-- +goose StatementBegin

-- Checkpoints table: records a snapshot point before each agent turn
CREATE TABLE IF NOT EXISTS checkpoints (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    FOREIGN KEY (session_id) REFERENCES sessions (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_checkpoints_session_id ON checkpoints (session_id);
CREATE INDEX IF NOT EXISTS idx_checkpoints_created_at ON checkpoints (created_at);

-- File snapshots: links each checkpoint to specific file versions
CREATE TABLE IF NOT EXISTS file_snapshots (
    checkpoint_id TEXT NOT NULL,
    path TEXT NOT NULL,
    history_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    PRIMARY KEY (checkpoint_id, path),
    FOREIGN KEY (checkpoint_id) REFERENCES checkpoints (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_file_snapshots_checkpoint_id ON file_snapshots (checkpoint_id);
CREATE INDEX IF NOT EXISTS idx_file_snapshots_path ON file_snapshots (path);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS file_snapshots;
DROP TABLE IF EXISTS checkpoints;
-- +goose StatementEnd