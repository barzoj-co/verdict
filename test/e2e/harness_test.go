//go:build e2e

package e2e_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestTenantIsolationStorageLevel(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	tenantA := uuid.New()
	tenantB := uuid.New()
	mustExec(t, admin, `INSERT INTO tenants (id, slug, name) VALUES ($1, $2, 'tenant-a'), ($3, $4, 'tenant-b')
		ON CONFLICT (id) DO NOTHING`,
		tenantA, "tenant-a-"+tenantA.String()[:8],
		tenantB, "tenant-b-"+tenantB.String()[:8])
	mustExec(t, admin, `INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
		VALUES ($1, 'operator:e2e', 'create', 'tenant', $2)`, tenantA, tenantA.String())
	mustExec(t, admin, `INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
		VALUES ($1, 'operator:e2e', 'create', 'tenant', $2)`, tenantB, tenantB.String())

	t.Run("query_without_tenant_returns_zero", func(t *testing.T) {
		var n int
		if err := store.Pool().QueryRow(ctx, `SELECT count(*) FROM tenants`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("expected 0 rows without app.tenant_id, got %d", n)
		}
	})

	t.Run("tenant_a_cannot_read_tenant_b", func(t *testing.T) {
		err := store.WithTenant(ctx, tenantA, func(ctx context.Context, tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, tenantB).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Fatalf("tenant A saw tenant B: count=%d", n)
			}
			var own int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, tenantA).Scan(&own); err != nil {
				return err
			}
			if own != 1 {
				t.Fatalf("tenant A should see itself, got %d", own)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("tenant_a_cannot_insert_as_tenant_b", func(t *testing.T) {
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantA.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
			VALUES ($1, 'operator:e2e', 'create', 'tenant', $2)`, tenantB, tenantB.String())
		if err == nil {
			t.Fatal("expected RLS WITH CHECK rejection for cross-tenant INSERT")
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("expected insufficient_privilege (42501), got: %v", err)
		}
	})

	t.Run("tenant_a_update_tenant_b_affects_zero_rows", func(t *testing.T) {
		const originalName = "tenant-b"
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantA.String()); err != nil {
			t.Fatal(err)
		}
		tag, err := tx.Exec(ctx, `UPDATE tenants SET name = 'hacked-by-a' WHERE id = $1`, tenantB)
		if err != nil {
			t.Fatal(err)
		}
		if tag.RowsAffected() != 0 {
			t.Fatalf("expected 0 rows updated across tenants, got %d", tag.RowsAffected())
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var name string
		if err := admin.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1`, tenantB).Scan(&name); err != nil {
			t.Fatal(err)
		}
		if name != originalName {
			t.Fatalf("tenant B row changed: got %q want %q", name, originalName)
		}
	})
}

func TestAppendOnlyStorageLevel(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	defer admin.Close()

	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	tenantID := uuid.New()
	mustExec(t, admin, `INSERT INTO tenants (id, slug, name) VALUES ($1, $2, 'append-only') ON CONFLICT (id) DO NOTHING`,
		tenantID, "append-only-"+tenantID.String()[:8])
	mustExec(t, admin, `INSERT INTO audit_log (tenant_id, actor, action, entity_type, entity_id)
		VALUES ($1, 'operator:e2e', 'create', 'tenant', $2)`, tenantID, tenantID.String())

	// Each check uses its own transaction so a permission error does not poison later checks.
	runDenied := func(name, sql string, args ...any) {
		t.Helper()
		tx, err := store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected rejection for verdict_app", name)
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
	}

	runDenied("delete tenants", `DELETE FROM tenants WHERE id = $1`, tenantID)
	runDenied("delete audit_log", `DELETE FROM audit_log WHERE tenant_id = $1`, tenantID)
	runDenied("update audit_log", `UPDATE audit_log SET action = 'tampered' WHERE tenant_id = $1`, tenantID)
	runDenied("truncate tenants", `TRUNCATE tenants`)
	runDenied("truncate audit_log", `TRUNCATE audit_log`)
}

func TestLiveHTTPHealthAndReadyz(t *testing.T) {
	declareAutomationKey(t, "e2e.ops.health_endpoints")
	cfg := testConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	mux := server.NewMux(&server.PublicAPI{DB: store}, &server.OperatorAPI{})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz: got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/readyz: got %d body=%s", rec.Code, rec.Body.String())
	}

	store.Close()
	down := server.NewMux(&server.PublicAPI{DB: store}, &server.OperatorAPI{})
	rec = httptest.NewRecorder()
	pingCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil).WithContext(pingCtx)
	down.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after store close, got %d", rec.Code)
	}
}

func isInsufficientPrivilege(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "insufficient_privilege") ||
		strings.Contains(msg, "row-level security") ||
		strings.Contains(msg, "new row violates")
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func isCheckViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec: %v\nsql: %s", err, sql)
	}
}

func testConfig(t *testing.T) postgres.Config {
	t.Helper()
	admin := envFirst("VERDICT_E2E_ADMIN_DATABASE_URL", "VERDICT_ADMIN_DATABASE_URL")
	migrator := envFirst("VERDICT_E2E_MIGRATOR_DATABASE_URL", "VERDICT_MIGRATOR_DATABASE_URL")
	app := envFirst("VERDICT_E2E_APP_DATABASE_URL", "VERDICT_APP_DATABASE_URL")
	if admin == "" || migrator == "" || app == "" {
		t.Skip("E2E database URLs not set; set VERDICT_E2E_ADMIN_DATABASE_URL, VERDICT_E2E_MIGRATOR_DATABASE_URL, and VERDICT_E2E_APP_DATABASE_URL")
	}
	return postgres.Config{
		AdminDSN:         admin,
		MigratorDSN:      migrator,
		AppDSN:           app,
		AppPassword:      envFirst("VERDICT_APP_PASSWORD"),
		MigratorPassword: envFirst("VERDICT_MIGRATOR_PASSWORD"),
		BootstrapRoles:   true,
		Mode:             postgres.ModeMulti,
	}
}

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}
