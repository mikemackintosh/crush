-- +goose Up
-- +goose StatementBegin
-- The date and git status a session's system prompt was first sent with. They
-- sit ahead of the whole conversation, so a provider can only reuse its cached
-- copy of a session while they stay the same.
CREATE TABLE IF NOT EXISTS session_environments (
    session_id TEXT NOT NULL PRIMARY KEY CHECK (session_id != ''),
    environment TEXT NOT NULL,
    summary_message_id TEXT NOT NULL DEFAULT '',  -- the summary the session started from at the time
    FOREIGN KEY (session_id) REFERENCES sessions (id) ON DELETE CASCADE
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS session_environments;
-- +goose StatementEnd
