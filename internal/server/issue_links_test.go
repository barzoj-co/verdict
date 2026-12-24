package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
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
	listErr   error
	createErr error
	deleteErr error
	covErr    error
	provErr   error
}

func (f *issueLinkHandlerStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestCase, error) {
	if ref != f.tc.Code && ref != f.tc.ID.String() {
		return nil, postgres.ErrNotFound
	}
	tc := f.tc
	return &tc, nil
}

func (f *issueLinkHandlerStore) ListIssueLinks(context.Context, uuid.UUID, string, string) ([]postgres.IssueLink, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return []postgres.IssueLink{f.link}, nil
}

func (f *issueLinkHandlerStore) CreateIssueLink(_ context.Context, _ uuid.UUID, _ string, in postgres.CreateIssueLinkInput, _, _ string) (*postgres.CreateIssueLinkResult, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.link = postgres.IssueLink{
		ID: uuid.New(), TestCaseID: f.tc.ID, TestCaseCode: f.tc.Code,
		Provider: in.Provider, IssueKey: in.IssueKey, LinkType: in.LinkType, ACID: in.ACID, URL: in.URL,
		VerificationStatus: in.VerificationStatus, CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy,
	}
	return &postgres.CreateIssueLinkResult{Link: f.link, Created: f.created}, nil
}

func (f *issueLinkHandlerStore) DeleteIssueLink(context.Context, uuid.UUID, string, uuid.UUID, string, string) error {
	return f.deleteErr
}

func (f *issueLinkHandlerStore) DistinctProvidersForIssue(context.Context, uuid.UUID, string, string, *string, bool, []uuid.UUID) ([]string, error) {
	if f.provErr != nil {
		return nil, f.provErr
	}
	return f.providers, nil
}

func (f *issueLinkHandlerStore) GetIssueCoverage(context.Context, uuid.UUID, postgres.IssueCoverageParams) (*postgres.IssueCoverage, error) {
	if f.covErr != nil {
		return nil, f.covErr
	}
	if f.coverage != nil {
		return f.coverage, nil
	}
	return &postgres.IssueCoverage{IssueKey: "X", LinkType: postgres.IssueLinkTypeRequirement, Cases: []postgres.IssueCoverageCase{}}, nil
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
		"provider": "jira", "issue_key": "BCKND-426", "link_type": "requirement", "ac_id": "AC2", "url": "https://example.test/browse/BCKND-426",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create link: %d %s", rec.Code, rec.Body.String())
	}
	store.created = false
	rec = doJSON(t, mux, http.MethodPost, "/v1/test-cases/TC-TMS-1/issue-links", secret, map[string]any{
		"provider": "jira", "issue_key": "BCKND-426", "link_type": "requirement",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent create: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodGet, "/v1/test-cases/TC-TMS-1/issue-links", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodPost, "/v1/test-cases/TC-TMS-1/issue-links", secret, map[string]any{
		"provider": "jira", "issue_key": "bad", "link_type": "requirement",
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
	var conflict struct {
		CandidateProviders []string `json:"candidate_providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatal(err)
	}
	if len(conflict.CandidateProviders) != 2 {
		t.Fatalf("candidates: %+v", conflict.CandidateProviders)
	}

	store.providers = []string{"jira"}
	store.coverage = &postgres.IssueCoverage{
		Provider: "jira", IssueKey: "BCKND-426", LinkType: postgres.IssueLinkTypeRequirement, Branch: "main",
		Cases: []postgres.IssueCoverageCase{{
			TestCaseID: tcID, TestCaseCode: "TC-TMS-1", ProjectKey: "TMS",
			Provider: "jira", IssueKey: "BCKND-426", LatestStatus: "passed",
			LastNStatuses: []string{"failed"},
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

func TestIssueLinkHandlersErrorMapping(t *testing.T) {
	t.Parallel()
	tcID := uuid.New()
	store := &issueLinkHandlerStore{
		tc:      postgres.TestCase{ID: tcID, ProjectID: uuid.New(), Code: "TC-TMS-9"},
		created: true,
		link: postgres.IssueLink{
			ID: uuid.New(), TestCaseID: tcID, TestCaseCode: "TC-TMS-9",
			Provider: "jira", IssueKey: "X-1", LinkType: postgres.IssueLinkTypeRequirement,
		},
	}
	svc := &service.IssueLinkService{Store: store}
	api := &PublicAPI{IssueLinks: svc}
	rw := &auth.Principal{
		TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}
	ctx := auth.WithPrincipal(context.Background(), rw)

	t.Run("list_nil_service_403", func(t *testing.T) {
		bare := &PublicAPI{}
		resp, err := bare.ListIssueLinks(ctx, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListIssueLinks403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_missing_principal_401", func(t *testing.T) {
		resp, err := api.ListIssueLinks(context.Background(), publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListIssueLinks401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_operator_401", func(t *testing.T) {
		op := auth.WithPrincipal(context.Background(), &auth.Principal{Operator: true, Name: "op"})
		resp, err := api.ListIssueLinks(op, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListIssueLinks401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_404", func(t *testing.T) {
		store.listErr = postgres.ErrNotFound
		defer func() { store.listErr = nil }()
		resp, err := api.ListIssueLinks(ctx, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListIssueLinks404JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_403_forbidden", func(t *testing.T) {
		deny := auth.WithPrincipal(context.Background(), &auth.Principal{
			TenantID: rw.TenantID, Name: "ci", ActorType: auth.ActorCI,
			Scopes: []auth.Scope{auth.ScopeCIIngest},
		})
		resp, err := api.ListIssueLinks(deny, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListIssueLinks403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_500", func(t *testing.T) {
		store.listErr = errors.New("db down")
		defer func() { store.listErr = nil }()
		resp, err := api.ListIssueLinks(ctx, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err == nil || resp != nil {
			t.Fatalf("want passthrough err, got resp=%T err=%v", resp, err)
		}
	})
	t.Run("list_200", func(t *testing.T) {
		resp, err := api.ListIssueLinks(ctx, publicapi.ListIssueLinksRequestObject{CaseRef: "TC-TMS-9"})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.ListIssueLinks200JSONResponse)
		if !ok || len(okResp.Items) != 1 {
			t.Fatalf("got %T %#v", resp, resp)
		}
	})

	t.Run("create_401", func(t *testing.T) {
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(context.Background(), publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_nil_body_400", func(t *testing.T) {
		resp, err := api.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: nil})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_nil_service_400", func(t *testing.T) {
		bare := &PublicAPI{}
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := bare.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_404", func(t *testing.T) {
		store.createErr = postgres.ErrNotFound
		defer func() { store.createErr = nil }()
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "missing", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink404JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_403", func(t *testing.T) {
		deny := auth.WithPrincipal(context.Background(), &auth.Principal{
			TenantID: rw.TenantID, Name: "ro", ActorType: auth.ActorAgent,
			Scopes: []auth.Scope{auth.ScopeAgentRO},
		})
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(deny, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_500", func(t *testing.T) {
		store.createErr = errors.New("insert failed")
		defer func() { store.createErr = nil }()
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err == nil || resp != nil {
			t.Fatalf("want passthrough err, got resp=%T err=%v", resp, err)
		}
	})
	t.Run("create_201", func(t *testing.T) {
		store.created = true
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink201JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_200_idempotent", func(t *testing.T) {
		store.created = false
		body := publicapi.CreateIssueLinkJSONRequestBody{Provider: "custom", IssueKey: "ANY-1", LinkType: publicapi.Requirement}
		resp, err := api.CreateIssueLink(ctx, publicapi.CreateIssueLinkRequestObject{CaseRef: "TC-TMS-9", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateIssueLink200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})

	t.Run("delete_401", func(t *testing.T) {
		resp, err := api.DeleteIssueLink(context.Background(), publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.DeleteIssueLink401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("delete_nil_service_403", func(t *testing.T) {
		bare := &PublicAPI{}
		resp, err := bare.DeleteIssueLink(ctx, publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.DeleteIssueLink403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("delete_404", func(t *testing.T) {
		store.deleteErr = postgres.ErrNotFound
		defer func() { store.deleteErr = nil }()
		resp, err := api.DeleteIssueLink(ctx, publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.DeleteIssueLink404JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("delete_403", func(t *testing.T) {
		deny := auth.WithPrincipal(context.Background(), &auth.Principal{
			TenantID: rw.TenantID, Name: "ro", ActorType: auth.ActorAgent,
			Scopes: []auth.Scope{auth.ScopeAgentRO},
		})
		resp, err := api.DeleteIssueLink(deny, publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.DeleteIssueLink403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("delete_500", func(t *testing.T) {
		store.deleteErr = errors.New("delete failed")
		defer func() { store.deleteErr = nil }()
		resp, err := api.DeleteIssueLink(ctx, publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err == nil || resp != nil {
			t.Fatalf("want passthrough err, got resp=%T err=%v", resp, err)
		}
	})
	t.Run("delete_204", func(t *testing.T) {
		resp, err := api.DeleteIssueLink(ctx, publicapi.DeleteIssueLinkRequestObject{CaseRef: "TC-TMS-9", LinkId: uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.DeleteIssueLink204Response); !ok {
			t.Fatalf("got %T", resp)
		}
	})

	t.Run("coverage_nil_service_403", func(t *testing.T) {
		bare := &PublicAPI{}
		resp, err := bare.GetIssueCoverage(ctx, publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{IssueKey: "X-1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetIssueCoverage403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("coverage_401", func(t *testing.T) {
		resp, err := api.GetIssueCoverage(context.Background(), publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{IssueKey: "X-1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetIssueCoverage401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("coverage_400", func(t *testing.T) {
		resp, err := api.GetIssueCoverage(ctx, publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{IssueKey: "  "},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetIssueCoverage400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("coverage_409_candidates", func(t *testing.T) {
		store.providers = []string{"asana", "custom"}
		resp, err := api.GetIssueCoverage(ctx, publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{IssueKey: "SHARED-1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		conflict, ok := resp.(publicapi.GetIssueCoverage409JSONResponse)
		if !ok || len(conflict.CandidateProviders) != 2 {
			t.Fatalf("got %T %#v", resp, resp)
		}
	})
	t.Run("coverage_500", func(t *testing.T) {
		store.providers = []string{"jira"}
		store.covErr = errors.New("coverage query failed")
		defer func() { store.covErr = nil }()
		prov := publicapi.VerdictCommonIssueProviderSlug("jira")
		resp, err := api.GetIssueCoverage(ctx, publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{IssueKey: "X-1", Provider: &prov},
		})
		if err == nil || resp != nil {
			t.Fatalf("want passthrough err, got resp=%T err=%v", resp, err)
		}
	})
	t.Run("coverage_200", func(t *testing.T) {
		store.providers = []string{"jira"}
		ac := "AC2"
		store.coverage = &postgres.IssueCoverage{
			Provider: "jira", IssueKey: "X-1", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac, Branch: "main",
			Cases: []postgres.IssueCoverageCase{{
				TestCaseID: tcID, TestCaseCode: "TC-TMS-9", ProjectKey: "TMS",
				Provider: "jira", IssueKey: "X-1", ACID: &ac, LatestStatus: "retest",
			}},
			Summary: postgres.IssueCoverageSummary{TotalCases: 1},
		}
		prov := publicapi.VerdictCommonIssueProviderSlug("jira")
		lastN := int32(2)
		branch := "main"
		resp, err := api.GetIssueCoverage(ctx, publicapi.GetIssueCoverageRequestObject{
			Params: publicapi.GetIssueCoverageParams{
				IssueKey: "X-1", Provider: &prov, AcId: &ac, Branch: &branch, LastN: &lastN,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetIssueCoverage200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
}

func TestMapIssueLinkAndCoverage(t *testing.T) {
	t.Parallel()
	ac := "AC1"
	url := "https://example.test/x"
	link := apiencode.MapIssueLink(postgres.IssueLink{
		ID: uuid.New(), TestCaseID: uuid.New(), TestCaseCode: "TC-A-1",
		Provider: "jira", IssueKey: "A-1", LinkType: postgres.IssueLinkTypeBug, ACID: &ac, URL: &url,
		VerificationStatus: "verified", CreatedAt: time.Now().UTC(), CreatedBy: "rw",
	})
	if link.Provider != "jira" || link.LinkType != publicapi.Bug || link.AcId == nil || *link.AcId != "AC1" {
		t.Fatalf("map link: %+v", link)
	}

	cov := apiencode.MapIssueCoverage(postgres.IssueCoverage{
		Provider: "github", IssueKey: "org/repo#1", LinkType: postgres.IssueLinkTypeRequirement, Branch: "feat",
		Cases: []postgres.IssueCoverageCase{{
			TestCaseID: uuid.New(), TestCaseCode: "TC-A-1", ProjectKey: "A",
			Provider: "github", IssueKey: "org/repo#1", LatestStatus: "failed",
			LastNStatuses: []string{"passed", "failed"},
		}},
		Summary: postgres.IssueCoverageSummary{
			TotalCases: 1, Passed: 0, Failed: 1, Blocked: 0, Skipped: 0, NotRun: 0,
		},
	})
	if cov.Provider == nil || *cov.Provider != "github" || cov.Branch == nil || *cov.Branch != "feat" {
		t.Fatalf("map coverage meta: %+v", cov)
	}
	if cov.LinkType != publicapi.Requirement {
		t.Fatalf("map coverage link_type: %s", cov.LinkType)
	}
	if len(cov.Cases) != 1 || cov.Cases[0].LastNStatuses == nil || len(*cov.Cases[0].LastNStatuses) != 2 {
		t.Fatalf("map coverage cases: %+v", cov.Cases)
	}
	if cov.Summary.TotalCases != 1 || cov.Summary.Failed != 1 {
		t.Fatalf("map summary: %+v", cov.Summary)
	}

	empty := apiencode.MapIssueCoverage(postgres.IssueCoverage{
		IssueKey: "NONE", LinkType: postgres.IssueLinkTypeRequirement, Cases: nil,
	})
	if empty.Provider != nil || empty.Branch != nil || len(empty.Cases) != 0 {
		t.Fatalf("empty map: %+v", empty)
	}
}
