package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const bootstrapLockKey int64 = 872364001

// Store is the PostgreSQL-backed storage handle used by the runtime.
type Store struct {
	pool *pgxpool.Pool
}

// Config controls admin (migration) and runtime (app) database access.
type Config struct {
	// AdminDSN is used to apply migrations and, on first bootstrap, ensure roles.
	// First boot requires a superuser or CREATEROLE connection. Later starts may
	// use the migrator role when the runtime roles already exist.
	AdminDSN string
	// AppDSN is the runtime connection string for role verdict_app.
	AppDSN string
	// AppPassword is applied to verdict_app when ensuring roles (local/compose).
	AppPassword string
	// MigratorPassword is applied to verdict_migrator when ensuring roles.
	// Required when the migrator role does not yet exist. Empty on later starts
	// leaves the existing password unchanged.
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

	if err := withBootstrapLock(ctx, cfg.AdminDSN, func() error {
		if err := EnsureRoles(ctx, cfg); err != nil {
			return err
		}
		return Migrate(ctx, cfg.AdminDSN)
	}); err != nil {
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
	if err := assertRuntimeRole(pingCtx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func withBootstrapLock(ctx context.Context, adminDSN string, fn func() error) error {
	pool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("postgres: open admin pool for bootstrap lock: %w", err)
	}
	defer pool.Close()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("postgres: acquire bootstrap connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, bootstrapLockKey); err != nil {
		return fmt.Errorf("postgres: bootstrap lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, bootstrapLockKey)
	}()

	return fn()
}

func assertRuntimeRole(ctx context.Context, pool *pgxpool.Pool) error {
	var user string
	var super, bypass bool
	if err := pool.QueryRow(ctx, `
		SELECT current_user, rolsuper, rolbypassrls
		FROM pg_roles
		WHERE rolname = current_user`).Scan(&user, &super, &bypass); err != nil {
		return fmt.Errorf("postgres: inspect runtime role: %w", err)
	}
	if user != "verdict_app" {
		return fmt.Errorf("postgres: runtime DSN must connect as verdict_app, got %q", user)
	}
	if super || bypass {
		return fmt.Errorf("postgres: runtime role must not be superuser or BYPASSRLS")
	}
	return nil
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
