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
		Provider: "jira", IssueKey: "ANDR-17", LinkType: postgres.IssueLinkTypeRequirement, VerificationStatus: "unverified", CreatedBy: actor,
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

func TestSearchStoreBodyViaFTSNotILIKE(t *testing.T) {
	// Body fields match via weighted search_tsv FTS only (no body-wide ILIKE).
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
	ten, err := store.OperatorCreateTenant(ctx, "body-"+uuid.NewString()[:8], "BodyFTS", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "BD", Name: "Body", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	stepsOnly, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID,
		Title:     "Unrelated title",
		Priority:  "medium",
		Status:    "active",
		Steps:     []postgres.TestStep{{Action: "mention signup buried in steps only", Expected: "ok"}},
		CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	descOnly, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID:   proj.ID,
		Title:       "Another unrelated",
		Description: "preflight checklist zebraquill token",
		Priority:    "medium",
		Status:      "active",
		CreatedBy:   actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	midBody, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID:     proj.ID,
		Title:         "no title hit",
		Preconditions: "xxpartialtokenyy buried mid-word only",
		Priority:      "medium",
		Status:        "active",
		CreatedBy:     actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	hits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "signup", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !searchContainsID(hits, stepsOnly.ID) {
		t.Fatalf("FTS should still match whole word in steps: %#v", hitTitles(hits))
	}

	hits, _, err = store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "zebraquill", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !searchContainsID(hits, descOnly.ID) {
		t.Fatalf("FTS should match description token: %#v", hitTitles(hits))
	}

	// Mid-word body substring is no longer an ILIKE arm; FTS 'simple' tokens
	// do not split "xxpartialtokenyy", so this must miss.
	hits, _, err = store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "partialtoken", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if searchContainsID(hits, midBody.ID) {
		t.Fatalf("body mid-word substring must not match without ILIKE: %#v", hitTitles(hits))
	}
}

func TestSearchStoreFuzzyTypoTolerance(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "fzzy-"+uuid.NewString()[:8], "Fuzzy", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "FZ", Name: "Fuzzy", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	tenantCase, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "tenant isolation checks", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	exactCase, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "tenat exact title", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	quietCase, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "sunny landlord flow", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	androidCase, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Android login", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	andrFiller, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "andr filler 16", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	linkedCase, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "linked android coverage", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateIssueLink(ctx, tenantID, linkedCase.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "ANDR-17", LinkType: postgres.IssueLinkTypeRequirement, VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	hits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "tenat", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !searchContainsID(hits, tenantCase.ID) {
		t.Fatalf("q=tenat should fuzzy-match tenant case: %#v", hitTitles(hits))
	}
	if !searchContainsID(hits, exactCase.ID) {
		t.Fatalf("q=tenat should ILIKE-match exact case: %#v", hitTitles(hits))
	}
	idxExact, idxFuzzy := -1, -1
	for i, h := range hits {
		if h.ID == exactCase.ID {
			idxExact = i
		}
		if h.ID == tenantCase.ID {
			idxFuzzy = i
		}
	}
	if idxExact < 0 || idxFuzzy < 0 || idxExact >= idxFuzzy {
		t.Fatalf("exact should rank above fuzzy: exact=%d fuzzy=%d titles=%v", idxExact, idxFuzzy, hitTitles(hits))
	}

	andrHits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "ANDR-17", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if searchContainsID(andrHits, androidCase.ID) {
		t.Fatalf("q=ANDR-17 must not fuzzy-match unlinked Android login: %#v", hitTitles(andrHits))
	}
	if searchContainsID(andrHits, andrFiller.ID) {
		t.Fatalf("q=ANDR-17 must not fuzzy-match andr filler title: %#v", hitTitles(andrHits))
	}
	if !searchContainsID(andrHits, linkedCase.ID) {
		t.Fatalf("q=ANDR-17 should still match linked external_key: %#v", hitTitles(andrHits))
	}

	multiHits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "tenat isolaton", Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !searchContainsID(multiHits, tenantCase.ID) {
		t.Fatalf("q=tenat isolaton should fuzzy-match tenant isolation: %#v", hitTitles(multiHits))
	}

	shortHits, _, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
		Q: "te", Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if searchContainsID(shortHits, quietCase.ID) {
		t.Fatalf("q=te must not fuzzy-hit sunny landlord: %#v", hitTitles(shortHits))
	}

	for i := 0; i < 4; i++ {
		if _, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
			ProjectID: proj.ID,
			Title:     "tenant page " + uuid.NewString()[:8],
			Priority:  "medium", Status: "active", CreatedBy: actor,
		}, actor, actorType); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[uuid.UUID]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		pageHits, next, err := store.SearchTestCases(ctx, tenantID, postgres.SearchTestCasesParams{
			Q: "tenat", Limit: 2, Cursor: cursor,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(pageHits) == 0 {
			break
		}
		for _, h := range pageHits {
			if seen[h.ID] {
				t.Fatalf("cursor pagination duplicated %s on page %d", h.ID, page)
			}
			seen[h.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) < 3 {
		t.Fatalf("expected stable multi-page fuzzy cursor walk, saw %d unique hits", len(seen))
	}
}

func searchContainsID(hits []postgres.TestCase, id uuid.UUID) bool {
	for _, h := range hits {
		if h.ID == id {
			return true
		}
	}
	return false
}

func hitTitles(hits []postgres.TestCase) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Title)
	}
	return out
}
