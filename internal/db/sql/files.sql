-- name: GetFile :one
SELECT *
FROM files
WHERE id = ? LIMIT 1;

-- name: GetFileByPathAndSession :one
SELECT *
FROM files
WHERE path = ? AND session_id = ?
ORDER BY version DESC, created_at DESC
LIMIT 1;

-- name: ListFilesBySession :many
SELECT *
FROM files
WHERE session_id = ?
ORDER BY version ASC, created_at ASC;

-- name: ListFilesBySessionTree :many
-- Files of a session and the sub-agent sessions under it, oldest first.
SELECT f.*
FROM files f
INNER JOIN sessions s ON s.id = f.session_id
WHERE s.id = ?1 OR s.parent_session_id = ?1
ORDER BY f.created_at ASC, f.rowid ASC;

-- name: ListLatestFilesBySessionTree :many
-- Newest version of each file of a session and the sub-agent sessions under
-- it. Going by rowid finds them without reading the content of the others.
SELECT f.*
FROM files f
WHERE f.rowid IN (
    SELECT MAX(v.rowid)
    FROM files v
    INNER JOIN sessions s ON s.id = v.session_id
    WHERE s.id = ?1 OR s.parent_session_id = ?1
    GROUP BY v.path
)
ORDER BY f.path;

-- name: GetLatestFileVersion :one
-- Highest version of a path in any session, or -1 if there is none.
SELECT CAST(COALESCE(MAX(version), -1) AS INTEGER) AS version
FROM files
WHERE path = ?;

-- name: ListFilesByPath :many
SELECT *
FROM files
WHERE path = ?
ORDER BY version DESC, created_at DESC;

-- name: CreateFile :one
INSERT INTO files (
    id,
    session_id,
    path,
    content,
    version,
    created_at,
    updated_at
) VALUES (
    ?, ?, ?, ?, ?, strftime('%s', 'now'), strftime('%s', 'now')
)
RETURNING *;

-- name: DeleteFile :exec
DELETE FROM files
WHERE id = ?;

-- name: DeleteSessionFiles :exec
DELETE FROM files
WHERE session_id = ?;

-- name: ListLatestSessionFiles :many
SELECT f.*
FROM files f
INNER JOIN (
    SELECT path, MAX(version) as max_version, MAX(created_at) as max_created_at
    FROM files
    GROUP BY path
) latest ON f.path = latest.path AND f.version = latest.max_version AND f.created_at = latest.max_created_at
WHERE f.session_id = ?
ORDER BY f.path;

-- name: ListNewFiles :many
SELECT *
FROM files
WHERE is_new = 1
ORDER BY version DESC, created_at DESC;
