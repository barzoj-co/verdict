//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/issueprovider"
	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func issueLinksMux(t *testing.T, reg *issueprovider.Registry) (http.Handler, *postgres.Store) {
	t.Helper()
	cfg := testConfig(t)
	store, err := postgres.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)
	authSvc := &service.AuthService{Store: store}
	catalogSvc := &service.CatalogService{Store: store}
	issueLinkSvc := &service.IssueLinkService{Store: store, Registry: reg}
	searchSvc := &service.SearchService{Store: store}
	runSvc := &service.RunService{Store: store}
	mux := server.NewMuxWithAuth(
		&server.PublicAPI{DB: store, Auth: authSvc, Catalog: catalogSvc, IssueLinks: issueLinkSvc, Search: searchSvc, Runs: runSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)
	return mux, store
}

func TestIssueLinksAndCoverage(t *testing.T) {
	// TC-TMS-26..29 / REQ-ISS-001..005 (+ TC-TMS-54/67/70 scope aspects covered here)
	reg := issueprovider.NewRegistry()
	reg.Register(issueprovider.NewAdapter("jira", regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`), func(_ context.Context, key string) (issueprovider.VerificationResult, error) {
		switch key {
		case "MISS-404":
			return issueprovider.VerificationResult{Status: issueprovider.StatusNotFound}, nil
		case "DOWN-1":
			return issueprovider.VerificationResult{}, errors.New("tracker outage")
		case "OK-1":
			return issueprovider.VerificationResult{Status: issueprovider.StatusVerified}, nil
		default:
			return issueprovider.VerificationResult{Status: issueprovider.StatusUnverified}, nil
		}
	}))

	mux, store := issueLinksMux(t, reg)
	adminA := provisionTenant(t, mux, "iss-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "iss-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "ANDR", "name": "Android"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "BCKND", "name": "Backend"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "ANDR", "name": "Other"})

	andrSuite := mustJSON(t, mux, http.MethodPost, "/v1/projects/ANDR/suites", rwTok.Secret, map[string]any{"name": "Core"})
	if andrSuite.Code != http.StatusCreated {
		t.Fatalf("andr suite: %d %s", andrSuite.Code, andrSuite.Body.String())
	}
	var andrSuiteBody struct {
		ID string `json:"id"`
	}
	mustDecode(t, andrSuite.Body, &andrSuiteBody)

	bckndSuite := mustJSON(t, mux, http.MethodPost, "/v1/projects/BCKND/suites", rwTok.Secret, map[string]any{"name": "API"})
	if bckndSuite.Code != http.StatusCreated {
		t.Fatalf("bcknd suite: %d %s", bckndSuite.Code, bckndSuite.Body.String())
	}
	var bckndSuiteBody struct {
		ID string `json:"id"`
	}
	mustDecode(t, bckndSuite.Body, &bckndSuiteBody)

	andrCase := mustJSON(t, mux, http.MethodPost, "/v1/projects/ANDR/test-cases", rwTok.Secret, map[string]any{
		"title": "Login", "suite_ref": andrSuiteBody.ID,
	})
	if andrCase.Code != http.StatusCreated {
		t.Fatalf("andr case: %d %s", andrCase.Code, andrCase.Body.String())
	}
	var andrCaseBody struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	mustDecode(t, andrCase.Body, &andrCaseBody)

	bckndCase := mustJSON(t, mux, http.MethodPost, "/v1/projects/BCKND/test-cases", rwTok.Secret, map[string]any{
		"title": "Auth", "suite_ref": bckndSuiteBody.ID,
	})
	if bckndCase.Code != http.StatusCreated {
		t.Fatalf("bcknd case: %d %s", bckndCase.Code, bckndCase.Body.String())
	}
	var bckndCaseBody struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	mustDecode(t, bckndCase.Body, &bckndCaseBody)

	otherCase := mustJSON(t, mux, http.MethodPost, "/v1/projects/ANDR/test-cases", adminB.Secret, map[string]any{
		"title": "Other tenant case",
	})
	if otherCase.Code != http.StatusCreated {
		t.Fatalf("other case: %d %s", otherCase.Code, otherCase.Body.String())
	}
	var otherCaseBody struct {
		Code string `json:"code"`
	}
	mustDecode(t, otherCase.Body, &otherCaseBody)

	t.Run("TC-TMS-26_generic_link_model_and_validation", func(t *testing.T) {
		declareAutomationKey(t, "e2e.issue.link_multi_provider_cross_project")
		declareAutomationKey(t, "e2e.issue.unverified_without_adapter")
		// REQ-ISS-001: multi-provider acceptance + slug/key/url validation
		accepted := []map[string]any{
			{"provider": "jira", "issue_key": "BCKND-426", "link_type": "requirement", "ac_id": "AC2", "url": "https://example.test/browse/BCKND-426"},
			{"provider": "github", "issue_key": "acme-co/tms#12", "link_type": "requirement"},
			{"provider": "bitbucket", "issue_key": "team/repo#7", "link_type": "requirement"},
			{"provider": "asana", "issue_key": "120987654321", "link_type": "requirement"},
			{"provider": "linear", "issue_key": "ENG-99", "link_type": "requirement"},
			{"provider": "custom", "issue_key": "ANY-1", "link_type": "requirement"},
		}
		for _, body := range accepted {
			rec := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("accept %+v: %d %s", body, rec.Code, rec.Body.String())
			}
			var link struct {
				Provider           string  `json:"provider"`
				IssueKey           string  `json:"issue_key"`
				AcID               *string `json:"ac_id"`
				URL                *string `json:"url"`
				VerificationStatus string  `json:"verification_status"`
			}
			mustDecode(t, rec.Body, &link)
			if link.Provider != body["provider"] || link.IssueKey != body["issue_key"] {
				t.Fatalf("payload mismatch: %+v", link)
			}
			if body["provider"] == "jira" {
				if link.AcID == nil || *link.AcID != "AC2" || link.URL == nil {
					t.Fatalf("optional fields: %+v", link)
				}
			}
			if link.VerificationStatus == "" {
				t.Fatal("verification_status required")
			}
		}

		badSlug := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "Bad_Slug", "issue_key": "X-1", "link_type": "requirement",
		})
		if badSlug.Code != http.StatusBadRequest {
			t.Fatalf("bad slug: %d", badSlug.Code)
		}
		badJira := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "bcknd-426", "link_type": "requirement",
		})
		if badJira.Code != http.StatusBadRequest {
			t.Fatalf("bad jira key: %d", badJira.Code)
		}
		badGH := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "github", "issue_key": "not-a-key", "link_type": "requirement",
		})
		if badGH.Code != http.StatusBadRequest {
			t.Fatalf("bad github key: %d", badGH.Code)
		}
		badURL := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "custom", "issue_key": "URL-1", "link_type": "requirement", "url": "ftp://example.test/x",
		})
		if badURL.Code != http.StatusBadRequest {
			t.Fatalf("bad url: %d", badURL.Code)
		}
		unknown := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "figma", "issue_key": "file-1", "link_type": "requirement",
		})
		if unknown.Code != http.StatusCreated {
			t.Fatalf("unknown well-formed slug: %d %s", unknown.Code, unknown.Body.String())
		}
		var unk struct {
			VerificationStatus string `json:"verification_status"`
		}
		mustDecode(t, unknown.Body, &unk)
		if unk.VerificationStatus != "unverified" {
			t.Fatalf("no adapter should be unverified, got %s", unk.VerificationStatus)
		}
	})

	t.Run("TC-TMS-27_mn_links_idempotent_soft_unlink", func(t *testing.T) {
		// Catalog TC-TMS-26 covers multi-provider / cross-project linking (not coverage);
		// declareAutomationKey for that key lives only on TC-TMS-26_generic_link_model_and_validation.
		rec := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "github", "issue_key": "acme-co/core#42", "link_type": "requirement",
		})
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("link github core: %d %s", rec.Code, rec.Body.String())
		}
		var first struct {
			ID string `json:"id"`
		}
		mustDecode(t, rec.Body, &first)

		dup := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "github", "issue_key": "acme-co/core#42", "link_type": "requirement",
		})
		if dup.Code != http.StatusOK {
			t.Fatalf("idempotent duplicate should be 200: %d %s", dup.Code, dup.Body.String())
		}
		var second struct {
			ID string `json:"id"`
		}
		mustDecode(t, dup.Body, &second)
		if second.ID != first.ID {
			t.Fatalf("duplicate created new id: %s vs %s", first.ID, second.ID)
		}

		// BCKND case also links same jira issue (cross-project).
		cross := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+bckndCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "BCKND-426", "link_type": "requirement", "ac_id": "AC2",
		})
		if cross.Code != http.StatusCreated {
			t.Fatalf("cross project link: %d %s", cross.Code, cross.Body.String())
		}

		denyRO := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", roTok.Secret, map[string]any{
			"provider": "custom", "issue_key": "RO-1", "link_type": "requirement",
		})
		if denyRO.Code != http.StatusForbidden {
			t.Fatalf("ro write: %d", denyRO.Code)
		}
		denyCI := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", ciTok.Secret, map[string]any{
			"provider": "custom", "issue_key": "CI-1", "link_type": "requirement",
		})
		if denyCI.Code != http.StatusForbidden {
			t.Fatalf("ci write: %d", denyCI.Code)
		}
		listCI := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", ciTok.Secret, nil)
		if listCI.Code != http.StatusForbidden {
			t.Fatalf("ci list links: %d", listCI.Code)
		}

		unlink := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links/"+first.ID, rwTok.Secret, nil)
		if unlink.Code != http.StatusNoContent {
			t.Fatalf("unlink: %d %s", unlink.Code, unlink.Body.String())
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", roTok.Secret, nil)
		if listed.Code != http.StatusOK {
			t.Fatalf("list after unlink: %d", listed.Code)
		}
		if containsIssueKey(listed.Body.Bytes(), "acme-co/core#42") {
			t.Fatal("soft-unlinked github core still listed")
		}

		tenantID := uuid.MustParse(adminA.TenantID)
		caseID := uuid.MustParse(andrCaseBody.ID)
		active, total, err := store.CountIssueLinksIncludingDeleted(context.Background(), tenantID, caseID)
		if err != nil {
			t.Fatal(err)
		}
		if total <= active {
			t.Fatalf("expected retained soft-deleted row: active=%d total=%d", active, total)
		}

		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log", adminA.Secret, nil)
		if audit.Code != http.StatusOK || !containsSubstring(audit.Body.Bytes(), "issue_link.delete") {
			t.Fatalf("audit missing issue_link.delete: %s", audit.Body.String())
		}

		// Re-link creates a fresh active row.
		relink := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "github", "issue_key": "acme-co/core#42", "link_type": "requirement",
		})
		if relink.Code != http.StatusCreated {
			t.Fatalf("re-link: %d %s", relink.Code, relink.Body.String())
		}
		var relinked struct {
			ID string `json:"id"`
		}
		mustDecode(t, relink.Body, &relinked)
		if relinked.ID == first.ID {
			t.Fatal("re-link reused soft-deleted id")
		}

		wrongCase := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+bckndCaseBody.Code+"/issue-links/"+relinked.ID, rwTok.Secret, nil)
		if wrongCase.Code != http.StatusNotFound {
			t.Fatalf("unlink wrong case: %d", wrongCase.Code)
		}
	})

	t.Run("TC-TMS-28_cross_project_coverage", func(t *testing.T) {
		declareAutomationKey(t, "e2e.issue.coverage_cross_project_cross_provider")
		cfg := testConfig(t)
		adminPool, err := pgxpool.New(context.Background(), cfg.AdminDSN)
		if err != nil {
			t.Fatal(err)
		}
		defer adminPool.Close()

		tenantID := uuid.MustParse(adminA.TenantID)
		andrProjectID := projectIDByKey(t, mux, adminA.Secret, "ANDR")
		bckndProjectID := projectIDByKey(t, mux, adminA.Secret, "BCKND")
		seedRunResult(t, adminPool, tenantID, andrProjectID, uuid.MustParse(andrSuiteBody.ID), uuid.MustParse(andrCaseBody.ID), "main", "passed")
		seedRunResult(t, adminPool, tenantID, bckndProjectID, uuid.MustParse(bckndSuiteBody.ID), uuid.MustParse(bckndCaseBody.ID), "main", "error")
		seedRunResult(t, adminPool, tenantID, andrProjectID, uuid.MustParse(andrSuiteBody.ID), uuid.MustParse(andrCaseBody.ID), "main", "failed") // newer

		// Also link other tenant with same key — must not leak.
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+otherCaseBody.Code+"/issue-links", adminB.Secret, map[string]any{
			"provider": "jira", "issue_key": "BCKND-426", "link_type": "requirement", "ac_id": "AC2",
		})

		cov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=BCKND-426&ac_id=AC2&last_n=2", roTok.Secret, nil)
		if cov.Code != http.StatusOK {
			t.Fatalf("coverage: %d %s", cov.Code, cov.Body.String())
		}
		var body struct {
			Provider string `json:"provider"`
			Cases    []struct {
				TestCaseCode  string   `json:"test_case_code"`
				ProjectKey    string   `json:"project_key"`
				LatestStatus  string   `json:"latest_status"`
				LastNStatuses []string `json:"last_n_statuses"`
			} `json:"cases"`
			Summary struct {
				TotalCases int `json:"total_cases"`
				Passed     int `json:"passed"`
				Failed     int `json:"failed"`
				Error      int `json:"error"`
				NotRun     int `json:"not_run"`
			} `json:"summary"`
		}
		mustDecode(t, cov.Body, &body)
		if body.Provider != "jira" || body.Summary.TotalCases != 2 {
			t.Fatalf("coverage payload: %+v", body)
		}
		if body.Summary.Failed < 1 {
			t.Fatalf("expected failed count: %+v", body.Summary)
		}
		if body.Summary.Error != 1 {
			t.Fatalf("expected error status counted in summary (not not_run): %+v", body.Summary)
		}
		for _, c := range body.Cases {
			if c.ProjectKey != "ANDR" && c.ProjectKey != "BCKND" {
				t.Fatalf("unexpected project: %s", c.ProjectKey)
			}
			if c.TestCaseCode == andrCaseBody.Code {
				if c.LatestStatus != "failed" || len(c.LastNStatuses) == 0 {
					t.Fatalf("andr statuses: %+v", c)
				}
			}
			if c.TestCaseCode == bckndCaseBody.Code && c.LatestStatus != "error" {
				t.Fatalf("bcknd latest_status want error, got %+v", c)
			}
		}

		gh := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=github&issue_key="+url.QueryEscape("acme-co/core#42"), ciTok.Secret, nil)
		if gh.Code != http.StatusOK {
			t.Fatalf("ci coverage: %d %s", gh.Code, gh.Body.String())
		}

		// Bare issue_key single provider.
		bare := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key="+url.QueryEscape("acme-co/core#42"), roTok.Secret, nil)
		if bare.Code != http.StatusOK || !containsSubstring(bare.Body.Bytes(), `"provider":"github"`) {
			t.Fatalf("bare single provider: %d %s", bare.Code, bare.Body.String())
		}

		// Make BCKND-426 ambiguous without ac_id by also linking github with same key? Can't — different key formats.
		// Link custom with same key "SHARED-1" on two providers.
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "custom", "issue_key": "SHARED-1", "link_type": "requirement",
		})
		mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+bckndCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "asana", "issue_key": "SHARED-1", "link_type": "requirement",
		})
		amb := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=SHARED-1", roTok.Secret, nil)
		if amb.Code != http.StatusConflict {
			t.Fatalf("ambiguous bare key: %d %s", amb.Code, amb.Body.String())
		}
		var ambBody struct {
			CandidateProviders []string `json:"candidate_providers"`
		}
		mustDecode(t, amb.Body, &ambBody)
		if len(ambBody.CandidateProviders) != 2 || ambBody.CandidateProviders[0] != "asana" || ambBody.CandidateProviders[1] != "custom" {
			t.Fatalf("candidates: %+v", ambBody.CandidateProviders)
		}

		empty := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?issue_key=NO-SUCH", roTok.Secret, nil)
		if empty.Code != http.StatusOK {
			t.Fatalf("empty coverage: %d", empty.Code)
		}
		var emptyBody struct {
			Cases   []any `json:"cases"`
			Summary struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
		}
		mustDecode(t, empty.Body, &emptyBody)
		if len(emptyBody.Cases) != 0 || emptyBody.Summary.TotalCases != 0 {
			t.Fatalf("expected empty: %+v", emptyBody)
		}

		// Soft-unlinked link disappears from coverage.
		listed := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", roTok.Secret, nil)
		var links struct {
			Items []struct {
				ID       string `json:"id"`
				IssueKey string `json:"issue_key"`
				Provider string `json:"provider"`
			} `json:"items"`
		}
		mustDecode(t, listed.Body, &links)
		var unlinkID string
		for _, it := range links.Items {
			if it.Provider == "github" && it.IssueKey == "acme-co/core#42" {
				unlinkID = it.ID
			}
		}
		if unlinkID == "" {
			t.Fatal("missing github core link to unlink for coverage check")
		}
		mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links/"+unlinkID, rwTok.Secret, nil)
		after := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=github&issue_key="+url.QueryEscape("acme-co/core#42"), roTok.Secret, nil)
		var afterBody struct {
			Cases   []any `json:"cases"`
			Summary struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
		}
		mustDecode(t, after.Body, &afterBody)
		if afterBody.Summary.TotalCases != 0 || len(afterBody.Cases) != 0 {
			t.Fatalf("soft-deleted link still in coverage: %+v", afterBody)
		}
	})

	t.Run("TC-TMS-29_adapters_scopes_isolation", func(t *testing.T) {
		// e2e.issue.unverified_without_adapter is declared only on
		// TC-TMS-26_generic_link_model_and_validation (unknown provider → unverified).
		declareAutomationKey(t, "e2e.issue.no_tracker_writeback")
		verified := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "OK-1", "link_type": "requirement",
		})
		if verified.Code != http.StatusCreated {
			t.Fatalf("verified write: %d %s", verified.Code, verified.Body.String())
		}
		var v struct {
			VerificationStatus string `json:"verification_status"`
		}
		mustDecode(t, verified.Body, &v)
		if v.VerificationStatus != "verified" {
			t.Fatalf("want verified got %s", v.VerificationStatus)
		}

		nf := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "MISS-404", "link_type": "requirement",
		})
		if nf.Code != http.StatusCreated {
			t.Fatalf("not_found must not fail write: %d %s", nf.Code, nf.Body.String())
		}
		mustDecode(t, nf.Body, &v)
		if v.VerificationStatus != "not_found" {
			t.Fatalf("want not_found got %s", v.VerificationStatus)
		}

		outage := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+andrCaseBody.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "DOWN-1", "link_type": "requirement",
		})
		if outage.Code != http.StatusCreated {
			t.Fatalf("outage must not fail write: %d %s", outage.Code, outage.Body.String())
		}
		mustDecode(t, outage.Body, &v)
		if v.VerificationStatus != "unverified" {
			t.Fatalf("want unverified on outage got %s", v.VerificationStatus)
		}

		// Project-restricted token isolation.
		restricted := createToken(t, mux, adminA.Secret, map[string]any{
			"name": "andr-only", "actor_type": "agent", "scopes": []string{"agent:ro"},
			"project_ids": []string{projectIDByKey(t, mux, adminA.Secret, "ANDR").String()},
		})
		cov := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=BCKND-426&ac_id=AC2", restricted.Secret, nil)
		if cov.Code != http.StatusOK {
			t.Fatalf("restricted coverage: %d %s", cov.Code, cov.Body.String())
		}
		var body struct {
			Cases []struct {
				ProjectKey string `json:"project_key"`
			} `json:"cases"`
		}
		mustDecode(t, cov.Body, &body)
		for _, c := range body.Cases {
			if c.ProjectKey != "ANDR" {
				t.Fatalf("leaked project %s", c.ProjectKey)
			}
		}

		missCase := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+bckndCaseBody.Code+"/issue-links", restricted.Secret, nil)
		if missCase.Code != http.StatusNotFound {
			t.Fatalf("restricted other project case: %d", missCase.Code)
		}

		// Cross-tenant: tenant B cannot see tenant A links via coverage.
		covB := mustJSON(t, mux, http.MethodGet, "/v1/issues/coverage?provider=jira&issue_key=OK-1", adminB.Secret, nil)
		if covB.Code != http.StatusOK {
			t.Fatalf("tenant B coverage: %d", covB.Code)
		}
		var bodyB struct {
			Summary struct {
				TotalCases int `json:"total_cases"`
			} `json:"summary"`
		}
		mustDecode(t, covB.Body, &bodyB)
		if bodyB.Summary.TotalCases != 0 {
			t.Fatalf("cross-tenant leak: %+v", bodyB)
		}
	})
}

func containsIssueKey(raw []byte, key string) bool {
	var body struct {
		Items []struct {
			IssueKey string `json:"issue_key"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return false
	}
	for _, it := range body.Items {
		if it.IssueKey == key {
			return true
		}
	}
	return false
}

func containsSubstring(b []byte, s string) bool {
	return strings.Contains(string(b), s)
}

func projectIDByKey(t *testing.T, mux http.Handler, secret, key string) uuid.UUID {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodGet, "/v1/projects/"+key, secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get project %s: %d %s", key, rec.Code, rec.Body.String())
	}
	var body struct {
		ID string `json:"id"`
	}
	mustDecode(t, rec.Body, &body)
	return uuid.MustParse(body.ID)
}

func seedRunResult(t *testing.T, admin *pgxpool.Pool, tenantID, projectID, suiteID, caseID uuid.UUID, branch, status string) {
	t.Helper()
	runID := uuid.New()
	resultID := uuid.New()
	mustExec(t, admin, `
		INSERT INTO test_runs (tenant_id, id, project_id, suite_id, name, source, status, git_branch, created_by)
		VALUES ($1, $2, $3, $4, $5, 'ci', 'finished', $6, 'e2e')`,
		tenantID, runID, projectID, suiteID, "run-"+runID.String()[:8], branch)
	mustExec(t, admin, `
		INSERT INTO test_results (tenant_id, id, run_id, test_case_id, status, actor)
		VALUES ($1, $2, $3, $4, $5, 'e2e')`,
		tenantID, resultID, runID, caseID, status)
}
