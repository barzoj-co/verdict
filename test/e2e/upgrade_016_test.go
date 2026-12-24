//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// TestNormalizeTestCaseTagsUpgradeFrom015 applies 001..015, seeds mixed-case
// / duplicate tags on live cases (and a revision snapshot), then applies 016
// and verifies live tags fold+dedupe while revision history stays untouched
// and FORCE RLS is restored.
func TestNormalizeTestCaseTagsUpgradeFrom015(t *testing.T) {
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

	dbName := "verdict_upg016_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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

	through015 := []string{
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
		"013_api_tokens_audit_immutability.sql",
		"014_visibility_indexes.sql",
		"015_lookup_active_tokens.sql",
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, through015); err != nil {
		t.Fatalf("apply 001..015: %v", err)
	}

	tenantID := uuid.New()
	projectID := uuid.New()
	caseID := uuid.New()
	revID := uuid.New()
	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, slug, name, status)
		VALUES ($1, $2, 'upgrade-016-tenant', 'active')`,
		tenantID, "upg016-"+tenantID.String()[:8])
	mustExec(t, upgradeAdmin, `
		INSERT INTO projects (tenant_id, id, key, name)
		VALUES ($1, $2, 'TMS', 'Tags upgrade')`, tenantID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_cases (
			tenant_id, id, project_id, code, title, status, priority, tags, current_revision, created_by, updated_by
		) VALUES (
			$1, $2, $3, 'TC-TMS-1', 'Mixed tags', 'active', 'medium',
			ARRAY[' Auth ', 'smoke', 'AUTH', '']::text[], 1, 'operator:e2e', 'operator:e2e'
		)`, tenantID, caseID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_case_revisions (
			tenant_id, id, test_case_id, revision, snapshot, changed_by
		) VALUES (
			$1, $2, $3, 1,
			'{"tags":[" Auth ","smoke","AUTH"]}'::jsonb,
			'operator:e2e'
		)`, tenantID, revID, caseID)

	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"016_normalize_test_case_tags.sql"}); err != nil {
		t.Fatalf("apply 016: %v", err)
	}

	var tags []string
	if err := upgradeAdmin.QueryRow(ctx, `SELECT tags FROM test_cases WHERE id = $1`, caseID).Scan(&tags); err != nil {
		t.Fatalf("read tags: %v", err)
	}
	if len(tags) != 2 || tags[0] != "auth" || tags[1] != "smoke" {
		t.Fatalf("live tags after 016: %#v want [auth smoke]", tags)
	}

	var snap string
	if err := upgradeAdmin.QueryRow(ctx,
		`SELECT snapshot::text FROM test_case_revisions WHERE id = $1`, revID,
	).Scan(&snap); err != nil {
		t.Fatalf("read revision: %v", err)
	}
	if !strings.Contains(snap, `" Auth "`) || !strings.Contains(snap, `"AUTH"`) {
		t.Fatalf("revision snapshot rewritten: %s", snap)
	}

	var force, enabled bool
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relname = 'test_cases'
	`).Scan(&enabled, &force); err != nil {
		t.Fatalf("rls flags: %v", err)
	}
	if !enabled || !force {
		t.Fatalf("test_cases RLS: enabled=%v force=%v", enabled, force)
	}

	// Idempotent re-apply should no-op cleanly (already recorded) via full Migrate.
	if err := postgres.Migrate(ctx, migratorDSN); err != nil {
		t.Fatalf("Migrate idempotent: %v", err)
	}
}
