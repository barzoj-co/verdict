//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/barzoj-co/verdict/internal/ingest"
	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func ingestMux(t *testing.T, maxBytes int64) http.Handler {
	t.Helper()
	cfg := testConfig(t)
	store, err := postgres.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)
	authSvc := &service.AuthService{Store: store}
	catalogSvc := &service.CatalogService{Store: store}
	issueLinkSvc := &service.IssueLinkService{Store: store}
	searchSvc := &service.SearchService{Store: store}
	runSvc := &service.RunService{Store: store}
	return server.NewMuxWithAuth(
		&server.PublicAPI{
			DB: store, Auth: authSvc, Catalog: catalogSvc, IssueLinks: issueLinkSvc, Search: searchSvc, Runs: runSvc,
			IngestMaxBytes: maxBytes,
		},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)
}

func TestCIIngestJUnitRobotUnmappedAndLimits(t *testing.T) {
	// TC-TMS-37..43 / REQ-ING-001..007 (1:1).
	mux := ingestMux(t, 0)
	adminA := provisionTenant(t, mux, "ing-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "ing-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "TMS", "name": "Ingest TMS"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "TMS", "name": "Other"})

	suite := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Ingest suite", nil)
	caseOK := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "OK", "status": "active", "suite_ref": suite.Code,
		"automation_key": "pkg.Class.ok",
	})
	caseFail := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Fail", "status": "active", "suite_ref": suite.Code,
		"automation_key": "pkg.Class.fail",
	})
	caseErr := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Err", "status": "active", "suite_ref": suite.Code,
		"automation_key": "solo_error",
	})
	caseSkip := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Skip", "status": "active", "suite_ref": suite.Code,
		"automation_key": "pkg.Class.skip",
	})
	caseRobot := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Robot login", "status": "active", "suite_ref": suite.Code,
		"automation_key": "Root.Sub.Login",
	})
	caseDup := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Dup", "status": "active", "suite_ref": suite.Code,
		"automation_key": "dup.key",
	})
	_ = caseOK
	_ = caseFail
	_ = caseErr
	_ = caseSkip
	_ = caseRobot
	_ = caseDup

	beforeCases := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?limit=100", roTok.Secret, nil)
	if beforeCases.Code != http.StatusOK {
		t.Fatalf("list cases: %d %s", beforeCases.Code, beforeCases.Body.String())
	}
	var casePage struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	mustDecode(t, beforeCases.Body, &casePage)
	caseCountBefore := len(casePage.Items)

	t.Run("TC-TMS-37_junit_variants_mapping", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.junit_variants_mapping")
		xml := `<?xml version="1.0"?>
<testsuites>
  <testsuite name="suite">
    <testcase classname="pkg.Class" name="ok" time="0.5"/>
    <testcase classname="pkg.Class" name="fail" time="1.25"><failure message="boom">stack</failure></testcase>
    <testcase name="solo_error"><error message="panic">trace</error></testcase>
    <testcase classname="pkg.Class" name="skip"><skipped message="pending"/></testcase>
    <testcase classname="other" name="unknown" time="0.1"><failure message="nope"/></testcase>
  </testsuite>
</testsuites>`
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "junit-variants", "branch": "main", "finish": true,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		if resp.MatchedCount != 4 || resp.UnmappedCount != 1 || resp.RunID == "" || !resp.Finished {
			t.Fatalf("ingest resp: %+v", resp)
		}
		// Re-ingest with finish=true must stay idempotent and not duplicate test_run.finish.
		again := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+resp.RunID+"/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "finish": true,
		})
		if again.Code != http.StatusOK {
			t.Fatalf("re-ingest: %d %s", again.Code, again.Body.String())
		}
		var againResp ingestResp
		mustDecode(t, again.Body, &againResp)
		if againResp.Finished {
			t.Fatalf("re-ingest finish=true must not re-transition: %+v", againResp)
		}
		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?action=test_run.finish&limit=50", adminA.Secret, nil)
		var page struct {
			Items []struct {
				Action   string `json:"action"`
				EntityID string `json:"entity_id"`
			} `json:"items"`
		}
		mustDecode(t, audit.Body, &page)
		finishCount := 0
		for _, item := range page.Items {
			if item.Action == "test_run.finish" && item.EntityID == resp.RunID {
				finishCount++
			}
		}
		if finishCount != 1 {
			t.Fatalf("expected exactly 1 finish audit after re-ingest, got %d in %s", finishCount, audit.Body.String())
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID, roTok.Secret, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("get run: %d %s", got.Code, got.Body.String())
		}
		var run struct {
			Source  string `json:"source"`
			Status  string `json:"status"`
			Summary struct {
				Passed        int `json:"passed"`
				Failed        int `json:"failed"`
				Error         int `json:"error"`
				Skipped       int `json:"skipped"`
				UnmappedCount int `json:"unmapped_count"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &run)
		if run.Source != "ci" || run.Status != "finished" {
			t.Fatalf("run fields: %+v", run)
		}
		if run.Summary.Passed != 1 || run.Summary.Failed != 1 || run.Summary.Error != 1 || run.Summary.Skipped != 1 || run.Summary.UnmappedCount != 1 {
			t.Fatalf("summary: %+v", run.Summary)
		}
		results := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID+"/results", roTok.Secret, nil)
		if results.Code != http.StatusOK {
			t.Fatalf("results: %d %s", results.Code, results.Body.String())
		}
		// Root <testsuite> form also maps.
		rootXML := `<testsuite name="root"><testcase classname="pkg.Class" name="ok" time="0.01"/></testsuite>`
		runRec := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+resp.RunID+"/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "junit", "xml": rootXML,
		})
		if runRec.Code != http.StatusOK {
			t.Fatalf("run ingest: %d %s", runRec.Code, runRec.Body.String())
		}
		charsetXML := `<?xml version="1.0" encoding="ISO-8859-1"?><testsuite name="root"><testcase classname="pkg.Class" name="ok" time="0.01"/></testsuite>`
		charsetRec := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+resp.RunID+"/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "junit", "xml": charsetXML,
		})
		if charsetRec.Code != http.StatusOK {
			t.Fatalf("declared charset: %d %s", charsetRec.Code, charsetRec.Body.String())
		}
	})

	t.Run("TC-TMS-38_robot_output_xml", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.robot_output_xml")
		xml := `<?xml version="1.0"?>
<robot>
  <suite name="Root">
    <suite name="Sub">
      <test name="Login"><status status="PASS" elapsed="0.01"/></test>
      <test name="Missing"><status status="FAIL">no case</status></test>
    </suite>
  </suite>
</robot>`
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "robot", "xml": xml, "name": "robot-run",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("robot ingest: %d %s", rec.Code, rec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		if resp.MatchedCount != 1 || resp.UnmappedCount != 1 {
			t.Fatalf("robot counts: %+v", resp)
		}
		um := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID+"/unmapped-results", roTok.Secret, nil)
		if um.Code != http.StatusOK {
			t.Fatalf("unmapped list: %d %s", um.Code, um.Body.String())
		}
		var page struct {
			Items []struct {
				AutomationKey string `json:"automation_key"`
				Status        string `json:"status"`
				RawName       string `json:"raw_name"`
			} `json:"items"`
		}
		mustDecode(t, um.Body, &page)
		if len(page.Items) != 1 || page.Items[0].AutomationKey != "Root.Sub.Missing" || page.Items[0].Status != "failed" {
			t.Fatalf("unmapped items: %+v", page.Items)
		}
	})

	t.Run("TC-TMS-39_unmapped_never_creates_cases", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.unmapped_never_creates_cases")
		xml := `<testsuites><testsuite><testcase classname="ghost" name="case"><failure message="x"/></testcase></testsuite></testsuites>`
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "unmapped-only",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		if resp.MatchedCount != 0 || resp.UnmappedCount != 1 {
			t.Fatalf("counts: %+v", resp)
		}
		after := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?limit=100", roTok.Secret, nil)
		mustDecode(t, after.Body, &casePage)
		if len(casePage.Items) != caseCountBefore {
			t.Fatalf("case count changed: before=%d after=%d", caseCountBefore, len(casePage.Items))
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID, roTok.Secret, nil)
		var run struct {
			Summary struct {
				UnmappedCount int `json:"unmapped_count"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &run)
		if run.Summary.UnmappedCount != 1 {
			t.Fatalf("summary unmapped: %+v", run.Summary)
		}
		denyCI := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID+"/unmapped-results", ciTok.Secret, nil)
		if denyCI.Code != http.StatusForbidden {
			t.Fatalf("ci:ingest read unmapped: got %d", denyCI.Code)
		}
		denyROWrite := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", roTok.Secret, map[string]any{
			"format": "junit", "xml": xml,
		})
		if denyROWrite.Code != http.StatusForbidden {
			t.Fatalf("agent:ro ingest: got %d", denyROWrite.Code)
		}
	})

	t.Run("TC-TMS-40_duplicate_automation_key_worst_wins", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.duplicate_automation_key_worst_wins")
		xml := `<testsuites><testsuite>
			<testcase classname="dup" name="key" time="0.1"/>
			<testcase classname="dup" name="key"><failure message="f"/></testcase>
			<testcase classname="dup" name="key"><error message="e"/></testcase>
		</testsuite></testsuites>`
		// Map key: classname.name => dup.key
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "dup-run",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		if resp.MatchedCount != 1 {
			t.Fatalf("matched: %+v", resp)
		}
		results := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID+"/results", roTok.Secret, nil)
		var page struct {
			Items []struct {
				Status          string `json:"status"`
				Duplicate       bool   `json:"duplicate"`
				OccurrenceCount int    `json:"occurrence_count"`
				CaseCode        string `json:"case_code"`
			} `json:"items"`
		}
		mustDecode(t, results.Body, &page)
		found := false
		for _, it := range page.Items {
			if it.CaseCode == caseDup.Code {
				found = true
				if it.Status != "error" || !it.Duplicate || it.OccurrenceCount != 3 {
					t.Fatalf("dup result: %+v", it)
				}
			}
		}
		if !found {
			t.Fatalf("dup case result missing: %+v", page.Items)
		}
	})

	t.Run("TC-TMS-41_reingest_idempotent", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.reingest_idempotent")
		xml := `<testsuites><testsuite>
			<testcase classname="pkg.Class" name="ok" time="0.2"/>
			<testcase classname="ghost" name="again"><failure message="x"/></testcase>
		</testsuite></testsuites>`
		first := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "idempotent",
		})
		if first.Code != http.StatusOK {
			t.Fatalf("first: %d %s", first.Code, first.Body.String())
		}
		var resp ingestResp
		mustDecode(t, first.Body, &resp)
		runID := resp.RunID
		second := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+runID+"/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml,
		})
		if second.Code != http.StatusOK {
			t.Fatalf("second: %d %s", second.Code, second.Body.String())
		}
		var again ingestResp
		mustDecode(t, second.Body, &again)
		if again.MatchedCount != 0 || again.UnmappedCount != 0 || again.UnchangedCount < 2 {
			t.Fatalf("second ingest should be no-op writes: %+v", again)
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+runID, roTok.Secret, nil)
		var run struct {
			Summary struct {
				Passed        int `json:"passed"`
				UnmappedCount int `json:"unmapped_count"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &run)
		if run.Summary.Passed != 1 || run.Summary.UnmappedCount != 1 {
			t.Fatalf("counts changed after reingest: %+v", run.Summary)
		}
	})

	t.Run("TC-TMS-42_malformed_report_non_fatal", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.malformed_report_non_fatal")
		bad := mustJSON(t, mux, http.MethodPost, "/v1/projects/NOPE/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": `<testsuites><testsuite><testcase name="x"/></testsuite></testsuites>`,
		})
		if bad.Code != http.StatusOK {
			t.Fatalf("unknown project non_fatal: %d %s", bad.Code, bad.Body.String())
		}
		var resp ingestResp
		mustDecode(t, bad.Body, &resp)
		if len(resp.Errors) == 0 || resp.Errors[0].Code != "unknown_project" {
			t.Fatalf("expected unknown_project error: %+v", resp.Errors)
		}
		mal := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": `<not-xml`,
		})
		if mal.Code != http.StatusOK {
			t.Fatalf("malformed non_fatal: %d %s", mal.Code, mal.Body.String())
		}
		mustDecode(t, mal.Body, &resp)
		if len(resp.Errors) == 0 || resp.Errors[0].Code != "malformed_xml" {
			t.Fatalf("expected malformed_xml: %+v", resp.Errors)
		}
		strict := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests?non_fatal=false", ciTok.Secret, map[string]any{
			"format": "junit", "xml": `<not-xml`,
		})
		if strict.Code != http.StatusBadRequest {
			t.Fatalf("strict malformed: got %d", strict.Code)
		}
		// Partial: missing name skipped with warning; valid entries stored.
		partial := `<testsuites><testsuite>
			<testcase classname="pkg.Class" name="ok" time="0.01"/>
			<testcase classname="pkg.Class" time="0.01"><failure message="nameless"/></testcase>
		</testsuite></testsuites>`
		ok := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": partial, "name": "partial",
		})
		if ok.Code != http.StatusOK {
			t.Fatalf("partial: %d %s", ok.Code, ok.Body.String())
		}
		mustDecode(t, ok.Body, &resp)
		if resp.MatchedCount != 1 || len(resp.Warnings) == 0 {
			t.Fatalf("partial resp: %+v", resp)
		}
		unauth := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", "vrd_not_a_real_token", map[string]any{
			"format": "junit", "xml": partial,
		})
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("auth must stay 401: got %d", unauth.Code)
		}
		invalid := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "csv", "xml": partial,
		})
		if invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid format must stay 400: got %d %s", invalid.Code, invalid.Body.String())
		}
		invalidMissing := mustJSON(t, mux, http.MethodPost, "/v1/projects/NOPE/ingests", ciTok.Secret, map[string]any{
			"format": "csv", "xml": partial,
		})
		if invalidMissing.Code != http.StatusBadRequest {
			t.Fatalf("invalid format on unknown project must stay 400: got %d %s", invalidMissing.Code, invalidMissing.Body.String())
		}
		skippedOnly := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit",
			"xml":    `<testsuites><testsuite><testcase classname="pkg.Class" time="0.01"/></testsuite></testsuites>`,
			"name":   "skipped-only",
			"finish": true,
		})
		if skippedOnly.Code != http.StatusOK {
			t.Fatalf("skipped-only: %d %s", skippedOnly.Code, skippedOnly.Body.String())
		}
		mustDecode(t, skippedOnly.Body, &resp)
		if resp.Finished || resp.MatchedCount != 0 || resp.UnmappedCount != 0 || resp.RunID == "" {
			t.Fatalf("finish without stored entries: %+v", resp)
		}
		gotSkip := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID, roTok.Secret, nil)
		var skipRun struct {
			Status string `json:"status"`
		}
		mustDecode(t, gotSkip.Body, &skipRun)
		if skipRun.Status != "running" {
			t.Fatalf("skipped-only run status: %s", skipRun.Status)
		}
	})

	t.Run("TC-TMS-43_oversize_and_xxe_rejected", func(t *testing.T) {
		declareAutomationKey(t, "e2e.ingest.oversize_and_xxe_rejected")
		tiny := ingestMux(t, 64)
		adminTiny := provisionTenant(t, tiny, "ing-tiny-"+uuid.NewString()[:8])
		ciTiny := createToken(t, tiny, adminTiny.Secret, map[string]any{
			"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
		})
		mustJSON(t, tiny, http.MethodPost, "/v1/projects", adminTiny.Secret, map[string]any{"key": "TMS", "name": "Tiny"})
		big := strings.Repeat("a", 200)
		xml := fmt.Sprintf(`<testsuites><testsuite><testcase name="%s"/></testsuite></testsuites>`, big)
		over := mustJSON(t, tiny, http.MethodPost, "/v1/projects/TMS/ingests", ciTiny.Secret, map[string]any{
			"format": "junit", "xml": xml,
		})
		if over.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversize: got %d %s", over.Code, over.Body.String())
		}
		xxe := `<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><testsuites><testsuite><testcase name="x"/></testsuite></testsuites>`
		xrec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xxe,
		})
		if xrec.Code != http.StatusOK {
			t.Fatalf("xxe non_fatal: %d %s", xrec.Code, xrec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, xrec.Body, &resp)
		if len(resp.Errors) == 0 || resp.Errors[0].Code != "xxe_rejected" {
			t.Fatalf("expected xxe_rejected: %+v", resp.Errors)
		}
		xstrict := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests?non_fatal=false", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xxe,
		})
		if xstrict.Code != http.StatusBadRequest {
			t.Fatalf("xxe strict: got %d", xstrict.Code)
		}
		if err := ingest.RejectUnsafeXML([]byte(xxe)); err == nil {
			t.Fatal("RejectUnsafeXML should fail")
		}
	})

	t.Run("finish_false_when_zero_valid_entries", func(t *testing.T) {
		// All cases skipped (missing name) → 0 stored entries; finish must stay false.
		xml := `<testsuites><testsuite>
			<testcase classname="pkg.Class" time="0.01"><failure message="nameless"/></testcase>
			<testcase classname="pkg.Class"><skipped message="also nameless"/></testcase>
		</testsuite></testsuites>`
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "zero-valid-finish", "finish": true,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
		}
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		if resp.Finished || resp.MatchedCount != 0 || resp.UnmappedCount != 0 {
			t.Fatalf("expected unfinished empty ingest: %+v", resp)
		}
		if resp.RunID == "" {
			t.Fatal("expected run id")
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID, roTok.Secret, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("get run: %d %s", got.Code, got.Body.String())
		}
		var run struct {
			Status string `json:"status"`
		}
		mustDecode(t, got.Body, &run)
		if run.Status != "running" {
			t.Fatalf("run status: %+v", run)
		}
	})

	t.Run("invalid_format_and_key_rule_400_with_non_fatal", func(t *testing.T) {
		badFormat := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "tap", "xml": `<testsuites><testsuite><testcase name="x"/></testsuite></testsuites>`,
		})
		if badFormat.Code != http.StatusBadRequest {
			t.Fatalf("invalid format: got %d %s", badFormat.Code, badFormat.Body.String())
		}
		badRule := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "junit", "key_rule": "classname_only",
			"xml": `<testsuites><testsuite><testcase classname="a" name="b"/></testsuite></testsuites>`,
		})
		if badRule.Code != http.StatusBadRequest {
			t.Fatalf("invalid key_rule: got %d %s", badRule.Code, badRule.Body.String())
		}
		robotXML := `<?xml version="1.0"?><robot><suite name="Root"><test name="T"><status status="PASS"/></test></suite></robot>`
		badRobotRule := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests?non_fatal=true", ciTok.Secret, map[string]any{
			"format": "robot", "key_rule": "classname_only", "xml": robotXML,
		})
		if badRobotRule.Code != http.StatusBadRequest {
			t.Fatalf("invalid key_rule with robot: got %d %s", badRobotRule.Code, badRobotRule.Body.String())
		}
	})

	t.Run("cross_tenant_and_unmapped_immutability", func(t *testing.T) {
		xml := `<testsuites><testsuite><testcase classname="ghost" name="iso"><failure message="x"/></testcase></testsuite></testsuites>`
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/ingests", ciTok.Secret, map[string]any{
			"format": "junit", "xml": xml, "name": "iso",
		})
		var resp ingestResp
		mustDecode(t, rec.Body, &resp)
		other := createToken(t, mux, adminB.Secret, map[string]any{
			"name": "bro", "actor_type": "agent", "scopes": []string{"agent:ro"},
		})
		miss := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+resp.RunID+"/unmapped-results", other.Secret, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant unmapped: got %d", miss.Code)
		}

		cfg := testConfig(t)
		store, err := postgres.Open(context.Background(), cfg)
		if err != nil {
			t.Fatalf("store: %v", err)
		}
		defer store.Close()
		runUUID, err := uuid.Parse(resp.RunID)
		if err != nil {
			t.Fatal(err)
		}
		tenantID := uuid.MustParse(adminA.TenantID)
		var unmappedID uuid.UUID
		err = store.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
				SELECT id FROM unmapped_results WHERE run_id = $1 AND is_current LIMIT 1`, runUUID).Scan(&unmappedID)
		})
		if err != nil {
			t.Fatalf("lookup unmapped: %v", err)
		}
		err = store.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE unmapped_results SET status = 'passed' WHERE id = $1`, unmappedID)
			return err
		})
		if err == nil {
			t.Fatal("expected unmapped content UPDATE rejection")
		}
		if !isInsufficientPrivilege(err) {
			t.Fatalf("expected privilege/immutability error, got: %v", err)
		}
	})
}

type ingestResp struct {
	RunID          string `json:"run_id"`
	MatchedCount   int32  `json:"matched_count"`
	UnmappedCount  int32  `json:"unmapped_count"`
	UnchangedCount int32  `json:"unchanged_count"`
	Finished       bool   `json:"finished"`
	Warnings       []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"warnings"`
	Errors []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
}
