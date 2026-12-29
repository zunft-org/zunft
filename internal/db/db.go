// Package db opens the PostgreSQL pool and applies Zunft's migrations (goose) and River's
// job-queue migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	pgvectorpgx "github.com/pgvector/pgvector-go/pgx"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

//go:embed migrations/*.sql
var migrations embed.FS

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	// The memory engine's vectors (memory_entries.embedding, SearchMemory, FindSimilarMemory)
	// are pgvector values: every connection of every pool knows how to encode and read them.
	// On a database whose migrations haven't run yet (no vector type), connections are left
	// unregistered: Migrate resets the pool once the extension exists.
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT to_regtype('vector') IS NOT NULL`).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return nil
		}
		return pgvectorpgx.RegisterTypes(ctx, conn)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return pool, nil
}

// Migrate applies all pending migrations: Zunft's own, then River's. It leaves the pool with
// connections that know pgvector (Migrate itself runs on connections that may predate the
// vector extension, so it resets the pool when it is done). embeddingDims is the size of the
// memory column's vectors (ZUNFT_LLM_EMBEDDING_DIMS): the schema fixes it at 1024, and on start
// the column is altered to match the configured value, so a deployment's embedding model of
// another size needs no migration of its own (see reconcileEmbeddingDims).
func Migrate(ctx context.Context, pool *pgxpool.Pool, embeddingDims int) error {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := newProvider(sqlDB)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return err
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return err
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("river migrations: %w", err)
	}
	if err := reconcileEmbeddingDims(ctx, pool, embeddingDims); err != nil {
		return err
	}
	pool.Reset()
	return nil
}

// reconcileEmbeddingDims makes memory_entries.embedding hold vectors of the configured size.
// Migration 00085 creates it as vector(1024); when ZUNFT_LLM_EMBEDDING_DIMS differs, the
// embedding model's vectors wouldn't fit the column and every memory write would fail, so the
// column is altered to match. The HNSW index is dropped and recreated around the change, since
// PostgreSQL drops an index it can't reuse for a column's type change and doesn't rebuild it.
// Re-running is a no-op once the column already matches.
func reconcileEmbeddingDims(ctx context.Context, pool *pgxpool.Pool, dims int) error {
	if dims < 1 {
		return nil
	}
	var typ string
	err := pool.QueryRow(ctx, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relname = 'memory_entries' AND a.attname = 'embedding' AND NOT a.attisdropped
	`).Scan(&typ)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no memory table (yet): nothing to reconcile
	}
	if err != nil {
		return fmt.Errorf("read memory embedding column type: %w", err)
	}
	if typ == fmt.Sprintf("vector(%d)", dims) {
		return nil
	}
	if _, err := pool.Exec(ctx, `DROP INDEX IF EXISTS memory_entries_embedding_idx`); err != nil {
		return fmt.Errorf("drop memory embedding index: %w", err)
	}
	// The dimension is a validated integer (config requires LLMEmbeddingDims >= 1), so it is
	// inlined into the DDL: pgx's prepared-statement path can't carry a type modifier like
	// vector($1) as a bound parameter.
	if _, err := pool.Exec(ctx, `ALTER TABLE memory_entries ALTER COLUMN embedding TYPE vector(`+strconv.Itoa(dims)+`) USING embedding::vector(`+strconv.Itoa(dims)+`)`); err != nil {
		return fmt.Errorf("set memory embedding column to vector(%d): %w", dims, err)
	}
	if _, err := pool.Exec(ctx, `CREATE INDEX memory_entries_embedding_idx ON memory_entries USING hnsw (embedding vector_cosine_ops)`); err != nil {
		return fmt.Errorf("recreate memory embedding index: %w", err)
	}
	return nil
}

// Pending reports whether the database lacks Zunft migrations of this build.
func Pending(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := newProvider(sqlDB)
	if err != nil {
		return false, err
	}
	return provider.HasPending(ctx)
}

func newProvider(sqlDB *sql.DB) (*goose.Provider, error) {
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	// A Postgres advisory lock serialises migrations when several replicas start at once.
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectPostgres, sqlDB, fsys, goose.WithSessionLocker(locker))
}
