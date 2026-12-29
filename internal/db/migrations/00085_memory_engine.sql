-- +goose Up

-- Zunft's memory becomes its own engine: one row per fact, the fact's embedding next to it
-- (pgvector, 1024 dimensions), the text it was extracted from, when it was last used, and
-- whether a machine made the last call on it (auto). Mem0 and its engine_id are gone; a
-- proposal is no longer a row into an outside store.
CREATE EXTENSION IF NOT EXISTS vector;

ALTER TABLE memory_entries
    DROP COLUMN engine_id,
    ADD COLUMN embedding      vector(1024),
    ADD COLUMN original_text  text NOT NULL DEFAULT '',
    ADD COLUMN last_used_at   timestamptz,
    ADD COLUMN auto           boolean NOT NULL DEFAULT false;

-- The search: nearest neighbours on the embedding, blended with full-text over the fact and
-- the text it was written in (0.7 * cosine similarity + 0.3 * ts_rank, see memory.Search).
CREATE INDEX memory_entries_embedding_idx ON memory_entries USING hnsw (embedding vector_cosine_ops);
CREATE INDEX memory_entries_fts_idx ON memory_entries USING gin (to_tsvector('english', content || ' ' || original_text));

-- The automation feed (Memory › Automation): what the memory decided on its own, with its
-- evidence and a way back. Every automatic confirm, retire, renewal and restore is one row,
-- undoable, so a machine decision is auditable and a wrong call one click from a person.
CREATE TABLE memory_decisions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    entry_id    uuid REFERENCES memory_entries (id) ON DELETE SET NULL,
    kind        text NOT NULL CHECK (kind IN ('confirmed', 'retired', 'renewed', 'restored', 'correction')),
    summary     text NOT NULL,
    evidence    text NOT NULL DEFAULT '',
    by_name     text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    undone      boolean NOT NULL DEFAULT false,
    undone_at   timestamptz
);
CREATE INDEX memory_decisions_feed_idx ON memory_decisions (created_at DESC);

CREATE TRIGGER memory_decisions_notify
AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON memory_decisions
FOR EACH STATEMENT EXECUTE FUNCTION zunft_notify_change();

-- +goose Down
DROP TRIGGER memory_decisions_notify ON memory_decisions;
DROP TABLE memory_decisions;
DROP INDEX memory_entries_fts_idx;
DROP INDEX memory_entries_embedding_idx;
ALTER TABLE memory_entries
    ADD COLUMN engine_id text,
    DROP COLUMN auto,
    DROP COLUMN last_used_at,
    DROP COLUMN original_text,
    DROP COLUMN embedding;
