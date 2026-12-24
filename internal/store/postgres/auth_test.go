package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestAuthStoreOperatorTokensAudit(t *testing.T) {
	cfg := integrationConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	slug := "auth-" + uuid.NewString()[:8]
	created, err := store.OperatorCreateTenant(ctx, slug, "Auth Tenant", auth.HashSecret(secret), "initial-admin")
	if err != nil {
		t.Fatal(err)
	}
	if created.Tenant.Slug != slug || len(created.Token.Scopes) != 1 {
		t.Fatalf("unexpected create result: %+v", created)
	}

	// Duplicate slug -> conflict
	_, err = store.OperatorCreateTenant(ctx, slug, "Other", auth.HashSecret(secret+"x"), "initial-admin")
	if !errors.Is(err, postgres.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}

	listed, err := store.OperatorListTenants(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ten := range listed {
		if ten.ID == created.Tenant.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("created tenant missing from list")
	}

	got, err := store.OperatorGetTenant(ctx, created.Tenant.ID)
	if err != nil || got.Name != "Auth Tenant" {
		t.Fatalf("get tenant: %#v err=%v", got, err)
	}
	if _, err := store.OperatorGetTenant(ctx, uuid.New()); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}

	rec, err := store.LookupTokenByHash(ctx, auth.HashSecret(secret))
	if err != nil || rec == nil || rec.TenantID != created.Tenant.ID {
		t.Fatalf("lookup: %#v err=%v", rec, err)
	}
	missing, err := store.LookupTokenByHash(ctx, auth.HashSecret("vrd_missing"))
	if err != nil || missing != nil {
		t.Fatalf("expected nil lookup, got %#v err=%v", missing, err)
	}

	if err := store.TouchTokenLastUsed(ctx, created.Tenant.ID, created.Token.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	adminActor := "initial-admin"
	ciHash := auth.HashSecret("vrd_" + uuid.NewString())
	tok, err := store.CreateToken(ctx, created.Tenant.ID, postgres.CreateTokenInput{
		Name: "ci", ActorType: "ci", Scopes: []string{"ci:ingest"},
		TokenHash: ciHash, CreatedBy: adminActor,
	}, adminActor, "operator")
	if err != nil {
		t.Fatal(err)
	}
	expiredHash := auth.HashSecret("vrd_" + uuid.NewString())
	_, err = store.CreateToken(ctx, created.Tenant.ID, postgres.CreateTokenInput{
		Name: "expired", ActorType: "human", Scopes: []string{"admin"},
		TokenHash: expiredHash, CreatedBy: adminActor,
		ExpiresAt: ptrTime(time.Now().UTC().Add(-time.Hour)),
	}, adminActor, "human")
	if err != nil {
		t.Fatal(err)
	}
	proj := uuid.New()
	_, err = store.CreateToken(ctx, created.Tenant.ID, postgres.CreateTokenInput{
		Name: "proj", ActorType: "human", Scopes: []string{"admin"}, ProjectIDs: []uuid.UUID{proj},
		TokenHash: auth.HashSecret("vrd_" + uuid.NewString()), CreatedBy: adminActor,
		ExpiresAt: ptrTime(time.Now().UTC().Add(time.Hour)),
	}, adminActor, "human")
	if err != nil {
		t.Fatal(err)
	}

	tokens, err := store.ListTokens(ctx, created.Tenant.ID, false)
	if err != nil || len(tokens) < 2 {
		t.Fatalf("list tokens: %d err=%v", len(tokens), err)
	}

	// Expired tokens must miss like unknown hashes (timing-equalized SQL filter).
	expiredRec, err := store.LookupTokenByHash(ctx, expiredHash)
	if err != nil || expiredRec != nil {
		t.Fatalf("expired lookup must miss: %#v err=%v", expiredRec, err)
	}

	if err := store.RevokeToken(ctx, created.Tenant.ID, tok.ID, adminActor, "human"); err != nil {
		t.Fatal(err)
	}
	// Revoked tokens must miss like unknown hashes (timing-equalized SQL filter).
	revokedRec, err := store.LookupTokenByHash(ctx, ciHash)
	if err != nil || revokedRec != nil {
		t.Fatalf("revoked lookup must miss: %#v err=%v", revokedRec, err)
	}
	if err := store.RevokeToken(ctx, created.Tenant.ID, tok.ID, adminActor, "human"); err != nil {
		t.Fatalf("idempotent revoke: %v", err)
	}
	if err := store.RevokeToken(ctx, created.Tenant.ID, uuid.New(), adminActor, "human"); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("expected not found revoke, got %v", err)
	}

	entries, next, err := store.ListAuditLog(ctx, created.Tenant.ID, postgres.ListAuditLogParams{Limit: 2})
	if err != nil || len(entries) == 0 {
		t.Fatalf("audit: %#v next=%q err=%v", entries, next, err)
	}
	if next != "" {
		more, _, err := store.ListAuditLog(ctx, created.Tenant.ID, postgres.ListAuditLogParams{Limit: 50, Cursor: next})
		if err != nil {
			t.Fatal(err)
		}
		_ = more
	}
	filtered, _, err := store.ListAuditLog(ctx, created.Tenant.ID, postgres.ListAuditLogParams{
		Limit: 50, Offset: 0, Action: "token.revoke", EntityType: "api_token",
	})
	if err != nil || len(filtered) == 0 {
		t.Fatalf("filtered audit: %#v err=%v", filtered, err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func integrationConfig(t *testing.T) postgres.Config {
	t.Helper()
	admin := envFirst("VERDICT_ADMIN_DATABASE_URL")
	migrator := envFirst("VERDICT_MIGRATOR_DATABASE_URL")
	app := envFirst("VERDICT_APP_DATABASE_URL")
	if admin == "" || migrator == "" || app == "" {
		t.Skip("database URLs not set")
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
