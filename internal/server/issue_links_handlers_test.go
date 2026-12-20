package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type issueLinkHandlerStore struct {
	tc        postgres.TestCase
	link      postgres.IssueLink
	created   bool
	providers []string
	coverage  *postgres.IssueCoverage
}

func (f *issueLinkHandlerStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestCase, error) {
	if ref != f.tc.Code && ref != f.tc.ID.String() {
		return nil, postgres.ErrNotFound
	}
	tc := f.tc
	return &tc, nil
}

func (f *issueLinkHandlerStore) ListIssueLinks(context.Context, uuid.UUID, string) ([]postgres.IssueLink, error) {
	return []postgres.IssueLink{f.link}, nil
}

func (f *issueLinkHandlerStore) CreateIssueLink(_ context.Context, _ uuid.UUID, _ string, in postgres.CreateIssueLinkInput, _, _ string) (*postgres.CreateIssueLinkResult, error) {
	f.link = postgres.IssueLink{
		ID: uuid.New(), TestCaseID: f.tc.ID, TestCaseCode: f.tc.Code,
		Provider: in.Provider, IssueKey: in.IssueKey, ACID: in.ACID, URL: in.URL,
		VerificationStatus: in.VerificationStatus, CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy,
	}
	return &postgres.CreateIssueLinkResult{Link: f.link, Created: f.created}, nil
}

func (f *issueLinkHandlerStore) DeleteIssueLink(context.Context, uuid.UUID, string, uuid.UUID, string, string) error {
	return nil
}

func (f *issueLinkHandlerStore) DistinctProvidersForIssue(context.Context, uuid.UUID, string, *string, bool, []uuid.UUID) ([]string, error) {
	return f.providers, nil
}

func (f *issueLinkHandlerStore) GetIssueCoverage(context.Context, uuid.UUID, postgres.IssueCoverageParams) (*postgres.IssueCoverage, error) {
	if f.coverage != nil {
		return f.coverage, nil
	}
	return &postgres.IssueCoverage{IssueKey: "X", Cases: []postgres.IssueCoverageCase{}}, nil
}

func TestIssueLinkHTTPHandlers(t *testing.T) {
	t.Parallel()
	tcID := uuid.New()
	projectID := uuid.New()
	store := &issueLinkHandlerStore{
		tc:      postgres.TestCase{ID: tcID, ProjectID: projectID, Code: "TC-TMS-1"},
		created: true,
	}
	svc := &service.IssueLinkService{Store: store}
	tenantID := uuid.New()
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: tenantID, ID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}}
	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, IssueLinks: svc},
		&OperatorAPI{},
		Options{OperatorKey: "op-key", Tokens: lookup},
	)

	rec := doJSON(t, mux, http.MethodPost, "/v1/test-cases/TC-TMS-1/issue-links", secret, map[string]any{
		"provider": "jira", "issue_key": "BCKND-426", "ac_id": "AC2", "url": "https://example.test/browse/BCKND-426",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create link: %d %s", rec.Code, rec.Body.String())
	}
	store.created = false
	rec = doJSON(t, mux, http.MethodPost, "/v1/test-cases/TC-TMS-1/issue-links", secret, map[string]any{
		"provider": "jira", "issue_key": "BCKND-426",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent create: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodGet, "/v1/test-cases/TC-TMS-1/issue-links", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodPost, "/v1/test-cases/TC-TMS-1/issue-links", secret, map[string]any{
		"provider": "jira", "issue_key": "bad",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad key: %d", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodDelete, "/v1/test-cases/TC-TMS-1/issue-links/"+store.link.ID.String(), secret, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}

	store.providers = []string{"asana", "custom"}
	rec = doJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=SHARED-1", secret, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("ambiguous: %d %s", rec.Code, rec.Body.String())
	}

	store.providers = []string{"jira"}
	store.coverage = &postgres.IssueCoverage{
		Provider: "jira", IssueKey: "BCKND-426", Branch: "main",
		Cases: []postgres.IssueCoverageCase{{
			TestCaseID: tcID, TestCaseCode: "TC-TMS-1", ProjectKey: "TMS",
			Provider: "jira", IssueKey: "BCKND-426", LatestStatus: "passed",
			LastNStatuses: []string{"passed", "failed"},
		}},
		Summary: postgres.IssueCoverageSummary{TotalCases: 1, Passed: 1, Retest: 0},
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=BCKND-426&last_n=2&branch=main", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("coverage: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=", secret, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing key: %d", rec.Code)
	}

	unauth := NewMuxWithAuth(&PublicAPI{DB: stubDB{}, IssueLinks: svc}, &OperatorAPI{}, Options{OperatorKey: "op-key", Tokens: lookup})
	rec = doJSON(t, unauth, http.MethodGet, "/v1/test-cases/TC-TMS-1/issue-links", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth: %d", rec.Code)
	}
}
