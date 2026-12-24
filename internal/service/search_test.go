package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type searchFakeStore struct {
	project    postgres.Project
	suite      postgres.TestSuite
	cases      []postgres.TestCase
	suites     []postgres.TestSuite
	nextCursor string
	lastCaseP  postgres.SearchTestCasesParams
	lastSuiteP postgres.SearchSuitesParams
	err        error
}

func (f *searchFakeStore) SearchTestCases(_ context.Context, _ uuid.UUID, p postgres.SearchTestCasesParams) ([]postgres.TestCase, string, error) {
	f.lastCaseP = p
	if f.err != nil {
		return nil, "", f.err
	}
	return f.cases, f.nextCursor, nil
}
func (f *searchFakeStore) SearchSuites(_ context.Context, _ uuid.UUID, p postgres.SearchSuitesParams) ([]postgres.TestSuite, string, error) {
	f.lastSuiteP = p
	if f.err != nil {
		return nil, "", f.err
	}
	return f.suites, f.nextCursor, nil
}
func (f *searchFakeStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error) {
	if f.project.Key != key || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *searchFakeStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, includeDeleted bool) (*postgres.Project, error) {
	if f.project.ID != id || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *searchFakeStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, projectID *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if projectID != nil && f.suite.ProjectID != *projectID {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}

func TestSearchServiceScopesAndFilters(t *testing.T) {
	t.Parallel()
	projID := uuid.New()
	suiteID := uuid.New()
	store := &searchFakeStore{
		project: postgres.Project{ID: projID, Key: "TMS", Name: "TMS"},
		suite: postgres.TestSuite{
			ID: suiteID, ProjectID: projID, ProjectKey: "TMS", Code: "TS-TMS-1", Name: "Root",
			UpdatedAt: time.Now().UTC(),
		},
		cases: []postgres.TestCase{{
			ID: uuid.New(), ProjectID: projID, ProjectKey: "TMS", Code: "TC-TMS-1", Title: "t",
			Steps: []postgres.TestStep{}, Tags: []string{}, Version: 1,
		}},
		suites: []postgres.TestSuite{{
			ID: suiteID, ProjectID: projID, ProjectKey: "TMS", Code: "TS-TMS-1", Name: "Root",
		}},
		nextCursor: "next",
	}
	svc := &SearchService{Store: store}
	admin := &auth.Principal{
		TenantID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}

	t.Run("ci_ingest_forbidden", func(t *testing.T) {
		ci := &auth.Principal{
			TenantID: admin.TenantID, Name: "ci", ActorType: auth.ActorCI,
			Scopes: []auth.Scope{auth.ScopeCIIngest},
		}
		if _, _, err := svc.SearchTestCases(context.Background(), ci, SearchTestCasesInput{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("got %v", err)
		}
		if _, _, err := svc.SearchSuites(context.Background(), ci, SearchSuitesInput{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid_status", func(t *testing.T) {
		_, _, err := svc.SearchTestCases(context.Background(), admin, SearchTestCasesInput{Status: "nope"})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid_provider", func(t *testing.T) {
		_, _, err := svc.SearchTestCases(context.Background(), admin, SearchTestCasesInput{Provider: "Bad"})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("project_and_suite_filters", func(t *testing.T) {
		desc := false
		hasAuto := true
		items, next, err := svc.SearchTestCases(context.Background(), admin, SearchTestCasesInput{
			Q: "signup", Project: "TMS", Suite: "TS-TMS-1", IncludeDescendants: &desc,
			Status: "active", Tags: []string{"smoke"}, IssueKey: "ANDR-17", Provider: "jira",
			HasAutomation: &hasAuto, Limit: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || next != "next" {
			t.Fatalf("items=%d next=%q", len(items), next)
		}
		if store.lastCaseP.ProjectID == nil || *store.lastCaseP.ProjectID != projID {
			t.Fatal("project filter missing")
		}
		if store.lastCaseP.SuiteID == nil || *store.lastCaseP.SuiteID != suiteID {
			t.Fatal("suite filter missing")
		}
		if store.lastCaseP.IncludeDescendants {
			t.Fatal("include_descendants should be false")
		}
		if store.lastCaseP.HasAutomation == nil || !*store.lastCaseP.HasAutomation {
			t.Fatal("has_automation")
		}
	})

	t.Run("project_uuid_and_restriction", func(t *testing.T) {
		restricted := &auth.Principal{
			TenantID: admin.TenantID, Name: "ro", ActorType: auth.ActorAgent,
			Scopes: []auth.Scope{auth.ScopeAgentRO}, ProjectIDs: []uuid.UUID{projID},
		}
		_, _, err := svc.SearchSuites(context.Background(), restricted, SearchSuitesInput{
			Q: "TS-TMS", Project: projID.String(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if !store.lastSuiteP.Restrict || len(store.lastSuiteP.AllowedIDs) != 1 {
			t.Fatalf("restrict=%v allowed=%v", store.lastSuiteP.Restrict, store.lastSuiteP.AllowedIDs)
		}
	})

	t.Run("disallowed_project_404", func(t *testing.T) {
		restricted := &auth.Principal{
			TenantID: admin.TenantID, Name: "ro", ActorType: auth.ActorAgent,
			Scopes: []auth.Scope{auth.ScopeAgentRO}, ProjectIDs: []uuid.UUID{uuid.New()},
		}
		_, _, err := svc.SearchTestCases(context.Background(), restricted, SearchTestCasesInput{Project: "TMS"})
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("nil_principal", func(t *testing.T) {
		_, _, err := svc.SearchTestCases(context.Background(), nil, SearchTestCasesInput{})
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("got %v", err)
		}
	})
}
