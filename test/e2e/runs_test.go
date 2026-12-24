//go:build e2e

package e2e_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func runsMux(t *testing.T) http.Handler {
	t.Helper()
	return catalogMux(t)
}

func TestUnifiedTestRunsAndResults(t *testing.T) {
	// TC-TMS-30..36 / REQ-RUN-001..007 (1:1). Cross-tenant RLS is covered separately
	// without claiming TC-TMS-41 (reserved for CI re-ingest idempotency / T-07).
	mux := runsMux(t)
	adminA := provisionTenant(t, mux, "run-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "run-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	humanTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "human-rw", "actor_type": "human", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "TMS", "name": "Runs TMS"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "ANDR", "name": "Android"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "TMS", "name": "Other TMS"})

	root := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Root", nil)
	child := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Child", &root.Code)
	_ = mustCreateSuite(t, mux, createToken(t, mux, adminB.Secret, map[string]any{
		"name": "brw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	}).Secret, "TMS", "Other root", nil)
	andrSuite := mustCreateSuite(t, mux, rwTok.Secret, "ANDR", "Andr root", nil)

	caseRoot := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Root case", "status": "active", "suite_ref": root.Code, "tags": []string{"smoke"},
	})
	caseChild := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Child case", "status": "active", "suite_ref": child.Code, "tags": []string{"smoke", "auth"},
	})
	caseDraft := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Draft case", "status": "draft", "suite_ref": root.Code,
	})
	_ = caseDraft
	andrCase := mustCreateCase(t, mux, rwTok.Secret, "ANDR", map[string]any{
		"title": "Andr case", "status": "active", "suite_ref": andrSuite.Code, "tags": []string{"mobile"},
	})

	otherTenantCase := mustCreateCase(t, mux, createToken(t, mux, adminB.Secret, map[string]any{
		"name": "brw2", "actor_type": "agent", "scopes": []string{"agent:rw"},
	}).Secret, "TMS", map[string]any{"title": "Other", "status": "active"})

	t.Run("TC-TMS-30_frozen_subtree_snapshot", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.create_frozen_snapshot")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "suite-run", "source": "manual", "suite_ref": root.Code, "branch": "main",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create run: %d %s", rec.Code, rec.Body.String())
		}
		var run struct {
			ID      string `json:"id"`
			Summary struct {
				Expected int `json:"expected"`
				Untested int `json:"untested"`
			} `json:"summary"`
			ScopeKind string `json:"scope_kind"`
			Status    string `json:"status"`
			Source    string `json:"source"`
		}
		mustDecode(t, rec.Body, &run)
		if run.ScopeKind != "suite" || run.Status != "running" || run.Source != "manual" {
			t.Fatalf("run fields: %+v", run)
		}
		if run.Summary.Expected != 2 || run.Summary.Untested != 2 {
			t.Fatalf("expected 2 active cases in subtree, got %+v", run.Summary)
		}

		// Late active case is excluded from the frozen run.
		late := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
			"title": "Late case", "status": "active", "suite_ref": child.Code,
		})
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("get run: %d %s", got.Code, got.Body.String())
		}
		var again struct {
			Summary struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &again)
		if again.Summary.Expected != 2 {
			t.Fatalf("late case leaked into snapshot: expected=2 got=%d (late=%s)", again.Summary.Expected, late.ID)
		}

		// Explicit foreign/missing case_ids → 404.
		bad := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "bad-cases", "source": "manual", "case_ids": []string{otherTenantCase.ID},
		})
		if bad.Code != http.StatusNotFound && bad.Code != http.StatusBadRequest {
			t.Fatalf("foreign case_ids: got %d %s", bad.Code, bad.Body.String())
		}
		missing := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "missing", "source": "manual", "case_ids": []string{uuid.NewString()},
		})
		if missing.Code != http.StatusNotFound && missing.Code != http.StatusBadRequest {
			t.Fatalf("missing case_ids: got %d", missing.Code)
		}
	})

	t.Run("TC-TMS-31_deprecated_after_create_retained", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.deprecated_after_creation_stays_in_snapshot")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "retain-run", "source": "manual", "suite_ref": root.Code,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
		}
		var run struct {
			ID      string `json:"id"`
			Summary struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, rec.Body, &run)
		beforeExpected := run.Summary.Expected

		upd := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseChild.Code, rwTok.Secret, map[string]any{
			"version": caseChild.Version, "status": "deprecated",
		})
		if upd.Code != http.StatusOK {
			// refresh version if needed
			cur := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseChild.Code, rwTok.Secret, nil)
			var body struct {
				Version int `json:"version"`
			}
			mustDecode(t, cur.Body, &body)
			upd = mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseChild.Code, rwTok.Secret, map[string]any{
				"version": body.Version, "status": "deprecated",
			})
			if upd.Code != http.StatusOK {
				t.Fatalf("deprecate: %d %s", upd.Code, upd.Body.String())
			}
		}

		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		var retained struct {
			Summary struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &retained)
		if retained.Summary.Expected != beforeExpected {
			t.Fatalf("deprecated case dropped from existing run: %d vs %d", retained.Summary.Expected, beforeExpected)
		}

		next := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "new-scope", "source": "manual", "suite_ref": root.Code,
		})
		var nextRun struct {
			Summary struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, next.Body, &nextRun)
		if nextRun.Summary.Expected >= beforeExpected {
			t.Fatalf("new run should exclude deprecated case: old=%d new=%d", beforeExpected, nextRun.Summary.Expected)
		}

		// Restore for later tests.
		cur := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseChild.Code, rwTok.Secret, nil)
		var body struct {
			Version int `json:"version"`
		}
		mustDecode(t, cur.Body, &body)
		mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseChild.Code, rwTok.Secret, map[string]any{
			"version": body.Version, "status": "active",
		})
	})

	t.Run("TC-TMS-32_single_and_batch_results_invalid_status", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.submit_results_single_and_batch")
		// TC-TMS-64 — invalid batch item rolls back (REQ-OPS-003 atomicity).
		declareAutomationKey(t, "e2e.ops.atomic_writes_fault_injection")
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "results-run", "source": "manual", "case_ids": []string{caseRoot.ID},
		})

		ok := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", humanTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "passed", "duration_ms": 12, "notes": "ok",
		})
		if ok.Code != http.StatusCreated {
			t.Fatalf("single result: %d %s", ok.Code, ok.Body.String())
		}
		var single struct {
			Reporter  string `json:"reporter"`
			IsCurrent bool   `json:"is_current"`
			Status    string `json:"status"`
		}
		mustDecode(t, ok.Body, &single)
		if single.Reporter != "human" || !single.IsCurrent || single.Status != "passed" {
			t.Fatalf("single payload: %+v", single)
		}

		badStatus := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "flaky",
		})
		if badStatus.Code != http.StatusBadRequest {
			t.Fatalf("invalid status: got %d", badStatus.Code)
		}

		// Atomic batch: invalid item rolls back (no new current for caseRoot from batch).
		batchRun := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "batch-run", "source": "manual",
			"case_ids": []string{caseRoot.ID, caseChild.ID},
		})
		badBatch := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+batchRun.ID+"/results/batch", rwTok.Secret, map[string]any{
			"items": []map[string]any{
				{"case_id": caseRoot.ID, "status": "passed"},
				{"case_id": caseChild.ID, "status": "not-a-status"},
			},
		})
		if badBatch.Code != http.StatusBadRequest {
			t.Fatalf("bad batch: got %d %s", badBatch.Code, badBatch.Body.String())
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+batchRun.ID+"/results", roTok.Secret, nil)
		var page struct {
			Items []any `json:"items"`
		}
		mustDecode(t, listed.Body, &page)
		if len(page.Items) != 0 {
			t.Fatalf("batch should be atomic; got %d results", len(page.Items))
		}

		goodBatch := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+batchRun.ID+"/results/batch", rwTok.Secret, map[string]any{
			"items": []map[string]any{
				{"case_id": caseRoot.ID, "status": "failed", "error_message": "boom"},
				{"case_code": caseChild.Code, "status": "skipped"},
			},
		})
		if goodBatch.Code != http.StatusCreated {
			t.Fatalf("good batch: %d %s", goodBatch.Code, goodBatch.Body.String())
		}
	})

	t.Run("TC-TMS-33_reporter_from_token_unified_shape", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.manual_and_ci_identical_history")
		manual := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "manual-shape", "source": "manual", "case_ids": []string{caseRoot.ID}, "branch": "main",
		})
		ciRun := mustCreateRun(t, mux, ciTok.Secret, map[string]any{
			"name": "ci-shape", "source": "ci", "case_ids": []string{caseRoot.ID}, "branch": "main",
			"commit_sha": "abc123", "pipeline_url": "https://example.invalid/pipe/1",
		})

		mRes := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+manual.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "passed",
		})
		cRes := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+ciRun.ID+"/results", ciTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "passed",
		})
		var mBody, cBody map[string]any
		mustDecode(t, mRes.Body, &mBody)
		mustDecode(t, cRes.Body, &cBody)
		for _, key := range []string{"case_id", "case_code", "status", "reporter", "is_current", "created_at", "run_id", "id"} {
			if _, ok := mBody[key]; !ok {
				t.Fatalf("manual missing %s", key)
			}
			if _, ok := cBody[key]; !ok {
				t.Fatalf("ci missing %s", key)
			}
		}
		if mBody["reporter"] != "agent" || cBody["reporter"] != "ci" {
			t.Fatalf("reporter mismatch: manual=%v ci=%v", mBody["reporter"], cBody["reporter"])
		}

		// Per-case history lists manual and CI entries with the same fields (REQ-VIS-002).
		hist := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseRoot.Code+"/history?branch=main&limit=10", roTok.Secret, nil)
		if hist.Code != http.StatusOK {
			t.Fatalf("history: %d %s", hist.Code, hist.Body.String())
		}
		var histBody struct {
			Items []struct {
				RunID      string  `json:"run_id"`
				Source     string  `json:"source"`
				Branch     *string `json:"branch"`
				CommitSHA  *string `json:"commit_sha"`
				Status     string  `json:"status"`
				Reporter   string  `json:"reporter"`
				RecordedAt string  `json:"recorded_at"`
			} `json:"items"`
		}
		mustDecode(t, hist.Body, &histBody)
		if len(histBody.Items) < 2 {
			t.Fatalf("want >=2 history items, got %d", len(histBody.Items))
		}
		sources := map[string]bool{}
		reporters := map[string]bool{}
		for _, it := range histBody.Items {
			for _, key := range []string{it.RunID, it.Source, it.Status, it.Reporter, it.RecordedAt} {
				if key == "" {
					t.Fatalf("history entry missing required field: %+v", it)
				}
			}
			sources[it.Source] = true
			reporters[it.Reporter] = true
		}
		if !sources["manual"] || !sources["ci"] {
			t.Fatalf("history must include manual and ci: %v", sources)
		}
		if !reporters["agent"] || !reporters["ci"] {
			t.Fatalf("history reporters: %v", reporters)
		}

		// ci:ingest cannot create manual runs; agent:ro cannot write.
		denyCI := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", ciTok.Secret, map[string]any{
			"name": "nope", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		if denyCI.Code != http.StatusForbidden {
			t.Fatalf("ci manual create: got %d", denyCI.Code)
		}
		denyRO := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", roTok.Secret, map[string]any{
			"name": "nope", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		if denyRO.Code != http.StatusForbidden {
			t.Fatalf("ro create: got %d", denyRO.Code)
		}
		denyCIRead := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+manual.ID, ciTok.Secret, nil)
		if denyCIRead.Code != http.StatusForbidden {
			t.Fatalf("ci read: got %d", denyCIRead.Code)
		}
	})

	t.Run("TC-TMS-34_append_only_resubmit_supersede_audit", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.result_resubmit_last_write_wins")
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "resubmit", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		first := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "failed",
		})
		var firstBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, first.Body, &firstBody)

		second := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "passed",
		})
		if second.Code != http.StatusCreated {
			t.Fatalf("resubmit: %d %s", second.Code, second.Body.String())
		}
		var secondBody struct {
			ID        string `json:"id"`
			IsCurrent bool   `json:"is_current"`
			Status    string `json:"status"`
		}
		mustDecode(t, second.Body, &secondBody)
		if !secondBody.IsCurrent || secondBody.Status != "passed" || secondBody.ID == firstBody.ID {
			t.Fatalf("second revision: %+v first=%s", secondBody, firstBody.ID)
		}

		hist := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID+"/results?include_superseded=true", roTok.Secret, nil)
		var page struct {
			Items []struct {
				ID           string  `json:"id"`
				IsCurrent    bool    `json:"is_current"`
				SupersededBy *string `json:"superseded_by"`
				Status       string  `json:"status"`
			} `json:"items"`
		}
		mustDecode(t, hist.Body, &page)
		if len(page.Items) != 2 {
			t.Fatalf("want 2 revisions, got %d", len(page.Items))
		}
		var current, prior int
		for _, it := range page.Items {
			if it.IsCurrent {
				current++
				if it.Status != "passed" {
					t.Fatalf("current status: %s", it.Status)
				}
			} else {
				prior++
				if it.SupersededBy == nil || *it.SupersededBy != secondBody.ID {
					t.Fatalf("prior superseded_by: %+v", it)
				}
			}
		}
		if current != 1 || prior != 1 {
			t.Fatalf("current=%d prior=%d", current, prior)
		}

		curOnly := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID+"/results", roTok.Secret, nil)
		var curPage struct {
			Items []any `json:"items"`
		}
		mustDecode(t, curOnly.Body, &curPage)
		if len(curPage.Items) != 1 {
			t.Fatalf("current-only list: %d", len(curPage.Items))
		}

		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?action=test_result.supersede&limit=10", adminA.Secret, nil)
		if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), "test_result.supersede") {
			t.Fatalf("audit supersede missing: %d %s", audit.Code, audit.Body.String())
		}

		summary := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		var sum struct {
			Summary struct {
				Passed   int `json:"passed"`
				Failed   int `json:"failed"`
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, summary.Body, &sum)
		if sum.Summary.Passed != 1 || sum.Summary.Failed != 0 || sum.Summary.Expected != 1 {
			t.Fatalf("summary after resubmit: %+v", sum.Summary)
		}
	})

	t.Run("TC-TMS-35_out_of_snapshot_400", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.result_for_case_outside_snapshot")
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "snap-only", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		out := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseChild.ID, "status": "passed",
		})
		if out.Code != http.StatusBadRequest {
			t.Fatalf("out of snapshot: got %d %s", out.Code, out.Body.String())
		}
		if !strings.Contains(strings.ToLower(out.Body.String()), "snapshot") &&
			!strings.Contains(strings.ToLower(out.Body.String()), "frozen") &&
			!strings.Contains(out.Body.String(), "Bad Request") {
			t.Fatalf("expected problem details mentioning snapshot: %s", out.Body.String())
		}
	})

	t.Run("TC-TMS-36_finish_run_late_result_audited", func(t *testing.T) {
		declareAutomationKey(t, "e2e.run.finish_and_late_results")
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "finish-me", "source": "manual", "case_ids": []string{caseRoot.ID, caseChild.ID},
		})
		fin := mustJSON(t, mux, http.MethodPatch, "/v1/runs/"+run.ID, rwTok.Secret, map[string]any{
			"status": "finished",
		})
		if fin.Code != http.StatusOK {
			t.Fatalf("finish: %d %s", fin.Code, fin.Body.String())
		}
		var finished struct {
			Status     string  `json:"status"`
			FinishedAt *string `json:"finished_at"`
		}
		mustDecode(t, fin.Body, &finished)
		if finished.Status != "finished" || finished.FinishedAt == nil {
			t.Fatalf("finished payload: %+v", finished)
		}

		late := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "error", "error_message": "late",
		})
		if late.Code != http.StatusCreated {
			t.Fatalf("late result: %d %s", late.Code, late.Body.String())
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		var sum struct {
			Summary struct {
				Error    int `json:"error"`
				Untested int `json:"untested"`
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, got.Body, &sum)
		if sum.Summary.Error != 1 || sum.Summary.Untested != 1 || sum.Summary.Expected != 2 {
			t.Fatalf("summary after late: %+v", sum.Summary)
		}
		// Idempotent re-finish must not append a second test_run.finish audit.
		again := mustJSON(t, mux, http.MethodPatch, "/v1/runs/"+run.ID, rwTok.Secret, map[string]any{
			"status": "finished",
		})
		if again.Code != http.StatusOK {
			t.Fatalf("re-finish: %d %s", again.Code, again.Body.String())
		}
		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?action=test_run.finish&limit=50", adminA.Secret, nil)
		if !strings.Contains(audit.Body.String(), "test_run.finish") {
			t.Fatalf("finish audit missing: %s", audit.Body.String())
		}
		var page struct {
			Items []struct {
				Action   string `json:"action"`
				EntityID string `json:"entity_id"`
			} `json:"items"`
		}
		mustDecode(t, audit.Body, &page)
		finishCount := 0
		for _, item := range page.Items {
			if item.Action == "test_run.finish" && item.EntityID == run.ID {
				finishCount++
			}
		}
		if finishCount != 1 {
			t.Fatalf("expected exactly 1 finish audit for run, got %d in %s", finishCount, audit.Body.String())
		}
	})

	t.Run("cross_tenant_rls_isolation", func(t *testing.T) {
		runA := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "tenant-a-run", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		adminBTok := createToken(t, mux, adminB.Secret, map[string]any{
			"name": "admin-b", "actor_type": "human", "scopes": []string{"admin"},
		})
		miss := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+runA.ID, adminBTok.Secret, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant get: got %d %s", miss.Code, miss.Body.String())
		}
		submit := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+runA.ID+"/results", adminBTok.Secret, map[string]any{
			"case_id": caseRoot.ID, "status": "passed",
		})
		if submit.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant submit: got %d", submit.Code)
		}
	})

	t.Run("filter_scope_soft_delete_retention_cross_project", func(t *testing.T) {
		filterRun := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "filter-auth", "source": "manual", "filter": map[string]any{"tags": []string{"auth"}},
		})
		if filterRun.Code != http.StatusCreated {
			t.Fatalf("filter scope: %d %s", filterRun.Code, filterRun.Body.String())
		}
		var filterBody struct {
			ScopeKind string `json:"scope_kind"`
			Summary   struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, filterRun.Body, &filterBody)
		if filterBody.ScopeKind != "filter" || filterBody.Summary.Expected != 1 {
			t.Fatalf("filter scope payload: %+v", filterBody)
		}

		softTarget := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
			"title": "Soft-delete retain", "status": "active", "suite_ref": root.Code,
		})
		softRun := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "soft-retain", "source": "manual", "case_ids": []string{softTarget.ID},
		})
		del := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+softTarget.Code, rwTok.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("soft delete case: %d %s", del.Code, del.Body.String())
		}
		afterDel := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+softRun.ID, roTok.Secret, nil)
		var softRetained struct {
			Summary struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, afterDel.Body, &softRetained)
		if softRetained.Summary.Expected != 1 {
			t.Fatalf("soft-deleted case dropped from existing run snapshot: %+v", softRetained.Summary)
		}

		crossProj := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "cross-project", "source": "manual", "case_ids": []string{andrCase.ID},
		})
		if crossProj.Code != http.StatusNotFound && crossProj.Code != http.StatusBadRequest {
			t.Fatalf("same-tenant cross-project case_ids: got %d %s", crossProj.Code, crossProj.Body.String())
		}
	})

	t.Run("list_runs_filters_and_project_scope", func(t *testing.T) {
		_ = mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "list-ci", "source": "ci", "branch": "feature/x", "case_ids": []string{caseRoot.ID},
		})
		listed := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/runs?source=ci&branch=feature%2Fx", roTok.Secret, nil)
		if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), "list-ci") {
			t.Fatalf("list filter: %d %s", listed.Code, listed.Body.String())
		}
		projRun := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "whole-project", "source": "manual",
		})
		if projRun.Code != http.StatusCreated {
			t.Fatalf("project scope: %d %s", projRun.Code, projRun.Body.String())
		}
		var body struct {
			ScopeKind string `json:"scope_kind"`
			Summary   struct {
				Expected int `json:"expected"`
			} `json:"summary"`
		}
		mustDecode(t, projRun.Body, &body)
		if body.ScopeKind != "project" || body.Summary.Expected < 2 {
			t.Fatalf("project scope payload: %+v", body)
		}
	})

	t.Run("empty_scope_selectors_rejected", func(t *testing.T) {
		emptyCases := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "empty-cases", "source": "manual", "case_ids": []string{},
		})
		if emptyCases.Code != http.StatusBadRequest {
			t.Fatalf("empty case_ids: got %d %s", emptyCases.Code, emptyCases.Body.String())
		}
		emptyFilter := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", rwTok.Secret, map[string]any{
			"name": "empty-filter", "source": "manual", "filter": map[string]any{},
		})
		if emptyFilter.Code != http.StatusBadRequest {
			t.Fatalf("empty filter: got %d %s", emptyFilter.Code, emptyFilter.Body.String())
		}
	})

	t.Run("duplicate_batch_items_report_current_flags", func(t *testing.T) {
		run := mustCreateRun(t, mux, rwTok.Secret, map[string]any{
			"name": "dup-batch", "source": "manual", "case_ids": []string{caseRoot.ID},
		})
		batch := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results/batch", rwTok.Secret, map[string]any{
			"items": []map[string]any{
				{"case_id": caseRoot.ID, "status": "failed"},
				{"case_id": caseRoot.ID, "status": "passed"},
			},
		})
		if batch.Code != http.StatusCreated {
			t.Fatalf("dup batch: %d %s", batch.Code, batch.Body.String())
		}
		var page struct {
			Items []struct {
				ID           string  `json:"id"`
				IsCurrent    bool    `json:"is_current"`
				SupersededBy *string `json:"superseded_by"`
				Status       string  `json:"status"`
			} `json:"items"`
		}
		mustDecode(t, batch.Body, &page)
		if len(page.Items) != 2 {
			t.Fatalf("dup batch items: %+v", page.Items)
		}
		if page.Items[0].IsCurrent || page.Items[0].SupersededBy == nil || *page.Items[0].SupersededBy != page.Items[1].ID {
			t.Fatalf("first revision flags: %+v", page.Items[0])
		}
		if !page.Items[1].IsCurrent || page.Items[1].Status != "passed" {
			t.Fatalf("second revision flags: %+v", page.Items[1])
		}
	})

	t.Run("deleted_project_runs_are_404", func(t *testing.T) {
		mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "GONE", "name": "Gone"})
		goneCase := mustCreateCase(t, mux, rwTok.Secret, "GONE", map[string]any{
			"title": "Gone case", "status": "active",
		})
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/GONE/runs", rwTok.Secret, map[string]any{
			"name": "gone-run", "source": "manual", "case_ids": []string{goneCase.ID},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create gone run: %d %s", rec.Code, rec.Body.String())
		}
		var run runDTO
		mustDecode(t, rec.Body, &run)
		del := mustJSON(t, mux, http.MethodDelete, "/v1/projects/GONE", adminA.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("delete project: %d %s", del.Code, del.Body.String())
		}
		got := mustJSON(t, mux, http.MethodGet, "/v1/runs/"+run.ID, roTok.Secret, nil)
		if got.Code != http.StatusNotFound {
			t.Fatalf("deleted project get run: got %d %s", got.Code, got.Body.String())
		}
		submit := mustJSON(t, mux, http.MethodPost, "/v1/runs/"+run.ID+"/results", rwTok.Secret, map[string]any{
			"case_id": goneCase.ID, "status": "passed",
		})
		if submit.Code != http.StatusNotFound {
			t.Fatalf("deleted project submit: got %d %s", submit.Code, submit.Body.String())
		}
	})
}

type runDTO struct {
	ID      string `json:"id"`
	Summary struct {
		Expected int `json:"expected"`
	} `json:"summary"`
}

func mustCreateRun(t *testing.T, mux http.Handler, secret string, body map[string]any) runDTO {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/runs", secret, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create run: %d %s", rec.Code, rec.Body.String())
	}
	var out runDTO
	mustDecode(t, rec.Body, &out)
	if out.ID == "" {
		t.Fatal("empty run id")
	}
	return out
}
