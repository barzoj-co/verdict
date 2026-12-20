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

// SECURITY DEFINER functions introduced by migrations/005_auth_audit.sql.
var authAuditSecurityDefinerFns = []string{
	"lookup_api_token_by_hash(text)",
	"operator_create_tenant(text, text, text, text)",
	"operator_list_tenants(boolean)",
	"operator_get_tenant(uuid)",
}

func TestSecurityDefinerFunctionACLs(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	assertSecurityDefinerACLs(t, admin)

	// Re-running helper bootstrap must not restore CREATE on public.
	if err := postgres.EnsureHelperRoles(ctx, cfg.AdminDSN); err != nil {
		t.Fatalf("EnsureHelperRoles: %v", err)
	}
	for _, role := range []string{"verdict_auth", "verdict_operator"} {
		var hasCreate bool
		if err := admin.QueryRow(ctx, `
			SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&hasCreate); err != nil {
			t.Fatalf("has_schema_privilege CREATE %s: %v", role, err)
		}
		if hasCreate {
			t.Fatalf("%s retained CREATE on schema public after EnsureHelperRoles", role)
		}
	}

	probeRole := "verdict_e2e_acl_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	dropProbe := func(pool *pgxpool.Pool) {
		_, _ = pool.Exec(context.Background(), `RESET ROLE`)
		_, _ = pool.Exec(context.Background(), fmt.Sprintf(
			`REVOKE ALL ON SCHEMA public FROM %s`, quoteIdent(probeRole)))
		_, _ = pool.Exec(context.Background(), fmt.Sprintf(`DROP ROLE IF EXISTS %s`, quoteIdent(probeRole)))
	}
	dropProbe(admin)
	mustExec(t, admin, fmt.Sprintf(
		`CREATE ROLE %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`,
		quoteIdent(probeRole),
	))
	t.Cleanup(func() {
		cleanup, err := pgxpool.New(context.Background(), cfg.AdminDSN)
		if err != nil {
			return
		}
		defer cleanup.Close()
		dropProbe(cleanup)
	})
	mustExec(t, admin, fmt.Sprintf(`GRANT USAGE ON SCHEMA public TO %s`, quoteIdent(probeRole)))

	mustExec(t, admin, fmt.Sprintf(`SET ROLE %s`, quoteIdent(probeRole)))
	defer func() { _, _ = admin.Exec(context.Background(), `RESET ROLE`) }()
	denyCalls := []struct {
		name string
		sql  string
		args []any
	}{
		{"operator_list_tenants", `SELECT * FROM operator_list_tenants(false)`, nil},
		{"operator_create_tenant", `SELECT * FROM operator_create_tenant($1, $2, $3, $4)`, []any{
			"acl-deny-slug", "acl-deny", "deadbeef", "acl-token",
		}},
		{"lookup_api_token_by_hash", `SELECT * FROM lookup_api_token_by_hash($1)`, []any{"deadbeef"}},
	}
	for _, call := range denyCalls {
		_, err := admin.Exec(ctx, call.sql, call.args...)
		if err == nil {
			t.Fatalf("%s: expected permission denied for unprivileged role", call.name)
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("%s: expected 42501, got: %v", call.name, err)
		}
	}
}

func assertSecurityDefinerACLs(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	for _, sig := range authAuditSecurityDefinerFns {
		var publicExec, appExec bool
		if err := pool.QueryRow(ctx, `
			SELECT
				has_function_privilege('public', $1::regprocedure, 'EXECUTE'),
				has_function_privilege('verdict_app', $1::regprocedure, 'EXECUTE')`,
			sig,
		).Scan(&publicExec, &appExec); err != nil {
			t.Fatalf("ACL check for %s: %v", sig, err)
		}
		if publicExec {
			t.Fatalf("%s: PUBLIC still has EXECUTE", sig)
		}
		if !appExec {
			t.Fatalf("%s: verdict_app missing EXECUTE", sig)
		}
	}
}
