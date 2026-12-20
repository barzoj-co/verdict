//go:build e2e

package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestVisibilityHistoryFailingFlaky(t *testing.T) {
	// TC-TMS-44..47 / REQ-VIS-001..005 (1:1). TC-TMS-33 history coverage lives in runs_test.go;
	// TC-TMS-42 malformed non-fatal lives in ingest_test.go.
	mux := catalogMux(t)
	admin := provisionTenant(t, mux, "vis-"+uuid.NewString()[:8])
	roTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{"key": "TMS", "name": "Visibility TMS"})
	suite := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Vis root", nil)
	cA := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Case A", "status": "active", "suite_ref": suite.Code, "tags": []string{"vis"},
	})
	cB := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Case B", "status": "active", "suite_ref": suite.Code, "tags": []string{"vis"},
	})
	cC := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Case C", "status": "active", "suite_ref": suite.Code, "tags": []string{"vis"},
	})
	cD := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Case D skip-only", "status": "active", "suite_ref": suite.Code, "tags": []string{"vis"},
	})

	t.Run("TC-TMS-44_run_summary_not_run", func(t *testing.T) {
		declareAutomationKey(t, "e2e.visibility.run_summary_not_run")
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "partial", "source": "manual",
			"case_ids": []string{cA.ID, cB.ID, cC.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cA.ID, "status": "passed",
		})
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("get run: %d %s", got.Code, got.Body.String())
		}
		var body struct {
			Summary struct {
				Expected      int `json:"expected"`
				Passed        int `json:"passed"`
				Untested      int `json:"untested"`
				NotRun        int `json:"not_run"`
				UnmappedCount int `json:"unmapped_count"`
				UntestedCases []struct {
					CaseID   string `json:"case_id"`
					CaseCode string `json:"case_code"`
				} `json:"untested_cases"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &body)
		if body.Summary.Expected != 3 || body.Summary.Passed != 1 {
			t.Fatalf("counts: %+v", body.Summary)
		}
		if body.Summary.Untested != 2 || body.Summary.NotRun != 2 {
			t.Fatalf("not-run count: untested=%d not_run=%d", body.Summary.Untested, body.Summary.NotRun)
		}
		if len(body.Summary.UntestedCases) != 2 {
			t.Fatalf("untested_cases: %+v", body.Summary.UntestedCases)
		}
		seen := map[string]bool{}
		for _, u := range body.Summary.UntestedCases {
			seen[u.CaseID] = true
		}
		if seen[cA.ID] || !seen[cB.ID] || !seen[cC.ID] {
			t.Fatalf("untested_cases ids: %v", seen)
		}
		// Counts sum to expected set size.
		summed := body.Summary.Passed + body.Summary.Untested
		if summed != body.Summary.Expected {
			t.Fatalf("counts do not sum to expected: passed+untested=%d expected=%d", summed, body.Summary.Expected)
		}
		// No CI gate field in the payload.
		raw := got.Body.String()
		for _, needle := range []string{`"gate"`, `"pass_fail"`, `"ci_gate"`} {
			if strings.Contains(raw, needle) {
				t.Fatalf("unexpected gate field %s in summary: %s", needle, raw)
			}
		}
	})

	t.Run("TC-TMS-45_history_branch_filter_limit", func(t *testing.T) {
		declareAutomationKey(t, "e2e.visibility.history_branch_filter_limit")
		mainRun := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "hist-main", "source": "manual", "branch": "main", "case_ids": []string{cA.ID},
		})
		featRun := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "hist-feat", "source": "manual", "branch": "feature/x", "case_ids": []string{cA.ID},
		})
		ciMain := mustCreateRun(t, mux, ciTok.Secret, map[string]any{
			"name": "hist-ci", "source": "ci", "branch": "main", "commit_sha": "deadbeef",
			"case_ids": []string{cA.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+mainRun.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cA.ID, "status": "passed",
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+featRun.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cA.ID, "status": "failed",
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+ciMain.ID+"/results", ciTok.Secret, map[string]any{
			"case_id": cA.ID, "status": "error",
		})

		mainHist := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+cA.Code+"/history?branch=main&limit=1", roTok.Secret, nil)
		if mainHist.Code != http.StatusOK {
			t.Fatalf("main hist: %d %s", mainHist.Code, mainHist.Body.String())
		}
		var page struct {
			Items []struct {
				RunID  string  `json:"run_id"`
				Source string  `json:"source"`
				Branch *string `json:"branch"`
				Status string  `json:"status"`
			} `json:"items"`
		}
		mustDecode(t, mainHist.Body, &page)
		if len(page.Items) != 1 {
			t.Fatalf("limit=1 want 1, got %d", len(page.Items))
		}
		if page.Items[0].Branch == nil || *page.Items[0].Branch != "main" {
			t.Fatalf("branch filter failed: %+v", page.Items[0])
		}

		all := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+cA.ID+"/history?limit=50", roTok.Secret, nil)
		mustDecode(t, all.Body, &page)
		if len(page.Items) < 3 {
			t.Fatalf("want >=3 history entries across branches, got %d", len(page.Items))
		}

		// Superseded (non-current) results are excluded: re-submit in the same run → one entry.
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+mainRun.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cA.ID, "status": "failed",
		})
		afterSuper := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+cA.Code+"/history?branch=main&limit=50", roTok.Secret, nil)
		if afterSuper.Code != http.StatusOK {
			t.Fatalf("history after supersede: %d %s", afterSuper.Code, afterSuper.Body.String())
		}
		mustDecode(t, afterSuper.Body, &page)
		mainCount := 0
		for _, it := range page.Items {
			if it.RunID == mainRun.ID {
				mainCount++
				if it.Status != "failed" {
					t.Fatalf("superseded history status: want failed, got %s", it.Status)
				}
			}
		}
		if mainCount != 1 {
			t.Fatalf("want exactly 1 current history entry for mainRun, got %d", mainCount)
		}
	})

	t.Run("soft_deleted_project_case_history_404", func(t *testing.T) {
		declareAutomationKey(t, "e2e.visibility.soft_deleted_project_case_history_404")
		mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{"key": "GONE", "name": "Gone Vis"})
		goneCase := mustCreateCase(t, mux, rwTok.Secret, "GONE", map[string]any{
			"title": "Gone hist case", "status": "active",
		})
		run := mustJSON(t, mux, http.MethodPost, "/v1/projects/GONE/runs", rwTok.Secret, map[string]any{
			"name": "gone-hist", "source": "manual", "case_ids": []string{goneCase.ID},
		})
		if run.Code != http.StatusCreated {
			t.Fatalf("create gone run: %d %s", run.Code, run.Body.String())
		}
		var goneRun struct {
			ID string `json:"id"`
		}
		mustDecode(t, run.Body, &goneRun)
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+goneRun.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": goneCase.ID, "status": "passed",
		})

		liveHist := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+goneCase.Code+"/history", roTok.Secret, nil)
		if liveHist.Code != http.StatusOK {
			t.Fatalf("live history: %d %s", liveHist.Code, liveHist.Body.String())
		}

		del := mustJSON(t, mux, http.MethodDelete, "/v1/projects/GONE", admin.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("delete project: %d %s", del.Code, del.Body.String())
		}

		goneCaseGet := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+goneCase.Code, roTok.Secret, nil)
		if goneCaseGet.Code != http.StatusNotFound {
			t.Fatalf("soft-deleted project get case: got %d, want 404", goneCaseGet.Code)
		}
		goneHist := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+goneCase.Code+"/history", roTok.Secret, nil)
		if goneHist.Code != http.StatusNotFound {
			t.Fatalf("soft-deleted project case history: got %d, want 404 (%s)", goneHist.Code, goneHist.Body.String())
		}
	})

	t.Run("TC-TMS-46_failing_tests_latest", func(t *testing.T) {
		declareAutomationKey(t, "e2e.visibility.failing_tests_latest")
		// cB: fail then pass → not listed
		r1 := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "fail-then-pass-1", "source": "manual", "branch": "main", "case_ids": []string{cB.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+r1.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cB.ID, "status": "failed",
		})
		r2 := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "fail-then-pass-2", "source": "manual", "branch": "main", "case_ids": []string{cB.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+r2.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cB.ID, "status": "passed",
		})

		// cC: pass then fail → listed
		r3 := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "pass-then-fail-1", "source": "manual", "branch": "main", "case_ids": []string{cC.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+r3.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cC.ID, "status": "passed",
		})
		r4 := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "pass-then-fail-2", "source": "manual", "branch": "main", "case_ids": []string{cC.ID},
		})
		mustJSON(t, mux, http.MethodPost, "/v1/runs/"+r4.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": cC.ID, "status": "error",
		})

		resp := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/failing-tests?branch=main", roTok.Secret, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("failing: %d %s", resp.Code, resp.Body.String())
		}
		var body struct {
			Items []struct {
				CaseID       string `json:"case_id"`
				LatestStatus string `json:"latest_status"`
			} `json:"items"`
		}
		mustDecode(t, resp.Body, &body)
		foundB, foundC := false, false
		for _, it := range body.Items {
			if it.CaseID == cB.ID {
				foundB = true
			}
			if it.CaseID == cC.ID {
				foundC = true
				if it.LatestStatus != "error" && it.LatestStatus != "failed" {
					t.Fatalf("cC latest_status=%s", it.LatestStatus)
				}
			}
		}
		if foundB {
			t.Fatal("cB failed then passed must NOT be listed")
		}
		if !foundC {
			t.Fatal("cC passed then failed/error must be listed")
		}
	})

	t.Run("TC-TMS-47_flaky_window", func(t *testing.T) {
		declareAutomationKey(t, "e2e.visibility.flaky_window")
		// cA: passed + failed in window → flaky
		for i, st := range []string{"passed", "failed", "passed"} {
			run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
				"name": fmt.Sprintf("flaky-a-%d", i), "source": "manual", "branch": "develop",
				"case_ids": []string{cA.ID},
			})
			mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
				"case_id": cA.ID, "status": st,
			})
		}
		// cD: only skipped/blocked flips → not flaky
		for i, st := range []string{"skipped", "blocked", "skipped"} {
			run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
				"name": fmt.Sprintf("skip-d-%d", i), "source": "manual", "branch": "develop",
				"case_ids": []string{cD.ID},
			})
			mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
				"case_id": cD.ID, "status": st,
			})
		}

		resp := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/flaky-tests?branch=develop&window=10", roTok.Secret, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("flaky: %d %s", resp.Code, resp.Body.String())
		}
		var body struct {
			Items []struct {
				CaseID      string   `json:"case_id"`
				PassedCount int      `json:"passed_count"`
				FailedCount int      `json:"failed_count"`
				Statuses    []string `json:"statuses"`
				Window      int      `json:"window"`
			} `json:"items"`
		}
		mustDecode(t, resp.Body, &body)
		foundA, foundD := false, false
		for _, it := range body.Items {
			if it.CaseID == cA.ID {
				foundA = true
				if it.PassedCount < 1 || it.FailedCount < 1 {
					t.Fatalf("flaky counts: %+v", it)
				}
				if it.Window != 10 {
					t.Fatalf("window: %d", it.Window)
				}
			}
			if it.CaseID == cD.ID {
				foundD = true
			}
		}
		if !foundA {
			t.Fatal("cA with passed+failed must be flaky")
		}
		if foundD {
			t.Fatal("cD with only skipped/blocked must NOT be flaky")
		}

		// Tenant/project scoping: unknown project → 404; ci:ingest cannot read.
		miss := mustJSON(t, mux, http.MethodGet, "/v1/projects/ZZZZ/flaky-tests", roTok.Secret, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("unknown project: got %d", miss.Code)
		}
		deny := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/flaky-tests", ciTok.Secret, nil)
		if deny.Code != http.StatusForbidden {
			t.Fatalf("ci flaky read: got %d", deny.Code)
		}
	})
}
