-- name: GetSessionEnvironment :one
SELECT *
FROM session_environments
WHERE session_id = ? LIMIT 1;

-- name: SetSessionEnvironment :exec
INSERT INTO session_environments (
    session_id,
    environment,
    summary_message_id
) VALUES (
    ?,
    ?,
    ?
) ON CONFLICT(session_id) DO UPDATE SET
    environment = excluded.environment,
    summary_message_id = excluded.summary_message_id;
