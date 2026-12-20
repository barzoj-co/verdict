package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestEscapeILIKE(t *testing.T) {
	t.Parallel()
	got := postgres.EscapeILIKE(`a%\b_c`)
	want := `a\%\\b\_c`
	if got != want {
		t.Fatalf("EscapeILIKE: got %q want %q", got, want)
	}
}

func TestSearchStoreCasesAndSuites(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "srch-"+uuid.NewString()[:8], "Search", auth.HashSecret(secret), "admin")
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
	suite, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "Auth flows", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	auto := "e2e.signup_onboarding_step2"
	tc, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &suite.ID,
		Title: "Регистрация user signup flow", Priority: "medium", Status: "active",
		AutomationKey: &auto, Tags: []string{"smoke"},
		Steps:     []postgres.TestStep{{Action: "open", Expected: "ok"}},
		CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "ANDR-17", VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	hits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "регистрация", Limit: 10,
	})
	if err != nil || len(hits) != 1 || hits[0].ID != tc.ID {
		t.Fatalf("ru search: %#v err=%v", hits, err)
	}
	hits, _, err = store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "onboarding_ste", Limit: 10,
	})
	if err != nil || len(hits) != 1 {
		t.Fatalf("substr: %#v err=%v", hits, err)
	}
	hits, _, err = store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "ANDR-17", Limit: 10,
	})
	if err != nil || len(hits) != 1 {
		t.Fatalf("issue key: %#v err=%v", hits, err)
	}
	if _, _, err = store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: `'"` + `%_\\|&!:*()`, Limit: 10,
	}); err != nil {
		t.Fatalf("special chars: %v", err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Second case", Priority: "medium", Status: "draft", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	hits, next, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		ProjectID: &proj.ID, Limit: 1,
	})
	if err != nil || len(hits) != 1 || next == "" {
		t.Fatalf("facet page: items=%d next=%q err=%v", len(hits), next, err)
	}
	page2, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		ProjectID: &proj.ID, Limit: 1, Cursor: next,
	})
	if err != nil || len(page2) != 1 || page2[0].ID == hits[0].ID {
		t.Fatalf("page2: %#v err=%v", page2, err)
	}

	suites, _, err := store.SearchSuites(ctx, tenantID, postgres.SearchSuitesParams{
		Q: suite.Code, Limit: 10,
	})
	if err != nil || len(suites) != 1 || suites[0].ID != suite.ID {
		t.Fatalf("suite search: %#v err=%v", suites, err)
	}
}
