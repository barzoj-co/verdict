//go:build e2e

package e2e_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// TestTypedIssueLinks covers requirement vs bug link roles (issue #49 / TC-TMS-71..82).
func TestTypedIssueLinks(t *testing.T) {
	declareAutomationKey(t, "e2e.issue.typed_link_create_list_idempotency")
	declareAutomationKey(t, "e2e.issue.bug_excluded_from_requirement_coverage")
	declareAutomationKey(t, "e2e.issue.same_key_both_roles")
	declareAutomationKey(t, "e2e.issue.coverage_link_type_filter")
	declareAutomationKey(t, "e2e.issue.typed_link_tenant_isolation")
	declareAutomationKey(t, "e2e.issue.typed_link_missing_type_rejected")
	declareAutomationKey(t, "e2e.issue.typed_link_list_filter")
	declareAutomationKey(t, "e2e.issue.bare_key_ignores_bug_only_providers")
	declareAutomationKey(t, "e2e.issue.bug_soft_unlink_retained")
	declareAutomationKey(t, "e2e.issue.typed_link_invalid_type_rejected")
	// e2e.issue.typed_link_mcp_parity is declared in mcp_test.go
	// e2e.issue.typed_link_upgrade_backfill is declared in upgrade_017_test.go

	mux, store := issueLinksMux(t, nil)
	adminA := provisionTenant(t, mux, "typed-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "typed-b-"+uuid.NewString()[:8])
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "TMS", "name": "TMS"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "TMS", "name": "Other"})

	suite := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{"name": "Typed"})
	if suite.Code != http.StatusCreated {
		t.Fatalf("suite: %d %s", suite.Code, suite.Body.String())
	}
	var suiteBody struct {
		ID string `json:"id"`
	}
	mustDecode(t, suite.Body, &suiteBody)

	tcRec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
		"title": "Failing case with bug backlink", "suite_ref": suiteBody.ID, "status": "active",
	})
	if tcRec.Code != http.StatusCreated {
		t.Fatalf("case: %d %s", tcRec.Code, tcRec.Body.String())
	}
	var tcBody struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	mustDecode(t, tcRec.Body, &tcBody)

	otherCase := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", adminB.Secret, map[string]any{
		"title": "Other tenant",
	})
	if otherCase.Code != http.StatusCreated {
		t.Fatalf("other case: %d %s", otherCase.Code, otherCase.Body.String())
	}
	var otherBody struct {
		Code string `json:"code"`
	}
	mustDecode(t, otherCase.Body, &otherBody)

	t.Run("missing_link_type_rejected", func(t *testing.T) {
		rec := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "REQ-1",
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("want 400 missing link_type, got %d %s", rec.Code, rec.Body.String())
		}
		bad := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "REQ-1", "link_type": "story",
		})
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("want 400 invalid link_type, got %d %s", bad.Code, bad.Body.String())
		}
	})

	t.Run("same_key_both_roles_and_idempotency", func(t *testing.T) {
		req := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "SHARED-7", "link_type": "requirement", "ac_id": "AC1",
		})
		if req.Code != http.StatusCreated {
			t.Fatalf("requirement create: %d %s", req.Code, req.Body.String())
		}
		var reqLink struct {
			ID       string `json:"id"`
			LinkType string `json:"link_type"`
		}
		mustDecode(t, req.Body, &reqLink)
		if reqLink.LinkType != "requirement" {
			t.Fatalf("link_type=%s", reqLink.LinkType)
		}

		bug := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "SHARED-7", "link_type": "bug", "ac_id": "AC1",
		})
		if bug.Code != http.StatusCreated {
			t.Fatalf("bug create: %d %s", bug.Code, bug.Body.String())
		}
		var bugLink struct {
			ID       string `json:"id"`
			LinkType string `json:"link_type"`
		}
		mustDecode(t, bug.Body, &bugLink)
		if bugLink.LinkType != "bug" || bugLink.ID == reqLink.ID {
			t.Fatalf("bug link: %+v req=%+v", bugLink, reqLink)
		}

		dupReq := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "SHARED-7", "link_type": "requirement", "ac_id": "AC1",
		})
		if dupReq.Code != http.StatusOK {
			t.Fatalf("idempotent requirement: %d %s", dupReq.Code, dupReq.Body.String())
		}
		var dupBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, dupReq.Body, &dupBody)
		if dupBody.ID != reqLink.ID {
			t.Fatalf("idempotent id mismatch: %s vs %s", dupBody.ID, reqLink.ID)
		}

		listed := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tcBody.Code+"/issue-links", roTok.Secret, nil)
		if listed.Code != http.StatusOK {
			t.Fatalf("list: %d %s", listed.Code, listed.Body.String())
		}
		var listBody struct {
			Items []struct {
				LinkType string `json:"link_type"`
				IssueKey string `json:"issue_key"`
			} `json:"items"`
		}
		mustDecode(t, listed.Body, &listBody)
		if len(listBody.Items) != 2 {
			t.Fatalf("want 2 links, got %+v", listBody.Items)
		}

		bugsOnly := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tcBody.Code+"/issue-links?link_type=bug", roTok.Secret, nil)
		if bugsOnly.Code != http.StatusOK {
			t.Fatalf("list bug: %d %s", bugsOnly.Code, bugsOnly.Body.String())
		}
		mustDecode(t, bugsOnly.Body, &listBody)
		if len(listBody.Items) != 1 || listBody.Items[0].LinkType != "bug" {
			t.Fatalf("bug filter: %+v", listBody.Items)
		}
	})

	t.Run("coverage_excludes_bug_links", func(t *testing.T) {
		// Default coverage is requirement-only.
		cov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=SHARED-7&ac_id=AC1", roTok.Secret, nil)
		if cov.Code != http.StatusOK {
			t.Fatalf("coverage: %d %s", cov.Code, cov.Body.String())
		}
		var covBody struct {
			LinkType string `json:"link_type"`
			Summary  struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
			Cases []struct {
				TestCaseCode string `json:"test_case_code"`
			} `json:"cases"`
		}
		mustDecode(t, cov.Body, &covBody)
		if covBody.LinkType != "requirement" || covBody.Summary.TotalCases != 1 {
			t.Fatalf("requirement coverage: %+v", covBody)
		}
		if len(covBody.Cases) != 1 || covBody.Cases[0].TestCaseCode != tcBody.Code {
			t.Fatalf("cases: %+v", covBody.Cases)
		}

		bugOnlyKey := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "custom", "issue_key": "BUG-ONLY-1", "link_type": "bug",
		})
		if bugOnlyKey.Code != http.StatusCreated {
			t.Fatalf("bug-only create: %d %s", bugOnlyKey.Code, bugOnlyKey.Body.String())
		}
		emptyReq := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=custom&issue_key=BUG-ONLY-1", roTok.Secret, nil)
		if emptyReq.Code != http.StatusOK {
			t.Fatalf("empty req coverage: %d %s", emptyReq.Code, emptyReq.Body.String())
		}
		mustDecode(t, emptyReq.Body, &covBody)
		if covBody.LinkType != "requirement" || covBody.Summary.TotalCases != 0 || len(covBody.Cases) != 0 {
			t.Fatalf("bug must not pollute requirement coverage: %+v", covBody)
		}

		bugCov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=custom&issue_key=BUG-ONLY-1&link_type=bug", roTok.Secret, nil)
		if bugCov.Code != http.StatusOK {
			t.Fatalf("bug coverage: %d %s", bugCov.Code, bugCov.Body.String())
		}
		mustDecode(t, bugCov.Body, &covBody)
		if covBody.LinkType != "bug" || covBody.Summary.TotalCases != 1 {
			t.Fatalf("bug coverage: %+v", covBody)
		}

		// Bare-key ambiguity: requirement-only providers must ignore bug-only providers.
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "asana", "issue_key": "BARE-9", "link_type": "bug",
		})
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "linear", "issue_key": "BARE-9", "link_type": "requirement",
		})
		bare := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=BARE-9", roTok.Secret, nil)
		if bare.Code != http.StatusOK {
			t.Fatalf("bare requirement resolve: %d %s", bare.Code, bare.Body.String())
		}
		var bareBody struct {
			Provider *string `json:"provider"`
			LinkType string  `json:"link_type"`
			Summary  struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
		}
		mustDecode(t, bare.Body, &bareBody)
		if bareBody.LinkType != "requirement" || bareBody.Provider == nil || *bareBody.Provider != "linear" || bareBody.Summary.TotalCases != 1 {
			t.Fatalf("bare resolve should ignore bug-only asana: %+v", bareBody)
		}
	})

	t.Run("soft_unlink_retains_bug_history", func(t *testing.T) {
		created := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+tcBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "github", "issue_key": "acme/repo#99", "link_type": "bug",
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", created.Code, created.Body.String())
		}
		var link struct {
			ID string `json:"id"`
		}
		mustDecode(t, created.Body, &link)
		del := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+tcBody.Code+"/issue-links/"+link.ID, rwTok.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("unlink: %d %s", del.Code, del.Body.String())
		}
		caseUUID := uuid.MustParse(tcBody.ID)
		tenantID := uuid.MustParse(adminA.TenantID)
		active, total, err := store.CountIssueLinksIncludingDeleted(context.Background(), tenantID, caseUUID)
		if err != nil {
			t.Fatal(err)
		}
		if total <= active {
			t.Fatalf("expected retained soft-deleted row: active=%d total=%d", active, total)
		}
		// Soft-unlinked bug is gone from active list/coverage but row retained.
		listed := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+tcBody.Code+"/issue-links?link_type=bug", roTok.Secret, nil)
		var listBody struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		mustDecode(t, listed.Body, &listBody)
		for _, it := range listBody.Items {
			if it.ID == link.ID {
				t.Fatal("soft-unlinked bug still listed")
			}
		}
	})

	t.Run("tenant_isolation", func(t *testing.T) {
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+otherBody.Code+"/issue-links", adminB.Secret, map[string]any{
			"provider": "jira", "issue_key": "SHARED-7", "link_type": "requirement", "ac_id": "AC1",
		})
		cov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=SHARED-7&ac_id=AC1", roTok.Secret, nil)
		if cov.Code != http.StatusOK {
			t.Fatalf("coverage: %d %s", cov.Code, cov.Body.String())
		}
		var covBody struct {
			Summary struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
			Cases []struct {
				TestCaseCode string `json:"test_case_code"`
			} `json:"cases"`
		}
		mustDecode(t, cov.Body, &covBody)
		if covBody.Summary.TotalCases != 1 || len(covBody.Cases) != 1 || covBody.Cases[0].TestCaseCode != tcBody.Code {
			t.Fatalf("tenant leak: %+v", covBody)
		}
	})
}
