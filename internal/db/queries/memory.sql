-- name: InsertMemory :one
INSERT INTO memory_entries (
    content, embedding, original_text, scope, scope_ref, owner_id, status, source, source_links,
    proposed_by_kind, proposed_by_id, proposed_by_name, shared_from, expires_at, auto
) VALUES (
    sqlc.arg(content), sqlc.arg(embedding)::vector, sqlc.arg(original_text), sqlc.arg(scope),
    sqlc.arg(scope_ref), sqlc.narg(owner_id), sqlc.arg(status), sqlc.arg(source), sqlc.arg(source_links),
    sqlc.arg(proposed_by_kind), sqlc.arg(proposed_by_id), sqlc.arg(proposed_by_name),
    sqlc.narg(shared_from), sqlc.narg(expires_at), sqlc.arg(auto)
)
RETURNING *;

-- name: GetMemory :one
SELECT * FROM memory_entries WHERE id = sqlc.arg(id);

-- name: ListMemoryByStatusScope :many
-- Shared entries in one status, optionally one scope, newest first.
SELECT * FROM memory_entries
WHERE status = sqlc.arg(status)
  AND scope <> 'personal'
  AND (sqlc.narg(scope)::text IS NULL OR scope = sqlc.narg(scope)::text)
ORDER BY created_at DESC
LIMIT sqlc.arg(max_rows);

-- name: ListPersonalMemory :many
SELECT * FROM memory_entries
WHERE owner_id = sqlc.arg(owner_id) AND status = 'confirmed'
ORDER BY created_at DESC
LIMIT sqlc.arg(max_rows);

-- name: SetMemoryReview :one
UPDATE memory_entries
SET status = sqlc.arg(status), auto = sqlc.arg(auto),
    reviewed_by = sqlc.narg(reviewed_by), reviewed_by_name = sqlc.arg(reviewed_by_name),
    reviewed_at = now(), review_note = sqlc.arg(review_note), expires_at = sqlc.narg(expires_at),
    updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: UpdateMemoryContent :one
UPDATE memory_entries
SET content = sqlc.arg(content), scope = sqlc.arg(scope), scope_ref = sqlc.arg(scope_ref),
    embedding = sqlc.arg(embedding)::vector, updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteMemory :exec
DELETE FROM memory_entries WHERE id = sqlc.arg(id);

-- name: ExpireDue :many
-- Shared confirmed entries whose time is up: one used again since renew_before is renewed
-- (expires at renew_expires), one nobody used since auto-retires. The machine's call is
-- marked on the row (auto), so the UI can say who decided.
UPDATE memory_entries SET
    status = CASE WHEN last_used_at IS NOT NULL AND last_used_at > sqlc.arg(renew_before)::timestamptz
                  THEN 'confirmed' ELSE 'expired' END,
    expires_at = CASE WHEN last_used_at IS NOT NULL AND last_used_at > sqlc.arg(renew_before)::timestamptz
                      THEN sqlc.arg(renew_expires)::timestamptz ELSE expires_at END,
    auto = true, reviewed_by = NULL, reviewed_by_name = 'auto', reviewed_at = now(), updated_at = now()
WHERE status = 'confirmed' AND expires_at IS NOT NULL AND expires_at < now()
RETURNING id, status;

-- name: TouchMemories :exec
-- Using an entry means it stays: the renewal window is measured from here.
UPDATE memory_entries SET last_used_at = now(), updated_at = now() WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: SearchMemory :many
-- The blended search: 0.7 * cosine similarity on the embedding, 0.3 * full-text rank over the
-- fact and the text it was written in. Hits below min_score are dropped, so a query that
-- matches nothing doesn't suggest unrelated facts. for_review searches proposals (what waits
-- for a person); otherwise only confirmed entries count, and personal ones only for their owner.
SELECT id, content, scope, scope_ref, status, source, source_links, proposed_by_kind,
       proposed_by_id, proposed_by_name, shared_from, created_at, reviewed_by_name,
       reviewed_at, review_note, expires_at, owner_id, original_text, auto, last_used_at,
       (0.7 * (1 - (embedding <=> sqlc.arg(query_embedding)::vector)) +
        0.3 * ts_rank(to_tsvector('english', content || ' ' || original_text),
                      plainto_tsquery('english', sqlc.arg(query_text)::text)))::double precision AS score
FROM memory_entries
WHERE embedding IS NOT NULL
  AND ((sqlc.arg(for_review)::boolean AND status IN ('proposed', 'stale'))
       OR (NOT sqlc.arg(for_review)::boolean AND status = 'confirmed'
           AND (scope <> 'personal' OR owner_id = sqlc.narg(owner_id))))
  AND (sqlc.narg(scope)::text IS NULL OR scope = sqlc.narg(scope)::text)
  AND (0.7 * (1 - (embedding <=> sqlc.arg(query_embedding)::vector)) +
       0.3 * ts_rank(to_tsvector('english', content || ' ' || original_text),
                     plainto_tsquery('english', sqlc.arg(query_text)::text))) >= sqlc.arg(min_score)::double precision
ORDER BY score DESC
LIMIT sqlc.arg(max_rows);

-- name: FindSimilarMemory :one
-- The nearest entry in the same scope that is close enough to count as the same fact: a
-- proposal that duplicates it is left out (dedup distance 0.05, see Service.Propose).
SELECT id FROM memory_entries
WHERE embedding IS NOT NULL
  AND scope = sqlc.arg(scope)::text
  AND scope_ref = sqlc.arg(scope_ref)::text
  AND (scope <> 'personal' OR owner_id = sqlc.narg(owner_id))
  AND status IN ('confirmed', 'proposed')
  AND (embedding <=> sqlc.arg(embedding)::vector) <= sqlc.arg(dedup_distance)::double precision
ORDER BY embedding <=> sqlc.arg(embedding)::vector
LIMIT 1;

-- name: CountProposedMemory :one
SELECT count(*) FROM memory_entries WHERE status = 'proposed';

-- name: GetMemoriesByIDs :many
SELECT * FROM memory_entries WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: KnownMemory :many
-- The shared entries that match the query, confirmed or waiting for review: what the team
-- knows already or soon will, so a proposal doesn't repeat it. Personal entries never count.
SELECT content FROM memory_entries
WHERE embedding IS NOT NULL AND scope <> 'personal' AND status IN ('confirmed', 'proposed')
  AND (0.7 * (1 - (embedding <=> sqlc.arg(query_embedding)::vector)) +
       0.3 * ts_rank(to_tsvector('english', content || ' ' || original_text),
                     plainto_tsquery('english', sqlc.arg(query_text)::text))) >= sqlc.arg(min_score)::double precision
ORDER BY (0.7 * (1 - (embedding <=> sqlc.arg(query_embedding)::vector)) +
          0.3 * ts_rank(to_tsvector('english', content || ' ' || original_text),
                        plainto_tsquery('english', sqlc.arg(query_text)::text))) DESC
LIMIT sqlc.arg(max_rows);
