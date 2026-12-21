package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const bootstrapLockKey int64 = 872364001

// Store is the PostgreSQL-backed storage handle used by the runtime.
type Store struct {
	pool *pgxpool.Pool
	// DefaultTenant is set in single-tenant mode after EnsureDefaultTenant.
	DefaultTenant uuid.UUID
	// DefaultAdminSecret is set once when single-mode bootstrap issues the
	// initial admin token. Callers should print it once and clear the field.
	DefaultAdminSecret string
}

// Config controls role bootstrap, migrations, and runtime database access.
type Config struct {
	// AdminDSN is optional and used only when BootstrapRoles is true,
	// or to create extensions (pg_trgm) when provided without bootstrap.
	// First boot requires a superuser, or a database+schema owner with CREATEROLE
	// (CONNECT/schema GRANTs and CREATE EXTENSION need ownership beyond CREATEROLE alone).
	AdminDSN string
	// MigratorDSN is required and used to apply migrations as verdict_migrator.
	MigratorDSN string
	// AppDSN is the runtime connection string for role verdict_app.
	AppDSN string
	// AppPassword is required when creating verdict_app (BootstrapRoles).
	// May also be taken from AppDSN when unset.
	AppPassword string
	// MigratorPassword is required when creating verdict_migrator (BootstrapRoles).
	MigratorPassword string
	// BootstrapRoles creates verdict_migrator / verdict_app via AdminDSN.
	BootstrapRoles bool
	// Mode selects single or multi tenant deployment (default multi).
	Mode Mode
	// DefaultTenantSlug configures the single tenant when Mode is ModeSingle.
	DefaultTenantSlug string

	// Optional runtime pool overrides (zero = built-in default from DefaultPoolSettings).
	PoolMaxConns          int32
	PoolConnectTimeout    time.Duration
	PoolStatementTimeout  time.Duration
	PoolMaxConnIdleTime   time.Duration
	PoolMaxConnLifetime   time.Duration
	PoolHealthCheckPeriod time.Duration
}

// Open optionally bootstraps roles, migrates as verdict_migrator, then opens a verdict_app pool.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.AppDSN == "" {
		return nil, fmt.Errorf("postgres: app DSN is required")
	}
	if cfg.MigratorDSN == "" {
		return nil, fmt.Errorf("postgres: migrator DSN is required")
	}
	if cfg.BootstrapRoles && cfg.AdminDSN == "" {
		return nil, fmt.Errorf("postgres: admin DSN is required to bootstrap roles")
	}

	lockDSN := cfg.MigratorDSN
	if cfg.BootstrapRoles {
		lockDSN = cfg.AdminDSN
	}

	mode := cfg.Mode
	if mode == "" {
		mode = ModeMulti
	}

	if err := withBootstrapLock(ctx, lockDSN, func() error {
		if cfg.BootstrapRoles {
			if err := EnsureRoles(ctx, cfg); err != nil {
				return err
			}
		} else if cfg.AdminDSN != "" {
			if err := ensureHelperRolesDSN(ctx, cfg.AdminDSN, cfg.MigratorDSN); err != nil {
				return err
			}
			if err := EnsureExtensions(ctx, cfg.AdminDSN); err != nil {
				return err
			}
		}
		if err := requireExtensions(ctx, cfg.MigratorDSN); err != nil {
			return err
		}
		if err := Migrate(ctx, cfg.MigratorDSN); err != nil {
			return err
		}
		// Re-run helper grants after migrate so CREATE on public is revoked once
		// every helper schema-public DDL migration is recorded (migrator cannot
		// revoke admin-granted schema privileges).
		if cfg.AdminDSN != "" {
			if err := ensureHelperRolesDSN(ctx, cfg.AdminDSN, cfg.MigratorDSN); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	poolCfg, err := buildAppPoolConfig(cfg.AppDSN, ResolvePoolSettings(cfg))
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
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

	store := &Store{pool: pool}
	defaultSlug := strings.TrimSpace(cfg.DefaultTenantSlug)
	tenantID, err := store.EnsureDefaultTenant(ctx, mode, defaultSlug)
	if err != nil {
		pool.Close()
		return nil, err
	}
	store.DefaultTenant = tenantID
	if mode == ModeSingle && tenantID != uuid.Nil {
		secret, err := store.ensureSingleModeAdminToken(ctx, tenantID, defaultSlug)
		if err != nil {
			pool.Close()
			return nil, err
		}
		store.DefaultAdminSecret = secret
	}
	return store, nil
}

func withBootstrapLock(ctx context.Context, dsn string, fn func() error) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("postgres: open pool for bootstrap lock: %w", err)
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
	// Reject SET ROLE / options=-c role=… overlays: both login (session_user)
	// and effective (current_user) identities must be the non-privileged app role.
	var currentUser, sessionUser string
	var currentSuper, currentBypass, sessionSuper, sessionBypass bool
	if err := pool.QueryRow(ctx, `
		SELECT
			current_user,
			session_user,
			c.rolsuper,
			c.rolbypassrls,
			s.rolsuper,
			s.rolbypassrls
		FROM pg_roles c
		CROSS JOIN pg_roles s
		WHERE c.rolname = current_user
		  AND s.rolname = session_user`).Scan(
		&currentUser, &sessionUser,
		&currentSuper, &currentBypass,
		&sessionSuper, &sessionBypass,
	); err != nil {
		return fmt.Errorf("postgres: inspect runtime role: %w", err)
	}
	if currentUser != "verdict_app" {
		return fmt.Errorf("postgres: runtime DSN must connect as verdict_app, got current_user=%q", currentUser)
	}
	if sessionUser != "verdict_app" {
		return fmt.Errorf("postgres: runtime DSN must authenticate as verdict_app, got session_user=%q (SET ROLE overlays are rejected)", sessionUser)
	}
	if currentSuper || currentBypass || sessionSuper || sessionBypass {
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

// WithTenant runs fn inside a transaction with app.tenant_id set (transaction-local).
func (s *Store) WithTenant(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if tenantID == uuid.Nil {
		return fmt.Errorf("postgres: tenant id is required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
		return fmt.Errorf("postgres: set tenant: %w", err)
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
