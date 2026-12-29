-- name: InsertMemoryDecision :one
INSERT INTO memory_decisions (entry_id, kind, summary, evidence, by_name)
VALUES (sqlc.narg(entry_id), sqlc.arg(kind), sqlc.arg(summary), sqlc.arg(evidence), sqlc.arg(by_name))
RETURNING *;

-- name: GetMemoryDecision :one
SELECT * FROM memory_decisions WHERE id = sqlc.arg(id);

-- name: ListMemoryDecisions :many
-- The automation feed, newest first, optionally one kind.
SELECT * FROM memory_decisions
WHERE (sqlc.narg(kind)::text IS NULL OR kind = sqlc.narg(kind)::text)
ORDER BY created_at DESC
LIMIT sqlc.arg(max_rows);

-- name: MarkMemoryDecisionUndone :exec
UPDATE memory_decisions SET undone = true, undone_at = now() WHERE id = sqlc.arg(id);
