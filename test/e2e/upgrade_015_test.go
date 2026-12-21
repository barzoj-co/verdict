//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// TestLookupActiveTokensUpgradeFrom012 reproduces the production upgrade path
// from migration 012 (CREATE already revoked on helpers) through 015, which
// replaces lookup_api_token_by_hash as verdict_auth and needs schema CREATE on
// public under PostgreSQL 16.
func TestLookupActiveTokensUpgradeFrom012(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	if err := postgres.EnsureRoles(ctx, cfg); err != nil {
		t.Fatalf("EnsureRoles: %v", err)
	}

	dbName := "verdict_upg015_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	mustExec(t, admin, fmt.Sprintf(`CREATE DATABASE %s`, quoteIdent(dbName)))
	t.Cleanup(func() {
		cleanup, err := pgxpool.New(context.Background(), cfg.AdminDSN)
		if err != nil {
			return
		}
		defer cleanup.Close()
		_, _ = cleanup.Exec(context.Background(), fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, quoteIdent(dbName)))
	})

	mustExec(t, admin, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_migrator`, quoteIdent(dbName)))
	mustExec(t, admin, fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO verdict_app`, quoteIdent(dbName)))

	adminDSN := rewriteDatabase(t, cfg.AdminDSN, dbName)
	migratorDSN := rewriteDatabase(t, cfg.MigratorDSN, dbName)
	appDSN := rewriteDatabase(t, cfg.AppDSN, dbName)

	upgradeAdmin, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatalf("upgrade admin pool: %v", err)
	}
	defer upgradeAdmin.Close()

	mustExec(t, upgradeAdmin, `GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator`)
	mustExec(t, upgradeAdmin, `GRANT USAGE ON SCHEMA public TO verdict_app`)
	if err := postgres.EnsureExtensions(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureExtensions on upgrade DB: %v", err)
	}
	if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles on upgrade DB: %v", err)
	}

	through012 := []string{
		"001_bootstrap.sql",
		"002_migrator_no_truncate.sql",
		"003_migrator_schema_owner.sql",
		"004_domain_schema.sql",
		"005_auth_audit.sql",
		"006_auth_audit_lock.sql",
		"007_test_cases_suite_nullable.sql",
		"008_reserve_deleted_automation_key.sql",
		"009_issue_links_extensions.sql",
		"010_search_weighted_tsv.sql",
		"011_test_runs_results.sql",
		"012_ci_ingest_unmapped.sql",
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, through012); err != nil {
		t.Fatalf("apply 001..012: %v", err)
	}

	// Simulate an existing hardened database past 005/006: helpers already lost
	// CREATE on public (the state EnsureRoles left under the pre-fix gate).
	mustExec(t, upgradeAdmin, `REVOKE CREATE ON SCHEMA public FROM verdict_auth, verdict_operator`)
	assertHelperCreate(t, upgradeAdmin, false)

	tenantID := uuid.New()
	tokenID := uuid.New()
	tokenHash := strings.Repeat("cd", 32)
	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, slug, name, status)
		VALUES ($1, $2, 'upgrade-015-tenant', 'active')`,
		tenantID, "upg015-"+tenantID.String()[:8])
	mustExec(t, upgradeAdmin, `
		INSERT INTO api_tokens (
			tenant_id, id, name, prefix, token_hash, scopes, actor_type, created_by
		) VALUES (
			$1, $2, 'active-token', 'vrd_', $3, ARRAY['admin']::TEXT[], 'human', 'operator:e2e'
		)`, tenantID, tokenID, tokenHash)

	upgradeCfg := postgres.Config{
		AdminDSN:         adminDSN,
		MigratorDSN:      migratorDSN,
		AppDSN:           appDSN,
		AppPassword:      cfg.AppPassword,
		MigratorPassword: cfg.MigratorPassword,
		BootstrapRoles:   true,
		Mode:             postgres.ModeMulti,
	}

	// Normal startup upgrade: EnsureRoles must re-grant helper CREATE while 015
	// is pending, Migrate applies 013..015, then post-migrate hardening revokes.
	runStartupUpgrade := func(label string) {
		t.Helper()
		if err := postgres.EnsureRoles(ctx, upgradeCfg); err != nil {
			t.Fatalf("%s EnsureRoles: %v", label, err)
		}
		if err := postgres.Migrate(ctx, migratorDSN); err != nil {
			t.Fatalf("%s Migrate: %v", label, err)
		}
		if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
			t.Fatalf("%s EnsureHelperRoles: %v", label, err)
		}
	}

	runStartupUpgrade("012->latest")

	var applied015 bool
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM schema_migrations WHERE version = '015_lookup_active_tokens.sql'
		)`).Scan(&applied015); err != nil {
		t.Fatalf("check 015 recorded: %v", err)
	}
	if !applied015 {
		t.Fatal("expected 015_lookup_active_tokens.sql to be recorded")
	}

	assertHelperCreate(t, upgradeAdmin, false)
	assertAppNoSchemaCreate(t, upgradeAdmin)
	assertSecurityDefinerACLs(t, upgradeAdmin)

	// Active token resolves as the function owner and as the runtime EXECUTE grantee.
	mustExec(t, upgradeAdmin, `SET ROLE verdict_auth`)
	var gotTenant, gotToken uuid.UUID
	lookupErr := upgradeAdmin.QueryRow(ctx, `
		SELECT tenant_id, id FROM lookup_api_token_by_hash($1)`, tokenHash,
	).Scan(&gotTenant, &gotToken)
	mustExec(t, upgradeAdmin, `RESET ROLE`)
	if lookupErr != nil {
		t.Fatalf("lookup_api_token_by_hash as verdict_auth: %v", lookupErr)
	}
	if gotTenant != tenantID || gotToken != tokenID {
		t.Fatalf("lookup mismatch: tenant=%s token=%s", gotTenant, gotToken)
	}

	appPool, err := pgxpool.New(ctx, appDSN)
	if err != nil {
		t.Fatalf("app pool: %v", err)
	}
	defer appPool.Close()
	if err := appPool.QueryRow(ctx, `
		SELECT tenant_id FROM lookup_api_token_by_hash($1)`, tokenHash,
	).Scan(&gotTenant); err != nil {
		t.Fatalf("lookup_api_token_by_hash as verdict_app: %v", err)
	}
	if gotTenant != tenantID {
		t.Fatalf("verdict_app lookup tenant: got %s want %s", gotTenant, tenantID)
	}

	// Owner must remain verdict_auth after CREATE OR REPLACE under SET ROLE.
	var owner string
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT r.rolname
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		JOIN pg_roles r ON r.oid = p.proowner
		WHERE n.nspname = 'public'
		  AND p.proname = 'lookup_api_token_by_hash'`).Scan(&owner); err != nil {
		t.Fatalf("function owner: %v", err)
	}
	if owner != "verdict_auth" {
		t.Fatalf("lookup_api_token_by_hash owner: got %q want verdict_auth", owner)
	}

	// Revoked tokens must miss after 015 (same path as unknown hashes).
	mustExec(t, upgradeAdmin, `
		UPDATE api_tokens SET revoked_at = $1 WHERE id = $2`, time.Now().UTC(), tokenID)
	var missCount int
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT count(*) FROM lookup_api_token_by_hash($1)`, tokenHash,
	).Scan(&missCount); err != nil {
		t.Fatalf("revoked lookup: %v", err)
	}
	if missCount != 0 {
		t.Fatalf("revoked token still returned %d row(s)", missCount)
	}

	runStartupUpgrade("idempotent")
	assertHelperCreate(t, upgradeAdmin, false)
	assertAppNoSchemaCreate(t, upgradeAdmin)
}

func assertHelperCreate(t *testing.T, pool *pgxpool.Pool, want bool) {
	t.Helper()
	ctx := context.Background()
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var hasCreate bool
		if err := pool.QueryRow(ctx, `
			SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); err != nil {
			t.Fatalf("has_schema_privilege CREATE %s: %v", role, err)
		}
		if hasCreate != want {
			t.Fatalf("%s CREATE on public: got %v want %v", role, hasCreate, want)
		}
	}
}

func assertAppNoSchemaCreate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var hasCreate bool
	if err := pool.QueryRow(context.Background(), `
		SELECT has_schema_privilege('verdict_app', 'public', 'CREATE')`).Scan(&hasCreate); err != nil {
		t.Fatalf("verdict_app CREATE check: %v", err)
	}
	if hasCreate {
		t.Fatal("verdict_app must not have CREATE on schema public")
	}
}
