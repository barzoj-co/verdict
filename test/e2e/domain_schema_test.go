//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// Domain tables covered by T-01 isolation / append-only checks.
var (
	tenantOwnedTables = []string{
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
	mutableDomainTables = []string{
		"api_tokens",
		"projects",
		"test_suites",
		"test_cases",
		"issue_links",
		"test_runs",
		"test_results",     // UPDATE only for is_current/superseded_by flips (T-06)
		"unmapped_results", // UPDATE only for is_current/superseded_by flips (T-07)
		"tenants",
	}
	appendOnlyTables = []string{
		"audit_log",
		"test_case_revisions",
		"test_run_expected_cases",
		"ci_ingests",
	}
)

func TestUnsetTenantContextBlocksDomainAccess(t *testing.T) {
	// REQ-TEN-004 / TC-TMS-6: unset app.tenant_id -> 0 rows on SELECT and error on INSERT.
	declareAutomationKey(t, "e2e.tenant.store_enforced_isolation")
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	for _, table := range tenantOwnedTables {
		table := table
		t.Run("select_"+table, func(t *testing.T) {
			var n int
			if err := store.Pool().QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s`, table)).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("%s: expected 0 rows without tenant context, got %d", table, n)
			}
		})
	}

	t.Run("insert_projects_without_tenant", func(t *testing.T) {
		_, err := store.Pool().Exec(ctx, `
			INSERT INTO projects (tenant_id, id, key, name)
			VALUES ($1, $2, 'NOPE', 'nope')`, fixture.tenantA, uuid.New())
		if err == nil {
			t.Fatal("expected INSERT rejection without app.tenant_id")
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("expected 42501/RLS rejection, got: %v", err)
		}
	})
}

func TestCrossTenantIsolationAndCompositeFK(t *testing.T) {
	// REQ-TEN-002, REQ-TEN-003, REQ-TEN-004
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	t.Run("TC-TMS-3_isolation_cross_tenant_read_denied", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tenant.isolation_cross_tenant_read_denied")
		err := store.WithTenant(ctx, fixture.tenantA, func(ctx context.Context, tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects WHERE id = $1`, fixture.projectB).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Fatalf("tenant A saw tenant B project")
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM test_cases WHERE id = $1`, fixture.caseB).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Fatalf("tenant A saw tenant B case")
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM issue_links WHERE id = $1`, fixture.linkB).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Fatalf("tenant A saw tenant B issue link")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("TC-TMS-5_isolation_cross_tenant_write_denied", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tenant.isolation_cross_tenant_write_denied")
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO projects (tenant_id, id, key, name)
			VALUES ($1, $2, 'HACK', 'hack')`, fixture.tenantB, uuid.New())
		if err == nil {
			t.Fatal("expected RLS rejection for cross-tenant project insert")
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("expected 42501, got: %v", err)
		}
	})

	t.Run("composite_fk_rejects_cross_tenant_suite_ref", func(t *testing.T) {
		// Insert as tenant A a case that references tenant B's suite id — composite FK must fail.
		err := store.WithTenant(ctx, fixture.tenantA, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `
				INSERT INTO test_cases (tenant_id, id, project_id, suite_id, code, title)
				VALUES ($1, $2, $3, $4, 'TC-CROSS-1', 'cross')`,
				fixture.tenantA, uuid.New(), fixture.projectA, fixture.suiteB)
			return err
		})
		if err == nil {
			t.Fatal("expected composite FK rejection for cross-tenant suite reference")
		}
		if !isForeignKeyViolation(err) && !isInsufficientPrivilege(err) {
			t.Fatalf("expected FK (23503) or RLS rejection, got: %v", err)
		}
	})
}

func TestIdenticalKeysAcrossTenantsAreIsolated(t *testing.T) {
	// REQ-TEN-005 / TC-TMS-4: two tenants both own TMS / TS-TMS-1 / TC-TMS-1 / same automation_key / same issue link.
	declareAutomationKey(t, "e2e.tenant.isolation_search_and_coverage_same_identifiers")
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	err := store.WithTenant(ctx, fixture.tenantA, func(ctx context.Context, tx pgx.Tx) error {
		var key, code, auto, ext string
		if err := tx.QueryRow(ctx, `SELECT key FROM projects WHERE id = $1`, fixture.projectA).Scan(&key); err != nil {
			return err
		}
		if key != "TMS" {
			t.Fatalf("project key: %q", key)
		}
		if err := tx.QueryRow(ctx, `SELECT code FROM test_suites WHERE id = $1`, fixture.suiteA).Scan(&code); err != nil {
			return err
		}
		if code != "TS-TMS-1" {
			t.Fatalf("suite code: %q", code)
		}
		if err := tx.QueryRow(ctx, `SELECT code, automation_key FROM test_cases WHERE id = $1`, fixture.caseA).Scan(&code, &auto); err != nil {
			return err
		}
		if code != "TC-TMS-1" || auto != "e2e.tenant.identical_keys" {
			t.Fatalf("case: code=%q auto=%q", code, auto)
		}
		if err := tx.QueryRow(ctx, `SELECT external_key FROM issue_links WHERE id = $1`, fixture.linkA).Scan(&ext); err != nil {
			return err
		}
		if ext != "TMS-1" {
			t.Fatalf("issue link: %q", ext)
		}
		var foreign int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects WHERE tenant_id = $1`, fixture.tenantB).Scan(&foreign); err != nil {
			return err
		}
		if foreign != 0 {
			t.Fatalf("tenant A leaked tenant B projects: %d", foreign)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = store.WithTenant(ctx, fixture.tenantB, func(ctx context.Context, tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects WHERE key = 'TMS'`).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("tenant B should see exactly one TMS project, got %d", n)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM test_cases WHERE code = 'TC-TMS-1'`).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			t.Fatalf("tenant B should see exactly one TC-TMS-1, got %d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestVerdictAppDeleteRejectedOnEveryTable(t *testing.T) {
	// REQ-STOR-001, REQ-STOR-003 / TC-TMS-69
	declareAutomationKey(t, "e2e.storage.app_role_cannot_delete_or_update_audit")
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	denyDML := func(name, sql string, args ...any) {
		t.Helper()
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected privilege rejection", name)
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("%s: expected 42501, got: %v", name, err)
		}
	}

	denyDML("tenants", `DELETE FROM tenants WHERE id = $1`, fixture.tenantA)
	denyDML("api_tokens", `DELETE FROM api_tokens WHERE tenant_id = $1`, fixture.tenantA)
	denyDML("projects", `DELETE FROM projects WHERE id = $1`, fixture.projectA)
	denyDML("test_suites", `DELETE FROM test_suites WHERE id = $1`, fixture.suiteA)
	denyDML("test_cases", `DELETE FROM test_cases WHERE id = $1`, fixture.caseA)
	denyDML("test_case_revisions", `DELETE FROM test_case_revisions WHERE id = $1`, fixture.revisionA)
	denyDML("issue_links", `DELETE FROM issue_links WHERE id = $1`, fixture.linkA)
	denyDML("test_runs", `DELETE FROM test_runs WHERE id = $1`, fixture.runA)
	denyDML("test_run_expected_cases", `DELETE FROM test_run_expected_cases WHERE run_id = $1`, fixture.runA)
	denyDML("ci_ingests", `DELETE FROM ci_ingests WHERE id = $1`, fixture.ingestA)
	denyDML("test_results", `DELETE FROM test_results WHERE id = $1`, fixture.resultA)
	denyDML("unmapped_results", `DELETE FROM unmapped_results WHERE id = $1`, fixture.unmappedA)
	denyDML("audit_log", `DELETE FROM audit_log WHERE tenant_id = $1`, fixture.tenantA)

	for _, table := range append(append([]string{}, tenantOwnedTables...), "tenants") {
		denyDML("truncate_"+table, fmt.Sprintf(`TRUNCATE %s`, table))
	}
}

func TestVerdictAppUpdateRejectedOnAppendOnly(t *testing.T) {
	// REQ-STOR-002, REQ-STOR-003 / TC-TMS-68
	declareAutomationKey(t, "e2e.storage.audit_and_revisions_append_only")
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	denyUpdate := func(name, sql string, args ...any) {
		t.Helper()
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected UPDATE rejection", name)
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("%s: expected 42501, got: %v", name, err)
		}
	}

	denyUpdate("audit_log", `UPDATE audit_log SET action = 'tampered' WHERE tenant_id = $1`, fixture.tenantA)
	denyUpdate("test_case_revisions", `UPDATE test_case_revisions SET change_reason = 'tampered' WHERE id = $1`, fixture.revisionA)
	denyUpdate("test_run_expected_cases", `UPDATE test_run_expected_cases SET test_case_code = 'X' WHERE run_id = $1`, fixture.runA)
	denyUpdate("ci_ingests", `UPDATE ci_ingests SET matched_count = 99 WHERE id = $1`, fixture.ingestA)
	denyUpdate("test_results_status", `UPDATE test_results SET status = 'passed' WHERE id = $1`, fixture.resultA)
	denyUpdate("unmapped_results_status", `UPDATE unmapped_results SET status = 'passed' WHERE id = $1`, fixture.unmappedA)

	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE test_results SET is_current = false WHERE id = $1`, fixture.resultA); err != nil {
		t.Fatalf("is_current flip should be allowed: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE unmapped_results SET is_current = false WHERE id = $1`, fixture.unmappedA); err != nil {
		t.Fatalf("unmapped is_current flip should be allowed: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	for _, table := range appendOnlyTables {
		_ = table // enumerated above; keep list for documentation parity with mutableDomainTables
	}
	_ = mutableDomainTables
}

func TestImmutabilityTriggersBlockPrivilegedMutation(t *testing.T) {
	// Migration 013: triggers reject UPDATE/DELETE even for roles that bypass grants.
	declareAutomationKey(t, "e2e.storage.immutability_triggers_audit_revisions_tokens")
	cfg := testConfig(t)
	ctx := context.Background()
	admin, store := openAdminAndStore(t, cfg)
	defer admin.Close()
	defer store.Close()

	fixture := seedTwinCatalog(t, admin)

	deny := func(name, sql string, args ...any) {
		t.Helper()
		_, err := admin.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected trigger rejection", name)
		}
		if !isInsufficientPrivilege(err) && !isCheckViolation(err) {
			t.Fatalf("%s: expected immutability denial, got: %v", name, err)
		}
	}

	deny("audit_log update", `UPDATE audit_log SET action = 'tampered' WHERE tenant_id = $1`, fixture.tenantA)
	deny("audit_log delete", `DELETE FROM audit_log WHERE tenant_id = $1`, fixture.tenantA)
	deny("revision update", `UPDATE test_case_revisions SET change_reason = 'tampered' WHERE id = $1`, fixture.revisionA)
	deny("revision delete", `DELETE FROM test_case_revisions WHERE id = $1`, fixture.revisionA)
	deny("api_tokens token_hash", `UPDATE api_tokens SET token_hash = 'tampered' WHERE id = $1`, fixture.tokenA)
	deny("api_tokens scopes", `UPDATE api_tokens SET scopes = ARRAY['admin'] WHERE id = $1`, fixture.tokenA)
	deny("api_tokens project_ids", `UPDATE api_tokens SET project_ids = ARRAY[$1]::uuid[] WHERE id = $2`, uuid.New(), fixture.tokenA)
	deny("api_tokens delete", `DELETE FROM api_tokens WHERE id = $1`, fixture.tokenA)

	denyAsApp := func(name, sql string, args ...any) {
		t.Helper()
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
		if !isInsufficientPrivilege(err) && !isCheckViolation(err) {
			t.Fatalf("%s: expected immutability denial, got: %v", name, err)
		}
	}

	// revoked_by without revoked_at fails for both runtime and privileged roles.
	deny("api_tokens revoked_by without revoked_at",
		`UPDATE api_tokens SET revoked_by = 'sneaky' WHERE id = $1`, fixture.tokenA)
	denyAsApp("app revoked_by without revoked_at",
		`UPDATE api_tokens SET revoked_by = 'sneaky' WHERE id = $1`, fixture.tokenA)

	// Allowed: advance last_used_at, then reject clear/backdate.
	touchedAt := time.Now().UTC().Truncate(time.Microsecond)
	mustExec(t, admin, `UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`, fixture.tokenA, touchedAt)
	deny("api_tokens clear last_used_at",
		`UPDATE api_tokens SET last_used_at = NULL WHERE id = $1`, fixture.tokenA)
	deny("api_tokens backdate last_used_at",
		`UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`, fixture.tokenA, touchedAt.Add(-time.Hour))
	denyAsApp("app clear last_used_at",
		`UPDATE api_tokens SET last_used_at = NULL WHERE id = $1`, fixture.tokenA)
	denyAsApp("app backdate last_used_at",
		`UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`, fixture.tokenA, touchedAt.Add(-time.Hour))

	// Soft-revoke then reject un-revoke and revoked_by overwrite via trigger.
	mustExec(t, admin, `UPDATE api_tokens SET revoked_at = now(), revoked_by = 'e2e' WHERE id = $1`, fixture.tokenA)
	deny("api_tokens unrevoke", `UPDATE api_tokens SET revoked_at = NULL WHERE id = $1`, fixture.tokenA)
	deny("api_tokens overwrite revoked_by",
		`UPDATE api_tokens SET revoked_by = 'other' WHERE id = $1`, fixture.tokenA)
	denyAsApp("app overwrite revoked_by",
		`UPDATE api_tokens SET revoked_by = 'other' WHERE id = $1`, fixture.tokenA)

	// Allowed mutable columns still work for the runtime role (advance last_used_at).
	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, fixture.tenantA.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`,
		fixture.tokenA, touchedAt.Add(time.Second)); err != nil {
		t.Fatalf("advancing last_used_at should be allowed: %v", err)
	}
}

func TestVerdictAppCannotGrantPrivileges(t *testing.T) {
	// REQ-STOR-003: runtime role cannot escalate; GRANT is a no-op warning without GRANT OPTION.
	cfg := testConfig(t)
	ctx := context.Background()
	_, store := openAdminAndStore(t, cfg)
	defer store.Close()

	assertNoDelete := func() {
		t.Helper()
		var canDelete bool
		if err := store.Pool().QueryRow(ctx,
			`SELECT has_table_privilege(current_user, 'projects', 'DELETE')`).Scan(&canDelete); err != nil {
			t.Fatal(err)
		}
		if canDelete {
			t.Fatal("verdict_app must not hold DELETE on projects")
		}
	}

	assertNoDelete()
	// PostgreSQL returns success with WARNING "no privileges were granted" when the
	// caller lacks GRANT OPTION — assert the privilege set is unchanged afterward.
	if _, err := store.Pool().Exec(ctx, `GRANT DELETE ON TABLE projects TO verdict_app`); err != nil {
		// Some deployments reject GRANT outright (42501); both outcomes are acceptable.
		if !isInsufficientPrivilege(err) {
			t.Fatalf("unexpected GRANT error: %v", err)
		}
	}
	assertNoDelete()

	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	_, err = tx.Exec(ctx, `DELETE FROM projects`)
	if err == nil {
		t.Fatal("expected DELETE still rejected after self-GRANT attempt")
	}
	if !isInsufficientPrivilege(err) {
		t.Fatalf("expected 42501, got: %v", err)
	}
}

func TestSingleAndMultiTenantModes(t *testing.T) {
	// REQ-TEN-005 / TC-TMS-7
	cfg := testConfig(t)
	ctx := context.Background()

	t.Run("TC-TMS-7_deploy_single_and_multi_mode", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tenant.deploy_single_and_multi_mode")
		multi := cfg
		multi.Mode = postgres.ModeMulti
		store, err := postgres.Open(ctx, multi)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if store.DefaultTenant != uuid.Nil {
			t.Fatalf("multi mode must not set DefaultTenant, got %s", store.DefaultTenant)
		}

		slug := "default-" + uuid.NewString()[:8]
		single := cfg
		single.Mode = postgres.ModeSingle
		single.DefaultTenantSlug = slug
		storeSingle, err := postgres.Open(ctx, single)
		if err != nil {
			t.Fatal(err)
		}
		defer storeSingle.Close()

		want := postgres.DefaultTenantID(slug)
		if storeSingle.DefaultTenant != want {
			t.Fatalf("DefaultTenant: got %s want %s", storeSingle.DefaultTenant, want)
		}

		err = storeSingle.WithTenant(ctx, storeSingle.DefaultTenant, func(ctx context.Context, tx pgx.Tx) error {
			var got string
			if err := tx.QueryRow(ctx, `SELECT slug FROM tenants WHERE id = $1`, storeSingle.DefaultTenant).Scan(&got); err != nil {
				return err
			}
			if got != slug {
				t.Fatalf("slug: got %q want %q", got, slug)
			}
			_, err := tx.Exec(ctx, `UPDATE tenants SET name = 'kept-name', status = 'suspended' WHERE id = $1`, storeSingle.DefaultTenant)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}

		// Re-open is idempotent and must not reset tenant state.
		store2, err := postgres.Open(ctx, single)
		if err != nil {
			t.Fatal(err)
		}
		defer store2.Close()
		if store2.DefaultTenant != want {
			t.Fatalf("re-open DefaultTenant mismatch")
		}
		err = store2.WithTenant(ctx, store2.DefaultTenant, func(ctx context.Context, tx pgx.Tx) error {
			var name, status string
			if err := tx.QueryRow(ctx, `SELECT name, status FROM tenants WHERE id = $1`, store2.DefaultTenant).Scan(&name, &status); err != nil {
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
	})

	t.Run("single_mode_requires_slug", func(t *testing.T) {
		bad := cfg
		bad.Mode = postgres.ModeSingle
		bad.DefaultTenantSlug = ""
		if _, err := postgres.Open(ctx, bad); err == nil {
			t.Fatal("expected error when single mode lacks slug")
		}
	})
}

type twinCatalog struct {
	tenantA, tenantB   uuid.UUID
	projectA, projectB uuid.UUID
	suiteA, suiteB     uuid.UUID
	caseA, caseB       uuid.UUID
	revisionA          uuid.UUID
	linkA, linkB       uuid.UUID
	runA               uuid.UUID
	ingestA            uuid.UUID
	resultA            uuid.UUID
	unmappedA          uuid.UUID
	tokenA             uuid.UUID
}

func seedTwinCatalog(t *testing.T, admin *pgxpool.Pool) twinCatalog {
	t.Helper()
	f := twinCatalog{
		tenantA:   uuid.New(),
		tenantB:   uuid.New(),
		projectA:  uuid.New(),
		projectB:  uuid.New(),
		suiteA:    uuid.New(),
		suiteB:    uuid.New(),
		caseA:     uuid.New(),
		caseB:     uuid.New(),
		revisionA: uuid.New(),
		linkA:     uuid.New(),
		linkB:     uuid.New(),
		runA:      uuid.New(),
		ingestA:   uuid.New(),
		resultA:   uuid.New(),
		unmappedA: uuid.New(),
		tokenA:    uuid.New(),
	}

	mustExec(t, admin, `INSERT INTO tenants (id, slug, name) VALUES ($1, $2, 'A'), ($3, $4, 'B')`,
		f.tenantA, "a-"+f.tenantA.String()[:8], f.tenantB, "b-"+f.tenantB.String()[:8])

	for _, tenant := range []struct {
		id, project, suite, caseID, link uuid.UUID
	}{
		{f.tenantA, f.projectA, f.suiteA, f.caseA, f.linkA},
		{f.tenantB, f.projectB, f.suiteB, f.caseB, f.linkB},
	} {
		mustExec(t, admin, `
			INSERT INTO projects (tenant_id, id, key, name)
			VALUES ($1, $2, 'TMS', 'Test Management System')`, tenant.id, tenant.project)
		mustExec(t, admin, `
			INSERT INTO test_suites (tenant_id, id, project_id, code, name)
			VALUES ($1, $2, $3, 'TS-TMS-1', 'Core')`, tenant.id, tenant.suite, tenant.project)
		mustExec(t, admin, `
			INSERT INTO test_cases (
				tenant_id, id, project_id, suite_id, code, title, automation_key
			) VALUES ($1, $2, $3, $4, 'TC-TMS-1', 'Isolation', 'e2e.tenant.identical_keys')`,
			tenant.id, tenant.caseID, tenant.project, tenant.suite)
		mustExec(t, admin, `
			INSERT INTO issue_links (tenant_id, id, test_case_id, provider, external_key)
			VALUES ($1, $2, $3, 'github', 'TMS-1')`, tenant.id, tenant.link, tenant.caseID)
	}

	mustExec(t, admin, `
		INSERT INTO api_tokens (tenant_id, id, name, token_hash, scopes)
		VALUES ($1, $2, 'e2e', $3, ARRAY['catalog:read'])`,
		f.tenantA, f.tokenA, "hash-"+f.tokenA.String())
	mustExec(t, admin, `
		INSERT INTO test_case_revisions (tenant_id, id, test_case_id, revision, snapshot, changed_by)
		VALUES ($1, $2, $3, 1, '{"title":"Isolation"}'::jsonb, 'operator')`,
		f.tenantA, f.revisionA, f.caseA)
	mustExec(t, admin, `
		INSERT INTO test_runs (tenant_id, id, project_id, suite_id, name, source)
		VALUES ($1, $2, $3, $4, 'run-1', 'manual')`,
		f.tenantA, f.runA, f.projectA, f.suiteA)
	mustExec(t, admin, `
		INSERT INTO test_run_expected_cases (
			tenant_id, run_id, test_case_id, test_case_code, test_case_revision, automation_key
		) VALUES ($1, $2, $3, 'TC-TMS-1', 1, 'e2e.tenant.identical_keys')`,
		f.tenantA, f.runA, f.caseA)
	mustExec(t, admin, `
		INSERT INTO ci_ingests (tenant_id, id, run_id, format, payload_sha256, created_by)
		VALUES ($1, $2, $3, 'junit', repeat('a', 64), 'ci')`,
		f.tenantA, f.ingestA, f.runA)
	mustExec(t, admin, `
		INSERT INTO test_results (tenant_id, id, run_id, test_case_id, ingest_id, status, actor)
		VALUES ($1, $2, $3, $4, $5, 'failed', 'ci')`,
		f.tenantA, f.resultA, f.runA, f.caseA, f.ingestA)
	mustExec(t, admin, `
		INSERT INTO unmapped_results (
			tenant_id, id, run_id, ingest_id, automation_key, raw_identifier, raw_name, status
		) VALUES ($1, $2, $3, $4, 'UnknownTest', 'UnknownTest', 'UnknownTest', 'failed')`,
		f.tenantA, f.unmappedA, f.runA, f.ingestA)
	mustExec(t, admin, `
		INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
		VALUES ($1, 'operator:e2e', 'seed', 'project', $2)`,
		f.tenantA, f.projectA.String())

	return f
}

func openAdminAndStore(t *testing.T, cfg postgres.Config) (*pgxpool.Pool, *postgres.Store) {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		admin.Close()
		t.Fatalf("open store: %v", err)
	}
	return admin, store
}
