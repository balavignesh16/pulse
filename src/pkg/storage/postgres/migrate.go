package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"pulse/src/pkg/storage/migrations"
)

// Migrator manages ordered, transactional PostgreSQL schema migrations using
// pinned pressly/goose/v3 and embedded SQL migration files.
type Migrator struct {
	sqlDB    *sql.DB
	provider *goose.Provider
}

// NewMigrator constructs a Migrator backed by pool without creating an extra pool.
// Call Close() when finished to release the database/sql wrapper handle.
func NewMigrator(pool *pgxpool.Pool) (*Migrator, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files)
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("initialize goose provider: %w", err)
	}
	return &Migrator{
		sqlDB:    sqlDB,
		provider: provider,
	}, nil
}

// Close closes the database/sql wrapper handle (does not close the underlying pgxpool.Pool).
func (m *Migrator) Close() error {
	if m == nil || m.sqlDB == nil {
		return nil
	}
	return m.sqlDB.Close()
}

// Up applies all pending ordered migrations transactionally without destructive resets.
func (m *Migrator) Up(ctx context.Context) ([]*goose.MigrationResult, error) {
	if m == nil || m.provider == nil {
		return nil, errors.New("migrator is not initialized")
	}
	res, err := m.provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("apply migrations up: %w", err)
	}
	return res, nil
}

// Status returns the current applied/pending status of every embedded migration.
func (m *Migrator) Status(ctx context.Context) ([]*goose.MigrationStatus, error) {
	if m == nil || m.provider == nil {
		return nil, errors.New("migrator is not initialized")
	}
	st, err := m.provider.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("query migration status: %w", err)
	}
	return st, nil
}

// Version returns the highest applied migration version recorded in goose_db_version.
func (m *Migrator) Version(ctx context.Context) (int64, error) {
	if m == nil || m.provider == nil {
		return 0, errors.New("migrator is not initialized")
	}
	v, err := m.provider.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("query migration version: %w", err)
	}
	return v, nil
}

// HasPending reports whether any embedded migrations have not yet been applied.
func (m *Migrator) HasPending(ctx context.Context) (bool, error) {
	if m == nil || m.provider == nil {
		return false, errors.New("migrator is not initialized")
	}
	pending, err := m.provider.HasPending(ctx)
	if err != nil {
		return false, fmt.Errorf("check pending migrations: %w", err)
	}
	return pending, nil
}
