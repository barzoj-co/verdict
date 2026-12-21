package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnsureRoles creates verdict_migrator and verdict_app (non-superuser) and grants CONNECT.
// Passwords are set only when a role is created. Existing roles are never rewritten on boot.
//
// AdminDSN must be a superuser, or the database and schema public owner with CREATEROLE.
// CREATEROLE alone is not enough: GRANT CONNECT ON DATABASE, GRANT on schema public, and
// CREATE EXTENSION pg_trgm require ownership (or superuser). When CONNECT/schema privileges
// are already present, EnsureRoles continues even if the admin cannot re-GRANT them.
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
		return fmt.Errorf("postgres: admin DSN must be a superuser, or database+schema owner with CREATEROLE, to bootstrap roles")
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
			`CREATE ROLE verdict_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT PASSWORD %s`,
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

	if err := grantConnectOrOK(ctx, pool, dbName, "verdict_migrator"); err != nil {
		return err
	}
	if err := grantConnectOrOK(ctx, pool, dbName, "verdict_app"); err != nil {
		return err
	}
	if err := grantSchemaOrOK(ctx, pool, "verdict_migrator", true); err != nil {
		return err
	}
	if err := grantSchemaOrOK(ctx, pool, "verdict_app", false); err != nil {
		return err
	}
	if err := ensureHelperRoles(ctx, pool, cfg.MigratorDSN); err != nil {
		return err
	}
	if err := ensureExtensions(ctx, pool); err != nil {
		return err
	}
	return nil
}

// ensureHelperRoles creates NOLOGIN helper roles used as SECURITY DEFINER owners.
// These roles never receive LOGIN or BYPASSRLS; verdict_app stays isolated.
// verdict_migrator is granted membership so migrations can ALTER FUNCTION ... OWNER TO
// the helpers (PostgreSQL requires membership to reassign ownership).
func ensureHelperRoles(ctx context.Context, pool *pgxpool.Pool, migratorDSN string) error {
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = $1)`, role).Scan(&exists); err != nil {
			return fmt.Errorf("postgres: check role %s: %w", role, err)
		}
		if !exists {
			stmt := fmt.Sprintf(
				`CREATE ROLE %s NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS`,
				role,
			)
			if _, err := pool.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("postgres: create role %s: %w", role, err)
			}
		}
	}
	// USAGE is always required. CREATE is needed while any helper schema-public
	// DDL migration is still pending (OWNER TO / SET ROLE + CREATE OR REPLACE).
	// Do not re-grant CREATE on every boot once that set has finished.
	needCreate, err := helperRolesNeedSchemaCreate(ctx, pool, migratorDSN)
	if err != nil {
		return err
	}
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		if err := grantSchemaOrOK(ctx, pool, role, needCreate); err != nil {
			return err
		}
		if !needCreate {
			if err := revokeSchemaCreateOrOK(ctx, pool, role); err != nil {
				return err
			}
		}
	}
	// Membership only — migrator is NOINHERIT so table privileges do not leak via INHERIT.
	if err := grantRoleMembershipOrOK(ctx, pool, "verdict_migrator", "verdict_auth"); err != nil {
		return err
	}
	if err := grantRoleMembershipOrOK(ctx, pool, "verdict_migrator", "verdict_operator"); err != nil {
		return err
	}
	return nil
}

// helperSchemaPublicDDLMigrations lists every forward migration that creates or
// replaces objects owned by verdict_auth / verdict_operator in schema public.
// Helpers need CREATE on public while any of these are still pending (PostgreSQL 16
// requires CREATE even for CREATE OR REPLACE of an existing owned function).
// Keep this list in sync when adding a helper SET ROLE / OWNER TO migration.
var helperSchemaPublicDDLMigrations = []string{
	"005_auth_audit.sql",           // CREATE FUNCTION + ALTER ... OWNER TO helpers
	"006_auth_audit_lock.sql",      // SET ROLE verdict_operator + CREATE OR REPLACE
	"015_lookup_active_tokens.sql", // SET ROLE verdict_auth + CREATE OR REPLACE
}

// helperRolesNeedSchemaCreate is true until every migration in
// helperSchemaPublicDDLMigrations is recorded in schema_migrations.
//
// schema_migrations is owned by verdict_migrator, so a CREATEROLE admin that is
// not the table owner cannot SELECT it. Detect the table via pg_catalog. If the
// admin cannot SELECT the version rows, read them as the migrator so post-DDL
// bootstrap still revokes helper CREATE.
func helperRolesNeedSchemaCreate(ctx context.Context, pool *pgxpool.Pool, migratorDSN string) (bool, error) {
	var hasTable bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_catalog.pg_class c
			JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public'
			  AND c.relname = 'schema_migrations'
			  AND c.relkind = 'r'
		)`).Scan(&hasTable); err != nil {
		return false, fmt.Errorf("postgres: check schema_migrations for helper CREATE: %w", err)
	}
	if !hasTable {
		return true, nil
	}
	pending, err := helperSchemaPublicDDLPending(ctx, pool)
	if err == nil {
		return pending, nil
	}
	if !isInsufficientPrivilege(err) || migratorDSN == "" {
		return false, fmt.Errorf("postgres: check helper DDL migrations for CREATE: %w", err)
	}
	migratorPool, merr := pgxpool.New(ctx, migratorDSN)
	if merr != nil {
		return false, fmt.Errorf("postgres: open migrator pool for helper CREATE: %w", merr)
	}
	defer migratorPool.Close()
	pending, err = helperSchemaPublicDDLPending(ctx, migratorPool)
	if err != nil {
		return false, fmt.Errorf("postgres: check helper DDL migrations for CREATE: %w", err)
	}
	return pending, nil
}

// helperSchemaPublicDDLPending reports whether any helper schema-public DDL
// migration is not yet recorded. Callers must already know schema_migrations exists.
func helperSchemaPublicDDLPending(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	for _, version := range helperSchemaPublicDDLMigrations {
		var applied bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM schema_migrations WHERE version = $1
			)`, version).Scan(&applied); err != nil {
			return false, err
		}
		if !applied {
			return true, nil
		}
	}
	return false, nil
}

// EnsureHelperRoles creates NOLOGIN verdict_auth / verdict_operator via AdminDSN.
func EnsureHelperRoles(ctx context.Context, adminDSN string) error {
	return ensureHelperRolesDSN(ctx, adminDSN, "")
}

func ensureHelperRolesDSN(ctx context.Context, adminDSN, migratorDSN string) error {
	if adminDSN == "" {
		return fmt.Errorf("postgres: admin DSN is required to ensure helper roles")
	}
	pool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("postgres: open admin pool for helper roles: %w", err)
	}
	defer pool.Close()
	return ensureHelperRoles(ctx, pool, migratorDSN)
}

// EnsureExtensions creates database extensions that require elevated privileges.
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
	return ensureExtensions(ctx, pool)
}

func ensureExtensions(ctx context.Context, pool *pgxpool.Pool) error {
	var installed bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')`).Scan(&installed); err != nil {
		return fmt.Errorf("postgres: check extension pg_trgm: %w", err)
	}
	if installed {
		return nil
	}
	if _, err := pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm`); err != nil {
		return fmt.Errorf("postgres: create extension pg_trgm (AdminDSN needs CREATE on the database, typically superuser or database owner): %w", err)
	}
	return nil
}

// requireExtensions checks that migrations can proceed without migrator CREATE EXTENSION.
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
		return fmt.Errorf("postgres: extension pg_trgm not installed; set VERDICT_ADMIN_DATABASE_URL so bootstrap can install it")
	}
	return nil
}

// privilegeDB is the Exec/QueryRow surface used by privilege helpers.
// *pgxpool.Pool satisfies it; tests supply fakes.
type privilegeDB interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// grantConnectOrOK grants CONNECT on the database. PostgreSQL may return success
// with "no privileges were granted" when the admin cannot GRANT; bootstrap then
// continues only if CONNECT is already present.
func grantConnectOrOK(ctx context.Context, db privilegeDB, dbName, role string) error {
	_, err := db.Exec(ctx, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO %s`, pgxQuoteIdent(dbName), pgxQuoteIdent(role)))
	if err != nil && !isInsufficientPrivilege(err) {
		return fmt.Errorf("postgres: grant %s connect: %w", role, err)
	}
	var hasConnect bool
	if qerr := db.QueryRow(ctx, `
		SELECT has_database_privilege($1, $2, 'CONNECT')`, role, dbName).Scan(&hasConnect); qerr != nil {
		return fmt.Errorf("postgres: check %s connect privilege: %w", role, qerr)
	}
	if hasConnect {
		return nil
	}
	if err != nil {
		return fmt.Errorf("postgres: grant %s connect: admin DSN needs superuser or database ownership (CREATEROLE alone cannot GRANT CONNECT): %w", role, err)
	}
	return fmt.Errorf("postgres: grant %s connect: privilege missing after GRANT; admin DSN needs superuser or database ownership (CREATEROLE alone cannot GRANT CONNECT)", role)
}

// grantSchemaOrOK grants USAGE (and optionally CREATE) on schema public.
// PostgreSQL may return success with "no privileges were granted" when the admin
// cannot GRANT; bootstrap then continues only if the needed privileges already exist.
func grantSchemaOrOK(ctx context.Context, db privilegeDB, role string, withCreate bool) error {
	stmt := `GRANT USAGE ON SCHEMA public TO ` + pgxQuoteIdent(role)
	if withCreate {
		stmt = `GRANT CREATE, USAGE ON SCHEMA public TO ` + pgxQuoteIdent(role)
	}
	_, err := db.Exec(ctx, stmt)
	if err != nil && !isInsufficientPrivilege(err) {
		return fmt.Errorf("postgres: grant %s schema: %w", role, err)
	}
	var hasUsage, hasCreate bool
	if qerr := db.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'USAGE')`, role).Scan(&hasUsage); qerr != nil {
		return fmt.Errorf("postgres: check %s schema USAGE: %w", role, qerr)
	}
	if withCreate {
		if qerr := db.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); qerr != nil {
			return fmt.Errorf("postgres: check %s schema CREATE: %w", role, qerr)
		}
	} else {
		hasCreate = true
	}
	if hasUsage && hasCreate {
		return nil
	}
	if err != nil {
		return fmt.Errorf("postgres: grant %s schema: admin DSN needs superuser or schema public ownership (CREATEROLE alone cannot GRANT on schema): %w", role, err)
	}
	return fmt.Errorf("postgres: grant %s schema: privilege missing after GRANT; admin DSN needs superuser or schema public ownership (CREATEROLE alone cannot GRANT on schema)", role)
}

// revokeSchemaCreateOrOK revokes CREATE on schema public. PostgreSQL may return
// success with "no privileges could be revoked" when the admin cannot REVOKE;
// bootstrap continues only if CREATE is already absent.
func revokeSchemaCreateOrOK(ctx context.Context, db privilegeDB, role string) error {
	_, err := db.Exec(ctx, `REVOKE CREATE ON SCHEMA public FROM `+pgxQuoteIdent(role))
	if err != nil && !isInsufficientPrivilege(err) {
		return fmt.Errorf("postgres: revoke %s schema CREATE: %w", role, err)
	}
	var hasCreate bool
	if qerr := db.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); qerr != nil {
		return fmt.Errorf("postgres: check %s schema CREATE: %w", role, qerr)
	}
	if !hasCreate {
		return nil
	}
	if err != nil {
		return fmt.Errorf("postgres: revoke %s schema CREATE: admin DSN needs superuser or schema public ownership (CREATEROLE alone cannot REVOKE on schema): %w", role, err)
	}
	return fmt.Errorf("postgres: revoke %s schema CREATE: privilege still present after REVOKE; admin DSN needs superuser or schema public ownership (CREATEROLE alone cannot REVOKE on schema)", role)
}

// grantRoleMembershipOrOK grants role membership. If GRANT is denied or has no
// effect, bootstrap continues only when the member already has the role.
func grantRoleMembershipOrOK(ctx context.Context, db privilegeDB, member, role string) error {
	_, err := db.Exec(ctx, fmt.Sprintf(`GRANT %s TO %s`, pgxQuoteIdent(role), pgxQuoteIdent(member)))
	if err != nil && !isInsufficientPrivilege(err) && !isRoleGrantDenied(err) {
		return fmt.Errorf("postgres: grant %s to %s: %w", role, member, err)
	}
	var isMember bool
	if qerr := db.QueryRow(ctx, `SELECT pg_has_role($1, $2, 'MEMBER')`, member, role).Scan(&isMember); qerr != nil {
		return fmt.Errorf("postgres: check %s membership in %s: %w", member, role, qerr)
	}
	if isMember {
		return nil
	}
	if err != nil {
		return fmt.Errorf("postgres: grant %s to %s: admin DSN needs superuser or role admin option: %w", role, member, err)
	}
	return fmt.Errorf("postgres: grant %s to %s: membership missing after GRANT; admin DSN needs superuser or role admin option", role, member)
}

func isRoleGrantDenied(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	// Role GRANT denials may use 42501 or a generic permission error depending on version.
	return pgErr.Code == "42501" || strings.Contains(strings.ToLower(pgErr.Message), "permission denied to grant role")
}

func isInsufficientPrivilege(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42501"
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
