package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store is the PostgreSQL-backed storage handle used by the runtime.
type Store struct {
	pool *pgxpool.Pool
}

// Config controls admin (migration) and runtime (app) database access.
type Config struct {
	// AdminDSN is used to apply migrations and ensure roles (superuser or migrator).
	AdminDSN string
	// AppDSN is the runtime connection string for role verdict_app.
	AppDSN string
	// AppPassword is applied to verdict_app when ensuring roles (local/compose).
	AppPassword string
	// MigratorPassword is applied to verdict_migrator when ensuring roles.
	MigratorPassword string
}

// Open migrates the schema with the admin DSN, then opens a pool as verdict_app.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.AdminDSN == "" {
		return nil, fmt.Errorf("postgres: admin DSN is required")
	}
	if cfg.AppDSN == "" {
		return nil, fmt.Errorf("postgres: app DSN is required")
	}

	if err := EnsureRoles(ctx, cfg); err != nil {
		return nil, err
	}
	if err := Migrate(ctx, cfg.AdminDSN); err != nil {
		return nil, err
	}

	pool, err := pgxpool.New(ctx, cfg.AppDSN)
	if err != nil {
		return nil, fmt.Errorf("postgres: open app pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping app pool: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the connection pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping checks database connectivity for readiness probes.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("postgres: store is not open")
	}
	return s.pool.Ping(ctx)
}

// Pool exposes the underlying pool for tests and advanced callers.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// WithTenant runs fn inside a transaction with app.tenant_id set.
func (s *Store) WithTenant(ctx context.Context, tenantID string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		return fmt.Errorf("postgres: set tenant: %w", err)
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
