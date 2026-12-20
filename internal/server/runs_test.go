package server

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type runHandlerStore struct {
	run       *postgres.TestRun
	results   []postgres.TestResult
	submitErr error
	getErr    error
}

func (f *runHandlerStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, _ bool) (*postgres.Project, error) {
	if f.run == nil || key != f.run.ProjectKey {
		return nil, postgres.ErrNotFound
	}
	return &postgres.Project{ID: f.run.ProjectID, Key: f.run.ProjectKey}, nil
}
func (f *runHandlerStore) ResolveSuiteRef(context.Context, uuid.UUID, *uuid.UUID, string, bool) (*postgres.TestSuite, error) {
	return nil, postgres.ErrNotFound
}
func (f *runHandlerStore) CreateTestRun(_ context.Context, _ uuid.UUID, in postgres.CreateTestRunInput, actor, _ string) (*postgres.TestRun, error) {
	out := *f.run
	out.Name = in.Name
	out.Source = in.Source
	out.ScopeKind = in.ScopeKind
	out.CreatedBy = actor
	out.StartedAt = time.Now().UTC()
	return &out, nil
}
func (f *runHandlerStore) GetTestRun(_ context.Context, _, id uuid.UUID) (*postgres.TestRun, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.run == nil || f.run.ID != id {
		return nil, postgres.ErrNotFound
	}
	out := *f.run
	return &out, nil
}
func (f *runHandlerStore) ListTestRuns(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestRunsParams) ([]postgres.TestRun, string, error) {
	if f.run == nil {
		return nil, "", nil
	}
	return []postgres.TestRun{*f.run}, "next", nil
}
func (f *runHandlerStore) FinishTestRun(_ context.Context, _, id uuid.UUID, _, _ string) (*postgres.TestRun, error) {
	if f.run == nil || f.run.ID != id {
		return nil, postgres.ErrNotFound
	}
	out := *f.run
	out.Status = "finished"
	now := time.Now().UTC()
	out.FinishedAt = &now
	return &out, nil
}
func (f *runHandlerStore) SubmitTestResults(_ context.Context, _, _ uuid.UUID, items []postgres.SubmitTestResultInput) ([]postgres.TestResult, error) {
	if f.submitErr != nil {
		return nil, f.submitErr
	}
	out := make([]postgres.TestResult, 0, len(items))
	for _, it := range items {
		r := postgres.TestResult{
			ID: uuid.New(), RunID: f.run.ID, Status: it.Status, Reporter: it.Reporter,
			IsCurrent: true, CreatedAt: time.Now().UTC(), CaseCode: "TC-TMS-1",
		}
		if it.CaseID != nil {
			r.CaseID = *it.CaseID
		}
		out = append(out, r)
	}
	f.results = out
	return out, nil
}
func (f *runHandlerStore) ListTestResults(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestResultsParams) ([]postgres.TestResult, string, error) {
	return f.results, "", nil
}
func (f *runHandlerStore) IngestReport(context.Context, uuid.UUID, postgres.IngestReportInput) (*postgres.IngestReportResult, error) {
	return &postgres.IngestReportResult{RunID: f.run.ID}, nil
}
func (f *runHandlerStore) CreateTestRunAndIngestReport(_ context.Context, _ uuid.UUID, in postgres.CreateTestRunInput, _ postgres.IngestReportInput, actor, _ string) (*postgres.TestRun, *postgres.IngestReportResult, error) {
	out := *f.run
	out.Name = in.Name
	out.Source = in.Source
	out.ScopeKind = in.ScopeKind
	out.CreatedBy = actor
	return &out, &postgres.IngestReportResult{RunID: out.ID}, nil
}
func (f *runHandlerStore) ListUnmappedResults(context.Context, uuid.UUID, uuid.UUID, postgres.ListUnmappedResultsParams) ([]postgres.UnmappedResult, string, error) {
	return nil, "", nil
}
func (f *runHandlerStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, _ bool) (*postgres.Project, error) {
	if f.run == nil || f.run.ProjectID != id {
		return nil, postgres.ErrNotFound
	}
	return &postgres.Project{ID: id, Key: f.run.ProjectKey}, nil
}
func (f *runHandlerStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestCase, error) {
	return &postgres.TestCase{ID: uuid.New(), ProjectID: f.run.ProjectID, Code: ref, Title: "t"}, nil
}
func (f *runHandlerStore) ListCaseHistory(context.Context, uuid.UUID, uuid.UUID, postgres.ListCaseHistoryParams) ([]postgres.CaseHistoryEntry, error) {
	return nil, nil
}
func (f *runHandlerStore) ListFailingTests(context.Context, uuid.UUID, uuid.UUID, postgres.ListFailingTestsParams) ([]postgres.FailingTestCase, error) {
	return nil, nil
}
func (f *runHandlerStore) ListFlakyTests(context.Context, uuid.UUID, uuid.UUID, postgres.ListFlakyTestsParams) ([]postgres.FlakyTestCase, error) {
	return nil, nil
}

func TestRunHandlersErrorMapping(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	projectID := uuid.New()
	store := &runHandlerStore{run: &postgres.TestRun{
		ID: runID, ProjectID: projectID, ProjectKey: "TMS", Name: "r", Source: "manual",
		Status: "running", ScopeKind: "project", StartedAt: time.Now().UTC(),
		Summary: postgres.TestRunSummary{Expected: 1, Untested: 1, NotRun: 1},
	}}
	svc := &service.RunService{Store: store}
	api := &PublicAPI{Runs: svc}
	rw := &auth.Principal{
		TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}
	ctx := auth.WithPrincipal(context.Background(), rw)

	t.Run("create_401", func(t *testing.T) {
		body := publicapi.CreateTestRunJSONRequestBody{Name: "r", Source: publicapi.VerdictCommonTestRunSourceManual}
		resp, err := api.CreateTestRun(context.Background(), publicapi.CreateTestRunRequestObject{
			ProjectKey: "TMS", Body: &body,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateTestRun401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_nil_body_400", func(t *testing.T) {
		resp, err := api.CreateTestRun(ctx, publicapi.CreateTestRunRequestObject{ProjectKey: "TMS", Body: nil})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateTestRun400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("create_201", func(t *testing.T) {
		body := publicapi.CreateTestRunJSONRequestBody{Name: "r", Source: publicapi.VerdictCommonTestRunSourceManual}
		resp, err := api.CreateTestRun(ctx, publicapi.CreateTestRunRequestObject{ProjectKey: "TMS", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateTestRun201JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("get_ci_403", func(t *testing.T) {
		deny := auth.WithPrincipal(context.Background(), &auth.Principal{
			TenantID: rw.TenantID, Name: "ci", ActorType: auth.ActorCI,
			Scopes: []auth.Scope{auth.ScopeCIIngest},
		})
		resp, err := api.GetTestRun(deny, publicapi.GetTestRunRequestObject{RunId: runID})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetTestRun403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("get_200", func(t *testing.T) {
		resp, err := api.GetTestRun(ctx, publicapi.GetTestRunRequestObject{RunId: runID})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.GetTestRun200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("list_200", func(t *testing.T) {
		resp, err := api.ListTestRuns(ctx, publicapi.ListTestRunsRequestObject{ProjectKey: "TMS"})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.ListTestRuns200JSONResponse)
		if !ok || len(okResp.Items) != 1 || okResp.NextCursor == nil {
			t.Fatalf("got %T %#v", resp, resp)
		}
	})
	t.Run("update_finish_200", func(t *testing.T) {
		body := publicapi.UpdateTestRunJSONRequestBody{Status: publicapi.Finished}
		resp, err := api.UpdateTestRun(ctx, publicapi.UpdateTestRunRequestObject{RunId: runID, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.UpdateTestRun200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("update_bad_status_400", func(t *testing.T) {
		body := publicapi.UpdateTestRunJSONRequestBody{Status: publicapi.Running}
		resp, err := api.UpdateTestRun(ctx, publicapi.UpdateTestRunRequestObject{RunId: runID, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.UpdateTestRun400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("submit_outside_snapshot_400", func(t *testing.T) {
		store.submitErr = postgres.ErrOutsideSnapshot
		defer func() { store.submitErr = nil }()
		caseID := uuid.New()
		body := publicapi.SubmitTestResultJSONRequestBody{
			CaseId: &caseID, Status: publicapi.VerdictCommonTestResultStatusPassed,
		}
		resp, err := api.SubmitTestResult(ctx, publicapi.SubmitTestResultRequestObject{RunId: runID, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.SubmitTestResult400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("submit_201", func(t *testing.T) {
		caseID := uuid.New()
		body := publicapi.SubmitTestResultJSONRequestBody{
			CaseId: &caseID, Status: publicapi.VerdictCommonTestResultStatusPassed,
		}
		resp, err := api.SubmitTestResult(ctx, publicapi.SubmitTestResultRequestObject{RunId: runID, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.SubmitTestResult201JSONResponse)
		if !ok || okResp.Reporter != publicapi.VerdictCommonTestResultReporterAgent {
			t.Fatalf("got %T %#v", resp, resp)
		}
	})
	t.Run("batch_201", func(t *testing.T) {
		caseID := uuid.New()
		body := publicapi.SubmitTestResultsBatchJSONRequestBody{
			Items: []publicapi.SubmitTestResultRequest{{
				CaseId: &caseID, Status: publicapi.VerdictCommonTestResultStatusFailed,
			}},
		}
		resp, err := api.SubmitTestResultsBatch(ctx, publicapi.SubmitTestResultsBatchRequestObject{RunId: runID, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		okResp, ok := resp.(publicapi.SubmitTestResultsBatch201JSONResponse)
		if !ok || len(okResp.Items) != 1 {
			t.Fatalf("got %T %#v", resp, resp)
		}
	})
	t.Run("list_results_200", func(t *testing.T) {
		incl := true
		resp, err := api.ListTestResults(ctx, publicapi.ListTestResultsRequestObject{
			RunId:  runID,
			Params: publicapi.ListTestResultsParams{IncludeSuperseded: &incl},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.ListTestResults200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
	t.Run("nil_service_create_400", func(t *testing.T) {
		bare := &PublicAPI{}
		body := publicapi.CreateTestRunJSONRequestBody{Name: "r", Source: publicapi.VerdictCommonTestRunSourceManual}
		resp, err := bare.CreateTestRun(ctx, publicapi.CreateTestRunRequestObject{ProjectKey: "TMS", Body: &body})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.CreateTestRun400JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})
}
