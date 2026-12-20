package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// RunStore is the persistence surface for test runs, results, and CI ingest.
type RunStore interface {
	GetProjectByKey(ctx context.Context, tenantID uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error)
	ResolveSuiteRef(ctx context.Context, tenantID uuid.UUID, projectID *uuid.UUID, ref string, includeDeleted bool) (*postgres.TestSuite, error)
	CreateTestRun(ctx context.Context, tenantID uuid.UUID, in postgres.CreateTestRunInput, actor, actorType string) (*postgres.TestRun, error)
	GetTestRun(ctx context.Context, tenantID, runID uuid.UUID) (*postgres.TestRun, error)
	ListTestRuns(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListTestRunsParams) ([]postgres.TestRun, string, error)
	FinishTestRun(ctx context.Context, tenantID, runID uuid.UUID, actor, actorType string) (*postgres.TestRun, error)
	SubmitTestResults(ctx context.Context, tenantID, runID uuid.UUID, items []postgres.SubmitTestResultInput) ([]postgres.TestResult, error)
	ListTestResults(ctx context.Context, tenantID, runID uuid.UUID, p postgres.ListTestResultsParams) ([]postgres.TestResult, string, error)
	IngestReport(ctx context.Context, tenantID uuid.UUID, in postgres.IngestReportInput) (*postgres.IngestReportResult, error)
	CreateTestRunAndIngestReport(ctx context.Context, tenantID uuid.UUID, runIn postgres.CreateTestRunInput, ingestIn postgres.IngestReportInput, actor, actorType string) (*postgres.TestRun, *postgres.IngestReportResult, error)
	ListUnmappedResults(ctx context.Context, tenantID, runID uuid.UUID, p postgres.ListUnmappedResultsParams) ([]postgres.UnmappedResult, string, error)
	GetProjectByID(ctx context.Context, tenantID, projectID uuid.UUID, includeDeleted bool) (*postgres.Project, error)
	GetTestCaseByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error)
	ListCaseHistory(ctx context.Context, tenantID, caseID uuid.UUID, p postgres.ListCaseHistoryParams) ([]postgres.CaseHistoryEntry, error)
	ListFailingTests(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListFailingTestsParams) ([]postgres.FailingTestCase, error)
	ListFlakyTests(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListFlakyTestsParams) ([]postgres.FlakyTestCase, error)
}

// RunService implements unified test runs and results (REQ-RUN-001..007).
type RunService struct {
	Store RunStore
}

// CreateTestRunInput is the service create payload.
type CreateTestRunInput struct {
	Name         string
	Source       string
	SuiteRef     *string
	CaseIDs      []uuid.UUID
	CaseIDsSet   bool
	FilterSet    bool
	FilterTags   []string
	FilterStatus *string
	Branch       *string
	CommitSHA    *string
	Release      *string
	PipelineURL  *string
}

// SubmitResultInput is one client-facing result (reporter filled from token).
type SubmitResultInput struct {
	CaseID       *uuid.UUID
	CaseCode     *string
	Status       string
	DurationMs   *int64
	Notes        *string
	ErrorMessage *string
	ArtifactURL  *string
	StepResults  []map[string]any
}

func requireRunRead(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !auth.CanReadCatalog(p.Scopes) {
		return ErrForbidden
	}
	return nil
}

func requireRunWrite(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !auth.CanIngestRuns(p.Scopes) {
		return ErrForbidden
	}
	return nil
}

func reporterFromPrincipal(p *auth.Principal) string {
	switch p.ActorType {
	case auth.ActorHuman:
		return "human"
	case auth.ActorCI:
		return "ci"
	default:
		return "agent"
	}
}

func trimOpt(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

// CreateTestRun creates a run and freezes its expected case set.
func (s *RunService) CreateTestRun(ctx context.Context, p *auth.Principal, projectKey string, in CreateTestRunInput) (*postgres.TestRun, error) {
	if err := requireRunWrite(p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name required", ErrInvalid)
	}
	source := strings.TrimSpace(in.Source)
	if source != "manual" && source != "ci" {
		return nil, fmt.Errorf("%w: source must be manual or ci", ErrInvalid)
	}
	// ci:ingest may only create CI runs.
	if auth.HasScope(p.Scopes, auth.ScopeCIIngest) && !auth.HasAnyScope(p.Scopes, auth.ScopeAgentRW, auth.ScopeAdmin) {
		if source != "ci" {
			return nil, fmt.Errorf("%w: ci:ingest may only create source=ci runs", ErrForbidden)
		}
	}

	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, projectKey, false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}

	suiteRef := trimOpt(in.SuiteRef)
	hasSuite := suiteRef != nil
	hasCases := in.CaseIDsSet || len(in.CaseIDs) > 0
	hasFilter := in.FilterSet || len(in.FilterTags) > 0 || in.FilterStatus != nil
	nScopes := 0
	if hasSuite {
		nScopes++
	}
	if hasCases {
		nScopes++
	}
	if hasFilter {
		nScopes++
	}
	if nScopes > 1 {
		return nil, fmt.Errorf("%w: provide at most one of suite_ref, case_ids, or filter", ErrInvalid)
	}

	storeIn := postgres.CreateTestRunInput{
		ProjectID:   proj.ID,
		Name:        name,
		Source:      source,
		Branch:      trimOpt(in.Branch),
		CommitSHA:   trimOpt(in.CommitSHA),
		Release:     trimOpt(in.Release),
		PipelineURL: trimOpt(in.PipelineURL),
		ScopeFilter: map[string]any{},
	}

	switch {
	case hasSuite:
		suite, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &proj.ID, *suiteRef, false)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if suite.ProjectID != proj.ID {
			return nil, ErrNotFound
		}
		storeIn.ScopeKind = "suite"
		id := suite.ID
		storeIn.SuiteID = &id
	case hasCases:
		if len(in.CaseIDs) == 0 {
			return nil, fmt.Errorf("%w: case_ids must be non-empty", ErrInvalid)
		}
		storeIn.ScopeKind = "cases"
		storeIn.CaseIDs = append([]uuid.UUID(nil), in.CaseIDs...)
	case hasFilter:
		storeIn.ScopeKind = "filter"
		tags := normalizeTags(in.FilterTags)
		storeIn.FilterTags = tags
		filter := map[string]any{}
		if len(tags) > 0 {
			filter["tags"] = tags
		}
		if in.FilterStatus != nil {
			st := strings.TrimSpace(*in.FilterStatus)
			if st == "" {
				return nil, fmt.Errorf("%w: filter.status invalid", ErrInvalid)
			}
			storeIn.FilterStatus = st
			filter["status"] = st
		}
		if len(tags) == 0 && storeIn.FilterStatus == "" {
			return nil, fmt.Errorf("%w: filter requires tags or status", ErrInvalid)
		}
		storeIn.ScopeFilter = filter
	default:
		storeIn.ScopeKind = "project"
	}

	out, err := s.Store.CreateTestRun(ctx, p.TenantID, storeIn, p.Name, string(p.ActorType))
	return out, mapRunStoreErr(err)
}

// GetTestRun returns a run with summary counts.
func (s *RunService) GetTestRun(ctx context.Context, p *auth.Principal, runID uuid.UUID) (*postgres.TestRun, error) {
	if err := requireRunRead(p); err != nil {
		return nil, err
	}
	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		return nil, ErrNotFound
	}
	return run, nil
}

// ListTestRuns lists runs for a project.
func (s *RunService) ListTestRuns(ctx context.Context, p *auth.Principal, projectKey string, params postgres.ListTestRunsParams) ([]postgres.TestRun, string, error) {
	if err := requireRunRead(p); err != nil {
		return nil, "", err
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, projectKey, false)
	if err != nil {
		return nil, "", mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, "", ErrNotFound
	}
	items, next, err := s.Store.ListTestRuns(ctx, p.TenantID, proj.ID, params)
	return items, next, mapStoreErr(err)
}

// FinishTestRun marks a run finished.
func (s *RunService) FinishTestRun(ctx context.Context, p *auth.Principal, runID uuid.UUID) (*postgres.TestRun, error) {
	if err := requireRunWrite(p); err != nil {
		return nil, err
	}
	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		return nil, ErrNotFound
	}
	// ci:ingest may only finish CI runs.
	if auth.HasScope(p.Scopes, auth.ScopeCIIngest) && !auth.HasAnyScope(p.Scopes, auth.ScopeAgentRW, auth.ScopeAdmin) {
		if run.Source != "ci" {
			return nil, ErrForbidden
		}
	}
	out, err := s.Store.FinishTestRun(ctx, p.TenantID, runID, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// SubmitResults submits one or more results atomically.
func (s *RunService) SubmitResults(ctx context.Context, p *auth.Principal, runID uuid.UUID, items []SubmitResultInput) ([]postgres.TestResult, error) {
	if err := requireRunWrite(p); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: items required", ErrInvalid)
	}
	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		return nil, ErrNotFound
	}
	if auth.HasScope(p.Scopes, auth.ScopeCIIngest) && !auth.HasAnyScope(p.Scopes, auth.ScopeAgentRW, auth.ScopeAdmin) {
		if run.Source != "ci" {
			return nil, ErrForbidden
		}
	}

	reporter := reporterFromPrincipal(p)
	storeItems := make([]postgres.SubmitTestResultInput, 0, len(items))
	for _, it := range items {
		status := strings.TrimSpace(it.Status)
		if status == "" {
			return nil, fmt.Errorf("%w: status required", ErrInvalid)
		}
		switch status {
		case "passed", "failed", "skipped", "blocked", "error":
		default:
			return nil, fmt.Errorf("%w: invalid status %q", ErrInvalid, status)
		}
		var caseCode string
		if it.CaseCode != nil {
			caseCode = strings.TrimSpace(*it.CaseCode)
		}
		if (it.CaseID == nil || *it.CaseID == uuid.Nil) && caseCode == "" {
			return nil, fmt.Errorf("%w: case_id or case_code required", ErrInvalid)
		}
		storeItems = append(storeItems, postgres.SubmitTestResultInput{
			CaseID:       it.CaseID,
			CaseCode:     caseCode,
			Status:       status,
			DurationMs:   it.DurationMs,
			Notes:        trimOpt(it.Notes),
			ErrorMessage: trimOpt(it.ErrorMessage),
			ArtifactURL:  trimOpt(it.ArtifactURL),
			StepResults:  it.StepResults,
			Reporter:     reporter,
			Actor:        p.Name,
			ActorType:    string(p.ActorType),
		})
	}
	out, err := s.Store.SubmitTestResults(ctx, p.TenantID, runID, storeItems)
	return out, mapRunStoreErr(err)
}

// ListTestResults lists results for a run.
func (s *RunService) ListTestResults(ctx context.Context, p *auth.Principal, runID uuid.UUID, params postgres.ListTestResultsParams) ([]postgres.TestResult, string, error) {
	if err := requireRunRead(p); err != nil {
		return nil, "", err
	}
	run, err := s.Store.GetTestRun(ctx, p.TenantID, runID)
	if err != nil {
		return nil, "", mapStoreErr(err)
	}
	if !p.AllowedProject(run.ProjectID) {
		return nil, "", ErrNotFound
	}
	items, next, err := s.Store.ListTestResults(ctx, p.TenantID, runID, params)
	return items, next, mapStoreErr(err)
}

// ListCaseHistory returns per-case results across runs (REQ-VIS-002).
func (s *RunService) ListCaseHistory(ctx context.Context, p *auth.Principal, caseRef string, params postgres.ListCaseHistoryParams) ([]postgres.CaseHistoryEntry, error) {
	if err := requireRunRead(p); err != nil {
		return nil, err
	}
	tc, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, strings.TrimSpace(caseRef), false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(tc.ProjectID) {
		return nil, ErrNotFound
	}
	// Children of soft-deleted projects are 404 (same as GetTestCase).
	if _, err := s.Store.GetProjectByID(ctx, p.TenantID, tc.ProjectID, false); err != nil {
		return nil, mapStoreErr(err)
	}
	items, err := s.Store.ListCaseHistory(ctx, p.TenantID, tc.ID, params)
	return items, mapStoreErr(err)
}

// ListFailingTests lists cases whose latest result is failed or error (REQ-VIS-003).
func (s *RunService) ListFailingTests(ctx context.Context, p *auth.Principal, projectKey string, params postgres.ListFailingTestsParams) ([]postgres.FailingTestCase, error) {
	if err := requireRunRead(p); err != nil {
		return nil, err
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, projectKey, false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}
	items, err := s.Store.ListFailingTests(ctx, p.TenantID, proj.ID, params)
	return items, mapStoreErr(err)
}

// ListFlakyTests lists cases with both passed and failed/error in a window (REQ-VIS-004).
func (s *RunService) ListFlakyTests(ctx context.Context, p *auth.Principal, projectKey string, params postgres.ListFlakyTestsParams) ([]postgres.FlakyTestCase, error) {
	if err := requireRunRead(p); err != nil {
		return nil, err
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, projectKey, false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}
	items, err := s.Store.ListFlakyTests(ctx, p.TenantID, proj.ID, params)
	return items, mapStoreErr(err)
}

func mapRunStoreErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, postgres.ErrOutsideSnapshot):
		return fmt.Errorf("%w: case is not in the run frozen snapshot", ErrInvalid)
	case errors.Is(err, postgres.ErrInvalidResultStatus):
		return fmt.Errorf("%w: invalid status", ErrInvalid)
	default:
		return mapStoreErr(err)
	}
}
