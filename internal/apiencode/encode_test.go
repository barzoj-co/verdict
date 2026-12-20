package apiencode

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestMapCatalogAndRunShapes(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	projID := uuid.New()
	suiteID := uuid.New()
	caseID := uuid.New()
	runID := uuid.New()
	resultID := uuid.New()
	superseded := uuid.New()
	parent := uuid.New()
	deleted := now
	actor := "actor"
	auto := "e2e.key"
	branch := "main"
	sha := "abc"
	release := "1.0"
	pipeline := "https://example.test/p"
	dur := int64(12)
	notes := "n"
	errMsg := "e"
	artifact := "https://example.test/a"

	proj := MapProject(postgres.Project{
		ID: projID, Key: "TMS", Name: "TMS", Description: "d",
		CreatedAt: now, CreatedBy: "a", UpdatedAt: now, UpdatedBy: "a",
		DeletedAt: &deleted, DeletedBy: &actor,
	})
	if proj.Key != "TMS" || proj.DeletedBy == nil {
		t.Fatalf("project: %+v", proj)
	}

	suite := MapSuite(postgres.TestSuite{
		ID: suiteID, ProjectID: projID, ProjectKey: "TMS", ParentID: &parent,
		Code: "TS-TMS-1", Name: "s", CreatedAt: now, UpdatedAt: now,
	})
	if suite.ParentId == nil || *suite.ParentId != parent {
		t.Fatalf("suite: %+v", suite)
	}

	tc := MapTestCase(postgres.TestCase{
		ID: caseID, ProjectID: projID, ProjectKey: "TMS", SuiteID: &suiteID,
		Code: "TC-TMS-1", Title: "t", Steps: []postgres.TestStep{{Action: "a", Expected: "e"}},
		Priority: "high", Status: "active", AutomationKey: &auto, Tags: nil, Version: 2,
		CreatedAt: now, UpdatedAt: now,
	})
	if tc.SuiteId == nil || len(tc.Steps) != 1 || len(tc.Tags) != 0 {
		t.Fatalf("case: %+v", tc)
	}

	rev := MapRevision(postgres.TestCaseRevision{
		ID: uuid.New(), TestCaseID: caseID, Revision: 1, Snapshot: nil, ChangedAt: now, ChangedBy: "a",
	})
	if rev.Snapshot == nil {
		t.Fatal("expected empty snapshot map")
	}

	run := MapTestRun(postgres.TestRun{
		ID: runID, ProjectID: projID, ProjectKey: "TMS", SuiteID: &suiteID,
		ScopeKind: "filter", ScopeFilter: map[string]any{"tags": []any{"mcp", 1}, "status": "active"},
		Name: "run", Source: "manual", Status: "running", StartedAt: now, CreatedBy: "a",
		Branch: &branch, CommitSHA: &sha, Release: &release, PipelineURL: &pipeline,
		Summary: postgres.TestRunSummary{
			Expected: 2, Untested: 1, NotRun: 1,
			UntestedCases: []postgres.UntestedCase{{CaseID: caseID, CaseCode: "TC-TMS-1"}},
		},
	})
	if run.SuiteId == nil || run.ScopeFilter == nil || run.ScopeFilter.Tags == nil || len(*run.ScopeFilter.Tags) != 1 {
		t.Fatalf("run filter []any: %+v", run)
	}
	run2 := MapTestRun(postgres.TestRun{
		ID: runID, ProjectID: projID, ProjectKey: "TMS", ScopeKind: "filter",
		ScopeFilter: map[string]any{"tags": []string{"x"}},
		Name:        "run2", Source: "ci", Status: "finished", StartedAt: now, CreatedBy: "a",
	})
	if run2.ScopeFilter == nil || run2.ScopeFilter.Tags == nil || (*run2.ScopeFilter.Tags)[0] != "x" {
		t.Fatalf("run filter []string: %+v", run2)
	}

	res := MapTestResult(postgres.TestResult{
		ID: resultID, RunID: runID, CaseID: caseID, CaseCode: "TC-TMS-1",
		Status: "failed", DurationMs: &dur, Notes: &notes, ErrorMessage: &errMsg, ArtifactURL: &artifact,
		Reporter: "agent", OccurrenceCount: 0, IsCurrent: true, SupersededBy: &superseded, CreatedAt: now,
		StepResults: []map[string]any{
			{"index": float64(1), "status": "failed", "notes": "step"},
			{"index": int32(2), "status": "passed"},
			{"index": 3, "status": "skipped", "notes": "n3"},
		},
	})
	if res.OccurrenceCount != 1 || res.SupersededBy == nil || res.StepResults == nil || len(*res.StepResults) != 3 {
		t.Fatalf("result: %+v", res)
	}

	hist := MapCaseHistoryEntry(postgres.CaseHistoryEntry{
		RunID: runID, Source: "manual", Branch: &branch, CommitSHA: &sha,
		Status: "passed", Reporter: "agent", RecordedAt: now,
	})
	if hist.RunId != runID {
		t.Fatalf("history: %+v", hist)
	}
	fail := MapFailingTestCase(postgres.FailingTestCase{
		CaseID: caseID, CaseCode: "TC-TMS-1", Title: "t", LatestStatus: "failed",
		RunID: runID, Branch: &branch, RecordedAt: now,
	})
	if fail.LatestStatus != "failed" {
		t.Fatalf("failing: %+v", fail)
	}
	flaky := MapFlakyTestCase(postgres.FlakyTestCase{
		CaseID: caseID, CaseCode: "TC-TMS-1", Title: "t", Window: 10,
		PassedCount: 2, FailedCount: 1, Statuses: []string{"passed", "failed"},
	})
	if len(flaky.Statuses) != 2 {
		t.Fatalf("flaky: %+v", flaky)
	}
}

func TestMapIssueAndUnmapped(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	ac := "AC1"
	url := "https://example.test/x"
	link := MapIssueLink(postgres.IssueLink{
		ID: uuid.New(), TestCaseID: uuid.New(), TestCaseCode: "TC-A-1",
		Provider: "jira", IssueKey: "A-1", ACID: &ac, URL: &url,
		VerificationStatus: "verified", CreatedAt: now, CreatedBy: "rw",
	})
	if link.Provider != "jira" || link.AcId == nil {
		t.Fatalf("link: %+v", link)
	}

	cov := MapIssueCoverage(postgres.IssueCoverage{
		Provider: "github", IssueKey: "org/repo#1", Branch: "feat",
		Cases: []postgres.IssueCoverageCase{{
			TestCaseID: uuid.New(), TestCaseCode: "TC-A-1", ProjectKey: "A",
			Provider: "github", IssueKey: "org/repo#1", LatestStatus: "failed",
			LastNStatuses: []string{"passed", "failed"},
		}},
		Summary: postgres.IssueCoverageSummary{TotalCases: 1, Failed: 1},
	})
	if cov.Provider == nil || cov.Branch == nil || len(cov.Cases) != 1 || cov.Cases[0].LastNStatuses == nil {
		t.Fatalf("coverage: %+v", cov)
	}
	empty := MapIssueCoverage(postgres.IssueCoverage{IssueKey: "NONE"})
	if empty.Provider != nil || empty.Branch != nil {
		t.Fatalf("empty coverage: %+v", empty)
	}

	sup := uuid.New()
	un := MapUnmappedResult(postgres.UnmappedResult{
		ID: uuid.New(), RunID: uuid.New(), AutomationKey: "k", RawName: "raw",
		Status: "failed", OccurrenceCount: 0, IsCurrent: false, SupersededBy: &sup, CreatedAt: now,
	})
	if un.OccurrenceCount != 1 || un.SupersededBy == nil {
		t.Fatalf("unmapped: %+v", un)
	}
}
