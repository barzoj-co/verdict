//go:build e2e

package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestInvalidCursorsAndProblemDetail(t *testing.T) {
	// TC-TMS-58 — uniform ProblemDetails + cursor 400s (REQ-API-002).
	declareAutomationKey(t, "e2e.api.error_shape_and_cursor")
	mux := catalogMux(t)
	admin := provisionTenant(t, mux, "page-"+uuid.NewString()[:8])
	rwTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})

	created := mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{
		"key": "PGE", "name": "Pagination",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", created.Code, created.Body.String())
	}
	for i := 0; i < 3; i++ {
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/PGE/test-cases", rwTok.Secret, map[string]any{
			"title": "case",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create case: %d %s", rec.Code, rec.Body.String())
		}
	}

	assertCursor400 := func(t *testing.T, path, bearer string) {
		t.Helper()
		rec := mustJSON(t, mux, http.MethodGet, path, bearer, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d %s", path, rec.Code, rec.Body.String())
		}
		var body struct {
			Title  string  `json:"title"`
			Detail *string `json:"detail"`
			Status int     `json:"status"`
		}
		mustDecode(t, rec.Body, &body)
		if body.Status != 400 || body.Title != "Bad Request" {
			t.Fatalf("problem envelope: %+v", body)
		}
		if body.Detail == nil || !strings.Contains(strings.ToLower(*body.Detail), "cursor") {
			t.Fatalf("expected non-empty detail mentioning cursor: %+v body=%s", body, rec.Body.String())
		}
	}

	t.Run("test_cases_malformed_cursor", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.invalid_cursor_test_cases")
		q := url.Values{"limit": {"1"}, "cursor": {"not-a-uuid"}}
		assertCursor400(t, "/v1/projects/PGE/test-cases?"+q.Encode(), admin.Secret)
	})
	t.Run("test_cases_unknown_cursor", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.unknown_cursor_test_cases")
		q := url.Values{"limit": {"1"}, "cursor": {uuid.New().String()}}
		assertCursor400(t, "/v1/projects/PGE/test-cases?"+q.Encode(), admin.Secret)
	})
	t.Run("audit_log_malformed_cursor", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.invalid_cursor_audit_log")
		q := url.Values{"limit": {"1"}, "cursor": {"garbage"}}
		assertCursor400(t, "/v1/audit-log?"+q.Encode(), admin.Secret)
	})
	t.Run("search_malformed_cursor", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.invalid_cursor_search")
		q := url.Values{"limit": {"1"}, "cursor": {"%%%"}}
		assertCursor400(t, "/v1/search/test-cases?"+q.Encode(), admin.Secret)
	})
	t.Run("runs_malformed_cursor", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.invalid_cursor_runs")
		q := url.Values{"limit": {"1"}, "cursor": {"nope"}}
		assertCursor400(t, "/v1/projects/PGE/runs?"+q.Encode(), admin.Secret)
	})

	t.Run("validation_detail_on_create_project", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.problem_details_detail_populated")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects", admin.Secret, map[string]any{
			"key": "bad", "name": "n",
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Detail *string `json:"detail"`
		}
		mustDecode(t, rec.Body, &body)
		if body.Detail == nil || strings.TrimSpace(*body.Detail) == "" {
			t.Fatalf("expected non-empty detail: %s", rec.Body.String())
		}
		if strings.Contains(strings.ToLower(*body.Detail), "postgres") ||
			strings.Contains(strings.ToLower(*body.Detail), "sql") {
			t.Fatalf("detail leaked internals: %q", *body.Detail)
		}
	})

	t.Run("automation_key_whitespace_trimmed_to_null", func(t *testing.T) {
		declareAutomationKey(t, "e2e.catalog.automation_key_whitespace_null")
		ws := "   \t  "
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/PGE/test-cases", rwTok.Secret, map[string]any{
			"title": "ws-key", "automation_key": ws,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
		}
		var createdCase struct {
			ID            string  `json:"id"`
			Version       int     `json:"version"`
			AutomationKey *string `json:"automation_key"`
		}
		mustDecode(t, rec.Body, &createdCase)
		if createdCase.AutomationKey != nil {
			t.Fatalf("expected null automation_key, got %q", *createdCase.AutomationKey)
		}

		padded := "  keep.me  "
		upd := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+createdCase.ID, rwTok.Secret, map[string]any{
			"version": createdCase.Version, "automation_key": padded,
		})
		if upd.Code != http.StatusOK {
			t.Fatalf("update pad: %d %s", upd.Code, upd.Body.String())
		}
		var afterPad struct {
			Version       int     `json:"version"`
			AutomationKey *string `json:"automation_key"`
		}
		mustDecode(t, upd.Body, &afterPad)
		if afterPad.AutomationKey == nil || *afterPad.AutomationKey != "keep.me" {
			t.Fatalf("expected trimmed key, got %#v", afterPad.AutomationKey)
		}

		clear := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+createdCase.ID, rwTok.Secret, map[string]any{
			"version": afterPad.Version, "automation_key": "  ",
		})
		if clear.Code != http.StatusOK {
			t.Fatalf("clear ws: %d %s", clear.Code, clear.Body.String())
		}
		var afterClear struct {
			AutomationKey *string `json:"automation_key"`
		}
		mustDecode(t, clear.Body, &afterClear)
		if afterClear.AutomationKey != nil {
			t.Fatalf("expected null after whitespace clear, got %q", *afterClear.AutomationKey)
		}
	})

	t.Run("cross_tenant_cursor_400", func(t *testing.T) {
		declareAutomationKey(t, "e2e.api.cross_tenant_cursor_rejected")
		other := provisionTenant(t, mux, "page2-"+uuid.NewString()[:8])
		page := mustJSON(t, mux, http.MethodGet, "/v1/projects/PGE/test-cases?limit=1", admin.Secret, nil)
		if page.Code != http.StatusOK {
			t.Fatalf("list: %d %s", page.Code, page.Body.String())
		}
		var list struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		mustDecode(t, page.Body, &list)
		if len(list.Items) == 0 {
			t.Fatal("expected items")
		}
		payload, err := json.Marshal(map[string]any{
			"u": time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
			"i": list.Items[0].ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		cur := base64.RawURLEncoding.EncodeToString(payload)
		q := url.Values{"limit": {"1"}, "cursor": {cur}}
		rec := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?"+q.Encode(), other.Secret, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("cross-tenant search cursor: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Detail *string `json:"detail"`
		}
		mustDecode(t, rec.Body, &body)
		if body.Detail == nil || !strings.Contains(strings.ToLower(*body.Detail), "cursor") {
			t.Fatalf("expected cursor detail: %s", rec.Body.String())
		}
	})
}
