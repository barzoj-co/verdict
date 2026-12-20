//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// TestDomainSchemaBackfillFromT00 applies only 001..003 (T-00 shape), inserts
// existing tenants/audit_log rows under FORCE RLS, then runs 004 as
// verdict_migrator and verifies NOT NULL backfills preserve those rows.
func TestDomainSchemaBackfillFromT00(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	// Ensure cluster roles and that the shared DB can still boot.
	if err := postgres.EnsureRoles(ctx, cfg); err != nil {
		t.Fatalf("EnsureRoles: %v", err)
	}

	dbName := "verdict_upg_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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

	t00 := []string{
		"001_bootstrap.sql",
		"002_migrator_no_truncate.sql",
		"003_migrator_schema_owner.sql",
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, t00); err != nil {
		t.Fatalf("apply T-00 migrations: %v", err)
	}

	tenantID := uuid.New()
	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, name)
		VALUES ($1, 'legacy-tenant')`, tenantID)
	mustExec(t, upgradeAdmin, `
		INSERT INTO audit_log (tenant_id, actor_type, actor_id, action, entity_type, entity_id)
		VALUES ($1, 'operator', 'e2e', 'create', 'tenant', $2)`, tenantID, tenantID.String())

	var tenantCount, auditCount int
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenantCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if tenantCount != 1 || auditCount != 1 {
		t.Fatalf("pre-004 seed: tenants=%d audit_log=%d", tenantCount, auditCount)
	}

	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"004_domain_schema.sql"}); err != nil {
		t.Fatalf("apply 004 as verdict_migrator: %v", err)
	}

	var slug, status string
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT slug, status FROM tenants WHERE id = $1`, tenantID).Scan(&slug, &status); err != nil {
		t.Fatalf("tenants after 004: %v", err)
	}
	if slug == "" {
		t.Fatal("expected non-empty slug backfill on existing tenant")
	}
	if status != "active" {
		t.Fatalf("status: got %q want active", status)
	}

	var actor string
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT actor FROM audit_log WHERE tenant_id = $1`, tenantID).Scan(&actor); err != nil {
		t.Fatalf("audit_log after 004: %v", err)
	}
	if actor != "operator:e2e" {
		t.Fatalf("actor backfill: got %q want operator:e2e", actor)
	}

	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenantCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if tenantCount != 1 || auditCount != 1 {
		t.Fatalf("row preservation after 004: tenants=%d audit_log=%d", tenantCount, auditCount)
	}

	rlsTables := append([]string{"tenants"}, tenantOwnedTables...)
	for _, table := range rlsTables {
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

	var migratorBypass bool
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT rolbypassrls FROM pg_roles WHERE rolname = 'verdict_migrator'`).Scan(&migratorBypass); err != nil {
		t.Fatal(err)
	}
	if migratorBypass {
		t.Fatal("verdict_migrator must not have BYPASSRLS; 004 backfills by temporarily disabling RLS")
	}
}

func rewriteDatabase(t *testing.T, dsn, dbName string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	u.Path = "/" + dbName
	return u.String()
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
