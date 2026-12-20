package postgres

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureRoles creates verdict_migrator and verdict_app (non-superuser) and grants CONNECT.
// The admin connection must be a superuser or CREATEROLE role on first bootstrap.
// Subsequent starts may use a connection that cannot create roles when both roles already exist.
func EnsureRoles(ctx context.Context, cfg Config) error {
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

	var migratorExists, appExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = 'verdict_migrator')`).Scan(&migratorExists); err != nil {
		return fmt.Errorf("postgres: check migrator role: %w", err)
	}
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = 'verdict_app')`).Scan(&appExists); err != nil {
		return fmt.Errorf("postgres: check app role: %w", err)
	}

	if !canCreateRole {
		if migratorExists && appExists {
			return nil
		}
		return fmt.Errorf("postgres: admin DSN cannot create roles; use a CREATEROLE or superuser connection for first bootstrap")
	}

	appPassword := cfg.AppPassword
	if appPassword == "" {
		appPassword = passwordFromDSN(cfg.AppDSN)
	}
	if appPassword == "" && !appExists {
		return fmt.Errorf("postgres: app password is required to create verdict_app")
	}
	if cfg.MigratorPassword == "" && !migratorExists {
		return fmt.Errorf("postgres: VERDICT_MIGRATOR_PASSWORD is required to create verdict_migrator")
	}

	dbName, err := databaseName(cfg.AdminDSN)
	if err != nil {
		return err
	}

	if !migratorExists {
		if _, err := pool.Exec(ctx, `CREATE ROLE verdict_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`); err != nil {
			return fmt.Errorf("postgres: create migrator role: %w", err)
		}
	}
	if !appExists {
		if _, err := pool.Exec(ctx, `CREATE ROLE verdict_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`); err != nil {
			return fmt.Errorf("postgres: create app role: %w", err)
		}
	}

	if cfg.MigratorPassword != "" {
		if _, err := pool.Exec(ctx, fmt.Sprintf(`ALTER ROLE verdict_migrator WITH LOGIN PASSWORD %s`, quoteLiteral(cfg.MigratorPassword))); err != nil {
			return fmt.Errorf("postgres: set migrator password: %w", err)
		}
	}
	if appPassword != "" {
		if _, err := pool.Exec(ctx, fmt.Sprintf(`ALTER ROLE verdict_app WITH LOGIN PASSWORD %s`, quoteLiteral(appPassword))); err != nil {
			return fmt.Errorf("postgres: set app password: %w", err)
		}
	}

	if _, err := pool.Exec(ctx, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_migrator`, pgxQuoteIdent(dbName))); err != nil {
		return fmt.Errorf("postgres: grant migrator connect: %w", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_app`, pgxQuoteIdent(dbName))); err != nil {
		return fmt.Errorf("postgres: grant app connect: %w", err)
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
