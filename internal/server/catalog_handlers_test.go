package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type catalogHandlerStore struct {
	project postgres.Project
	suite   postgres.TestSuite
	tc      postgres.TestCase
	revs    []postgres.TestCaseRevision
}

func (f *catalogHandlerStore) CreateProject(_ context.Context, tenantID uuid.UUID, in postgres.CreateProjectInput, _, _ string) (*postgres.Project, error) {
	if in.Key == "DUP" {
		return nil, postgres.ErrConflict
	}
	f.project = postgres.Project{
		TenantID: tenantID, ID: uuid.New(), Key: in.Key, Name: in.Name, Description: in.Description,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	return &f.project, nil
}
func (f *catalogHandlerStore) ListProjects(context.Context, uuid.UUID, bool, bool, []uuid.UUID) ([]postgres.Project, error) {
	if f.project.ID == uuid.Nil {
		return nil, nil
	}
	return []postgres.Project{f.project}, nil
}
func (f *catalogHandlerStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error) {
	if f.project.Key != key || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *catalogHandlerStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, includeDeleted bool) (*postgres.Project, error) {
	if f.project.ID != id || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *catalogHandlerStore) UpdateProject(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateProjectInput, _, _ string) (*postgres.Project, error) {
	if f.project.ID != id || f.project.DeletedAt != nil {
		return nil, postgres.ErrNotFound
	}
	if in.Name != nil {
		f.project.Name = *in.Name
	}
	if in.Description != nil {
		f.project.Description = *in.Description
	}
	return &f.project, nil
}
func (f *catalogHandlerStore) DeleteProject(_ context.Context, _ uuid.UUID, id uuid.UUID, actor, _ string) error {
	if f.project.ID != id || f.project.DeletedAt != nil {
		return postgres.ErrNotFound
	}
	now := time.Now().UTC()
	f.project.DeletedAt = &now
	f.project.DeletedBy = &actor
	return nil
}
func (f *catalogHandlerStore) CreateSuite(_ context.Context, tenantID uuid.UUID, in postgres.CreateSuiteInput, _, _ string) (*postgres.TestSuite, error) {
	f.suite = postgres.TestSuite{
		TenantID: tenantID, ID: uuid.New(), ProjectID: in.ProjectID, ProjectKey: f.project.Key,
		ParentID: in.ParentID, Code: "TS-" + f.project.Key + "-1", Name: in.Name, Description: in.Description,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	return &f.suite, nil
}
func (f *catalogHandlerStore) ListSuites(context.Context, uuid.UUID, uuid.UUID, postgres.ListSuitesParams) ([]postgres.TestSuite, error) {
	return []postgres.TestSuite{f.suite}, nil
}
func (f *catalogHandlerStore) GetSuiteByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}
func (f *catalogHandlerStore) GetSuiteSubtree(context.Context, uuid.UUID, uuid.UUID, bool) ([]postgres.TestSuite, []postgres.TestCase, error) {
	return []postgres.TestSuite{}, []postgres.TestCase{f.tc}, nil
}
func (f *catalogHandlerStore) UpdateSuite(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateSuiteInput, _, _ string) (*postgres.TestSuite, error) {
	if f.suite.ID != id {
		return nil, postgres.ErrNotFound
	}
	if in.Name != nil {
		f.suite.Name = *in.Name
	}
	return &f.suite, nil
}
func (f *catalogHandlerStore) DeleteSuite(_ context.Context, _, id uuid.UUID, _, _ string) error {
	if f.suite.ID != id {
		return postgres.ErrNotFound
	}
	return nil
}
func (f *catalogHandlerStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, projectID *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if projectID != nil && f.suite.ProjectID != *projectID {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}
func (f *catalogHandlerStore) CreateTestCase(_ context.Context, tenantID uuid.UUID, in postgres.CreateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	f.tc = postgres.TestCase{
		TenantID: tenantID, ID: uuid.New(), ProjectID: in.ProjectID, ProjectKey: f.project.Key,
		SuiteID: in.SuiteID, Code: "TC-" + f.project.Key + "-1", Title: in.Title, Description: in.Description,
		Preconditions: in.Preconditions, Steps: in.Steps, ExpectedResult: in.ExpectedResult,
		Priority: in.Priority, Status: in.Status, AutomationKey: in.AutomationKey, Tags: in.Tags, Version: 1,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	if f.tc.Steps == nil {
		f.tc.Steps = []postgres.TestStep{}
	}
	if f.tc.Tags == nil {
		f.tc.Tags = []string{}
	}
	f.revs = []postgres.TestCaseRevision{{
		ID: uuid.New(), TestCaseID: f.tc.ID, Revision: 1, Snapshot: map[string]any{"title": f.tc.Title},
		ChangedAt: time.Now().UTC(), ChangedBy: in.CreatedBy,
	}}
	return &f.tc, nil
}
func (f *catalogHandlerStore) ListProjectTags(context.Context, uuid.UUID, uuid.UUID, postgres.ListProjectTagsParams) ([]postgres.ProjectTag, error) {
	return []postgres.ProjectTag{}, nil
}

func (f *catalogHandlerStore) ListTestCases(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestCasesParams) ([]postgres.TestCase, string, error) {
	return []postgres.TestCase{f.tc}, "", nil
}
func (f *catalogHandlerStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error) {
	if f.tc.Code != ref && f.tc.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if !includeDeleted && f.tc.DeletedAt != nil {
		return nil, postgres.ErrNotFound
	}
	c := f.tc
	return &c, nil
}
func (f *catalogHandlerStore) ListTestCaseRevisions(context.Context, uuid.UUID, string) ([]postgres.TestCaseRevision, error) {
	return f.revs, nil
}
func (f *catalogHandlerStore) UpdateTestCase(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	if f.tc.ID != id {
		return nil, postgres.ErrNotFound
	}
	if f.tc.Version != in.ExpectedVersion {
		return nil, postgres.ErrVersionConflict
	}
	if in.Title != nil {
		f.tc.Title = *in.Title
	}
	f.tc.Version++
	f.revs = append(f.revs, postgres.TestCaseRevision{
		ID: uuid.New(), TestCaseID: f.tc.ID, Revision: f.tc.Version, Snapshot: map[string]any{"title": f.tc.Title},
		ChangedAt: time.Now().UTC(), ChangedBy: in.UpdatedBy,
	})
	return &f.tc, nil
}
func (f *catalogHandlerStore) DeleteTestCase(_ context.Context, _, id uuid.UUID, actor, _ string) error {
	if f.tc.ID != id || f.tc.DeletedAt != nil {
		return postgres.ErrNotFound
	}
	now := time.Now().UTC()
	f.tc.DeletedAt = &now
	f.tc.DeletedBy = &actor
	return nil
}

// AuthStore methods unused by catalog handlers but required if shared — catalog uses CatalogService only.

func TestCatalogHTTPHandlers(t *testing.T) {
	t.Parallel()
	store := &catalogHandlerStore{}
	catalog := &service.CatalogService{Store: store}
	tenantID := uuid.New()
	tokenID := uuid.New()
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: tenantID, ID: tokenID, Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}}
	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Catalog: catalog},
		&OperatorAPI{},
		Options{OperatorKey: "op-key", Tokens: lookup},
	)

	// create project
	rec := doJSON(t, mux, http.MethodPost, "/v1/projects", secret, map[string]any{
		"key": "TMS", "name": "Test", "description": "d",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", rec.Code, rec.Body.String())
	}
	// conflict
	rec = doJSON(t, mux, http.MethodPost, "/v1/projects", secret, map[string]any{
		"key": "DUP", "name": "x",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("dup project: %d", rec.Code)
	}
	// invalid key
	rec = doJSON(t, mux, http.MethodPost, "/v1/projects", secret, map[string]any{
		"key": "bad", "name": "x",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad key: %d", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodGet, "/v1/projects", secret, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "TMS") {
		t.Fatalf("list projects: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/projects/TMS", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get project: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodPatch, "/v1/projects/TMS", secret, map[string]any{"name": "TMS2"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "TMS2") {
		t.Fatalf("patch project: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", secret, map[string]any{"name": "Root"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create suite: %d %s", rec.Code, rec.Body.String())
	}
	var suite struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	mustDecodeBody(t, rec, &suite)

	rec = doJSON(t, mux, http.MethodGet, "/v1/projects/TMS/suites", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list suites: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/suites/"+suite.Code+"?include_descendants=true", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get suite: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodPatch, "/v1/suites/"+suite.Code, secret, map[string]any{"name": "Root2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch suite: %d", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", secret, map[string]any{
		"title":     "Case",
		"steps":     []map[string]string{{"action": "a", "expected": "e"}},
		"tags":      []string{" t ", "t"},
		"suite_ref": suite.Code,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create case: %d %s", rec.Code, rec.Body.String())
	}
	var tc struct {
		ID      string `json:"id"`
		Code    string `json:"code"`
		Version int    `json:"version"`
	}
	mustDecodeBody(t, rec, &tc)

	rec = doJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list cases: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tc.Code, secret, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("etag") == "" && rec.Header().Get("Etag") == "" {
		t.Fatalf("get case: %d etag=%q", rec.Code, rec.Header().Get("etag"))
	}
	rec = doJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tc.Code+"/revisions", secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revisions: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+tc.Code, secret, map[string]any{
		"version": tc.Version, "title": "Case2",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch case: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+tc.Code, secret, map[string]any{
		"version": 1, "title": "stale",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale patch: %d", rec.Code)
	}

	rec = doJSON(t, mux, http.MethodDelete, "/v1/suites/"+suite.Code, secret, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete suite: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+tc.Code, secret, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete case: %d", rec.Code)
	}
	rec = doJSON(t, mux, http.MethodDelete, "/v1/projects/TMS", secret, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete project: %d", rec.Code)
	}

	// unauthorized
	rec = doJSON(t, mux, http.MethodGet, "/v1/projects", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth: %d", rec.Code)
	}
}

func doJSON(t *testing.T, mux http.Handler, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func mustDecodeBody(t *testing.T, rec *httptest.ResponseRecorder, dest any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(dest); err != nil {
		t.Fatal(err)
	}
}
