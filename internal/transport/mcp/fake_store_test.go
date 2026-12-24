package mcp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type memStore struct {
	project postgres.Project
	suite   postgres.TestSuite
	tc      postgres.TestCase
	run     postgres.TestRun
	result  postgres.TestResult
	link    postgres.IssueLink
	next    string
}

func newMemStore() *memStore {
	now := time.Now().UTC()
	projID := uuid.New()
	suiteID := uuid.New()
	caseID := uuid.New()
	runID := uuid.New()
	s := &memStore{next: "cursor-1"}
	s.project = postgres.Project{
		ID: projID, Key: "TMS", Name: "TMS", CreatedAt: now, UpdatedAt: now, CreatedBy: "rw", UpdatedBy: "rw",
	}
	s.suite = postgres.TestSuite{
		ID: suiteID, ProjectID: projID, ProjectKey: "TMS", Code: "TS-TMS-1", Name: "suite",
		CreatedAt: now, UpdatedAt: now, CreatedBy: "rw", UpdatedBy: "rw",
	}
	s.tc = postgres.TestCase{
		ID: caseID, ProjectID: projID, ProjectKey: "TMS", SuiteID: &suiteID,
		Code: "TC-TMS-1", Title: "case", Priority: "medium", Status: "active",
		Steps: []postgres.TestStep{}, Tags: []string{}, Version: 1,
		CreatedAt: now, UpdatedAt: now, CreatedBy: "rw", UpdatedBy: "rw",
	}
	s.run = postgres.TestRun{
		ID: runID, ProjectID: projID, ProjectKey: "TMS", ScopeKind: "project",
		Name: "run", Source: "manual", Status: "running", StartedAt: now, CreatedBy: "rw",
		Summary: postgres.TestRunSummary{Expected: 1, Untested: 1, NotRun: 1},
	}
	s.result = postgres.TestResult{
		ID: uuid.New(), RunID: runID, CaseID: caseID, CaseCode: "TC-TMS-1",
		Status: "passed", Reporter: "agent", OccurrenceCount: 1, IsCurrent: true, CreatedAt: now,
	}
	s.link = postgres.IssueLink{
		ID: uuid.New(), TestCaseID: caseID, TestCaseCode: "TC-TMS-1",
		Provider: "jira", IssueKey: "MCP-1", LinkType: postgres.IssueLinkTypeRequirement,
		VerificationStatus: "unverified", CreatedAt: now, CreatedBy: "rw",
	}
	return s
}

func (s *memStore) CreateProject(context.Context, uuid.UUID, postgres.CreateProjectInput, string, string) (*postgres.Project, error) {
	return &s.project, nil
}
func (s *memStore) ListProjects(context.Context, uuid.UUID, bool, bool, []uuid.UUID) ([]postgres.Project, error) {
	return []postgres.Project{s.project}, nil
}
func (s *memStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, _ bool) (*postgres.Project, error) {
	if key != s.project.Key {
		return nil, postgres.ErrNotFound
	}
	p := s.project
	return &p, nil
}
func (s *memStore) GetProjectByID(_ context.Context, _, id uuid.UUID, _ bool) (*postgres.Project, error) {
	if id != s.project.ID {
		return nil, postgres.ErrNotFound
	}
	p := s.project
	return &p, nil
}
func (s *memStore) UpdateProject(context.Context, uuid.UUID, uuid.UUID, postgres.UpdateProjectInput, string, string) (*postgres.Project, error) {
	return &s.project, nil
}
func (s *memStore) DeleteProject(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return nil
}
func (s *memStore) CreateSuite(context.Context, uuid.UUID, postgres.CreateSuiteInput, string, string) (*postgres.TestSuite, error) {
	return &s.suite, nil
}
func (s *memStore) ListSuites(context.Context, uuid.UUID, uuid.UUID, postgres.ListSuitesParams) ([]postgres.TestSuite, error) {
	return []postgres.TestSuite{s.suite}, nil
}
func (s *memStore) GetSuiteByRef(context.Context, uuid.UUID, string, bool) (*postgres.TestSuite, error) {
	su := s.suite
	return &su, nil
}
func (s *memStore) GetSuiteSubtree(context.Context, uuid.UUID, uuid.UUID, bool) ([]postgres.TestSuite, []postgres.TestCase, error) {
	return []postgres.TestSuite{s.suite}, []postgres.TestCase{s.tc}, nil
}
func (s *memStore) UpdateSuite(context.Context, uuid.UUID, uuid.UUID, postgres.UpdateSuiteInput, string, string) (*postgres.TestSuite, error) {
	return &s.suite, nil
}
func (s *memStore) DeleteSuite(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return nil
}
func (s *memStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, projectID *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if ref != s.suite.Code && ref != s.suite.ID.String() {
		return nil, postgres.ErrNotFound
	}
	if projectID != nil && *projectID != s.suite.ProjectID {
		return nil, postgres.ErrNotFound
	}
	su := s.suite
	return &su, nil
}
func (s *memStore) CreateTestCase(_ context.Context, tenantID uuid.UUID, in postgres.CreateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	s.tc.ID = uuid.New()
	s.tc.TenantID = tenantID
	s.tc.ProjectID = in.ProjectID
	s.tc.Title = in.Title
	s.tc.SuiteID = in.SuiteID
	s.tc.Steps = in.Steps
	s.tc.Tags = in.Tags
	s.tc.Version = 1
	c := s.tc
	return &c, nil
}
func (s *memStore) ListProjectTags(context.Context, uuid.UUID, uuid.UUID, postgres.ListProjectTagsParams) ([]postgres.ProjectTag, error) {
	return []postgres.ProjectTag{}, nil
}

func (s *memStore) ListTestCases(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestCasesParams) ([]postgres.TestCase, string, error) {
	return []postgres.TestCase{s.tc}, "", nil
}
func (s *memStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestCase, error) {
	if ref != s.tc.Code && ref != s.tc.ID.String() {
		return nil, postgres.ErrNotFound
	}
	c := s.tc
	return &c, nil
}
func (s *memStore) ListTestCaseRevisions(context.Context, uuid.UUID, string) ([]postgres.TestCaseRevision, error) {
	return nil, nil
}
func (s *memStore) UpdateTestCase(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	if id != s.tc.ID {
		return nil, postgres.ErrNotFound
	}
	if in.ExpectedVersion != s.tc.Version {
		return nil, postgres.ErrVersionConflict
	}
	if in.Title != nil {
		s.tc.Title = *in.Title
	}
	if in.Steps != nil {
		s.tc.Steps = *in.Steps
	}
	s.tc.Version++
	c := s.tc
	return &c, nil
}
func (s *memStore) DeleteTestCase(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return nil
}

func (s *memStore) SearchTestCases(context.Context, uuid.UUID, postgres.SearchTestCasesParams) ([]postgres.TestCase, string, error) {
	return []postgres.TestCase{s.tc}, s.next, nil
}
func (s *memStore) SearchSuites(context.Context, uuid.UUID, postgres.SearchSuitesParams) ([]postgres.TestSuite, string, error) {
	return []postgres.TestSuite{s.suite}, "", nil
}

func (s *memStore) ListIssueLinks(context.Context, uuid.UUID, string, string) ([]postgres.IssueLink, error) {
	return []postgres.IssueLink{s.link}, nil
}
func (s *memStore) CreateIssueLink(context.Context, uuid.UUID, string, postgres.CreateIssueLinkInput, string, string) (*postgres.CreateIssueLinkResult, error) {
	return &postgres.CreateIssueLinkResult{Link: s.link, Created: true}, nil
}
func (s *memStore) DeleteIssueLink(context.Context, uuid.UUID, string, uuid.UUID, string, string) error {
	return nil
}
func (s *memStore) DistinctProvidersForIssue(context.Context, uuid.UUID, string, string, *string, bool, []uuid.UUID) ([]string, error) {
	return []string{"jira"}, nil
}
func (s *memStore) GetIssueCoverage(_ context.Context, _ uuid.UUID, p postgres.IssueCoverageParams) (*postgres.IssueCoverage, error) {
	return &postgres.IssueCoverage{
		Provider: p.Provider, IssueKey: p.IssueKey, LinkType: p.LinkType, Branch: p.Branch,
		Cases: []postgres.IssueCoverageCase{{
			TestCaseID: s.tc.ID, TestCaseCode: s.tc.Code, ProjectKey: s.project.Key,
			Provider: p.Provider, IssueKey: p.IssueKey, LatestStatus: "not-run",
		}},
		Summary: postgres.IssueCoverageSummary{TotalCases: 1, NotRun: 1},
	}, nil
}

func (s *memStore) CreateTestRun(_ context.Context, _ uuid.UUID, in postgres.CreateTestRunInput, _, _ string) (*postgres.TestRun, error) {
	s.run.ID = uuid.New()
	s.run.Name = in.Name
	s.run.Source = in.Source
	s.run.ScopeKind = in.ScopeKind
	r := s.run
	return &r, nil
}
func (s *memStore) GetTestRun(_ context.Context, _, runID uuid.UUID) (*postgres.TestRun, error) {
	if runID != s.run.ID {
		return nil, postgres.ErrNotFound
	}
	r := s.run
	return &r, nil
}
func (s *memStore) ListTestRuns(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestRunsParams) ([]postgres.TestRun, string, error) {
	return []postgres.TestRun{s.run}, "", nil
}
func (s *memStore) FinishTestRun(context.Context, uuid.UUID, uuid.UUID, string, string) (*postgres.TestRun, error) {
	return &s.run, nil
}
func (s *memStore) SubmitTestResults(context.Context, uuid.UUID, uuid.UUID, []postgres.SubmitTestResultInput) ([]postgres.TestResult, error) {
	return []postgres.TestResult{s.result}, nil
}
func (s *memStore) ListTestResults(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestResultsParams) ([]postgres.TestResult, string, error) {
	return []postgres.TestResult{s.result}, "", nil
}
func (s *memStore) IngestReport(context.Context, uuid.UUID, postgres.IngestReportInput) (*postgres.IngestReportResult, error) {
	return &postgres.IngestReportResult{}, nil
}
func (s *memStore) CreateTestRunAndIngestReport(context.Context, uuid.UUID, postgres.CreateTestRunInput, postgres.IngestReportInput, string, string) (*postgres.TestRun, *postgres.IngestReportResult, error) {
	return &s.run, &postgres.IngestReportResult{}, nil
}
func (s *memStore) ListUnmappedResults(context.Context, uuid.UUID, uuid.UUID, postgres.ListUnmappedResultsParams) ([]postgres.UnmappedResult, string, error) {
	return []postgres.UnmappedResult{{
		ID: uuid.New(), RunID: s.run.ID, AutomationKey: "k", RawName: "raw", Status: "failed",
		OccurrenceCount: 1, IsCurrent: true, CreatedAt: time.Now().UTC(),
	}}, s.next, nil
}
func (s *memStore) ListCaseHistory(context.Context, uuid.UUID, uuid.UUID, postgres.ListCaseHistoryParams) ([]postgres.CaseHistoryEntry, error) {
	return []postgres.CaseHistoryEntry{{
		RunID: s.run.ID, Source: "manual", Status: "passed", Reporter: "agent", RecordedAt: time.Now().UTC(),
	}}, nil
}
func (s *memStore) ListFailingTests(context.Context, uuid.UUID, uuid.UUID, postgres.ListFailingTestsParams) ([]postgres.FailingTestCase, error) {
	return nil, nil
}
func (s *memStore) ListFlakyTests(context.Context, uuid.UUID, uuid.UUID, postgres.ListFlakyTestsParams) ([]postgres.FlakyTestCase, error) {
	return []postgres.FlakyTestCase{{
		CaseID: s.tc.ID, CaseCode: s.tc.Code, Title: s.tc.Title, Window: 10, PassedCount: 1, FailedCount: 1,
		Statuses: []string{"passed", "failed"},
	}}, nil
}
