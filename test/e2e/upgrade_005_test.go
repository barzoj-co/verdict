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

// TestAuthAuditUpgradeFromT01 applies 001..004, seeds T-01 rows, applies 005,
// and verifies row preservation plus SECURITY DEFINER ACLs (PUBLIC revoked,
// verdict_app granted).
func TestAuthAuditUpgradeFromT01(t *testing.T) {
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

	dbName := "verdict_upg5_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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
	// Helper CREATE is required for ALTER FUNCTION ... OWNER TO during 005.
	if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles on upgrade DB: %v", err)
	}

	through004 := []string{
		"001_bootstrap.sql",
		"002_migrator_no_truncate.sql",
		"003_migrator_schema_owner.sql",
		"004_domain_schema.sql",
	}
	if err := postgres.MigrateNamed(ctx, migratorDSN, through004); err != nil {
		t.Fatalf("apply 001..004: %v", err)
	}

	tenantID := uuid.New()
	tokenID := uuid.New()
	tokenHash := strings.Repeat("ab", 32) // 64 hex chars
	mustExec(t, upgradeAdmin, `
		INSERT INTO tenants (id, slug, name, status)
		VALUES ($1, $2, 'legacy-auth-tenant', 'active')`,
		tenantID, "legacy-auth-"+tenantID.String()[:8])
	mustExec(t, upgradeAdmin, `
		INSERT INTO api_tokens (
			tenant_id, id, name, prefix, token_hash, scopes, created_by
		) VALUES (
			$1, $2, 'legacy-token', 'vrd_', $3, ARRAY['admin']::TEXT[], 'operator:e2e'
		)`, tenantID, tokenID, tokenHash)
	mustExec(t, upgradeAdmin, `
		INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
		VALUES ($1, 'operator:e2e', 'token.create', 'api_token', $2)`,
		tenantID, tokenID.String())

	var tenantCount, tokenCount, auditCount int
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenantCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&tokenCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if tenantCount != 1 || tokenCount != 1 || auditCount != 1 {
		t.Fatalf("pre-005 seed: tenants=%d api_tokens=%d audit_log=%d",
			tenantCount, tokenCount, auditCount)
	}

	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"005_auth_audit.sql"}); err != nil {
		t.Fatalf("apply 005 as verdict_migrator: %v", err)
	}
	// 006 replaces operator_create_tenant while SET ROLE verdict_operator (needs CREATE).
	if err := postgres.MigrateNamed(ctx, migratorDSN, []string{"006_auth_audit_lock.sql"}); err != nil {
		t.Fatalf("apply 006 as verdict_migrator: %v", err)
	}

	var actorType string
	var projectIDs []uuid.UUID
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT actor_type, project_ids FROM api_tokens WHERE id = $1`, tokenID).
		Scan(&actorType, &projectIDs); err != nil {
		t.Fatalf("api_tokens after 005: %v", err)
	}
	if actorType != "human" {
		t.Fatalf("api_tokens.actor_type backfill: got %q want human", actorType)
	}
	if projectIDs != nil {
		t.Fatalf("api_tokens.project_ids: got %#v want NULL", projectIDs)
	}

	var auditActorType string
	if err := upgradeAdmin.QueryRow(ctx, `
		SELECT actor_type FROM audit_log WHERE tenant_id = $1`, tenantID).
		Scan(&auditActorType); err != nil {
		t.Fatalf("audit_log after 005: %v", err)
	}
	if auditActorType != "operator" {
		t.Fatalf("audit_log.actor_type backfill: got %q want operator", auditActorType)
	}

	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&tenantCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&tokenCount); err != nil {
		t.Fatal(err)
	}
	if err := upgradeAdmin.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if tenantCount != 1 || tokenCount != 1 || auditCount != 1 {
		t.Fatalf("row preservation after 005: tenants=%d api_tokens=%d audit_log=%d",
			tenantCount, tokenCount, auditCount)
	}

	assertSecurityDefinerACLs(t, upgradeAdmin)

	// After 006 only, later helper DDL (015) is still pending, so CREATE must remain.
	if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles after 006: %v", err)
	}
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var hasCreate bool
		if err := upgradeAdmin.QueryRow(ctx, `
			SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); err != nil {
			t.Fatalf("post-006 CREATE %s: %v", role, err)
		}
		if !hasCreate {
			t.Fatalf("%s lost CREATE on schema public while helper DDL migrations remain pending", role)
		}
	}

	// Finish remaining migrations, then post-migrate hardening must revoke CREATE.
	if err := postgres.Migrate(ctx, migratorDSN); err != nil {
		t.Fatalf("migrate remaining after 006: %v", err)
	}
	if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles after latest: %v", err)
	}
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var hasCreate bool
		if err := upgradeAdmin.QueryRow(ctx, `
			SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); err != nil {
			t.Fatalf("post-latest CREATE %s: %v", role, err)
		}
		if hasCreate {
			t.Fatalf("%s retained CREATE on schema public after EnsureHelperRoles at latest", role)
		}
	}

	// A second boot must not restore CREATE.
	if err := postgres.EnsureHelperRoles(ctx, adminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles second pass: %v", err)
	}
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var hasCreate bool
		if err := upgradeAdmin.QueryRow(ctx, `
			SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); err != nil {
			t.Fatalf("second-pass CREATE %s: %v", role, err)
		}
		if hasCreate {
			t.Fatalf("%s regained CREATE on schema public after second EnsureHelperRoles", role)
		}
	}
}
