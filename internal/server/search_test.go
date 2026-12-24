package server

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type searchHandlerStore struct {
	project postgres.Project
	suite   postgres.TestSuite
	cases   []postgres.TestCase
	suites  []postgres.TestSuite
	next    string
	err     error
}

func (f *searchHandlerStore) SearchTestCases(context.Context, uuid.UUID, postgres.SearchTestCasesParams) ([]postgres.TestCase, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	return f.cases, f.next, nil
}
func (f *searchHandlerStore) SearchSuites(context.Context, uuid.UUID, postgres.SearchSuitesParams) ([]postgres.TestSuite, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	return f.suites, f.next, nil
}
func (f *searchHandlerStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error) {
	if f.project.Key != key || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *searchHandlerStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, includeDeleted bool) (*postgres.Project, error) {
	if f.project.ID != id || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *searchHandlerStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, projectID *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if projectID != nil && f.suite.ProjectID != *projectID {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}

func TestSearchHTTPHandlers(t *testing.T) {
	t.Parallel()
	projID := uuid.New()
	store := &searchHandlerStore{
		project: postgres.Project{ID: projID, Key: "TMS", Name: "TMS"},
		suite:   postgres.TestSuite{ID: uuid.New(), ProjectID: projID, ProjectKey: "TMS", Code: "TS-TMS-2", Name: "Auth"},
		cases: []postgres.TestCase{{
			ID: uuid.New(), ProjectID: projID, ProjectKey: "TMS", Code: "TC-TMS-48", Title: "Регистрация user signup flow",
			Steps: []postgres.TestStep{}, Tags: []string{"smoke"}, Status: "active", Priority: "medium", Version: 1,
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}},
		suites: []postgres.TestSuite{{
			ID: uuid.New(), ProjectID: projID, ProjectKey: "TMS", Code: "TS-TMS-2", Name: "Auth",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}},
		next: "cursor-1",
	}
	svc := &service.SearchService{Store: store}
	api := &PublicAPI{Search: svc}
	ro := &auth.Principal{
		TenantID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO},
	}
	ctx := auth.WithPrincipal(context.Background(), ro)

	t.Run("cases_nil_service_403", func(t *testing.T) {
		bare := &PublicAPI{}
		resp, err := bare.SearchTestCases(ctx, publicapi.SearchTestCasesRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchTestCases403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("cases_missing_principal_401", func(t *testing.T) {
		resp, err := api.SearchTestCases(context.Background(), publicapi.SearchTestCasesRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchTestCases401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("cases_ci_403", func(t *testing.T) {
		deny := auth.WithPrincipal(context.Background(), &auth.Principal{
			TenantID: ro.TenantID, Name: "ci", ActorType: auth.ActorCI,
			Scopes: []auth.Scope{auth.ScopeCIIngest},
		})
		resp, err := api.SearchTestCases(deny, publicapi.SearchTestCasesRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchTestCases403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("cases_400_invalid", func(t *testing.T) {
		status := publicapi.VerdictCommonTestCaseStatus("nope")
		resp, err := api.SearchTestCases(ctx, publicapi.SearchTestCasesRequestObject{
			Params: publicapi.SearchTestCasesParams{Status: &status},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchTestCases400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("cases_404", func(t *testing.T) {
		proj := "MISSING"
		resp, err := api.SearchTestCases(ctx, publicapi.SearchTestCasesRequestObject{
			Params: publicapi.SearchTestCasesParams{Project: &proj},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchTestCases404JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("cases_500", func(t *testing.T) {
		store.err = errors.New("db down")
		defer func() { store.err = nil }()
		resp, err := api.SearchTestCases(ctx, publicapi.SearchTestCasesRequestObject{})
		if err == nil || resp != nil {
			t.Fatalf("want passthrough err, got resp=%T err=%v", resp, err)
		}
	})
	t.Run("cases_200", func(t *testing.T) {
		q := "signup"
		limit := publicapi.SearchCursorPageParamsLimit(10)
		cursor := publicapi.SearchCursorPageParamsCursor("prev")
		status := publicapi.Active
		tag := "smoke"
		hasAuto := true
		resp, err := api.SearchTestCases(ctx, publicapi.SearchTestCasesRequestObject{
			Params: publicapi.SearchTestCasesParams{
				Q: &q, Limit: &limit, Cursor: &cursor, Status: &status, Tags: &[]string{tag}, HasAutomation: &hasAuto,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.SearchTestCases200JSONResponse)
		if !ok {
			t.Fatalf("got %T", resp)
		}
		if len(okResp.Items) != 1 || okResp.NextCursor == nil || *okResp.NextCursor != "cursor-1" {
			t.Fatalf("items=%d next=%v", len(okResp.Items), okResp.NextCursor)
		}
	})

	t.Run("suites_200", func(t *testing.T) {
		q := "TS-TMS-2"
		resp, err := api.SearchSuites(ctx, publicapi.SearchSuitesRequestObject{
			Params: publicapi.SearchSuitesParams{Q: &q},
		})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.SearchSuites200JSONResponse)
		if !ok {
			t.Fatalf("got %T", resp)
		}
		if len(okResp.Items) != 1 {
			t.Fatalf("items=%d", len(okResp.Items))
		}
	})
	t.Run("suites_nil_service_403", func(t *testing.T) {
		bare := &PublicAPI{}
		resp, err := bare.SearchSuites(ctx, publicapi.SearchSuitesRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SearchSuites403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
}

func TestSearchMuxRoute(t *testing.T) {
	t.Parallel()
	store := &searchHandlerStore{
		project: postgres.Project{ID: uuid.New(), Key: "TMS", Name: "TMS"},
		cases:   []postgres.TestCase{},
		suites:  []postgres.TestSuite{},
	}
	svc := &service.SearchService{Store: store}
	tenantID := uuid.New()
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: tenantID, ID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO},
	}}
	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Search: svc},
		&OperatorAPI{},
		Options{OperatorKey: "op-key", Tokens: lookup},
	)
	rec := doJSON(t, mux, http.MethodGet, "/v1/search/test-cases?q=hello", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search cases: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/search/suites?q=TS-TMS", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search suites: %d %s", rec.Code, rec.Body.String())
	}
}
