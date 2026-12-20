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

// TestRunsResultsBackfillFromT01 applies 001..010, seeds legacy runs/results
// under FORCE RLS, then applies 011 as verdict_migrator and verifies backfill,
// duplicate collapse, and restored FORCE RLS.
func TestRunsResultsBackfillFromT01(t *testing.T) {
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

	dbName := "verdict_upg011_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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

	through010 := []string{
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
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, through010); err != nil {
		t.Fatalf("apply 001..010: %v", err)
	}

	tenantID := uuid.New()
	projectID := uuid.New()
	suiteID := uuid.New()
	caseID := uuid.New()
	openRunID := uuid.New()
	cancelledRunID := uuid.New()
	olderResultID := uuid.New()
	newerResultID := uuid.New()

	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, slug, name, status)
		VALUES ($1, $2, 'legacy-runs-tenant', 'active')`,
		tenantID, "legacy-runs-"+tenantID.String()[:8])
	mustExec(t, upgradeAdmin, `
		INSERT INTO projects (tenant_id, id, key, name)
		VALUES ($1, $2, 'TMS', 'Legacy')`, tenantID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_suites (tenant_id, id, project_id, code, name)
		VALUES ($1, $2, $3, 'TS-TMS-1', 'Root')`, tenantID, suiteID, projectID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_cases (tenant_id, id, project_id, suite_id, code, title, status)
		VALUES ($1, $2, $3, $4, 'TC-TMS-1', 'Legacy case', 'active')`,
		tenantID, caseID, projectID, suiteID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_runs (tenant_id, id, project_id, suite_id, name, source, status)
		VALUES ($1, $2, $3, $4, 'open-run', 'mixed', 'open')`,
		tenantID, openRunID, projectID, suiteID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_runs (tenant_id, id, project_id, suite_id, name, source, status, completed_at)
		VALUES ($1, $2, $3, $4, 'cancelled-run', 'manual', 'cancelled', now())`,
		tenantID, cancelledRunID, projectID, suiteID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_results (tenant_id, id, run_id, test_case_id, status, message, stack_trace, actor, created_at)
		VALUES ($1, $2, $3, $4, 'failed', 'old note', 'old stack', 'ci', $5)`,
		tenantID, olderResultID, openRunID, caseID, time.Now().Add(-time.Minute))
	mustExec(t, upgradeAdmin, `
		INSERT INTO test_results (tenant_id, id, run_id, test_case_id, status, message, actor, created_at)
		VALUES ($1, $2, $3, $4, 'passed', 'new note', 'ci', $5)`,
		tenantID, newerResultID, openRunID, caseID, time.Now())

	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"011_test_runs_results.sql"}); err != nil {
		t.Fatalf("apply 011 as verdict_migrator: %v", err)
	}

	var status, source string
	var startedAt time.Time
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT status, source, started_at FROM test_runs WHERE id = $1`, openRunID,
	).Scan(&status, &source, &startedAt); err != nil {
		t.Fatalf("open run after 011: %v", err)
	}
	if status != "running" || source != "ci" || startedAt.IsZero() {
		t.Fatalf("open run rewrite: status=%s source=%s started_at=%v", status, source, startedAt)
	}

	var cancelledStatus string
	var finishedAt *time.Time
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT status, finished_at FROM test_runs WHERE id = $1`, cancelledRunID,
	).Scan(&cancelledStatus, &finishedAt); err != nil {
		t.Fatalf("cancelled run after 011: %v", err)
	}
	if cancelledStatus != "finished" || finishedAt == nil {
		t.Fatalf("cancelled rewrite: status=%s finished_at=%v", cancelledStatus, finishedAt)
	}

	var notes *string
	if err := upgradeAdmin.QueryRow(ctx, `SELECT notes FROM test_results WHERE id = $1`, olderResultID).Scan(&notes); err != nil {
		t.Fatalf("notes backfill: %v", err)
	}
	if notes == nil || *notes != "old note" {
		t.Fatalf("notes backfill: %v", notes)
	}

	var olderCurrent, newerCurrent bool
	var supersededBy *uuid.UUID
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT is_current, superseded_by FROM test_results WHERE id = $1`, olderResultID,
	).Scan(&olderCurrent, &supersededBy); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT is_current FROM test_results WHERE id = $1`, newerResultID,
	).Scan(&newerCurrent); err != nil {
		t.Fatal(err)
	}
	if olderCurrent || supersededBy == nil || *supersededBy != newerResultID || !newerCurrent {
		t.Fatalf("duplicate collapse: olderCurrent=%v superseded=%v newerCurrent=%v",
			olderCurrent, supersededBy, newerCurrent)
	}

	for _, table := range []string{"test_runs", "test_results"} {
		var rowSecurity, forceRowSecurity bool
		if err := upgradeAdmin.QueryRow(ctx, `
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
