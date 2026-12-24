//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	mcptport "github.com/barzoj-co/verdict/internal/transport/mcp"
)

func TestMCPStreamableHTTP(t *testing.T) {
	// TC-TMS-53..56, TC-TMS-70 / REQ-MCP-001..004
	mux := catalogMux(t)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	adminA := provisionTenant(t, mux, "mcp-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "mcp-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "TMS", "name": "MCP TMS"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "TMS", "name": "Other TMS"})

	suite := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "MCP suite", nil)
	c1 := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "MCP case one", "status": "active", "suite_ref": suite.Code, "tags": []string{"mcp"},
	})
	c2 := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "MCP case two", "status": "active", "suite_ref": suite.Code, "tags": []string{"mcp"},
	})

	t.Run("TC-TMS-53_initialize_and_list_tools", func(t *testing.T) {
		declareAutomationKey(t, "e2e.mcp.initialize_and_list_tools")
		session := mcpConnect(t, srv.URL, rwTok.Secret)
		defer session.Close()

		listed, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		got := make([]string, 0, len(listed.Tools))
		for _, tool := range listed.Tools {
			got = append(got, tool.Name)
		}
		sort.Strings(got)
		want := append([]string(nil), mcptport.ToolNames...)
		sort.Strings(want)
		if len(got) != len(want) {
			t.Fatalf("tool count: got %d %v want %d %v", len(got), got, len(want), want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("tools mismatch at %d: got %q want %q\nall=%v", i, got[i], want[i], got)
			}
		}
	})

	t.Run("TC-TMS-54_tool_rest_parity", func(t *testing.T) {
		declareAutomationKey(t, "e2e.mcp.tool_rest_parity")
		session := mcpConnect(t, srv.URL, rwTok.Secret)
		defer session.Close()

		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "parity", "source": "manual", "case_ids": []string{c1.ID, c2.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": c1.ID, "status": "passed",
		})
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+c1.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "MCP-1", "link_type": "requirement",
		})

		// list_projects
		restProjects := mustJSON(t, mux, http.MethodGet, "/v1/projects", rwTok.Secret, nil)
		if restProjects.Code != http.StatusOK {
			t.Fatalf("rest list projects: %d %s", restProjects.Code, restProjects.Body.String())
		}
		mcpProjects := mcpCallOK(t, session, "list_projects", map[string]any{})
		assertJSONEqual(t, "list_projects", restProjects.Body.Bytes(), mcpProjects)

		// search_test_cases
		restSearch := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?q=MCP&project=TMS", rwTok.Secret, nil)
		if restSearch.Code != http.StatusOK {
			t.Fatalf("rest search: %d %s", restSearch.Code, restSearch.Body.String())
		}
		mcpSearch := mcpCallOK(t, session, "search_test_cases", map[string]any{"q": "MCP", "project": "TMS"})
		assertJSONEqual(t, "search_test_cases", restSearch.Body.Bytes(), mcpSearch)

		// get_test_case
		restCase := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+c1.Code, rwTok.Secret, nil)
		if restCase.Code != http.StatusOK {
			t.Fatalf("rest get case: %d %s", restCase.Code, restCase.Body.String())
		}
		mcpCase := mcpCallOK(t, session, "get_test_case", map[string]any{"case_ref": c1.Code})
		assertJSONEqual(t, "get_test_case", restCase.Body.Bytes(), mcpCase)

		// get_issue_coverage
		restCov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=MCP-1&provider=jira", rwTok.Secret, nil)
		if restCov.Code != http.StatusOK {
			t.Fatalf("rest coverage: %d %s", restCov.Code, restCov.Body.String())
		}
		mcpCov := mcpCallOK(t, session, "get_issue_coverage", map[string]any{
			"issue_key": "MCP-1", "provider": "jira",
		})
		assertJSONEqual(t, "get_issue_coverage", restCov.Body.Bytes(), mcpCov)

		// get_run_summary
		restRun := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, rwTok.Secret, nil)
		if restRun.Code != http.StatusOK {
			t.Fatalf("rest get run: %d %s", restRun.Code, restRun.Body.String())
		}
		mcpRun := mcpCallOK(t, session, "get_run_summary", map[string]any{"run_id": run.ID})
		assertJSONEqual(t, "get_run_summary", restRun.Body.Bytes(), mcpRun)

		// get_test_case_history
		restHist := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+c1.Code+"/history", rwTok.Secret, nil)
		if restHist.Code != http.StatusOK {
			t.Fatalf("rest history: %d %s", restHist.Code, restHist.Body.String())
		}
		mcpHist := mcpCallOK(t, session, "get_test_case_history", map[string]any{"case_ref": c1.Code})
		assertJSONEqual(t, "get_test_case_history", restHist.Body.Bytes(), mcpHist)

		// get_flaky_tests
		restFlaky := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/flaky-tests", rwTok.Secret, nil)
		if restFlaky.Code != http.StatusOK {
			t.Fatalf("rest flaky: %d %s", restFlaky.Code, restFlaky.Body.String())
		}
		mcpFlaky := mcpCallOK(t, session, "get_flaky_tests", map[string]any{"project_key": "TMS"})
		assertJSONEqual(t, "get_flaky_tests", restFlaky.Body.Bytes(), mcpFlaky)

		// list_unmapped_results (empty but shape-matched)
		restUnmapped := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID+"/unmapped-results", rwTok.Secret, nil)
		if restUnmapped.Code != http.StatusOK {
			t.Fatalf("rest unmapped: %d %s", restUnmapped.Code, restUnmapped.Body.String())
		}
		mcpUnmapped := mcpCallOK(t, session, "list_unmapped_results", map[string]any{"run_id": run.ID})
		assertJSONEqual(t, "list_unmapped_results", restUnmapped.Body.Bytes(), mcpUnmapped)

		// create_test_case parity vs REST create+get
		mcpCreated := mcpCallOK(t, session, "create_test_case", map[string]any{
			"project_key": "TMS", "title": "Parity create", "status": "active", "suite_ref": suite.Code,
		})
		var created struct {
			Code string `json:"code"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, mcpCreated))), &created)
		restCreated := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+created.Code, rwTok.Secret, nil)
		if restCreated.Code != http.StatusOK {
			t.Fatalf("rest get created: %d %s", restCreated.Code, restCreated.Body.String())
		}
		assertJSONEqual(t, "create_test_case", restCreated.Body.Bytes(), mcpCreated)

		// update_test_case
		var createdFull struct {
			Code    string `json:"code"`
			Version int    `json:"version"`
			Title   string `json:"title"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, mcpCreated))), &createdFull)
		mcpUpdated := mcpCallOK(t, session, "update_test_case", map[string]any{
			"case_ref": createdFull.Code, "version": createdFull.Version, "title": "Parity updated",
		})
		restUpdated := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+createdFull.Code, rwTok.Secret, nil)
		if restUpdated.Code != http.StatusOK {
			t.Fatalf("rest get updated: %d", restUpdated.Code)
		}
		assertJSONEqual(t, "update_test_case", restUpdated.Body.Bytes(), mcpUpdated)

		// create_test_run + submit_test_result
		mcpRunCreated := mcpCallOK(t, session, "create_test_run", map[string]any{
			"project_key": "TMS", "name": "mcp-parity-run", "source": "manual",
			"case_ids": []string{c2.ID},
		})
		var mcpRunBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, mcpRunCreated))), &mcpRunBody)
		restRunCreated := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+mcpRunBody.ID, rwTok.Secret, nil)
		if restRunCreated.Code != http.StatusOK {
			t.Fatalf("rest get mcp run: %d", restRunCreated.Code)
		}
		assertJSONEqual(t, "create_test_run", restRunCreated.Body.Bytes(), mcpRunCreated)

		mcpResult := mcpCallOK(t, session, "submit_test_result", map[string]any{
			"run_id": mcpRunBody.ID, "case_id": c2.ID, "status": "failed",
		})
		restResults := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+mcpRunBody.ID+"/results", rwTok.Secret, nil)
		if restResults.Code != http.StatusOK {
			t.Fatalf("rest results: %d %s", restResults.Code, restResults.Body.String())
		}
		var restPage struct {
			Items []json.RawMessage `json:"items"`
		}
		mustDecode(t, restResults.Body, &restPage)
		if len(restPage.Items) != 1 {
			t.Fatalf("expected 1 result, got %d", len(restPage.Items))
		}
		assertJSONEqual(t, "submit_test_result", restPage.Items[0], mcpResult)

		// link_issue (requirement + bug roles; MCP/REST parity for typed links)
		declareAutomationKey(t, "e2e.issue.typed_link_mcp_parity")
		mcpLink := mcpCallOK(t, session, "link_issue", map[string]any{
			"case_ref": c2.Code, "provider": "github", "issue_key": "acme/repo#42", "link_type": "requirement",
		})
		_ = mcpCallOK(t, session, "link_issue", map[string]any{
			"case_ref": c2.Code, "provider": "github", "issue_key": "acme/repo#42", "link_type": "bug",
		})
		mcpBugCov := mcpCallOK(t, session, "get_issue_coverage", map[string]any{
			"issue_key": "acme/repo#42", "provider": "github", "link_type": "bug",
		})
		if !jsonContains(mustMarshal(t, mcpBugCov), `"link_type":"bug"`) {
			t.Fatalf("mcp bug coverage missing link_type: %v", mcpBugCov)
		}
		restLinks := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+c2.Code+"/issue-links", rwTok.Secret, nil)
		if restLinks.Code != http.StatusOK {
			t.Fatalf("rest links: %d", restLinks.Code)
		}
		var linksPage struct {
			Items []json.RawMessage `json:"items"`
		}
		mustDecode(t, restLinks.Body, &linksPage)
		found := false
		for _, raw := range linksPage.Items {
			if jsonContains(raw, `"issue_key":"acme/repo#42"`) {
				assertJSONEqual(t, "link_issue", raw, mcpLink)
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("linked issue not found in REST list: %s", restLinks.Body.String())
		}
	})

	t.Run("TC-TMS-55_scope_parity_ro_write_denied", func(t *testing.T) {
		declareAutomationKey(t, "e2e.mcp.scope_parity_ro_write_denied")

		// Invalid / missing / revoked → HTTP 401 at transport.
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("missing token: got %d", rec.Code)
		}
		rec = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer vrd_not-a-real-token")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("invalid token: got %d", rec.Code)
		}
		revoked := createToken(t, mux, adminA.Secret, map[string]any{
			"name": "soon-revoked", "actor_type": "agent", "scopes": []string{"agent:rw"},
		})
		del := mustJSON(t, mux, http.MethodDelete, "/v1/tokens/"+revoked.ID, adminA.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("revoke: %d %s", del.Code, del.Body.String())
		}
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+revoked.Secret)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("revoked token: got %d", rec.Code)
		}

		roSession := mcpConnect(t, srv.URL, roTok.Secret)
		defer roSession.Close()
		_ = mcpCallOK(t, roSession, "list_projects", map[string]any{})

		before := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?limit=200", adminA.Secret, nil)
		if before.Code != http.StatusOK {
			t.Fatalf("list cases before: %d", before.Code)
		}
		var beforePage struct {
			Items []struct {
				Code string `json:"code"`
			} `json:"items"`
		}
		mustDecode(t, before.Body, &beforePage)
		beforeCount := len(beforePage.Items)

		assertMCPForbidden := func(name string, args map[string]any) {
			t.Helper()
			res := mcpCall(t, roSession, name, args)
			if !res.IsError {
				t.Fatalf("agent:ro %s should be tool error, got %#v", name, res)
			}
			if !toolErrorMentions(res, "Forbidden") {
				t.Fatalf("agent:ro %s expected Forbidden, got %#v", name, res)
			}
		}
		assertMCPForbidden("create_test_case", map[string]any{
			"project_key": "TMS", "title": "should-fail", "status": "active",
		})
		assertMCPForbidden("update_test_case", map[string]any{
			"case_ref": c1.Code, "title": "ro-should-fail",
		})
		assertMCPForbidden("link_issue", map[string]any{
			"case_ref": c1.Code, "provider": "jira", "issue_key": "RO-1", "link_type": "requirement",
		})
		assertMCPForbidden("create_test_run", map[string]any{
			"project_key": "TMS", "name": "ro-run", "source": "manual", "case_ids": []string{c1.ID},
		})
		assertMCPForbidden("submit_test_result", map[string]any{
			"run_id": uuid.NewString(), "case_id": c1.ID, "status": "passed",
		})

		after := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?limit=200", adminA.Secret, nil)
		var afterPage struct {
			Items []struct {
				Code string `json:"code"`
			} `json:"items"`
		}
		mustDecode(t, after.Body, &afterPage)
		if len(afterPage.Items) != beforeCount {
			t.Fatalf("RO write mutated catalog: before=%d after=%d", beforeCount, len(afterPage.Items))
		}

		// ci:ingest cannot write catalog; may only create/submit on source=ci runs.
		ciSession := mcpConnect(t, srv.URL, ciTok.Secret)
		defer ciSession.Close()
		manualRun := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "scope-deny-manual", "source": "manual", "case_ids": []string{c1.ID},
		})
		for _, call := range []struct {
			name string
			args map[string]any
		}{
			{"create_test_case", map[string]any{"project_key": "TMS", "title": "ci-should-fail", "status": "active"}},
			{"update_test_case", map[string]any{"case_ref": c1.Code, "title": "ci-should-fail"}},
			{"link_issue", map[string]any{"case_ref": c1.Code, "provider": "jira", "issue_key": "CI-1", "link_type": "requirement"}},
			{"create_test_run", map[string]any{"project_key": "TMS", "name": "ci-manual", "source": "manual", "case_ids": []string{c1.ID}}},
			{"submit_test_result", map[string]any{"run_id": manualRun.ID, "case_id": c1.ID, "status": "passed"}},
		} {
			ciRes := mcpCall(t, ciSession, call.name, call.args)
			if !ciRes.IsError {
				t.Fatalf("ci:ingest MCP %s should error, got %#v", call.name, ciRes)
			}
			if !toolErrorMentions(ciRes, "Forbidden") {
				t.Fatalf("ci:ingest MCP %s expected Forbidden, got %#v", call.name, ciRes)
			}
		}
		for _, pathMethod := range []struct {
			method, path string
			body         map[string]any
		}{
			{http.MethodPost, "/v1/projects/TMS/test-cases", map[string]any{"title": "ci-rest-fail"}},
			{http.MethodPatch, "/v1/test-cases/" + c1.Code, map[string]any{"title": "ci-rest-fail"}},
			{http.MethodPost, "/v1/test-cases/" + c1.Code + "/issue-links", map[string]any{"provider": "jira", "issue_key": "CI-REST-1", "link_type": "requirement"}},
			{http.MethodPost, "/v1/projects/TMS/runs", map[string]any{"name": "ci-rest-manual", "source": "manual", "case_ids": []string{c1.ID}}},
			{http.MethodPost, "/v1/runs/" + manualRun.ID + "/results", map[string]any{"case_id": c1.ID, "status": "passed"}},
		} {
			deny := mustJSON(t, mux, pathMethod.method, pathMethod.path, ciTok.Secret, pathMethod.body)
			if deny.Code != http.StatusForbidden {
				t.Fatalf("ci:ingest REST %s %s: got %d %s", pathMethod.method, pathMethod.path, deny.Code, deny.Body.String())
			}
		}
	})

	t.Run("TC-TMS-56_tenant_isolation_and_audit", func(t *testing.T) {
		declareAutomationKey(t, "e2e.mcp.tenant_isolation_and_audit")
		sessionA := mcpConnect(t, srv.URL, rwTok.Secret)
		defer sessionA.Close()
		sessionB := mcpConnect(t, srv.URL, adminB.Secret)
		defer sessionB.Close()

		created := mcpCallOK(t, sessionA, "create_test_case", map[string]any{
			"project_key": "TMS", "title": "audited mcp case", "status": "active", "suite_ref": suite.Code,
		})
		var body struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, created))), &body)

		// Cross-tenant get is not found (no existence leak).
		cross := mcpCall(t, sessionB, "get_test_case", map[string]any{"case_ref": body.Code})
		if !cross.IsError {
			t.Fatalf("cross-tenant get should error, got %#v", cross)
		}
		if !toolErrorMentions(cross, "Not Found") {
			t.Fatalf("cross-tenant error should be Not Found: %#v", cross)
		}

		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?limit=100", adminA.Secret, nil)
		if audit.Code != http.StatusOK {
			t.Fatalf("audit: %d %s", audit.Code, audit.Body.String())
		}
		var auditPage struct {
			Items []struct {
				ActorType  string `json:"actor_type"`
				EntityType string `json:"entity_type"`
				EntityID   string `json:"entity_id"`
				Action     string `json:"action"`
				Details    any    `json:"details"`
			} `json:"items"`
		}
		mustDecode(t, audit.Body, &auditPage)
		matched := false
		for _, entry := range auditPage.Items {
			if entry.ActorType != "agent" {
				continue
			}
			sameEntry := entry.EntityID == body.ID || entry.EntityID == body.Code
			if !sameEntry {
				rawDetails := string(mustMarshal(t, entry.Details))
				sameEntry = strings.Contains(rawDetails, body.ID) || strings.Contains(rawDetails, body.Code)
			}
			if sameEntry {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("expected one audit entry with actor_type=agent and case id/code %s/%s; got %+v",
				body.ID, body.Code, auditPage.Items)
		}
	})

	t.Run("TC-TMS-70_issue_link_and_coverage_tools", func(t *testing.T) {
		declareAutomationKey(t, "e2e.mcp.issue_link_and_coverage_tools")
		session := mcpConnect(t, srv.URL, rwTok.Secret)
		defer session.Close()

		cGeneric := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
			"title": "coverage case", "status": "active", "suite_ref": suite.Code,
		})
		linkJira := mcpCallOK(t, session, "link_issue", map[string]any{
			"case_ref": cGeneric.Code, "provider": "jira", "issue_key": "COV-99", "link_type": "requirement",
		})
		var linkBody struct {
			Provider string `json:"provider"`
			IssueKey string `json:"issue_key"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, linkJira))), &linkBody)
		if linkBody.Provider != "jira" || linkBody.IssueKey != "COV-99" {
			t.Fatalf("unexpected link: %+v", linkBody)
		}

		// Generic tracker provider also works.
		_ = mcpCallOK(t, session, "link_issue", map[string]any{
			"case_ref": cGeneric.Code, "provider": "linear", "issue_key": "LIN-7", "link_type": "requirement",
		})

		cov := mcpCallOK(t, session, "get_issue_coverage", map[string]any{
			"issue_key": "COV-99", "provider": "jira",
		})
		var covBody struct {
			IssueKey string `json:"issue_key"`
			Cases    []struct {
				TestCaseCode string `json:"test_case_code"`
			} `json:"cases"`
			Summary struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
		}
		mustDecode(t, strings.NewReader(string(mustMarshal(t, cov))), &covBody)
		if covBody.IssueKey != "COV-99" || covBody.Summary.TotalCases < 1 {
			t.Fatalf("coverage: %+v", covBody)
		}
		found := false
		for _, c := range covBody.Cases {
			if c.TestCaseCode == cGeneric.Code {
				found = true
			}
		}
		if !found {
			t.Fatalf("coverage missing case %s: %+v", cGeneric.Code, covBody)
		}

		genericCov := mcpCallOK(t, session, "get_issue_coverage", map[string]any{
			"issue_key": "LIN-7", "provider": "linear",
		})
		if !jsonContains(mustMarshal(t, genericCov), `"issue_key":"LIN-7"`) {
			t.Fatalf("generic coverage missing key: %s", mustMarshal(t, genericCov))
		}
	})
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	base := b.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func mcpConnect(t *testing.T, baseURL, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "verdict-e2e", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: baseURL + "/mcp",
		HTTPClient: &http.Client{
			Transport: bearerRoundTripper{token: token},
		},
		DisableStandaloneSSE: true,
	}
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	return session
}

func mcpCall(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

func mcpCallOK(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) any {
	t.Helper()
	res := mcpCall(t, session, name, args)
	if res.IsError {
		t.Fatalf("call %s returned tool error: %#v content=%v", name, res, res.Content)
	}
	if res.StructuredContent == nil {
		t.Fatalf("call %s: missing structured content", name)
	}
	return res.StructuredContent
}

func assertJSONEqual(t *testing.T, label string, restRaw []byte, mcpVal any) {
	t.Helper()
	mcpRaw, err := json.Marshal(mcpVal)
	if err != nil {
		t.Fatalf("%s marshal mcp: %v", label, err)
	}
	var restObj, mcpObj any
	if err := json.Unmarshal(restRaw, &restObj); err != nil {
		t.Fatalf("%s unmarshal rest: %v body=%s", label, err, restRaw)
	}
	if err := json.Unmarshal(mcpRaw, &mcpObj); err != nil {
		t.Fatalf("%s unmarshal mcp: %v body=%s", label, err, mcpRaw)
	}
	restNorm, _ := json.Marshal(restObj)
	mcpNorm, _ := json.Marshal(mcpObj)
	if string(restNorm) != string(mcpNorm) {
		t.Fatalf("%s mismatch\nREST: %s\nMCP:  %s", label, restNorm, mcpNorm)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jsonContains(raw []byte, needle string) bool {
	return strings.Contains(string(raw), needle)
}

func toolErrorMentions(res *mcp.CallToolResult, needle string) bool {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok && strings.Contains(tc.Text, needle) {
			return true
		}
	}
	return false
}
