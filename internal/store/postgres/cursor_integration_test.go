package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
)

func TestInvalidCursorsRejected(t *testing.T) {
	cfg, ok := integrationConfig()
	if !ok {
		t.Skip("database URLs not set")
	}
	ctx := context.Background()
	store, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	ten, err := store.OperatorCreateTenant(ctx, "cur-"+uuid.NewString()[:8], "Cursor", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	secret2, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.OperatorCreateTenant(ctx, "cur2-"+uuid.NewString()[:8], "Other", auth.HashSecret(secret2), "admin")
	if err != nil {
		t.Fatal(err)
	}

	key := "C" + strings.ToUpper(uuid.NewString()[:3])
	proj, err := store.CreateProject(ctx, tenantID, CreateProjectInput{
		Key: key, Name: "Cursor", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := store.CreateTestCase(ctx, tenantID, CreateTestCaseInput{
			ProjectID: proj.ID, Title: "c", Priority: "medium", Status: "active",
			Steps: []TestStep{}, Tags: []string{}, CreatedBy: actor,
		}, actor, actorType); err != nil {
			t.Fatal(err)
		}
	}

	malformed := "not-a-uuid"
	unknown := uuid.New().String()

	t.Run("list_test_cases_malformed", func(t *testing.T) {
		_, _, err := store.ListTestCases(ctx, tenantID, proj.ID, ListTestCasesParams{Limit: 1, Cursor: malformed})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("list_test_cases_unknown", func(t *testing.T) {
		_, _, err := store.ListTestCases(ctx, tenantID, proj.ID, ListTestCasesParams{Limit: 1, Cursor: unknown})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("list_test_cases_cross_tenant", func(t *testing.T) {
		cases, _, err := store.ListTestCases(ctx, tenantID, proj.ID, ListTestCasesParams{Limit: 1})
		if err != nil || len(cases) == 0 {
			t.Fatalf("seed list: %v", err)
		}
		_, _, err = store.ListTestCases(ctx, other.Tenant.ID, proj.ID, ListTestCasesParams{Limit: 1, Cursor: cases[0].ID.String()})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("cross-tenant cursor: %v", err)
		}
	})
	t.Run("audit_log_malformed", func(t *testing.T) {
		_, _, err := store.ListAuditLog(ctx, tenantID, ListAuditLogParams{Limit: 1, Cursor: malformed})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("search_malformed", func(t *testing.T) {
		_, _, err := store.SearchTestCases(ctx, tenantID, SearchTestCasesParams{Limit: 1, Cursor: "%%%"})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("search_unknown_id", func(t *testing.T) {
		payload, _ := json.Marshal(searchCursor{UpdatedAt: time.Now().UTC(), ID: uuid.New()})
		cur := base64.RawURLEncoding.EncodeToString(payload)
		_, _, err := store.SearchTestCases(ctx, tenantID, SearchTestCasesParams{Limit: 1, Cursor: cur})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("list_runs_malformed", func(t *testing.T) {
		_, _, err := store.ListTestRuns(ctx, tenantID, proj.ID, ListTestRunsParams{Limit: 1, Cursor: malformed})
		if !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("got %v", err)
		}
	})
}
