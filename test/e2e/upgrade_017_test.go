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

// TestIssueLinksLinkTypeUpgradeFrom016 applies 001..016, seeds an untyped
// issue_links row, then applies 017 and verifies backfill to requirement,
// unique index includes link_type, and FORCE RLS is restored.
func TestIssueLinksLinkTypeUpgradeFrom016(t *testing.T) {
	declareAutomationKey(t, "e2e.issue.typed_link_upgrade_backfill")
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

	dbName := "verdict_upg017_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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

	through016 := []string{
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
		"016_normalize_test_case_tags.sql",
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, through016); err != nil {
		t.Fatalf("apply 001..016: %v", err)
	}

	tenantID := uuid.New()
	projectID := uuid.New()
	caseID := uuid.New()
	linkID := uuid.New()
	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, slug, name, status)
		VALUES ($1, $2, 'upgrade-017-tenant', 'active')`,
		tenantID, "upg017-"+tenantID.String()[:8])
	mustExec(t, upgradeAdmin, `
		INSERT INTO projects (tenant_id, id, key, name)
		VALUES ($1, $2, 'TMS', 'Links upgrade')`, tenantID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_cases (
			tenant_id, id, project_id, code, title, status, priority, tags, current_revision, created_by, updated_by
		) VALUES (
			$1, $2, $3, 'TC-TMS-1', 'Linked case', 'active', 'medium',
			'{}'::text[], 1, 'operator:e2e', 'operator:e2e'
		)`, tenantID, caseID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO issue_links (
			tenant_id, id, test_case_id, provider, external_key, ac_id, verification_status, created_by
		) VALUES (
			$1, $2, $3, 'jira', 'LEGACY-1', 'AC1', 'unverified', 'operator:e2e'
		)`, tenantID, linkID, caseID)

	var hasCol bool
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = 'issue_links' AND column_name = 'link_type'
		)`).Scan(&hasCol); err != nil {
		t.Fatalf("check column pre-017: %v", err)
	}
	if hasCol {
		t.Fatal("link_type must not exist before 017")
	}

	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"017_issue_links_link_type.sql"}); err != nil {
		t.Fatalf("apply 017: %v", err)
	}

	var linkType string
	if err := upgradeAdmin.QueryRow(ctx,
		`SELECT link_type FROM issue_links WHERE id = $1`, linkID,
	).Scan(&linkType); err != nil {
		t.Fatalf("read link_type: %v", err)
	}
	if linkType != "requirement" {
		t.Fatalf("backfill link_type=%q want requirement", linkType)
	}

	// Same key with bug role must be allowed after uniqueness includes link_type.
	mustExec(t, upgradeAdmin, `
		INSERT INTO issue_links (
			tenant_id, id, test_case_id, provider, external_key, link_type, ac_id, verification_status, created_by
		) VALUES (
			$1, $2, $3, 'jira', 'LEGACY-1', 'bug', 'AC1', 'unverified', 'operator:e2e'
		)`, tenantID, uuid.New(), caseID)

	var force, enabled bool
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relname = 'issue_links'
	`).Scan(&enabled, &force); err != nil {
		t.Fatalf("rls flags: %v", err)
	}
	if !enabled || !force {
		t.Fatalf("issue_links RLS: enabled=%v force=%v", enabled, force)
	}

	if err := postgres.Migrate(ctx, migratorDSN); err != nil {
		t.Fatalf("Migrate idempotent: %v", err)
	}
}
