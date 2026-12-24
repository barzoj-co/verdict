package service

import "github.com/barzoj-co/verdict/internal/store/postgres"

// Domain/store row and query types re-exported so HTTP/MCP transport can depend on
// service without importing internal/store/postgres (ENG-PRIN-3).

type (
	Tenant                    = postgres.Tenant
	APIToken                  = postgres.APIToken
	AuditEntry                = postgres.AuditEntry
	ListAuditLogParams        = postgres.ListAuditLogParams
	Project                   = postgres.Project
	TestSuite                 = postgres.TestSuite
	TestCase                  = postgres.TestCase
	TestCaseRevision          = postgres.TestCaseRevision
	TestStep                  = postgres.TestStep
	ListSuitesParams          = postgres.ListSuitesParams
	ListTestCasesParams       = postgres.ListTestCasesParams
	ProjectTag                = postgres.ProjectTag
	ListProjectTagsParams     = postgres.ListProjectTagsParams
	TestRun                   = postgres.TestRun
	TestResult                = postgres.TestResult
	UnmappedResult            = postgres.UnmappedResult
	UntestedCase              = postgres.UntestedCase
	ListTestRunsParams        = postgres.ListTestRunsParams
	ListTestResultsParams     = postgres.ListTestResultsParams
	ListUnmappedResultsParams = postgres.ListUnmappedResultsParams
	CaseHistoryEntry          = postgres.CaseHistoryEntry
	FailingTestCase           = postgres.FailingTestCase
	FlakyTestCase             = postgres.FlakyTestCase
	ListCaseHistoryParams     = postgres.ListCaseHistoryParams
	ListFailingTestsParams    = postgres.ListFailingTestsParams
	ListFlakyTestsParams      = postgres.ListFlakyTestsParams
	IssueLink                 = postgres.IssueLink
	IssueCoverage             = postgres.IssueCoverage
)
