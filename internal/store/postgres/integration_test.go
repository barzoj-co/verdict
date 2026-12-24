package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/migrations"
)

func TestStoreOpenMigratePingTenant(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if store.Pool() == nil {
		t.Fatal("Pool is nil")
	}

	if err := Migrate(ctx, cfg.MigratorDSN); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}

	tenantID := uuid.New()
	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO tenants (id, slug, name)
		VALUES ($1, $2, 'integration')
		ON CONFLICT (id) DO NOTHING`, tenantID, "integration-"+tenantID.String()[:8]); err != nil {
		t.Fatal(err)
	}

	err = store.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1`, tenantID).Scan(&name); err != nil {
			return err
		}
		if name != "integration" {
			t.Fatalf("name: got %q", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenRequiresDSNs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if _, err := Open(ctx, Config{}); err == nil {
		t.Fatal("expected error for empty config")
	}
	if _, err := Open(ctx, Config{AppDSN: "postgres://x"}); err == nil {
		t.Fatal("expected error for missing migrator DSN")
	}
	if _, err := Open(ctx, Config{AppDSN: "postgres://x", MigratorDSN: "postgres://y", BootstrapRoles: true}); err == nil {
		t.Fatal("expected error for missing admin DSN when bootstrapping")
	}
}

func TestOpenRejectsSuperuserRuntimeDSN(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	bad := cfg
	bad.AppDSN = cfg.AdminDSN
	if _, err := Open(ctx, bad); err == nil {
		t.Fatal("expected Open to reject a superuser runtime DSN")
	}
}

func TestOpenRejectsSessionUserOverlay(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Ensure roles exist so SET ROLE verdict_app succeeds for a privileged login.
	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	overlay, err := dsnWithRoleOption(cfg.AdminDSN, "verdict_app")
	if err != nil {
		t.Fatal(err)
	}
	// Confirm the overlay yields current_user=verdict_app while session_user stays privileged.
	probe, err := pgxpool.New(ctx, overlay)
	if err != nil {
		t.Fatalf("open overlay DSN: %v", err)
	}
	var currentUser, sessionUser string
	if err := probe.QueryRow(ctx, `SELECT current_user, session_user`).Scan(&currentUser, &sessionUser); err != nil {
		probe.Close()
		t.Fatal(err)
	}
	probe.Close()
	if currentUser != "verdict_app" {
		t.Fatalf("overlay current_user: got %q want verdict_app", currentUser)
	}
	if sessionUser == "verdict_app" {
		t.Fatal("overlay session_user unexpectedly equals verdict_app; test cannot exercise SET ROLE rejection")
	}

	bad := cfg
	bad.AppDSN = overlay
	if _, err := Open(ctx, bad); err == nil {
		t.Fatal("expected Open to reject session_user overlay (privileged login + SET ROLE verdict_app)")
	}
}

func TestConcurrentOpen(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			store, err := Open(ctx, cfg)
			if err == nil {
				store.Close()
			}
			errCh <- err
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent Open: %v", err)
		}
	}
}

func TestHelpers(t *testing.T) {
	t.Parallel()
	if got := pgxQuoteIdent(`weird"name`); got != `"weird""name"` {
		t.Fatalf("pgxQuoteIdent: %q", got)
	}
	if _, err := databaseName("postgres://localhost"); err == nil {
		t.Fatal("expected error for missing db name")
	}
	if _, err := databaseName("://bad"); err == nil {
		t.Fatal("expected parse error")
	}
	name, err := databaseName("postgres://localhost:5432/verdict?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if name != "verdict" {
		t.Fatalf("name: %q", name)
	}
	if got := passwordFromDSN("not-a-url"); got != "" {
		t.Fatalf("passwordFromDSN invalid: %q", got)
	}
	if got := passwordFromDSN("postgres://localhost/verdict"); got != "" {
		t.Fatalf("passwordFromDSN missing user: %q", got)
	}
}

func TestEnsureRolesRequiresAdminPrivilege(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	appCfg := cfg
	appCfg.AdminDSN = cfg.AppDSN
	if err := EnsureRoles(ctx, appCfg); err == nil {
		t.Fatal("expected EnsureRoles to reject verdict_app as admin")
	}
}

func TestEnsureRolesContinuesWhenGrantsAlreadyPresent(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()

	role := "boot_createrole_" + uuid.NewString()[:8]
	pass := "boot-createrole-pass"
	if _, err := adminPool.Exec(ctx, fmt.Sprintf(
		`CREATE ROLE %s LOGIN NOSUPERUSER CREATEROLE NOCREATEDB NOINHERIT PASSWORD %s`,
		pgxQuoteIdent(role), quoteLiteral(pass),
	)); err != nil {
		t.Fatalf("create createrole admin: %v", err)
	}
	dbName, err := databaseName(cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, fmt.Sprintf(
		`GRANT CONNECT ON DATABASE %s TO %s`, pgxQuoteIdent(dbName), pgxQuoteIdent(role),
	)); err != nil {
		t.Fatalf("grant connect to createrole admin: %v", err)
	}
	t.Cleanup(func() {
		cleanup, err := pgxpool.New(context.Background(), cfg.AdminDSN)
		if err != nil {
			t.Errorf("cleanup pool: %v", err)
			return
		}
		defer cleanup.Close()
		if _, err := cleanup.Exec(context.Background(), `DROP OWNED BY `+pgxQuoteIdent(role)); err != nil {
			t.Errorf("drop owned by %s: %v", role, err)
		}
		if _, err := cleanup.Exec(context.Background(), `DROP ROLE IF EXISTS `+pgxQuoteIdent(role)); err != nil {
			t.Errorf("drop role %s: %v", role, err)
		}
	})

	u, err := url.Parse(cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, pass)
	createroleDSN := u.String()

	limitedPool, err := pgxpool.New(ctx, createroleDSN)
	if err != nil {
		t.Fatalf("open createrole admin: %v", err)
	}
	defer limitedPool.Close()

	// Non-owner CREATEROLE admins cannot confer CREATE on schema public.
	// PostgreSQL may WARN and still return success, so assert the privilege itself.
	probe := "boot_grant_probe_" + uuid.NewString()[:8]
	if _, err := adminPool.Exec(ctx, `CREATE ROLE `+pgxQuoteIdent(probe)+` NOLOGIN`); err != nil {
		t.Fatalf("create grant probe role: %v", err)
	}
	t.Cleanup(func() {
		cleanup, err := pgxpool.New(context.Background(), cfg.AdminDSN)
		if err != nil {
			t.Errorf("cleanup pool: %v", err)
			return
		}
		defer cleanup.Close()
		if _, err := cleanup.Exec(context.Background(), `DROP ROLE IF EXISTS `+pgxQuoteIdent(probe)); err != nil {
			t.Errorf("drop probe role %s: %v", probe, err)
		}
	})
	if _, err := limitedPool.Exec(ctx, `GRANT CREATE ON SCHEMA public TO `+pgxQuoteIdent(probe)); err != nil && !isInsufficientPrivilege(err) {
		t.Fatalf("limited GRANT CREATE: %v", err)
	}
	var probeCreate bool
	if err := adminPool.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'CREATE')`, probe).Scan(&probeCreate); err != nil {
		t.Fatal(err)
	}
	if probeCreate {
		t.Fatal("expected limited CREATEROLE admin not to confer schema CREATE")
	}
	if err := grantConnectOrOK(ctx, limitedPool, dbName, "verdict_app"); err != nil {
		t.Fatalf("grantConnectOrOK fallback: %v", err)
	}
	if err := grantSchemaOrOK(ctx, limitedPool, "verdict_app", false); err != nil {
		t.Fatalf("grantSchemaOrOK fallback: %v", err)
	}
	if err := revokeSchemaCreateOrOK(ctx, limitedPool, "verdict_auth"); err != nil {
		t.Fatalf("revokeSchemaCreateOrOK fallback: %v", err)
	}
	if err := grantRoleMembershipOrOK(ctx, limitedPool, "verdict_migrator", "verdict_auth"); err != nil {
		t.Fatalf("grantRoleMembershipOrOK fallback: %v", err)
	}

	limited := cfg
	limited.AdminDSN = createroleDSN
	if err := EnsureRoles(ctx, limited); err != nil {
		t.Fatalf("EnsureRoles with CREATEROLE admin after grants exist: %v", err)
	}
	if err := ensureHelperRolesDSN(ctx, createroleDSN, cfg.MigratorDSN); err != nil {
		t.Fatalf("EnsureHelperRoles with CREATEROLE admin after grants exist: %v", err)
	}

	// After every helper schema-public DDL migration is recorded, helper CREATE
	// is not required even if a helper currently holds CREATE. A CREATEROLE
	// admin cannot SELECT schema_migrations, so the check must use the migrator
	// DSN rather than inferring from current privileges.
	if _, err := adminPool.Exec(ctx, `GRANT CREATE ON SCHEMA public TO verdict_auth, verdict_operator`); err != nil {
		t.Fatalf("grant helper CREATE: %v", err)
	}
	needCreate, err := helperRolesNeedSchemaCreate(ctx, limitedPool, cfg.MigratorDSN)
	if err != nil {
		t.Fatalf("helperRolesNeedSchemaCreate: %v", err)
	}
	if needCreate {
		t.Fatal("expected helper CREATE to be finished after helper schema-public DDL migrations")
	}
	if _, err := adminPool.Exec(ctx, `REVOKE CREATE ON SCHEMA public FROM verdict_auth, verdict_operator`); err != nil {
		t.Fatalf("restore helper CREATE revoke: %v", err)
	}

	reopen := cfg
	reopen.BootstrapRoles = false
	reopen.AdminDSN = createroleDSN
	store, err = Open(ctx, reopen)
	if err != nil {
		t.Fatalf("Open with CREATEROLE admin after grants exist: %v", err)
	}
	store.Close()
}

func TestWithTenantError(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	want := context.Canceled
	err = store.WithTenant(ctx, uuid.MustParse("00000000-0000-0000-0000-000000000001"), func(ctx context.Context, tx pgx.Tx) error {
		return want
	})
	if err != want {
		t.Fatalf("WithTenant error: got %v", err)
	}

	if err := store.WithTenant(ctx, uuid.Nil, func(ctx context.Context, tx pgx.Tx) error {
		return nil
	}); err == nil {
		t.Fatal("expected error for nil tenant id")
	}
}

func TestOpenWithoutBootstrapAfterRolesExist(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	later := cfg
	later.BootstrapRoles = false
	later.AdminDSN = ""
	store, err = Open(ctx, later)
	if err != nil {
		t.Fatalf("Open without bootstrap after roles exist: %v", err)
	}
	store.Close()
}

func TestEnsureRolesDoesNotRewriteExistingPassword(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	// Re-run EnsureRoles with a different migrator password; existing role must keep working.
	rewrite := cfg
	rewrite.MigratorPassword = "must-not-be-applied-" + uuid.NewString()
	if err := EnsureRoles(ctx, rewrite); err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(cfg.MigratorDSN)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatalf("migrator DSN must still authenticate after EnsureRoles: %v", err)
	}
	pool.Close()
}

func TestMigrateInvalidDSN(t *testing.T) {
	t.Parallel()
	if err := Migrate(context.Background(), "postgres://127.0.0.1:1/nope?sslmode=disable"); err == nil {
		t.Fatal("expected migrate failure")
	}
}

func TestEnsureExtensions(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := EnsureExtensions(ctx, ""); err == nil {
		t.Fatal("expected error for empty admin DSN")
	}
	if err := EnsureExtensions(ctx, "postgres://127.0.0.1:1/nope?sslmode=disable"); err == nil {
		t.Fatal("expected connection failure")
	}
	if err := EnsureExtensions(ctx, cfg.AdminDSN); err != nil {
		t.Fatalf("EnsureExtensions: %v", err)
	}
}

func TestRequireExtensions(t *testing.T) {
	t.Parallel()
	if err := requireExtensions(context.Background(), "postgres://127.0.0.1:1/nope?sslmode=disable"); err == nil {
		t.Fatal("expected connection failure")
	}
}

func TestOpenSingleTenantMode(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	slug := "it-single-" + uuid.NewString()[:8]
	single := cfg
	single.Mode = ModeSingle
	single.DefaultTenantSlug = slug
	store, err := Open(ctx, single)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	want := DefaultTenantID(slug)
	if store.DefaultTenant != want {
		t.Fatalf("DefaultTenant: got %s want %s", store.DefaultTenant, want)
	}
	err = store.WithTenant(ctx, store.DefaultTenant, func(ctx context.Context, tx pgx.Tx) error {
		var got string
		if err := tx.QueryRow(ctx, `SELECT slug FROM tenants WHERE id = $1`, store.DefaultTenant).Scan(&got); err != nil {
			return err
		}
		if got != slug {
			t.Fatalf("slug: got %q want %q", got, slug)
		}
		_, err := tx.Exec(ctx, `UPDATE tenants SET name = 'kept-name', status = 'suspended' WHERE id = $1`, store.DefaultTenant)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	store, err = Open(ctx, single)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	err = store.WithTenant(ctx, store.DefaultTenant, func(ctx context.Context, tx pgx.Tx) error {
		var name, status string
		if err := tx.QueryRow(ctx, `SELECT name, status FROM tenants WHERE id = $1`, store.DefaultTenant).Scan(&name, &status); err != nil {
			return err
		}
		if name != "kept-name" || status != "suspended" {
			t.Fatalf("restart mutated tenant: name=%q status=%q", name, status)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	bad := cfg
	bad.Mode = ModeSingle
	bad.DefaultTenantSlug = ""
	if _, err := Open(ctx, bad); err == nil {
		t.Fatal("expected Open to reject single mode without slug")
	}
}

func TestMigrateDomainSchemaBackfillsLegacyRows(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	if err := EnsureRoles(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	dbName := "verdict_t01_" + uuid.NewString()[:8]
	adminRoot, err := dsnWithDatabase(cfg.AdminDSN, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	rootPool, err := pgxpool.New(ctx, adminRoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rootPool.Exec(ctx, `CREATE DATABASE `+pgxQuoteIdent(dbName)); err != nil {
		rootPool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, err := pgxpool.New(context.Background(), adminRoot)
		if err != nil {
			t.Errorf("cleanup pool: %v", err)
			return
		}
		defer cleanup.Close()
		if _, err := cleanup.Exec(context.Background(), `DROP DATABASE IF EXISTS `+pgxQuoteIdent(dbName)+` WITH (FORCE)`); err != nil {
			t.Errorf("drop temp database %s: %v", dbName, err)
		}
	})
	rootPool.Close()

	adminDSN, err := dsnWithDatabase(cfg.AdminDSN, dbName)
	if err != nil {
		t.Fatal(err)
	}
	migratorDSN, err := dsnWithDatabase(cfg.MigratorDSN, dbName)
	if err != nil {
		t.Fatal(err)
	}

	adminPool, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()

	if _, err := adminPool.Exec(ctx, `GRANT CONNECT ON DATABASE `+pgxQuoteIdent(dbName)+` TO verdict_migrator`); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, `GRANT CONNECT ON DATABASE `+pgxQuoteIdent(dbName)+` TO verdict_app`); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, `GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator`); err != nil {
		t.Fatal(err)
	}
	if err := EnsureExtensions(ctx, adminDSN); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"001_bootstrap.sql", "002_migrator_no_truncate.sql", "003_migrator_schema_owner.sql"} {
		body, err := migrationsSQL(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := adminPool.Exec(ctx, body); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	var tenantID uuid.UUID
	if err := adminPool.QueryRow(ctx, `INSERT INTO tenants (name) VALUES ('legacy') RETURNING id`).Scan(&tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO audit_log (tenant_id, actor_type, actor_id, action, entity_type, entity_id)
		VALUES ($1, 'operator', 'legacy', 'create', 'tenant', $2)`, tenantID, tenantID.String()); err != nil {
		t.Fatal(err)
	}

	migratorPool, err := pgxpool.New(ctx, migratorDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer migratorPool.Close()

	body, err := migrationsSQL("004_domain_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migratorPool.Exec(ctx, body); err != nil {
		t.Fatalf("apply 004 as migrator: %v", err)
	}

	var slug, actor string
	if err := adminPool.QueryRow(ctx, `SELECT slug FROM tenants WHERE id = $1`, tenantID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	if slug == "" {
		t.Fatal("expected slug backfill")
	}
	if err := adminPool.QueryRow(ctx, `SELECT actor FROM audit_log WHERE tenant_id = $1`, tenantID).Scan(&actor); err != nil {
		t.Fatal(err)
	}
	if actor != "operator:legacy" {
		t.Fatalf("actor backfill: got %q", actor)
	}

	rlsTables := []string{
		"tenants",
		"api_tokens",
		"projects",
		"test_suites",
		"test_cases",
		"test_case_revisions",
		"issue_links",
		"test_runs",
		"test_run_expected_cases",
		"ci_ingests",
		"test_results",
		"unmapped_results",
		"audit_log",
	}
	for _, table := range rlsTables {
		var rowSecurity, forceRowSecurity bool
		if err := adminPool.QueryRow(ctx, `
			SELECT c.relrowsecurity, c.relforcerowsecurity
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = current_schema()
			  AND c.relname = $1`, table).Scan(&rowSecurity, &forceRowSecurity); err != nil {
			t.Fatalf("pg_class RLS flags for %s: %v", table, err)
		}
		if !rowSecurity || !forceRowSecurity {
			t.Fatalf("%s: relrowsecurity=%v relforcerowsecurity=%v, want both true",
				table, rowSecurity, forceRowSecurity)
		}
	}
}

func TestOpenWithAdminExtensionsOnly(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Roles already exist from prior Open; exercise AdminDSN extension path without bootstrap.
	later := cfg
	later.BootstrapRoles = false
	store, err := Open(ctx, later)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
}

func TestConcurrentTokenlessRecoveryMintsOneAdminToken(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()

	tenantID := uuid.New()
	slug := "race-bare-" + uuid.NewString()[:8]
	if _, err := adminPool.Exec(ctx, `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $3, 'active')`, tenantID, slug, slug); err != nil {
		t.Fatal(err)
	}

	const workers = 8
	var (
		wg      sync.WaitGroup
		okCount atomic.Int32
		started = make(chan struct{})
	)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-started
			secret, genErr := auth.GenerateSecret()
			if genErr != nil {
				errs <- genErr
				return
			}
			_, createErr := store.OperatorCreateTenant(ctx, slug, slug, auth.HashSecret(secret), "initial-admin")
			if createErr == nil {
				okCount.Add(1)
				return
			}
			if !errors.Is(createErr, ErrConflict) {
				errs <- createErr
			}
		}()
	}
	close(started)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if okCount.Load() != 1 {
		t.Fatalf("successful recoveries: got %d want 1", okCount.Load())
	}

	var tokens int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE tenant_id = $1`, tenantID).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if tokens != 1 {
		t.Fatalf("token count: got %d want 1", tokens)
	}
}

func TestConcurrentSingleModeBootstrapIssuesOneSecret(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	slug := "race-single-" + uuid.NewString()[:8]
	single := cfg
	single.Mode = ModeSingle
	single.DefaultTenantSlug = slug

	const workers = 6
	var (
		wg       sync.WaitGroup
		secrets  atomic.Int32
		started  = make(chan struct{})
		openErrs = make(chan error, workers)
		stores   = make(chan *Store, workers)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-started
			store, err := Open(ctx, single)
			if err != nil {
				openErrs <- err
				return
			}
			stores <- store
			if store.DefaultAdminSecret != "" {
				secrets.Add(1)
			}
		}()
	}
	close(started)
	wg.Wait()
	close(openErrs)
	close(stores)
	for err := range openErrs {
		t.Fatal(err)
	}
	for store := range stores {
		store.Close()
	}
	if secrets.Load() != 1 {
		t.Fatalf("issued secrets: got %d want 1", secrets.Load())
	}

	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	var tokens int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE tenant_id = $1`, DefaultTenantID(slug)).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if tokens != 1 {
		t.Fatalf("token count: got %d want 1", tokens)
	}
}

func TestSingleModeBootstrapTrimsDefaultSlug(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL, VERDICT_MIGRATOR_DATABASE_URL, and VERDICT_APP_DATABASE_URL for store integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	slug := "trim-single-" + uuid.NewString()[:8]
	single := cfg
	single.Mode = ModeSingle
	single.DefaultTenantSlug = "  " + slug + "  "
	store, err := Open(ctx, single)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if store.DefaultTenant != DefaultTenantID(slug) {
		t.Fatalf("DefaultTenant: got %s want %s", store.DefaultTenant, DefaultTenantID(slug))
	}
	if store.DefaultAdminSecret == "" {
		t.Fatal("expected initial admin secret")
	}
	rec, err := store.LookupTokenByHash(ctx, auth.HashSecret(store.DefaultAdminSecret))
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || rec.TenantID != store.DefaultTenant {
		t.Fatalf("secret bound to unexpected tenant: %+v", rec)
	}

	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	var padded int
	if err := adminPool.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE slug = $1`, single.DefaultTenantSlug).Scan(&padded); err != nil {
		t.Fatal(err)
	}
	if padded != 0 {
		t.Fatalf("untrimmed slug created a tenant")
	}

	store.Close()
	store, err = Open(ctx, single)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if store.DefaultAdminSecret != "" {
		t.Fatal("restart with padded slug issued a second admin secret")
	}
}

func integrationConfig() (Config, bool) {
	admin := os.Getenv("VERDICT_ADMIN_DATABASE_URL")
	migrator := os.Getenv("VERDICT_MIGRATOR_DATABASE_URL")
	app := os.Getenv("VERDICT_APP_DATABASE_URL")
	if admin == "" || migrator == "" || app == "" {
		admin = os.Getenv("VERDICT_E2E_ADMIN_DATABASE_URL")
		migrator = os.Getenv("VERDICT_E2E_MIGRATOR_DATABASE_URL")
		app = os.Getenv("VERDICT_E2E_APP_DATABASE_URL")
	}
	if admin == "" || migrator == "" || app == "" {
		return Config{}, false
	}
	return Config{
		AdminDSN:         admin,
		MigratorDSN:      migrator,
		AppDSN:           app,
		AppPassword:      envOr("VERDICT_APP_PASSWORD", "verdict_app_dev"),
		MigratorPassword: envOr("VERDICT_MIGRATOR_PASSWORD", "verdict_migrator_dev"),
		BootstrapRoles:   true,
	}, true
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func dsnWithDatabase(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

// dsnWithRoleOption appends libpq options=-c role=<role> so current_user becomes
// the named role while session_user remains the authenticated login identity.
func dsnWithRoleOption(dsn, role string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	// libpq options must keep a real space before the GUC name. url.Values.Encode
	// turns spaces into "+", which Postgres then treats as part of the GUC name.
	opt := "options=-c%20role%3D" + url.PathEscape(role)
	if u.RawQuery == "" {
		u.RawQuery = opt
	} else {
		u.RawQuery += "&" + opt
	}
	return u.String(), nil
}

func migrationsSQL(name string) (string, error) {
	body, err := migrations.FS.ReadFile(name)
	if err != nil {
		return "", err
	}
	return string(body), nil
}
