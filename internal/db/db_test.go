package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"zunft/internal/db"
	"zunft/internal/db/dbq"
	"zunft/internal/testdb"
)

// embeddingColumnType reads the live type of memory_entries.embedding, e.g. vector(1024).
func embeddingColumnType(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
	t.Helper()
	var typ string
	err := pool.QueryRow(ctx, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relname = 'memory_entries' AND a.attname = 'embedding' AND NOT a.attisdropped
	`).Scan(&typ)
	if err != nil {
		t.Fatal(err)
	}
	return typ
}

// TestMigrateReconcilesEmbeddingDims: migration 00085 fixes the column at vector(1024); a
// Migrate call with another dimension alters the column to match, so an embedding model of a
// different size (e.g. jina's 768) needs no migration of its own. Re-running with the same
// dimension is a no-op, and a fresh database is left at the configured dimension.
func TestMigrateReconcilesEmbeddingDims(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	if got := embeddingColumnType(t, ctx, pool); got != "vector(1024)" {
		t.Fatalf("after the test database's migration: column is %s, want vector(1024)", got)
	}

	// The deployment runs Migrate again with its configured dimension; this deployment's
	// embedding model returns 768.
	if err := db.Migrate(ctx, pool, 768); err != nil {
		t.Fatalf("Migrate with 768 dims: %v", err)
	}
	if got := embeddingColumnType(t, ctx, pool); got != "vector(768)" {
		t.Fatalf("after Migrate(768): column is %s, want vector(768)", got)
	}

	// A 768-dimensional embedding fits the altered column, a 1024-dimensional one no longer
	// does: the mismatch that broke memory writes now surfaces as a failed insert.
	q := dbq.New(pool)
	embed := make([]float32, 768)
	for i := range embed {
		embed[i] = float32(i % 7)
	}
	if _, err := q.InsertMemory(ctx, dbq.InsertMemoryParams{
		Content: "jina-embedded fact", Embedding: pgvector.NewVector(embed), OriginalText: "jina-embedded fact",
		Scope: "team", Status: "confirmed", ProposedByKind: "agent", ProposedByID: "test",
		ProposedByName: "Test", SourceLinks: []string{},
	}); err != nil {
		t.Fatalf("insert with a 768-dim embedding: %v", err)
	}
	wrong := make([]float32, 1024)
	if _, err := q.InsertMemory(ctx, dbq.InsertMemoryParams{
		Content: "over-wide embedding", Embedding: pgvector.NewVector(wrong), OriginalText: "over-wide embedding",
		Scope: "team", Status: "confirmed", ProposedByKind: "agent", ProposedByID: "test",
		ProposedByName: "Test", SourceLinks: []string{},
	}); err == nil {
		t.Fatal("insert with a 1024-dim embedding into a vector(768) column must fail")
	}

	// Re-running with the same dimension leaves the column alone.
	if err := db.Migrate(ctx, pool, 768); err != nil {
		t.Fatalf("Migrate(768) again: %v", err)
	}
	if got := embeddingColumnType(t, ctx, pool); got != "vector(768)" {
		t.Fatalf("after the second Migrate(768): column is %s, want vector(768)", got)
	}
}

// TestMigrateDefaultDimsNoop: a Migrate run at the migration's own dimension (1024, the config
// default) is a no-op — the test database's call and the schema agree.
func TestMigrateDefaultDimsNoop(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	if err := db.Migrate(ctx, pool, 1024); err != nil {
		t.Fatalf("Migrate(1024): %v", err)
	}
	if got := embeddingColumnType(t, ctx, pool); got != "vector(1024)" {
		t.Fatalf("column is %s, want vector(1024)", got)
	}
}
