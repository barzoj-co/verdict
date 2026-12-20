package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestAPITokensImmutableGuard(t *testing.T) {
	cfg := integrationConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	ten, err := store.OperatorCreateTenant(ctx, "tok-"+uuid.NewString()[:8], "Tokens", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	tokenID := ten.Token.ID

	denyAsApp := func(name, sql string, args ...any) {
		t.Helper()
		err := store.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
		if err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
		if !isImmutabilityDenied(err) {
			t.Fatalf("%s: expected privilege/immutability denial, got: %v", name, err)
		}
	}
	denyAsAdmin := func(name, sql string, args ...any) {
		t.Helper()
		_, err := admin.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected admin rejection via trigger", name)
		}
		if !isImmutabilityDenied(err) {
			t.Fatalf("%s: expected trigger denial, got: %v", name, err)
		}
	}

	// revoked_by without revoked_at must fail for both runtime and privileged roles.
	denyAsApp("revoked_by without revoked_at",
		`UPDATE api_tokens SET revoked_by = 'sneaky' WHERE id = $1`, tokenID)
	denyAsAdmin("admin revoked_by without revoked_at",
		`UPDATE api_tokens SET revoked_by = 'sneaky' WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)

	// Allowed: advance last_used_at via store helper (verdict_app column UPDATE).
	touchedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := store.TouchTokenLastUsed(ctx, tenantID, tokenID, touchedAt); err != nil {
		t.Fatalf("last_used_at update should be allowed: %v", err)
	}
	// Advancing further still succeeds.
	if err := store.TouchTokenLastUsed(ctx, tenantID, tokenID, touchedAt.Add(time.Second)); err != nil {
		t.Fatalf("advancing last_used_at should be allowed: %v", err)
	}

	// Clearing or backdating last_used_at must fail.
	denyAsApp("clear last_used_at",
		`UPDATE api_tokens SET last_used_at = NULL WHERE id = $1`, tokenID)
	denyAsApp("backdate last_used_at",
		`UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`, tokenID, touchedAt.Add(-time.Hour))
	denyAsAdmin("admin clear last_used_at",
		`UPDATE api_tokens SET last_used_at = NULL WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)
	denyAsAdmin("admin backdate last_used_at",
		`UPDATE api_tokens SET last_used_at = $3 WHERE tenant_id = $1 AND id = $2`,
		tenantID, tokenID, touchedAt.Add(-time.Hour))

	// Allowed: soft-revoke sets revoked_at + revoked_by together from NULL.
	if err := store.RevokeToken(ctx, tenantID, tokenID, "admin", "human"); err != nil {
		t.Fatalf("revoke should be allowed: %v", err)
	}

	denyAsApp("token_hash", `UPDATE api_tokens SET token_hash = 'tampered' WHERE id = $1`, tokenID)
	denyAsApp("scopes", `UPDATE api_tokens SET scopes = ARRAY['admin'] WHERE id = $1`, tokenID)
	denyAsApp("project_ids", `UPDATE api_tokens SET project_ids = ARRAY[$1]::uuid[] WHERE id = $2`, uuid.New(), tokenID)
	denyAsApp("unrevoke", `UPDATE api_tokens SET revoked_at = NULL WHERE id = $1`, tokenID)
	denyAsApp("overwrite revoked_by", `UPDATE api_tokens SET revoked_by = 'other' WHERE id = $1`, tokenID)
	denyAsApp("delete", `DELETE FROM api_tokens WHERE id = $1`, tokenID)

	// Trigger also blocks table-owner / superuser mutations of immutable columns.
	denyAsAdmin("admin token_hash", `UPDATE api_tokens SET token_hash = 'admin-tamper' WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)
	denyAsAdmin("admin unrevoke", `UPDATE api_tokens SET revoked_at = NULL WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)
	denyAsAdmin("admin overwrite revoked_by",
		`UPDATE api_tokens SET revoked_by = 'other' WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)
	denyAsAdmin("admin delete", `DELETE FROM api_tokens WHERE tenant_id = $1 AND id = $2`, tenantID, tokenID)
}

func TestAuditAndRevisionImmutabilityTriggers(t *testing.T) {
	cfg := integrationConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	ten, err := store.OperatorCreateTenant(ctx, "imm-"+uuid.NewString()[:8], "Immutability", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Case", Status: "active", Priority: "medium", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	var auditID, revisionID uuid.UUID
	if err := admin.QueryRow(ctx, `
		SELECT id FROM audit_log WHERE tenant_id = $1 ORDER BY created_at DESC LIMIT 1`, tenantID).Scan(&auditID); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `
		SELECT id FROM test_case_revisions WHERE tenant_id = $1 ORDER BY changed_at DESC LIMIT 1`, tenantID).Scan(&revisionID); err != nil {
		t.Fatal(err)
	}

	deny := func(name, sql string, args ...any) {
		t.Helper()
		_, err := admin.Exec(ctx, sql, args...)
		if err == nil {
			t.Fatalf("%s: expected trigger rejection", name)
		}
		if !isImmutabilityDenied(err) {
			t.Fatalf("%s: expected immutability denial, got: %v", name, err)
		}
	}

	deny("audit update", `UPDATE audit_log SET action = 'tampered' WHERE tenant_id = $1 AND id = $2`, tenantID, auditID)
	deny("audit delete", `DELETE FROM audit_log WHERE tenant_id = $1 AND id = $2`, tenantID, auditID)
	deny("revision update", `UPDATE test_case_revisions SET change_reason = 'tampered' WHERE tenant_id = $1 AND id = $2`, tenantID, revisionID)
	deny("revision delete", `DELETE FROM test_case_revisions WHERE tenant_id = $1 AND id = $2`, tenantID, revisionID)
}

func TestFinishTestRunAuditIdempotent(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "fin-"+uuid.NewString()[:8], "Finish", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "finish-once", Source: "manual",
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	first, err := store.FinishTestRun(ctx, tenantID, run.ID, actor, actorType)
	if err != nil || first.Status != "finished" || first.FinishedAt == nil {
		t.Fatalf("first finish: %#v err=%v", first, err)
	}
	second, err := store.FinishTestRun(ctx, tenantID, run.ID, actor, actorType)
	if err != nil || second.Status != "finished" {
		t.Fatalf("second finish: %#v err=%v", second, err)
	}

	entries, _, err := store.ListAuditLog(ctx, tenantID, postgres.ListAuditLogParams{
		Limit: 50, Action: "test_run.finish", EntityType: "test_run",
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries {
		if e.EntityID == run.ID.String() {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 test_run.finish audit, got %d", count)
	}
}

func TestIngestFinishAuditIdempotent(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "ingf-"+uuid.NewString()[:8], "IngestFinish", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: "admin",
	}, "admin", "human")
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "ingest-finish-once", Source: "ci",
	}, "ci", "ci")
	if err != nil {
		t.Fatal(err)
	}

	entries := []postgres.IngestEntry{
		{AutomationKey: "ghost.x", RawName: "x", Status: "passed", OccurrenceCount: 1},
	}
	first, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte("p1"), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Finish: true, Entries: entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Finished {
		t.Fatalf("first finish=true should transition: %+v", first)
	}

	second, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte("p2"), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Finish: true, Entries: entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Finished {
		t.Fatalf("second finish=true must not re-transition: %+v", second)
	}

	audits, _, err := store.ListAuditLog(ctx, tenantID, postgres.ListAuditLogParams{
		Limit: 50, Action: "test_run.finish", EntityType: "test_run",
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range audits {
		if e.EntityID == run.ID.String() {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 test_run.finish audit after repeated finish=true ingest, got %d", count)
	}
}

func isImmutabilityDenied(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42501", "23514": // insufficient_privilege, check_violation
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "insufficient_privilege") ||
		strings.Contains(msg, "immutable") ||
		strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "un-revoke") ||
		strings.Contains(msg, "revoked_by") ||
		strings.Contains(msg, "last_used_at") ||
		strings.Contains(msg, "check_violation")
}
