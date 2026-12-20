package postgres

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureRoles creates verdict_migrator and verdict_app (non-superuser) and grants CONNECT.
// Passwords are set only when a role is created. Existing roles are never rewritten on boot.
// Requires AdminDSN with superuser or CREATEROLE privilege.
func EnsureRoles(ctx context.Context, cfg Config) error {
	if cfg.AdminDSN == "" {
		return fmt.Errorf("postgres: admin DSN is required to ensure roles")
	}

	pool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		return fmt.Errorf("postgres: open admin pool for roles: %w", err)
	}
	defer pool.Close()

	var canCreateRole bool
	if err := pool.QueryRow(ctx, `
		SELECT rolsuper OR rolcreaterole
		FROM pg_roles
		WHERE rolname = current_user`).Scan(&canCreateRole); err != nil {
		return fmt.Errorf("postgres: inspect admin role: %w", err)
	}
	if !canCreateRole {
		return fmt.Errorf("postgres: admin DSN must be a CREATEROLE or superuser connection to bootstrap roles")
	}

	var migratorExists, appExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = 'verdict_migrator')`).Scan(&migratorExists); err != nil {
		return fmt.Errorf("postgres: check migrator role: %w", err)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = 'verdict_app')`).Scan(&appExists); err != nil {
		return fmt.Errorf("postgres: check app role: %w", err)
	}

	migratorPassword := cfg.MigratorPassword
	if migratorPassword == "" {
		migratorPassword = passwordFromDSN(cfg.MigratorDSN)
	}
	if !migratorExists && migratorPassword == "" {
		return fmt.Errorf("postgres: VERDICT_MIGRATOR_PASSWORD (or password in migrator DSN) is required to create verdict_migrator")
	}

	appPassword := cfg.AppPassword
	if appPassword == "" {
		appPassword = passwordFromDSN(cfg.AppDSN)
	}
	if !appExists && appPassword == "" {
		return fmt.Errorf("postgres: VERDICT_APP_PASSWORD (or password in app DSN) is required to create verdict_app")
	}

	dbName, err := databaseName(cfg.AdminDSN)
	if err != nil {
		return err
	}

	if !migratorExists {
		stmt := fmt.Sprintf(
			`CREATE ROLE verdict_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT BYPASSRLS PASSWORD %s`,
			quoteLiteral(migratorPassword),
		)
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("postgres: create migrator role: %w", err)
		}
	}
	if !appExists {
		stmt := fmt.Sprintf(
			`CREATE ROLE verdict_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT PASSWORD %s`,
			quoteLiteral(appPassword),
		)
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("postgres: create app role: %w", err)
		}
	}

	// Migrator must bypass FORCE RLS so forward migrations can backfill existing rows.
	// Never grant BYPASSRLS to verdict_app (asserted at Open).
	if err := ensureMigratorBypassRLS(ctx, pool); err != nil {
		return err
	}

	if _, err := pool.Exec(ctx, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_migrator`, pgxQuoteIdent(dbName))); err != nil {
		return fmt.Errorf("postgres: grant migrator connect: %w", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_app`, pgxQuoteIdent(dbName))); err != nil {
		return fmt.Errorf("postgres: grant app connect: %w", err)
	}
	if _, err := pool.Exec(ctx, `GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator`); err != nil {
		return fmt.Errorf("postgres: grant migrator schema: %w", err)
	}
	if _, err := pool.Exec(ctx, `GRANT USAGE ON SCHEMA public TO verdict_app`); err != nil {
		return fmt.Errorf("postgres: grant app schema: %w", err)
	}
	if err := ensureExtensions(ctx, pool); err != nil {
		return err
	}
	return nil
}

// EnsureExtensions creates database extensions that require elevated privileges
// and ensures verdict_migrator has BYPASSRLS for FORCE RLS backfills.
// Safe to call repeatedly; used when AdminDSN is available without BootstrapRoles.
func EnsureExtensions(ctx context.Context, adminDSN string) error {
	if adminDSN == "" {
		return fmt.Errorf("postgres: admin DSN is required to ensure extensions")
	}
	pool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("postgres: open admin pool for extensions: %w", err)
	}
	defer pool.Close()
	if err := ensureMigratorBypassRLS(ctx, pool); err != nil {
		return err
	}
	return ensureExtensions(ctx, pool)
}

func ensureMigratorBypassRLS(ctx context.Context, pool *pgxpool.Pool) error {
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = 'verdict_migrator')`).Scan(&exists); err != nil {
		return fmt.Errorf("postgres: check migrator role for BYPASSRLS: %w", err)
	}
	if !exists {
		return nil
	}
	if _, err := pool.Exec(ctx, `ALTER ROLE verdict_migrator WITH BYPASSRLS`); err != nil {
		return fmt.Errorf("postgres: grant migrator BYPASSRLS: %w", err)
	}
	return nil
}

func ensureExtensions(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm`); err != nil {
		return fmt.Errorf("postgres: create extension pg_trgm: %w", err)
	}
	return nil
}

// requireExtensions checks that migrations can proceed without superuser CREATE EXTENSION.
func requireExtensions(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("postgres: open pool to check extensions: %w", err)
	}
	defer pool.Close()

	var installed bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')`).Scan(&installed); err != nil {
		return fmt.Errorf("postgres: check extension pg_trgm: %w", err)
	}
	if !installed {
		return fmt.Errorf("postgres: extension pg_trgm not installed; run bootstrap with VERDICT_ADMIN_DATABASE_URL and -bootstrap-roles")
	}
	return nil
}

func quoteLiteral(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func pgxQuoteIdent(v string) string {
	return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}

func passwordFromDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return ""
	}
	pass, _ := u.User.Password()
	return pass
}

func databaseName(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("postgres: parse DSN: %w", err)
	}
	name := strings.TrimPrefix(u.Path, "/")
	if i := strings.IndexByte(name, '?'); i >= 0 {
		name = name[:i]
	}
	if name == "" {
		return "", fmt.Errorf("postgres: database name missing from DSN")
	}
	return name, nil
}
