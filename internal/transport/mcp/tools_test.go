package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func testDeps(store *memStore) Deps {
	return Deps{
		Catalog:    &service.CatalogService{Store: store},
		IssueLinks: &service.IssueLinkService{Store: store},
		Search:     &service.SearchService{Store: store},
		Runs:       &service.RunService{Store: store},
	}
}

func rwCtx() context.Context {
	return auth.WithPrincipal(context.Background(), &auth.Principal{
		TenantID: uuid.New(), TokenID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	})
}

func roCtx() context.Context {
	return auth.WithPrincipal(context.Background(), &auth.Principal{
		TenantID: uuid.New(), TokenID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO},
	})
}

func TestToolHandlersSuccessAndAuthz(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s := &toolServer{deps: testDeps(store)}
	ctx := rwCtx()

	mustOK := func(name string, res *sdkmcp.CallToolResult, out any, err error) {
		t.Helper()
		if err != nil || res != nil || out == nil {
			t.Fatalf("%s: res=%v out=%v err=%v", name, res, out, err)
		}
	}

	res, out, err := s.listProjects(ctx, nil, listProjectsIn{})
	mustOK("list_projects", res, out, err)

	res, out, err = s.searchTestCases(ctx, nil, searchTestCasesIn{Q: "case"})
	mustOK("search_test_cases", res, out, err)
	m, _ := out.(map[string]any)
	if m["next_cursor"] == nil {
		t.Fatalf("expected next_cursor, got %#v", out)
	}

	res, out, err = s.getTestCase(ctx, nil, getTestCaseIn{CaseRef: store.tc.Code})
	mustOK("get_test_case", res, out, err)

	prov := "jira"
	res, out, err = s.getIssueCoverage(ctx, nil, getIssueCoverageIn{IssueKey: "MCP-1", Provider: &prov})
	mustOK("get_issue_coverage", res, out, err)

	res, out, err = s.getRunSummary(ctx, nil, getRunSummaryIn{RunID: store.run.ID.String()})
	mustOK("get_run_summary", res, out, err)
	res, _, err = s.getRunSummary(ctx, nil, getRunSummaryIn{RunID: "not-a-uuid"})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("bad run id: res=%v err=%v", res, err)
	}

	res, out, err = s.getTestCaseHistory(ctx, nil, getTestCaseHistoryIn{CaseRef: store.tc.Code, Branch: "main", Limit: 5})
	mustOK("get_test_case_history", res, out, err)

	res, out, err = s.listUnmappedResults(ctx, nil, listUnmappedResultsIn{RunID: store.run.ID.String()})
	mustOK("list_unmapped_results", res, out, err)
	res, _, err = s.listUnmappedResults(ctx, nil, listUnmappedResultsIn{RunID: "bad"})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("bad unmapped run id")
	}

	res, out, err = s.getFlakyTests(ctx, nil, getFlakyTestsIn{ProjectKey: "TMS", Window: 10, Limit: 5})
	mustOK("get_flaky_tests", res, out, err)

	suite := store.suite.Code
	status := "active"
	res, out, err = s.createTestCase(ctx, nil, createTestCaseIn{
		ProjectKey: "TMS", Title: "created", SuiteRef: &suite, Status: &status,
		Steps: []testStepIn{{Action: "do", Expected: "done"}}, Tags: []string{"mcp"},
	})
	mustOK("create_test_case", res, out, err)

	ver := store.tc.Version
	title := "updated"
	steps := []testStepIn{{Action: "a"}}
	res, out, err = s.updateTestCase(ctx, nil, updateTestCaseIn{CaseRef: store.tc.Code, Version: &ver, Title: &title, Steps: &steps})
	mustOK("update_test_case", res, out, err)

	res, out, err = s.linkIssue(ctx, nil, linkIssueIn{CaseRef: store.tc.Code, Provider: "jira", IssueKey: "MCP-1", LinkType: "requirement"})
	mustOK("link_issue", res, out, err)

	res, out, err = s.createTestRun(ctx, nil, createTestRunIn{
		ProjectKey: "TMS", Name: "mcp-run", Source: "manual", CaseIDs: []string{store.tc.ID.String()},
	})
	mustOK("create_test_run", res, out, err)
	res, _, err = s.createTestRun(ctx, nil, createTestRunIn{
		ProjectKey: "TMS", Name: "bad", Source: "manual", CaseIDs: []string{"nope"},
	})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("bad case id")
	}
	st := "active"
	res, out, err = s.createTestRun(ctx, nil, createTestRunIn{
		ProjectKey: "TMS", Name: "filt", Source: "manual",
		Filter: &createTestRunFilterIn{Tags: []string{"mcp"}, Status: &st},
	})
	mustOK("create_test_run filter", res, out, err)
	res, out, err = s.createTestRun(ctx, nil, createTestRunIn{
		ProjectKey: "TMS", Name: "suite", Source: "manual", SuiteRef: &suite,
	})
	mustOK("create_test_run suite", res, out, err)

	caseID := store.tc.ID.String()
	res, out, err = s.submitTestResult(ctx, nil, submitTestResultIn{RunID: store.run.ID.String(), CaseID: &caseID, Status: "passed"})
	mustOK("submit_test_result", res, out, err)
	code := store.tc.Code
	res, out, err = s.submitTestResult(ctx, nil, submitTestResultIn{RunID: store.run.ID.String(), CaseCode: &code, Status: "failed"})
	mustOK("submit by code", res, out, err)
	res, _, err = s.submitTestResult(ctx, nil, submitTestResultIn{RunID: "bad", Status: "passed"})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("bad submit run id")
	}
	badCase := "nope"
	res, _, err = s.submitTestResult(ctx, nil, submitTestResultIn{RunID: store.run.ID.String(), CaseID: &badCase, Status: "passed"})
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("bad submit case id")
	}

	res, _, err = s.createTestCase(roCtx(), nil, createTestCaseIn{ProjectKey: "TMS", Title: "nope"})
	if err != nil || res == nil || !toolTextContains(res, "Forbidden") {
		t.Fatalf("ro write: res=%v err=%v", res, err)
	}

	res, _, err = s.listProjects(context.Background(), nil, listProjectsIn{})
	if err != nil || res == nil || !toolTextContains(res, "Unauthorized") {
		t.Fatalf("missing principal: res=%v err=%v", res, err)
	}

	empty := &toolServer{}
	for _, call := range []func() (*sdkmcp.CallToolResult, any, error){
		func() (*sdkmcp.CallToolResult, any, error) { return empty.listProjects(ctx, nil, listProjectsIn{}) },
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.searchTestCases(ctx, nil, searchTestCasesIn{})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.getTestCase(ctx, nil, getTestCaseIn{CaseRef: "x"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.getIssueCoverage(ctx, nil, getIssueCoverageIn{IssueKey: "X"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.getRunSummary(ctx, nil, getRunSummaryIn{RunID: uuid.NewString()})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.getTestCaseHistory(ctx, nil, getTestCaseHistoryIn{CaseRef: "x"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.listUnmappedResults(ctx, nil, listUnmappedResultsIn{RunID: uuid.NewString()})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.getFlakyTests(ctx, nil, getFlakyTestsIn{ProjectKey: "TMS"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.createTestCase(ctx, nil, createTestCaseIn{ProjectKey: "TMS", Title: "t"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.updateTestCase(ctx, nil, updateTestCaseIn{CaseRef: "x"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.linkIssue(ctx, nil, linkIssueIn{CaseRef: "x", Provider: "jira", IssueKey: "A-1", LinkType: "requirement"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.createTestRun(ctx, nil, createTestRunIn{ProjectKey: "TMS", Name: "n", Source: "manual"})
		},
		func() (*sdkmcp.CallToolResult, any, error) {
			return empty.submitTestResult(ctx, nil, submitTestResultIn{RunID: uuid.NewString(), Status: "passed"})
		},
	} {
		res, _, err = call()
		if err != nil || res == nil || !toolTextContains(res, "Forbidden") {
			t.Fatalf("nil deps: res=%v err=%v", res, err)
		}
	}
}

func TestStreamableHTTPInitializeAndListTools(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	h := NewHandler(testDeps(store))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(rwCtx()))
	}))
	t.Cleanup(srv.Close)

	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint:             srv.URL,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	listed, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed.Tools) != len(ToolNames) {
		t.Fatalf("tools=%d want %d", len(listed.Tools), len(ToolNames))
	}

	called, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name: "list_projects", Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if called.IsError {
		t.Fatalf("list_projects error: %#v", called)
	}
}

func TestSubmitEmptyResults(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s := &toolServer{deps: Deps{Runs: &service.RunService{Store: &emptySubmitStore{memStore: store}}}}
	caseID := store.tc.ID.String()
	res, _, err := s.submitTestResult(rwCtx(), nil, submitTestResultIn{
		RunID: store.run.ID.String(), CaseID: &caseID, Status: "passed",
	})
	if err != nil || res == nil || !toolTextContains(res, "Not Found") {
		t.Fatalf("empty submit: res=%v err=%v", res, err)
	}
}

func TestListProjectsSanitizesInternalStoreError(t *testing.T) {
	t.Parallel()
	store := &boomListStore{memStore: newMemStore()}
	s := &toolServer{deps: Deps{Catalog: &service.CatalogService{Store: store}}}
	res, out, err := s.listProjects(rwCtx(), nil, listProjectsIn{})
	if err != nil {
		t.Fatalf("SDK Go error must stay nil, got %v", err)
	}
	if out != nil || res == nil || !res.IsError {
		t.Fatalf("expected isError tool result, got res=%#v out=%v", res, out)
	}
	if !toolTextContains(res, "Internal Server Error") {
		t.Fatalf("expected sanitized message, got %#v", res.Content)
	}
	for _, leak := range []string{"SQLSTATE", "secret_tbl", "42P01", "postgres:"} {
		if toolTextContains(res, leak) {
			t.Fatalf("leaked %q in %#v", leak, res.Content)
		}
	}
}

type emptySubmitStore struct{ *memStore }

func (s *emptySubmitStore) SubmitTestResults(context.Context, uuid.UUID, uuid.UUID, []postgres.SubmitTestResultInput) ([]postgres.TestResult, error) {
	return nil, nil
}

type boomListStore struct{ *memStore }

func (s *boomListStore) ListProjects(context.Context, uuid.UUID, bool, bool, []uuid.UUID) ([]postgres.Project, error) {
	return nil, fmt.Errorf(`postgres: create project: ERROR: relation "secret_tbl" (SQLSTATE 42P01)`)
}
