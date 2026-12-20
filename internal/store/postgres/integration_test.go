package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStoreOpenMigratePingTenant(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("set VERDICT_ADMIN_DATABASE_URL and VERDICT_APP_DATABASE_URL for store integration tests")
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

	if err := Migrate(ctx, cfg.AdminDSN); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}

	tenantID := uuid.NewString()
	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	if _, err := adminPool.Exec(ctx, `INSERT INTO tenants (id, name) VALUES ($1::uuid, 'integration') ON CONFLICT DO NOTHING`, tenantID); err != nil {
		t.Fatal(err)
	}

	err = store.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1::uuid`, tenantID).Scan(&name); err != nil {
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
	if _, err := Open(ctx, Config{AdminDSN: "postgres://x"}); err == nil {
		t.Fatal("expected error for missing app DSN")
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
	if got := passwordFromDSN("not-a-url"); got != "" {
		t.Fatalf("passwordFromDSN invalid: %q", got)
	}
}

func integrationConfig() (Config, bool) {
	admin := os.Getenv("VERDICT_ADMIN_DATABASE_URL")
	app := os.Getenv("VERDICT_APP_DATABASE_URL")
	if admin == "" || app == "" {
		admin = os.Getenv("VERDICT_E2E_ADMIN_DATABASE_URL")
		app = os.Getenv("VERDICT_E2E_APP_DATABASE_URL")
	}
	if admin == "" || app == "" {
		return Config{}, false
	}
	return Config{
		AdminDSN:         admin,
		AppDSN:           app,
		AppPassword:      envOr("VERDICT_APP_PASSWORD", "verdict_app_dev"),
		MigratorPassword: envOr("VERDICT_MIGRATOR_PASSWORD", "verdict_migrator_dev"),
	}, true
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
