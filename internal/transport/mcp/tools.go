package mcp

import (
	"context"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// ToolNames is the canonical set of MCP tools (REQ-MCP-002).
var ToolNames = []string{
	"list_projects",
	"search_test_cases",
	"list_tags",
	"get_test_case",
	"get_issue_coverage",
	"get_run_summary",
	"get_test_case_history",
	"list_unmapped_results",
	"get_flaky_tests",
	"create_test_case",
	"update_test_case",
	"link_issue",
	"create_test_run",
	"submit_test_result",
}

func registerTools(server *mcp.Server, deps Deps) {
	s := &toolServer{deps: deps}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_projects",
		Description: "List projects visible to the authenticated token",
	}, s.listProjects)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_test_cases",
		Description: "Search test cases with full-text and facet filters",
	}, s.searchTestCases)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_tags",
		Description: "List distinct project tags with usage counts (optional prefix filter)",
	}, s.listTags)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_test_case",
		Description: "Get a test case by UUID or code",
	}, s.getTestCase)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_issue_coverage",
		Description: "Get cross-project coverage for an external issue key (defaults to requirement links; pass link_type=bug for defect backlinks)",
	}, s.getIssueCoverage)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_run_summary",
		Description: "Get a test run including summary counts",
	}, s.getRunSummary)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_test_case_history",
		Description: "List recent results for a test case across runs",
	}, s.getTestCaseHistory)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_unmapped_results",
		Description: "List unmapped CI results for a run",
	}, s.listUnmappedResults)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_flaky_tests",
		Description: "List flaky tests in a project",
	}, s.getFlakyTests)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_test_case",
		Description: "Create a test case in a project",
	}, s.createTestCase)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_test_case",
		Description: "Update a test case (optimistic concurrency via version)",
	}, s.updateTestCase)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "link_issue",
		Description: "Link an external issue to a test case as requirement (coverage) or bug (defect backlink)",
	}, s.linkIssue)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_test_run",
		Description: "Create a test run with a frozen expected-case snapshot",
	}, s.createTestRun)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "submit_test_result",
		Description: "Submit a single test result to a run",
	}, s.submitTestResult)
}

type toolServer struct {
	deps Deps
}

func principal(ctx context.Context) (*auth.Principal, *mcp.CallToolResult) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return nil, toolError("Unauthorized")
	}
	return p, nil
}

type listProjectsIn struct {
	IncludeDeleted bool `json:"include_deleted,omitempty" jsonschema:"Include soft-deleted projects (admin only)"`
}

func (s *toolServer) listProjects(ctx context.Context, _ *mcp.CallToolRequest, in listProjectsIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Catalog == nil {
		return toolError("Forbidden"), nil, nil
	}
	items, err := s.deps.Catalog.ListProjects(ctx, p, in.IncludeDeleted)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapProject(it))
	}
	return nil, map[string]any{"items": out}, nil
}

type searchTestCasesIn struct {
	Q                  string   `json:"q,omitempty"`
	Project            string   `json:"project,omitempty"`
	Suite              string   `json:"suite,omitempty"`
	IncludeDescendants *bool    `json:"include_descendants,omitempty"`
	Status             string   `json:"status,omitempty"`
	IssueKey           string   `json:"issue_key,omitempty"`
	Provider           string   `json:"provider,omitempty"`
	Tags               []string `json:"tags,omitempty" jsonschema:"Match cases that have all of these tags (AND)"`
	HasAutomation      *bool    `json:"has_automation,omitempty"`
	Limit              int      `json:"limit,omitempty"`
	Cursor             string   `json:"cursor,omitempty"`
}

func (s *toolServer) searchTestCases(ctx context.Context, _ *mcp.CallToolRequest, in searchTestCasesIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Search == nil {
		return toolError("Forbidden"), nil, nil
	}
	items, next, err := s.deps.Search.SearchTestCases(ctx, p, service.SearchTestCasesInput{
		Q: in.Q, Project: in.Project, Suite: in.Suite,
		IncludeDescendants: in.IncludeDescendants, Status: in.Status,
		IssueKey: in.IssueKey, Provider: in.Provider, Tags: in.Tags,
		HasAutomation: in.HasAutomation, Limit: in.Limit, Cursor: in.Cursor,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapTestCase(it))
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["next_cursor"] = next
	}
	return nil, resp, nil
}

type listTagsIn struct {
	ProjectKey string `json:"project_key" jsonschema:"Project key"`
	Q          string `json:"q,omitempty" jsonschema:"Optional case-insensitive prefix filter"`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum items (default 50, max 200; values above 200 clamped to 200)"`
}

func (s *toolServer) listTags(ctx context.Context, _ *mcp.CallToolRequest, in listTagsIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Catalog == nil {
		return toolError("Forbidden"), nil, nil
	}
	items, err := s.deps.Catalog.ListProjectTags(ctx, p, in.ProjectKey, service.ListProjectTagsInput{
		Q: in.Q, Limit: in.Limit,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapProjectTag(it))
	}
	return nil, map[string]any{"items": out}, nil
}

type getTestCaseIn struct {
	CaseRef        string `json:"case_ref" jsonschema:"Test case UUID or code"`
	IncludeDeleted bool   `json:"include_deleted,omitempty"`
}

func (s *toolServer) getTestCase(ctx context.Context, _ *mcp.CallToolRequest, in getTestCaseIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Catalog == nil {
		return toolError("Forbidden"), nil, nil
	}
	out, err := s.deps.Catalog.GetTestCase(ctx, p, in.CaseRef, in.IncludeDeleted)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapTestCase(*out), nil
}

type getIssueCoverageIn struct {
	IssueKey string  `json:"issue_key" jsonschema:"External issue key"`
	Provider *string `json:"provider,omitempty"`
	LinkType *string `json:"link_type,omitempty" jsonschema:"requirement (default) or bug"`
	ACID     *string `json:"ac_id,omitempty"`
	Branch   *string `json:"branch,omitempty"`
	LastN    *int    `json:"last_n,omitempty"`
}

func (s *toolServer) getIssueCoverage(ctx context.Context, _ *mcp.CallToolRequest, in getIssueCoverageIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.IssueLinks == nil {
		return toolError("Forbidden"), nil, nil
	}
	out, err := s.deps.IssueLinks.GetIssueCoverage(ctx, p, in.IssueKey, in.Provider, in.LinkType, in.ACID, in.Branch, in.LastN)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapIssueCoverage(*out), nil
}

type getRunSummaryIn struct {
	RunID string `json:"run_id" jsonschema:"Test run UUID"`
}

func (s *toolServer) getRunSummary(ctx context.Context, _ *mcp.CallToolRequest, in getRunSummaryIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	runID, err := uuid.Parse(in.RunID)
	if err != nil {
		return toolError("Bad Request"), nil, nil
	}
	out, err := s.deps.Runs.GetTestRun(ctx, p, runID)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapTestRun(*out), nil
}

type getTestCaseHistoryIn struct {
	CaseRef string `json:"case_ref" jsonschema:"Test case UUID or code"`
	Branch  string `json:"branch,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

func (s *toolServer) getTestCaseHistory(ctx context.Context, _ *mcp.CallToolRequest, in getTestCaseHistoryIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	items, err := s.deps.Runs.ListCaseHistory(ctx, p, in.CaseRef, service.ListCaseHistoryParams{
		Branch: in.Branch,
		Limit:  in.Limit,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapCaseHistoryEntry(e))
	}
	return nil, map[string]any{"items": out}, nil
}

type listUnmappedResultsIn struct {
	RunID             string `json:"run_id" jsonschema:"Test run UUID"`
	IncludeSuperseded bool   `json:"include_superseded,omitempty"`
	Limit             int    `json:"limit,omitempty"`
	Cursor            string `json:"cursor,omitempty"`
}

func (s *toolServer) listUnmappedResults(ctx context.Context, _ *mcp.CallToolRequest, in listUnmappedResultsIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	runID, err := uuid.Parse(in.RunID)
	if err != nil {
		return toolError("Bad Request"), nil, nil
	}
	items, next, err := s.deps.Runs.ListUnmappedResults(ctx, p, runID, service.ListUnmappedResultsParams{
		IncludeSuperseded: in.IncludeSuperseded,
		Limit:             in.Limit,
		Cursor:            in.Cursor,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapUnmappedResult(it))
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["next_cursor"] = next
	}
	return nil, resp, nil
}

type getFlakyTestsIn struct {
	ProjectKey string `json:"project_key" jsonschema:"Project key"`
	Branch     string `json:"branch,omitempty"`
	Window     int    `json:"window,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

func (s *toolServer) getFlakyTests(ctx context.Context, _ *mcp.CallToolRequest, in getFlakyTestsIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	items, err := s.deps.Runs.ListFlakyTests(ctx, p, in.ProjectKey, service.ListFlakyTestsParams{
		Branch: in.Branch,
		Window: in.Window,
		Limit:  in.Limit,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	out := make([]any, 0, len(items))
	for _, e := range items {
		out = append(out, apiencode.MapFlakyTestCase(e))
	}
	return nil, map[string]any{"items": out}, nil
}

type testStepIn struct {
	Action   string `json:"action"`
	Expected string `json:"expected,omitempty"`
}

type createTestCaseIn struct {
	ProjectKey     string       `json:"project_key" jsonschema:"Project key"`
	Title          string       `json:"title" jsonschema:"Case title"`
	SuiteRef       *string      `json:"suite_ref,omitempty"`
	Description    *string      `json:"description,omitempty"`
	Preconditions  *string      `json:"preconditions,omitempty"`
	Steps          []testStepIn `json:"steps,omitempty"`
	ExpectedResult *string      `json:"expected_result,omitempty"`
	Priority       *string      `json:"priority,omitempty"`
	Status         *string      `json:"status,omitempty"`
	AutomationKey  *string      `json:"automation_key,omitempty"`
	Tags           []string     `json:"tags,omitempty"`
}

func (s *toolServer) createTestCase(ctx context.Context, _ *mcp.CallToolRequest, in createTestCaseIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Catalog == nil {
		return toolError("Forbidden"), nil, nil
	}
	svcIn := service.CreateTestCaseInput{
		Title:          in.Title,
		SuiteRef:       in.SuiteRef,
		Description:    in.Description,
		Preconditions:  in.Preconditions,
		ExpectedResult: in.ExpectedResult,
		Priority:       in.Priority,
		Status:         in.Status,
		AutomationKey:  in.AutomationKey,
		Tags:           append([]string(nil), in.Tags...),
	}
	if len(in.Steps) > 0 {
		steps := make([]service.TestStep, 0, len(in.Steps))
		for _, st := range in.Steps {
			steps = append(steps, service.TestStep{Action: st.Action, Expected: st.Expected})
		}
		svcIn.Steps = steps
	}
	out, err := s.deps.Catalog.CreateTestCase(ctx, p, in.ProjectKey, svcIn)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapTestCase(*out), nil
}

type updateTestCaseIn struct {
	CaseRef        string        `json:"case_ref" jsonschema:"Test case UUID or code"`
	Version        *int          `json:"version,omitempty"`
	IfMatch        *string       `json:"if_match,omitempty"`
	Title          *string       `json:"title,omitempty"`
	SuiteRef       *string       `json:"suite_ref,omitempty"`
	Description    *string       `json:"description,omitempty"`
	Preconditions  *string       `json:"preconditions,omitempty"`
	Steps          *[]testStepIn `json:"steps,omitempty"`
	ExpectedResult *string       `json:"expected_result,omitempty"`
	Priority       *string       `json:"priority,omitempty"`
	Status         *string       `json:"status,omitempty"`
	AutomationKey  *string       `json:"automation_key,omitempty"`
	Tags           *[]string     `json:"tags,omitempty"`
}

func (s *toolServer) updateTestCase(ctx context.Context, _ *mcp.CallToolRequest, in updateTestCaseIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Catalog == nil {
		return toolError("Forbidden"), nil, nil
	}
	svcIn := service.UpdateTestCaseInput{
		Version:        in.Version,
		IfMatch:        in.IfMatch,
		Title:          in.Title,
		SuiteRef:       in.SuiteRef,
		Description:    in.Description,
		Preconditions:  in.Preconditions,
		ExpectedResult: in.ExpectedResult,
		Priority:       in.Priority,
		Status:         in.Status,
		AutomationKey:  in.AutomationKey,
		Tags:           in.Tags,
	}
	if in.Steps != nil {
		steps := make([]service.TestStep, 0, len(*in.Steps))
		for _, st := range *in.Steps {
			steps = append(steps, service.TestStep{Action: st.Action, Expected: st.Expected})
		}
		svcIn.Steps = &steps
	}
	out, err := s.deps.Catalog.UpdateTestCase(ctx, p, in.CaseRef, svcIn)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapTestCase(*out), nil
}

type linkIssueIn struct {
	CaseRef  string  `json:"case_ref" jsonschema:"Test case UUID or code"`
	Provider string  `json:"provider" jsonschema:"Tracker provider slug"`
	IssueKey string  `json:"issue_key" jsonschema:"External issue key"`
	LinkType string  `json:"link_type" jsonschema:"requirement or bug"`
	ACID     *string `json:"ac_id,omitempty"`
	URL      *string `json:"url,omitempty"`
}

func (s *toolServer) linkIssue(ctx context.Context, _ *mcp.CallToolRequest, in linkIssueIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.IssueLinks == nil {
		return toolError("Forbidden"), nil, nil
	}
	out, err := s.deps.IssueLinks.CreateIssueLink(ctx, p, in.CaseRef, service.CreateIssueLinkInput{
		Provider: in.Provider,
		IssueKey: in.IssueKey,
		LinkType: in.LinkType,
		ACID:     in.ACID,
		URL:      in.URL,
	})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapIssueLink(out.Link), nil
}

type createTestRunFilterIn struct {
	Tags   []string `json:"tags,omitempty"`
	Status *string  `json:"status,omitempty"`
}

type createTestRunIn struct {
	ProjectKey  string                 `json:"project_key" jsonschema:"Project key"`
	Name        string                 `json:"name" jsonschema:"Run name"`
	Source      string                 `json:"source" jsonschema:"manual or ci"`
	SuiteRef    *string                `json:"suite_ref,omitempty"`
	CaseIDs     []string               `json:"case_ids,omitempty"`
	Filter      *createTestRunFilterIn `json:"filter,omitempty"`
	Branch      *string                `json:"branch,omitempty"`
	CommitSHA   *string                `json:"commit_sha,omitempty"`
	Release     *string                `json:"release,omitempty"`
	PipelineURL *string                `json:"pipeline_url,omitempty"`
}

func (s *toolServer) createTestRun(ctx context.Context, _ *mcp.CallToolRequest, in createTestRunIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	svcIn := service.CreateTestRunInput{
		Name:        in.Name,
		Source:      in.Source,
		SuiteRef:    in.SuiteRef,
		Branch:      in.Branch,
		CommitSHA:   in.CommitSHA,
		Release:     in.Release,
		PipelineURL: in.PipelineURL,
	}
	if in.CaseIDs != nil {
		svcIn.CaseIDsSet = true
		ids := make([]uuid.UUID, 0, len(in.CaseIDs))
		for _, raw := range in.CaseIDs {
			id, err := uuid.Parse(raw)
			if err != nil {
				return toolError("Bad Request"), nil, nil
			}
			ids = append(ids, id)
		}
		svcIn.CaseIDs = ids
	}
	if in.Filter != nil {
		svcIn.FilterSet = true
		svcIn.FilterTags = append([]string(nil), in.Filter.Tags...)
		svcIn.FilterStatus = in.Filter.Status
	}
	out, err := s.deps.Runs.CreateTestRun(ctx, p, in.ProjectKey, svcIn)
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	return nil, apiencode.MapTestRun(*out), nil
}

type submitTestResultIn struct {
	RunID        string           `json:"run_id" jsonschema:"Test run UUID"`
	CaseID       *string          `json:"case_id,omitempty"`
	CaseCode     *string          `json:"case_code,omitempty"`
	Status       string           `json:"status" jsonschema:"passed|failed|skipped|blocked|error"`
	DurationMs   *int64           `json:"duration_ms,omitempty"`
	Notes        *string          `json:"notes,omitempty"`
	ErrorMessage *string          `json:"error_message,omitempty"`
	ArtifactURL  *string          `json:"artifact_url,omitempty"`
	StepResults  []map[string]any `json:"step_results,omitempty"`
}

func (s *toolServer) submitTestResult(ctx context.Context, _ *mcp.CallToolRequest, in submitTestResultIn) (*mcp.CallToolResult, any, error) {
	p, errRes := principal(ctx)
	if errRes != nil {
		return errRes, nil, nil
	}
	if s.deps.Runs == nil {
		return toolError("Forbidden"), nil, nil
	}
	runID, err := uuid.Parse(in.RunID)
	if err != nil {
		return toolError("Bad Request"), nil, nil
	}
	item := service.SubmitResultInput{
		CaseCode:     in.CaseCode,
		Status:       in.Status,
		DurationMs:   in.DurationMs,
		Notes:        in.Notes,
		ErrorMessage: in.ErrorMessage,
		ArtifactURL:  in.ArtifactURL,
		StepResults:  in.StepResults,
	}
	if in.CaseID != nil {
		id, err := uuid.Parse(*in.CaseID)
		if err != nil {
			return toolError("Bad Request"), nil, nil
		}
		item.CaseID = &id
	}
	out, err := s.deps.Runs.SubmitResults(ctx, p, runID, []service.SubmitResultInput{item})
	if res, _, mapErr := mapServiceError(err); mapErr != nil || res != nil {
		return res, nil, mapErr
	}
	if len(out) == 0 {
		return toolError("Not Found"), nil, nil
	}
	return nil, apiencode.MapTestResult(out[0]), nil
}
