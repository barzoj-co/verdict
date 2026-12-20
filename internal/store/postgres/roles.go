package postgres

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureRoles creates verdict_migrator and verdict_app (non-superuser) and grants CONNECT.
func EnsureRoles(ctx context.Context, cfg Config) error {
	pool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		return fmt.Errorf("postgres: open admin pool for roles: %w", err)
	}
	defer pool.Close()

	appPassword := cfg.AppPassword
	if appPassword == "" {
		appPassword = passwordFromDSN(cfg.AppDSN)
	}
	migratorPassword := cfg.MigratorPassword
	if migratorPassword == "" {
		migratorPassword = "verdict_migrator_dev"
	}
	if appPassword == "" {
		return fmt.Errorf("postgres: app password is required to ensure verdict_app role")
	}

	dbName, err := databaseName(cfg.AdminDSN)
	if err != nil {
		return err
	}

	stmts := []string{
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'verdict_migrator') THEN
				CREATE ROLE verdict_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
			END IF;
		END $$;`,
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'verdict_app') THEN
				CREATE ROLE verdict_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT;
			END IF;
		END $$;`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("postgres: ensure role: %w", err)
		}
	}

	if _, err := pool.Exec(ctx, fmt.Sprintf(`ALTER ROLE verdict_migrator WITH LOGIN PASSWORD %s`, quoteLiteral(migratorPassword))); err != nil {
		return fmt.Errorf("postgres: set migrator password: %w", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`ALTER ROLE verdict_app WITH LOGIN PASSWORD %s`, quoteLiteral(appPassword))); err != nil {
		return fmt.Errorf("postgres: set app password: %w", err)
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
	if name == "" {
		return "", fmt.Errorf("postgres: database name missing from DSN")
	}
	return name, nil
}
