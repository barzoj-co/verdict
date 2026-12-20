package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type runFakeStore struct {
	project   *postgres.Project
	suite     *postgres.TestSuite
	run       *postgres.TestRun
	results   []postgres.TestResult
	createIn  *postgres.CreateTestRunInput
	submitIn  []postgres.SubmitTestResultInput
	createErr error
	ingestErr error
	submitErr error
	getErr    error
}

func (f *runFakeStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, _ bool) (*postgres.Project, error) {
	if f.project == nil || f.project.Key != key {
		return nil, postgres.ErrNotFound
	}
	return f.project, nil
}

func (f *runFakeStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, _ *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite == nil || (f.suite.Code != ref && f.suite.ID.String() != ref) {
		return nil, postgres.ErrNotFound
	}
	return f.suite, nil
}

func (f *runFakeStore) CreateTestRun(_ context.Context, _ uuid.UUID, in postgres.CreateTestRunInput, _, _ string) (*postgres.TestRun, error) {
	f.createIn = &in
	if f.createErr != nil {
		return nil, f.createErr
	}
	out := *f.run
	out.ScopeKind = in.ScopeKind
	out.Source = in.Source
	out.Name = in.Name
	return &out, nil
}

func (f *runFakeStore) GetTestRun(_ context.Context, _, runID uuid.UUID) (*postgres.TestRun, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.run == nil || f.run.ID != runID {
		return nil, postgres.ErrNotFound
	}
	out := *f.run
	return &out, nil
}

func (f *runFakeStore) ListTestRuns(_ context.Context, _, _ uuid.UUID, _ postgres.ListTestRunsParams) ([]postgres.TestRun, string, error) {
	if f.run == nil {
		return nil, "", nil
	}
	return []postgres.TestRun{*f.run}, "", nil
}

func (f *runFakeStore) FinishTestRun(_ context.Context, _, runID uuid.UUID, _, _ string) (*postgres.TestRun, error) {
	if f.run == nil || f.run.ID != runID {
		return nil, postgres.ErrNotFound
	}
	out := *f.run
	out.Status = "finished"
	return &out, nil
}

func (f *runFakeStore) SubmitTestResults(_ context.Context, _, _ uuid.UUID, items []postgres.SubmitTestResultInput) ([]postgres.TestResult, error) {
	f.submitIn = items
	if f.submitErr != nil {
		return nil, f.submitErr
	}
	out := make([]postgres.TestResult, 0, len(items))
	for _, it := range items {
		r := postgres.TestResult{
			ID:        uuid.New(),
			Status:    it.Status,
			Reporter:  it.Reporter,
			IsCurrent: true,
		}
		if it.CaseID != nil {
			r.CaseID = *it.CaseID
		}
		out = append(out, r)
	}
	return out, nil
}

func (f *runFakeStore) ListTestResults(_ context.Context, _, _ uuid.UUID, _ postgres.ListTestResultsParams) ([]postgres.TestResult, string, error) {
	return f.results, "", nil
}

func (f *runFakeStore) IngestReport(_ context.Context, _ uuid.UUID, _ postgres.IngestReportInput) (*postgres.IngestReportResult, error) {
	if f.ingestErr != nil {
		return nil, f.ingestErr
	}
	return &postgres.IngestReportResult{}, nil
}

func (f *runFakeStore) CreateTestRunAndIngestReport(_ context.Context, _ uuid.UUID, runIn postgres.CreateTestRunInput, _ postgres.IngestReportInput, _, _ string) (*postgres.TestRun, *postgres.IngestReportResult, error) {
	f.createIn = &runIn
	if f.createErr != nil {
		return nil, nil, f.createErr
	}
	if f.ingestErr != nil {
		return nil, nil, f.ingestErr
	}
	out := *f.run
	out.ScopeKind = runIn.ScopeKind
	out.Source = runIn.Source
	out.Name = runIn.Name
	return &out, &postgres.IngestReportResult{RunID: out.ID}, nil
}

func (f *runFakeStore) ListUnmappedResults(_ context.Context, _, _ uuid.UUID, _ postgres.ListUnmappedResultsParams) ([]postgres.UnmappedResult, string, error) {
	return nil, "", nil
}

func (f *runFakeStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, includeDeleted bool) (*postgres.Project, error) {
	if f.project == nil || f.project.ID != id {
		return nil, postgres.ErrNotFound
	}
	if !includeDeleted && f.project.DeletedAt != nil {
		return nil, postgres.ErrNotFound
	}
	return f.project, nil
}

func (f *runFakeStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, _ string, _ bool) (*postgres.TestCase, error) {
	if f.project == nil {
		return nil, postgres.ErrNotFound
	}
	return &postgres.TestCase{ID: uuid.New(), ProjectID: f.project.ID, Code: "TC-TMS-1", Title: "t"}, nil
}

func (f *runFakeStore) ListCaseHistory(_ context.Context, _, _ uuid.UUID, _ postgres.ListCaseHistoryParams) ([]postgres.CaseHistoryEntry, error) {
	return nil, nil
}

func (f *runFakeStore) ListFailingTests(_ context.Context, _, _ uuid.UUID, _ postgres.ListFailingTestsParams) ([]postgres.FailingTestCase, error) {
	return nil, nil
}

func (f *runFakeStore) ListFlakyTests(_ context.Context, _, _ uuid.UUID, _ postgres.ListFlakyTestsParams) ([]postgres.FlakyTestCase, error) {
	return nil, nil
}

func TestRunServiceScopesAndReporter(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	runID := uuid.New()
	caseID := uuid.New()
	store := &runFakeStore{
		project: &postgres.Project{ID: projectID, Key: "TMS"},
		suite:   &postgres.TestSuite{ID: uuid.New(), ProjectID: projectID, Code: "TS-TMS-1"},
		run:     &postgres.TestRun{ID: runID, ProjectID: projectID, Source: "manual", Status: "running"},
	}
	svc := &service.RunService{Store: store}

	ro := &auth.Principal{TenantID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRO}}
	rw := &auth.Principal{TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRW}}
	ci := &auth.Principal{TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI, Scopes: []auth.Scope{auth.ScopeCIIngest}}
	human := &auth.Principal{TenantID: uuid.New(), Name: "human", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAgentRW}}

	if _, err := svc.CreateTestRun(ctx, ro, "TMS", service.CreateTestRunInput{Name: "n", Source: "manual"}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("ro create: %v", err)
	}
	if _, err := svc.CreateTestRun(ctx, ci, "TMS", service.CreateTestRunInput{Name: "n", Source: "manual"}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("ci manual: %v", err)
	}
	if _, err := svc.CreateTestRun(ctx, ci, "TMS", service.CreateTestRunInput{Name: "n", Source: "ci"}); err != nil {
		t.Fatalf("ci create: %v", err)
	}
	suiteRef := "TS-TMS-1"
	if _, err := svc.CreateTestRun(ctx, rw, "TMS", service.CreateTestRunInput{Name: "n", Source: "manual", SuiteRef: &suiteRef}); err != nil {
		t.Fatalf("rw suite create: %v", err)
	}
	if store.createIn == nil || store.createIn.ScopeKind != "suite" {
		t.Fatalf("scope: %+v", store.createIn)
	}

	if _, err := svc.GetTestRun(ctx, ci, runID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("ci read: %v", err)
	}
	if _, err := svc.GetTestRun(ctx, ro, runID); err != nil {
		t.Fatalf("ro read: %v", err)
	}

	if _, err := svc.SubmitResults(ctx, human, runID, []service.SubmitResultInput{{
		CaseID: &caseID, Status: "passed",
	}}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(store.submitIn) != 1 || store.submitIn[0].Reporter != "human" {
		t.Fatalf("reporter: %+v", store.submitIn)
	}

	if _, err := svc.SubmitResults(ctx, rw, runID, []service.SubmitResultInput{{
		CaseID: &caseID, Status: "nope",
	}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid status: %v", err)
	}

	store.submitErr = postgres.ErrOutsideSnapshot
	if _, err := svc.SubmitResults(ctx, rw, runID, []service.SubmitResultInput{{
		CaseID: &caseID, Status: "passed",
	}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("outside snapshot: %v", err)
	}

	if _, err := svc.CreateTestRun(ctx, rw, "TMS", service.CreateTestRunInput{
		Name: "x", Source: "manual", SuiteRef: &suiteRef, CaseIDs: []uuid.UUID{caseID},
	}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("multi scope: %v", err)
	}
	if _, err := svc.CreateTestRun(ctx, rw, "TMS", service.CreateTestRunInput{
		Name: "empty-cases", Source: "manual", CaseIDsSet: true,
	}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("empty case_ids: %v", err)
	}
	if _, err := svc.CreateTestRun(ctx, rw, "TMS", service.CreateTestRunInput{
		Name: "empty-filter", Source: "manual", FilterSet: true,
	}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("empty filter: %v", err)
	}
}

func TestRunServiceFinishAndList(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	runID := uuid.New()
	store := &runFakeStore{
		project: &postgres.Project{ID: projectID, Key: "TMS"},
		run:     &postgres.TestRun{ID: runID, ProjectID: projectID, Source: "ci", Status: "running"},
	}
	svc := &service.RunService{Store: store}
	ci := &auth.Principal{TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI, Scopes: []auth.Scope{auth.ScopeCIIngest}}
	rw := &auth.Principal{TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRW}}

	if _, err := svc.FinishTestRun(ctx, ci, runID); err != nil {
		t.Fatalf("ci finish ci run: %v", err)
	}
	store.run.Source = "manual"
	if _, err := svc.FinishTestRun(ctx, ci, runID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("ci finish manual: %v", err)
	}
	items, _, err := svc.ListTestRuns(ctx, rw, "TMS", postgres.ListTestRunsParams{})
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %#v", err, items)
	}
}

func TestListCaseHistorySoftDeletedProject(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	now := time.Now().UTC()
	store := &runFakeStore{
		project: &postgres.Project{ID: projectID, Key: "GONE", DeletedAt: &now},
	}
	svc := &service.RunService{Store: store}
	ro := &auth.Principal{TenantID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRO}}

	_, err := svc.ListCaseHistory(ctx, ro, "TC-GONE-1", postgres.ListCaseHistoryParams{})
	if !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("soft-deleted project history: got %v, want ErrNotFound", err)
	}
}
