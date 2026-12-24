//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func catalogMux(t *testing.T) http.Handler {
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
		&server.PublicAPI{DB: store, Auth: authSvc, Catalog: catalogSvc, IssueLinks: issueLinkSvc, Search: searchSvc, Runs: runSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)
}

func TestCatalogProjectsSuitesCases(t *testing.T) {
	// TC-TMS-17..25 / REQ-CAT-001..009 + REQ-AUTH-002/003/005 + REQ-STOR-001..003
	mux := catalogMux(t)
	adminA := provisionTenant(t, mux, "cat-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "cat-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})
	var projectScopedSecret string

	t.Run("projects_crud_and_validation", func(t *testing.T) {
		declareAutomationKey(t, "e2e.catalog.project_create_validation")
		for _, bad := range []string{"a", "TOOLONGKEY1", "Bad-Key", "1ABC", "ab"} {
			rec := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
				"key": bad, "name": "n",
			})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("invalid key %q: got %d %s", bad, rec.Code, rec.Body.String())
			}
		}
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "OK", "name": "  ",
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("empty name: %d %s", rec.Code, rec.Body.String())
		}

		created := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "TMS", "name": "Test Management", "description": "dogfood",
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create project: %d %s", created.Code, created.Body.String())
		}
		var proj struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		}
		mustDecode(t, created.Body, &proj)
		if proj.Key != "TMS" || proj.ID == "" {
			t.Fatalf("project payload: %+v", proj)
		}

		dup := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "TMS", "name": "again",
		})
		if dup.Code != http.StatusConflict {
			t.Fatalf("dup key: %d %s", dup.Code, dup.Body.String())
		}

		other := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{
			"key": "TMS", "name": "Other TMS",
		})
		if other.Code != http.StatusCreated {
			t.Fatalf("cross-tenant same key: %d %s", other.Code, other.Body.String())
		}

		got := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS", adminA.Secret, nil)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"key":"TMS"`) {
			t.Fatalf("get project: %d %s", got.Code, got.Body.String())
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/projects", rwTok.Secret, nil)
		if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"TMS"`) {
			t.Fatalf("list projects: %d %s", listed.Code, listed.Body.String())
		}

		upd := mustJSON(t, mux, http.MethodPatch, "/v1/projects/TMS", adminA.Secret, map[string]any{
			"name": "TMS Updated", "description": "changed",
		})
		if upd.Code != http.StatusOK || !strings.Contains(upd.Body.String(), "TMS Updated") {
			t.Fatalf("update project: %d %s", upd.Code, upd.Body.String())
		}

		deny := mustJSON(t, mux, http.MethodPost, "/v1/projects", rwTok.Secret, map[string]any{
			"key": "ANDR", "name": "Android",
		})
		if deny.Code != http.StatusForbidden {
			t.Fatalf("rw create project: got %d", deny.Code)
		}

		andr := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "ANDR", "name": "Android",
		})
		if andr.Code != http.StatusCreated {
			t.Fatalf("create ANDR: %d %s", andr.Code, andr.Body.String())
		}
		var andrBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, andr.Body, &andrBody)

		restricted := createToken(t, mux, adminA.Secret, map[string]any{
			"name": "proj-only", "actor_type": "human", "scopes": []string{"admin"},
			"project_ids": []string{andrBody.ID},
		})
		miss := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS", restricted.Secret, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("restricted get other project: got %d", miss.Code)
		}
		ok := mustJSON(t, mux, http.MethodGet, "/v1/projects/ANDR", restricted.Secret, nil)
		if ok.Code != http.StatusOK {
			t.Fatalf("restricted get own project: got %d", ok.Code)
		}
		createDenied := mustJSON(t, mux, http.MethodPost, "/v1/projects", restricted.Secret, map[string]any{
			"key": "WEB", "name": "Web",
		})
		if createDenied.Code != http.StatusForbidden {
			t.Fatalf("project-scoped create project: got %d %s", createDenied.Code, createDenied.Body.String())
		}

		// Keep a live project + token for suite/case allowlist checks in later subtests.
		scopeProj := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "SCOPE", "name": "Scoped only",
		})
		if scopeProj.Code != http.StatusCreated {
			t.Fatalf("create SCOPE: %d %s", scopeProj.Code, scopeProj.Body.String())
		}
		var scopeProjBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, scopeProj.Body, &scopeProjBody)
		scopedTok := createToken(t, mux, adminA.Secret, map[string]any{
			"name": "scope-only", "actor_type": "human", "scopes": []string{"admin"},
			"project_ids": []string{scopeProjBody.ID},
		})
		projectScopedSecret = scopedTok.Secret

		andrSuite := mustJSON(t, mux, http.MethodPost, "/v1/projects/ANDR/suites", adminA.Secret, map[string]any{
			"name": "AndrRoot",
		})
		if andrSuite.Code != http.StatusCreated {
			t.Fatalf("andr suite: %d %s", andrSuite.Code, andrSuite.Body.String())
		}
		var andrSuiteBody struct {
			Code string `json:"code"`
		}
		mustDecode(t, andrSuite.Body, &andrSuiteBody)

		del := mustJSON(t, mux, http.MethodDelete, "/v1/projects/ANDR", adminA.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("delete project: %d %s", del.Code, del.Body.String())
		}
		gone := mustJSON(t, mux, http.MethodGet, "/v1/projects/ANDR", adminA.Secret, nil)
		if gone.Code != http.StatusNotFound {
			t.Fatalf("deleted project default get: %d", gone.Code)
		}
		inc := mustJSON(t, mux, http.MethodGet, "/v1/projects/ANDR?include_deleted=true", adminA.Secret, nil)
		if inc.Code != http.StatusOK || !strings.Contains(inc.Body.String(), "deleted_at") {
			t.Fatalf("include_deleted get: %d %s", inc.Code, inc.Body.String())
		}
		childGone := mustJSON(t, mux, http.MethodGet, "/v1/suites/"+andrSuiteBody.Code, adminA.Secret, nil)
		if childGone.Code != http.StatusNotFound {
			t.Fatalf("suite after project delete: %d %s", childGone.Code, childGone.Body.String())
		}
		recreate := mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "ANDR", "name": "Android again",
		})
		if recreate.Code != http.StatusCreated {
			t.Fatalf("recreate key: %d %s", recreate.Code, recreate.Body.String())
		}
		var recreateBody struct {
			ID string `json:"id"`
		}
		mustDecode(t, recreate.Body, &recreateBody)
		preferLive := mustJSON(t, mux, http.MethodGet, "/v1/projects/ANDR?include_deleted=true", adminA.Secret, nil)
		var liveBody struct {
			ID        string  `json:"id"`
			DeletedAt *string `json:"deleted_at"`
		}
		mustDecode(t, preferLive.Body, &liveBody)
		if preferLive.Code != http.StatusOK || liveBody.ID != recreateBody.ID || liveBody.DeletedAt != nil {
			t.Fatalf("prefer live project: %d %s", preferLive.Code, preferLive.Body.String())
		}
		nextSuite := mustJSON(t, mux, http.MethodPost, "/v1/projects/ANDR/suites", adminA.Secret, map[string]any{
			"name": "AndrNext",
		})
		if nextSuite.Code != http.StatusCreated || !strings.Contains(nextSuite.Body.String(), `"TS-ANDR-2"`) {
			t.Fatalf("reused key suite code: %d %s", nextSuite.Code, nextSuite.Body.String())
		}
	})

	t.Run("suites_nestable_tree", func(t *testing.T) {
		declareAutomationKey(t, "e2e.catalog.suite_nesting_and_cycles")
		_ = mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "BCKND", "name": "Backend",
		})
		root := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{
			"name": "Root", "description": "top",
		})
		if root.Code != http.StatusCreated {
			t.Fatalf("create root suite: %d %s", root.Code, root.Body.String())
		}
		var rootBody struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		mustDecode(t, root.Body, &rootBody)
		if rootBody.Code != "TS-TMS-1" {
			t.Fatalf("root code: %s", rootBody.Code)
		}

		child := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{
			"name": "Child", "parent_ref": rootBody.Code,
		})
		if child.Code != http.StatusCreated {
			t.Fatalf("create child: %d %s", child.Code, child.Body.String())
		}
		var childBody struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		mustDecode(t, child.Body, &childBody)
		if childBody.Code != "TS-TMS-2" {
			t.Fatalf("child code: %s", childBody.Code)
		}

		grand := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{
			"name": "Grand", "parent_ref": childBody.ID,
		})
		if grand.Code != http.StatusCreated {
			t.Fatalf("create grand: %d %s", grand.Code, grand.Body.String())
		}
		var grandBody struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		mustDecode(t, grand.Body, &grandBody)

		crossParent := mustJSON(t, mux, http.MethodPost, "/v1/projects/BCKND/suites", rwTok.Secret, map[string]any{
			"name": "X", "parent_ref": rootBody.Code,
		})
		if crossParent.Code != http.StatusNotFound && crossParent.Code != http.StatusBadRequest {
			t.Fatalf("cross-project parent: got %d %s", crossParent.Code, crossParent.Body.String())
		}

		cycle := mustJSON(t, mux, http.MethodPatch, "/v1/suites/"+rootBody.Code, rwTok.Secret, map[string]any{
			"parent_ref": grandBody.Code,
		})
		if cycle.Code != http.StatusBadRequest {
			t.Fatalf("cycle: got %d %s", cycle.Code, cycle.Body.String())
		}

		tree := mustJSON(t, mux, http.MethodGet, "/v1/suites/"+rootBody.Code+"?include_descendants=true", roTok.Secret, nil)
		if tree.Code != http.StatusOK {
			t.Fatalf("tree: %d %s", tree.Code, tree.Body.String())
		}
		body := tree.Body.String()
		if !strings.Contains(body, childBody.Code) || !strings.Contains(body, grandBody.Code) {
			t.Fatalf("descendants missing: %s", body)
		}

		byID := mustJSON(t, mux, http.MethodGet, "/v1/suites/"+childBody.ID, roTok.Secret, nil)
		byCode := mustJSON(t, mux, http.MethodGet, "/v1/suites/"+childBody.Code, roTok.Secret, nil)
		if byID.Code != http.StatusOK || byCode.Code != http.StatusOK {
			t.Fatalf("lookup suite id/code: %d / %d", byID.Code, byCode.Code)
		}

		if projectScopedSecret == "" {
			t.Fatal("projectScopedSecret not set")
		}
		for _, tc := range []struct {
			method string
			path   string
			body   map[string]any
		}{
			{http.MethodGet, "/v1/suites/" + rootBody.Code, nil},
			{http.MethodPatch, "/v1/suites/" + rootBody.Code, map[string]any{"name": "Nope"}},
			{http.MethodDelete, "/v1/suites/" + rootBody.Code, nil},
		} {
			denied := mustJSON(t, mux, tc.method, tc.path, projectScopedSecret, tc.body)
			if denied.Code != http.StatusNotFound {
				t.Fatalf("project-scoped %s suite: got %d %s", tc.method, denied.Code, denied.Body.String())
			}
		}

		delRoot := mustJSON(t, mux, http.MethodDelete, "/v1/suites/"+rootBody.Code, rwTok.Secret, nil)
		if delRoot.Code != http.StatusConflict {
			t.Fatalf("delete non-empty: got %d", delRoot.Code)
		}

		delGrand := mustJSON(t, mux, http.MethodDelete, "/v1/suites/"+grandBody.Code, rwTok.Secret, nil)
		if delGrand.Code != http.StatusNoContent {
			t.Fatalf("delete empty: %d %s", delGrand.Code, delGrand.Body.String())
		}
		again := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{
			"name": "Next", "parent_ref": childBody.Code,
		})
		if again.Code != http.StatusCreated {
			t.Fatalf("create after delete: %d %s", again.Code, again.Body.String())
		}
		var againBody struct {
			Code string `json:"code"`
		}
		mustDecode(t, again.Body, &againBody)
		if againBody.Code == grandBody.Code || againBody.Code != "TS-TMS-4" {
			t.Fatalf("code reuse: got %s want TS-TMS-4 (not %s)", againBody.Code, grandBody.Code)
		}

		for _, secret := range []string{roTok.Secret, ciTok.Secret} {
			deny := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", secret, map[string]any{
				"name": "Nope",
			})
			if deny.Code != http.StatusForbidden {
				t.Fatalf("read-only write suite: got %d", deny.Code)
			}
		}
	})

	t.Run("test_cases_fields_codes_concurrency", func(t *testing.T) {
		declareAutomationKey(t, "e2e.catalog.case_create_full_fields")
		declareAutomationKey(t, "e2e.catalog.case_code_sequential_concurrent")
		declareAutomationKey(t, "e2e.catalog.case_status_values")
		declareAutomationKey(t, "e2e.catalog.automation_key_unique_per_project")
		declareAutomationKey(t, "e2e.catalog.tags_normalized")
		declareAutomationKey(t, "e2e.catalog.case_concurrent_edit_conflict")
		declareAutomationKey(t, "e2e.catalog.case_soft_delete_preserves_history")
		suite := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/suites", rwTok.Secret, map[string]any{
			"name": "CasesHome",
		})
		if suite.Code != http.StatusCreated {
			t.Fatalf("suite for cases: %d %s", suite.Code, suite.Body.String())
		}
		var suiteBody struct {
			Code string `json:"code"`
		}
		mustDecode(t, suite.Body, &suiteBody)

		emptyTitle := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "  ",
		})
		if emptyTitle.Code != http.StatusBadRequest {
			t.Fatalf("empty title: %d", emptyTitle.Code)
		}
		badStatus := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "x", "status": "unknown",
		})
		if badStatus.Code != http.StatusBadRequest {
			t.Fatalf("bad status: %d", badStatus.Code)
		}

		created := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title":         "Login flow",
			"suite_ref":     suiteBody.Code,
			"description":   "desc",
			"preconditions": "user exists",
			"steps": []map[string]string{
				{"action": "open", "expected": "page"},
				{"action": "submit", "expected": "ok"},
			},
			"expected_result": "logged in",
			"priority":        "high",
			"status":          "active",
			"automation_key":  "e2e.catalog.login",
			"tags":            []string{" auth ", "smoke", "auth", ""},
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create case: %d %s", created.Code, created.Body.String())
		}
		var caseBody struct {
			ID      string   `json:"id"`
			Code    string   `json:"code"`
			Version int      `json:"version"`
			Tags    []string `json:"tags"`
			Steps   []struct {
				Action   string `json:"action"`
				Expected string `json:"expected"`
			} `json:"steps"`
		}
		mustDecode(t, created.Body, &caseBody)
		if !strings.HasPrefix(caseBody.Code, "TC-TMS-") {
			t.Fatalf("case code: %s", caseBody.Code)
		}
		if len(caseBody.Steps) != 2 || caseBody.Steps[0].Action != "open" || caseBody.Steps[1].Action != "submit" {
			t.Fatalf("step order: %+v", caseBody.Steps)
		}
		if len(caseBody.Tags) != 2 || caseBody.Tags[0] != "auth" || caseBody.Tags[1] != "smoke" {
			t.Fatalf("tags normalized: %+v", caseBody.Tags)
		}
		if caseBody.Version != 1 {
			t.Fatalf("version: %d", caseBody.Version)
		}

		dupKey := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "dup", "automation_key": "e2e.catalog.login",
		})
		if dupKey.Code != http.StatusConflict {
			t.Fatalf("dup automation_key: %d %s", dupKey.Code, dupKey.Body.String())
		}
		_ = mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{
			"key": "IOS", "name": "iOS",
		})
		otherProj := mustJSON(t, mux, http.MethodPost, "/v1/projects/IOS/test-cases", rwTok.Secret, map[string]any{
			"title": "ios login", "automation_key": "e2e.catalog.login",
		})
		if otherProj.Code != http.StatusCreated {
			t.Fatalf("automation_key other project: %d %s", otherProj.Code, otherProj.Body.String())
		}

		// REQ-CAT-009 AC3: soft delete keeps automation_key reserved.
		held := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "held key", "automation_key": "e2e.catalog.reserved",
		})
		if held.Code != http.StatusCreated {
			t.Fatalf("held key create: %d %s", held.Code, held.Body.String())
		}
		var heldBody struct {
			Code string `json:"code"`
		}
		mustDecode(t, held.Body, &heldBody)
		heldDel := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+heldBody.Code, rwTok.Secret, nil)
		if heldDel.Code != http.StatusNoContent {
			t.Fatalf("held key delete: %d %s", heldDel.Code, heldDel.Body.String())
		}
		heldReuse := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "steal key", "automation_key": "e2e.catalog.reserved",
		})
		if heldReuse.Code != http.StatusConflict {
			t.Fatalf("automation_key after soft delete: %d %s", heldReuse.Code, heldReuse.Body.String())
		}

		// REQ-CAT-006 AC3: clearing via PATCH frees the key.
		clear := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseBody.Code, rwTok.Secret, map[string]any{
			"version": caseBody.Version, "automation_key": "",
		})
		if clear.Code != http.StatusOK {
			t.Fatalf("clear key: %d %s", clear.Code, clear.Body.String())
		}
		reuse := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "reuse", "automation_key": "e2e.catalog.login",
		})
		if reuse.Code != http.StatusCreated {
			t.Fatalf("reuse key: %d %s", reuse.Code, reuse.Body.String())
		}

		tagged := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags=smoke", roTok.Secret, nil)
		if tagged.Code != http.StatusOK || !strings.Contains(tagged.Body.String(), caseBody.Code) {
			t.Fatalf("tag filter: %d %s", tagged.Code, tagged.Body.String())
		}

		got := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.ID, roTok.Secret, nil)
		if got.Code != http.StatusOK {
			t.Fatalf("get case: %d", got.Code)
		}
		if got.Header().Get("Etag") == "" && got.Header().Get("etag") == "" {
			t.Fatal("missing ETag")
		}
		var gotBody struct {
			Version int `json:"version"`
		}
		mustDecode(t, got.Body, &gotBody)

		if projectScopedSecret == "" {
			t.Fatal("projectScopedSecret not set")
		}
		for _, tc := range []struct {
			method string
			path   string
			body   map[string]any
		}{
			{http.MethodGet, "/v1/test-cases/" + caseBody.Code, nil},
			{http.MethodPatch, "/v1/test-cases/" + caseBody.Code, map[string]any{"version": gotBody.Version, "title": "Nope"}},
			{http.MethodDelete, "/v1/test-cases/" + caseBody.Code, nil},
		} {
			denied := mustJSON(t, mux, tc.method, tc.path, projectScopedSecret, tc.body)
			if denied.Code != http.StatusNotFound {
				t.Fatalf("project-scoped %s case: got %d %s", tc.method, denied.Code, denied.Body.String())
			}
		}

		stale := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseBody.Code, rwTok.Secret, map[string]any{
			"version": 1, "title": "stale",
		})
		if stale.Code != http.StatusConflict && stale.Code != http.StatusPreconditionFailed {
			t.Fatalf("stale version: got %d %s", stale.Code, stale.Body.String())
		}

		req := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+caseBody.Code, rwTok.Secret, map[string]any{
			"version": gotBody.Version, "title": "Login flow v2",
		})
		if req.Code != http.StatusOK {
			t.Fatalf("current version patch: %d %s", req.Code, req.Body.String())
		}
		var patched struct {
			Version int    `json:"version"`
			Title   string `json:"title"`
		}
		mustDecode(t, req.Body, &patched)
		if patched.Version != gotBody.Version+1 || patched.Title != "Login flow v2" {
			t.Fatalf("patched: %+v", patched)
		}

		staleHeader := mustJSONHeaders(t, mux, http.MethodPatch, "/v1/test-cases/"+caseBody.Code, rwTok.Secret, map[string]any{
			"title": "nope",
		}, map[string]string{"If-Match": `"1"`})
		if staleHeader.Code != http.StatusPreconditionFailed && staleHeader.Code != http.StatusConflict {
			t.Fatalf("If-Match stale: %d %s", staleHeader.Code, staleHeader.Body.String())
		}

		// Real concurrent PATCH CAS race: two clients share the same version;
		// exactly one must win (200 + version bump), the other must get 409.
		raceCase := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "CAS race seed",
		})
		if raceCase.Code != http.StatusCreated {
			t.Fatalf("cas race seed: %d %s", raceCase.Code, raceCase.Body.String())
		}
		var raceSeed struct {
			Code    string `json:"code"`
			Version int    `json:"version"`
		}
		mustDecode(t, raceCase.Body, &raceSeed)
		const racers = 2
		type raceResult struct {
			code int
			body []byte
			err  error
		}
		bodies := make([][]byte, racers)
		for i := 0; i < racers; i++ {
			b, err := json.Marshal(map[string]any{
				"version": raceSeed.Version,
				"title":   fmt.Sprintf("CAS winner-%d", i),
			})
			if err != nil {
				t.Fatalf("cas race marshal %d: %v", i, err)
			}
			bodies[i] = b
		}
		results := make([]raceResult, racers)
		var raceWG sync.WaitGroup
		raceWG.Add(racers)
		startBarrier := make(chan struct{})
		for i := 0; i < racers; i++ {
			i := i
			go func() {
				defer raceWG.Done()
				<-startBarrier
				req, err := http.NewRequest(http.MethodPatch, "/v1/test-cases/"+raceSeed.Code, bytes.NewReader(bodies[i]))
				if err != nil {
					results[i] = raceResult{err: err}
					return
				}
				req.Header.Set("Authorization", "Bearer "+rwTok.Secret)
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				results[i] = raceResult{code: rec.Code, body: append([]byte(nil), rec.Body.Bytes()...)}
			}()
		}
		close(startBarrier)
		raceWG.Wait()

		var winners, conflicts int
		var winningTitle string
		var winningVersion int
		for i, r := range results {
			if r.err != nil {
				t.Fatalf("cas race request %d: %v", i, r.err)
			}
			switch r.code {
			case http.StatusOK:
				winners++
				var okBody struct {
					Version int    `json:"version"`
					Title   string `json:"title"`
				}
				if err := json.Unmarshal(r.body, &okBody); err != nil {
					t.Fatalf("cas winner decode %d: %v body=%s", i, err, r.body)
				}
				if okBody.Version != raceSeed.Version+1 {
					t.Fatalf("cas winner version: got %d want %d", okBody.Version, raceSeed.Version+1)
				}
				if okBody.Title != fmt.Sprintf("CAS winner-%d", i) {
					t.Fatalf("cas winner title: got %q", okBody.Title)
				}
				winningTitle = okBody.Title
				winningVersion = okBody.Version
			case http.StatusConflict:
				conflicts++
				var problem struct {
					Type   string  `json:"type"`
					Title  string  `json:"title"`
					Status int     `json:"status"`
					Detail *string `json:"detail"`
				}
				if err := json.Unmarshal(r.body, &problem); err != nil {
					t.Fatalf("cas conflict ProblemDetails decode %d: %v body=%s", i, err, r.body)
				}
				if problem.Status != http.StatusConflict {
					t.Fatalf("cas conflict status field: got %d", problem.Status)
				}
				if problem.Type == "" {
					t.Fatalf("cas conflict missing type: %s", r.body)
				}
				if problem.Title == "" {
					t.Fatalf("cas conflict missing title: %s", r.body)
				}
			default:
				t.Fatalf("cas race unexpected status %d: %s", r.code, r.body)
			}
		}
		if winners != 1 || conflicts != 1 {
			t.Fatalf("cas race outcomes: winners=%d conflicts=%d results=%+v", winners, conflicts, results)
		}
		final := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+raceSeed.Code, roTok.Secret, nil)
		if final.Code != http.StatusOK {
			t.Fatalf("cas final get: %d %s", final.Code, final.Body.String())
		}
		var finalBody struct {
			Version int    `json:"version"`
			Title   string `json:"title"`
		}
		mustDecode(t, final.Body, &finalBody)
		if finalBody.Version != winningVersion || finalBody.Title != winningTitle {
			t.Fatalf("cas final state lost update: got %+v want version=%d title=%q", finalBody, winningVersion, winningTitle)
		}

		revs := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.Code+"/revisions", roTok.Secret, nil)
		if revs.Code != http.StatusOK {
			t.Fatalf("revisions: %d %s", revs.Code, revs.Body.String())
		}
		if !strings.Contains(revs.Body.String(), `"revision":1`) || !strings.Contains(revs.Body.String(), fmt.Sprintf(`"revision":%d`, patched.Version)) {
			t.Fatalf("revisions content: %s", revs.Body.String())
		}

		del := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+caseBody.Code, rwTok.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("delete case: %d %s", del.Code, del.Body.String())
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases", roTok.Secret, nil)
		if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), caseBody.Code) {
			t.Fatalf("deleted case in default list: %s", listed.Body.String())
		}
		revsAfterDel := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.Code+"/revisions", roTok.Secret, nil)
		if revsAfterDel.Code != http.StatusOK {
			t.Fatalf("revisions after soft delete: %d %s", revsAfterDel.Code, revsAfterDel.Body.String())
		}
		if !strings.Contains(revsAfterDel.Body.String(), `"revision":1`) || !strings.Contains(revsAfterDel.Body.String(), fmt.Sprintf(`"revision":%d`, patched.Version)) {
			t.Fatalf("revisions after soft delete content: %s", revsAfterDel.Body.String())
		}
		for _, secret := range []string{roTok.Secret, rwTok.Secret} {
			denyInc := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.Code+"?include_deleted=true", secret, nil)
			if denyInc.Code != http.StatusForbidden {
				t.Fatalf("non-admin include_deleted: got %d %s", denyInc.Code, denyInc.Body.String())
			}
		}
		inc := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.Code+"?include_deleted=true", adminA.Secret, nil)
		if inc.Code != http.StatusOK || !strings.Contains(inc.Body.String(), "deleted_at") {
			t.Fatalf("include_deleted case: %d %s", inc.Code, inc.Body.String())
		}

		audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?entity_type=test_case", adminA.Secret, nil)
		if audit.Code != http.StatusOK || !strings.Contains(audit.Body.String(), "test_case") {
			t.Fatalf("audit: %d %s", audit.Code, audit.Body.String())
		}

		for _, secret := range []string{roTok.Secret, ciTok.Secret} {
			deny := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", secret, map[string]any{
				"title": "nope",
			})
			if deny.Code != http.StatusForbidden {
				t.Fatalf("ro/ci write case: got %d", deny.Code)
			}
		}

		cross := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+caseBody.Code, adminB.Secret, nil)
		if cross.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant get case: %d", cross.Code)
		}

		const n = 20
		type createResult struct {
			code   string
			status int
			body   []byte
			err    error
		}
		payloads := make([][]byte, n)
		for i := 0; i < n; i++ {
			b, err := json.Marshal(map[string]any{"title": fmt.Sprintf("concurrent-%d", i)})
			if err != nil {
				t.Fatalf("concurrent marshal %d: %v", i, err)
			}
			payloads[i] = b
		}
		createResults := make([]createResult, n)
		var wg sync.WaitGroup
		wg.Add(n)
		for i := 0; i < n; i++ {
			i := i
			go func() {
				defer wg.Done()
				req, err := http.NewRequest(http.MethodPost, "/v1/projects/TMS/test-cases", bytes.NewReader(payloads[i]))
				if err != nil {
					createResults[i] = createResult{err: err}
					return
				}
				req.Header.Set("Authorization", "Bearer "+rwTok.Secret)
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				var b struct {
					Code string `json:"code"`
				}
				if rec.Code == http.StatusCreated {
					if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
						createResults[i] = createResult{status: rec.Code, body: append([]byte(nil), rec.Body.Bytes()...), err: err}
						return
					}
				}
				createResults[i] = createResult{
					code:   b.Code,
					status: rec.Code,
					body:   append([]byte(nil), rec.Body.Bytes()...),
				}
			}()
		}
		wg.Wait()
		seen := map[string]struct{}{}
		for i, r := range createResults {
			if r.err != nil {
				t.Fatalf("concurrent create %d: %v", i, r.err)
			}
			if r.status != http.StatusCreated {
				t.Fatalf("concurrent create %d: status %d: %s", i, r.status, r.body)
			}
			if r.code == "" {
				t.Fatalf("empty code at %d", i)
			}
			if _, ok := seen[r.code]; ok {
				t.Fatalf("duplicate code %s", r.code)
			}
			seen[r.code] = struct{}{}
		}
	})
}

func mustJSONHeaders(t *testing.T, mux http.Handler, method, path, bearer string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}
