//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestTagsCatalogHardening(t *testing.T) {
	// TC-TMS-83..98 / TS-TMS-15 — tags normalize, multi-tag AND, catalog, MCP parity
	mux := catalogMux(t)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	adminA := provisionTenant(t, mux, "tags-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "tags-b-"+uuid.NewString()[:8])
	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "TMS", "name": "Tags TMS"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminA.Secret, map[string]any{"key": "ANDR", "name": "Android"})
	mustJSON(t, mux, http.MethodPost, "/v1/projects", adminB.Secret, map[string]any{"key": "TMS", "name": "Other TMS"})
	tmsID := projectID(t, mux, adminA.Secret, "TMS")
	projScoped := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "scoped", "actor_type": "agent", "scopes": []string{"agent:ro"},
		"project_ids": []string{tmsID},
	})

	t.Run("create_omit_empty", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.create_omit_empty")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "omit tags",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create omit: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if body.Tags == nil || len(body.Tags) != 0 {
			t.Fatalf("omit tags: %#v", body.Tags)
		}
	})

	t.Run("create_empty_array", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.create_empty_array")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "empty tags", "tags": []string{},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create empty: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if len(body.Tags) != 0 {
			t.Fatalf("empty tags: %#v", body.Tags)
		}
	})

	t.Run("create_one", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.create_one")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "one tag", "tags": []string{"smoke"},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create one: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if len(body.Tags) != 1 || body.Tags[0] != "smoke" {
			t.Fatalf("one tag: %#v", body.Tags)
		}
	})

	t.Run("create_many", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.create_many")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "many tags", "tags": []string{"auth", "smoke", "api"},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create many: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Code string   `json:"code"`
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if len(body.Tags) != 3 || body.Tags[0] != "auth" || body.Tags[1] != "smoke" || body.Tags[2] != "api" {
			t.Fatalf("many tags: %#v", body.Tags)
		}
	})

	var patchCase struct {
		Code    string   `json:"code"`
		Version int      `json:"version"`
		Tags    []string `json:"tags"`
	}

	t.Run("patch_replace_clear", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.patch_replace_clear")
		created := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "patch tags", "tags": []string{"old", "keep"},
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", created.Code, created.Body.String())
		}
		mustDecode(t, created.Body, &patchCase)
		replaced := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+patchCase.Code, rwTok.Secret, map[string]any{
			"version": patchCase.Version, "tags": []string{"new", "set"},
		})
		if replaced.Code != http.StatusOK {
			t.Fatalf("replace: %d %s", replaced.Code, replaced.Body.String())
		}
		mustDecode(t, replaced.Body, &patchCase)
		if len(patchCase.Tags) != 2 || patchCase.Tags[0] != "new" || patchCase.Tags[1] != "set" {
			t.Fatalf("replaced: %#v", patchCase.Tags)
		}
		cleared := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+patchCase.Code, rwTok.Secret, map[string]any{
			"version": patchCase.Version, "tags": []string{},
		})
		if cleared.Code != http.StatusOK {
			t.Fatalf("clear: %d %s", cleared.Code, cleared.Body.String())
		}
		mustDecode(t, cleared.Body, &patchCase)
		if len(patchCase.Tags) != 0 {
			t.Fatalf("cleared: %#v", patchCase.Tags)
		}
		omit := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+patchCase.Code, rwTok.Secret, map[string]any{
			"version": patchCase.Version, "title": "patch tags omit",
		})
		if omit.Code != http.StatusOK {
			t.Fatalf("omit: %d %s", omit.Code, omit.Body.String())
		}
		mustDecode(t, omit.Body, &patchCase)
		if len(patchCase.Tags) != 0 {
			t.Fatalf("omit left tags: %#v", patchCase.Tags)
		}
	})

	t.Run("normalize_trim_dedupe", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.normalize_trim_dedupe")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "trim dedupe", "tags": []string{" auth ", "smoke", "auth", "", "  "},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if len(body.Tags) != 2 || body.Tags[0] != "auth" || body.Tags[1] != "smoke" {
			t.Fatalf("normalized: %#v", body.Tags)
		}
	})

	t.Run("case_folding", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.case_folding")
		rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "case fold", "tags": []string{"Auth", "SMOKE", "auth"},
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Code string   `json:"code"`
			Tags []string `json:"tags"`
		}
		mustDecode(t, rec.Body, &body)
		if len(body.Tags) != 2 || body.Tags[0] != "auth" || body.Tags[1] != "smoke" {
			t.Fatalf("folded: %#v", body.Tags)
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags=AUTH", roTok.Secret, nil)
		if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), body.Code) {
			t.Fatalf("filter fold: %d %s", listed.Code, listed.Body.String())
		}
	})

	t.Run("validation_limits", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.validation_limits")
		badCharset := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "bad", "tags": []string{"has space"},
		})
		if badCharset.Code != http.StatusBadRequest {
			t.Fatalf("charset: %d %s", badCharset.Code, badCharset.Body.String())
		}
		tooLong := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "long", "tags": []string{strings.Repeat("a", 64)},
		})
		if tooLong.Code != http.StatusBadRequest {
			t.Fatalf("length: %d %s", tooLong.Code, tooLong.Body.String())
		}
		many := make([]string, 33)
		for i := range many {
			many[i] = fmt.Sprintf("t%d", i)
		}
		tooMany := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "many", "tags": many,
		})
		if tooMany.Code != http.StatusBadRequest {
			t.Fatalf("count: %d %s", tooMany.Code, tooMany.Body.String())
		}
		if !strings.Contains(tooMany.Body.String(), "per test case") {
			t.Fatalf("write count wording: %s", tooMany.Body.String())
		}
		badFilter := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags=bad%20tag", roTok.Secret, nil)
		if badFilter.Code != http.StatusBadRequest {
			t.Fatalf("list filter invalid: %d %s", badFilter.Code, badFilter.Body.String())
		}
		badSearch := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?tags=bad!", roTok.Secret, nil)
		if badSearch.Code != http.StatusBadRequest {
			t.Fatalf("search filter invalid: %d %s", badSearch.Code, badSearch.Body.String())
		}
		filterMany := make([]string, 33)
		for i := range filterMany {
			filterMany[i] = fmt.Sprintf("f%d", i)
		}
		q := url.Values{"tags": filterMany}
		badFilterCount := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?"+q.Encode(), roTok.Secret, nil)
		if badFilterCount.Code != http.StatusBadRequest {
			t.Fatalf("list filter count: %d %s", badFilterCount.Code, badFilterCount.Body.String())
		}
		if !strings.Contains(badFilterCount.Body.String(), "per filter") {
			t.Fatalf("filter count wording: %s", badFilterCount.Body.String())
		}
		patchBad := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "patch invalid tag target", "tags": []string{"ok"},
		})
		if patchBad.Code != http.StatusCreated {
			t.Fatalf("seed patch target: %d %s", patchBad.Code, patchBad.Body.String())
		}
		var patchTarget struct {
			Code    string `json:"code"`
			Version int    `json:"version"`
		}
		mustDecode(t, patchBad.Body, &patchTarget)
		badPatch := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+patchTarget.Code, rwTok.Secret, map[string]any{
			"version": patchTarget.Version, "tags": []string{"bad tag"},
		})
		if badPatch.Code != http.StatusBadRequest {
			t.Fatalf("PATCH invalid tag: %d %s", badPatch.Code, badPatch.Body.String())
		}
	})

	both := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
		"title": "both tags", "tags": []string{"alpha", "beta"},
	})
	onlyAlpha := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
		"title": "alpha only", "tags": []string{"alpha"},
	})
	if both.Code != http.StatusCreated || onlyAlpha.Code != http.StatusCreated {
		t.Fatalf("seed filter cases: %d %d", both.Code, onlyAlpha.Code)
	}
	var bothBody, alphaBody struct {
		Code string `json:"code"`
	}
	mustDecode(t, both.Body, &bothBody)
	mustDecode(t, onlyAlpha.Body, &alphaBody)

	t.Run("list_filter_single", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.list_filter_single")
		rec := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags=alpha", roTok.Secret, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, bothBody.Code) || !strings.Contains(body, alphaBody.Code) {
			t.Fatalf("single filter missed cases: %s", body)
		}
	})

	t.Run("filter_multi_and", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.filter_multi_and")
		rec := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags=alpha&tags=beta", roTok.Secret, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list AND: %d %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, bothBody.Code) {
			t.Fatalf("AND missed both: %s", body)
		}
		if strings.Contains(body, alphaBody.Code) {
			t.Fatalf("AND leaked alpha-only: %s", body)
		}
		search := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?project=TMS&tags=alpha&tags=beta", roTok.Secret, nil)
		if search.Code != http.StatusOK {
			t.Fatalf("search AND: %d %s", search.Code, search.Body.String())
		}
		sBody := search.Body.String()
		if !strings.Contains(sBody, bothBody.Code) || strings.Contains(sBody, alphaBody.Code) {
			t.Fatalf("search AND: %s", sBody)
		}
	})

	t.Run("search_q_and_tags", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.search_q_and_tags")
		named := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "unique-q-and-tags-marker", "tags": []string{"alpha", "beta"},
		})
		if named.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", named.Code, named.Body.String())
		}
		var namedBody struct {
			Code string `json:"code"`
		}
		mustDecode(t, named.Body, &namedBody)
		rec := mustJSON(t, mux, http.MethodGet,
			"/v1/search/test-cases?"+url.Values{
				"q": {"unique-q-and-tags-marker"}, "project": {"TMS"}, "tags": {"alpha", "beta"},
			}.Encode(),
			roTok.Secret, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), namedBody.Code) {
			t.Fatalf("q+tags missed: %s", rec.Body.String())
		}
		miss := mustJSON(t, mux, http.MethodGet,
			"/v1/search/test-cases?"+url.Values{
				"q": {"unique-q-and-tags-marker"}, "project": {"TMS"}, "tags": {"alpha", "missing"},
			}.Encode(),
			roTok.Secret, nil)
		if miss.Code != http.StatusOK || strings.Contains(miss.Body.String(), namedBody.Code) {
			t.Fatalf("q+tags should miss: %d %s", miss.Code, miss.Body.String())
		}
	})

	t.Run("list_autocomplete", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.list_autocomplete")
		rec := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q=al&limit=10", roTok.Secret, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list tags: %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Items []struct {
				Name  string `json:"name"`
				Count int    `json:"count"`
			} `json:"items"`
		}
		mustDecode(t, rec.Body, &body)
		found := false
		for _, it := range body.Items {
			if it.Name == "alpha" && it.Count >= 2 {
				found = true
			}
			if it.Name == "beta" {
				t.Fatalf("prefix al should not include beta: %#v", body.Items)
			}
		}
		if !found {
			t.Fatalf("expected alpha in %#v", body.Items)
		}

		// Sort: count DESC, then name ASC. Seed equal-count tags for the tie-break.
		tieA := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "tie sort a", "tags": []string{"zz-tie-a"},
		})
		tieB := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "tie sort b", "tags": []string{"zz-tie-b"},
		})
		if tieA.Code != http.StatusCreated || tieB.Code != http.StatusCreated {
			t.Fatalf("seed tie tags: %d %d", tieA.Code, tieB.Code)
		}
		sorted := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?limit=200", roTok.Secret, nil)
		if sorted.Code != http.StatusOK {
			t.Fatalf("sorted tags: %d %s", sorted.Code, sorted.Body.String())
		}
		mustDecode(t, sorted.Body, &body)
		if len(body.Items) < 2 {
			t.Fatalf("expected tag catalog items, got %#v", body.Items)
		}
		for i := 1; i < len(body.Items); i++ {
			prev, cur := body.Items[i-1], body.Items[i]
			if prev.Count < cur.Count {
				t.Fatalf("count DESC violated at %d: %#v then %#v", i, prev, cur)
			}
			if prev.Count == cur.Count && prev.Name > cur.Name {
				t.Fatalf("name ASC tie-break violated at %d: %#v then %#v", i, prev, cur)
			}
		}
		var alphaIdx, betaIdx = -1, -1
		for i, it := range body.Items {
			if it.Name == "alpha" {
				alphaIdx = i
			}
			if it.Name == "beta" {
				betaIdx = i
			}
		}
		if alphaIdx < 0 || betaIdx < 0 || alphaIdx >= betaIdx {
			t.Fatalf("expected alpha (higher count) before beta: alpha=%d beta=%d items=%#v", alphaIdx, betaIdx, body.Items)
		}

		// q LIKE metacharacters are literal (ESCAPE '\'), not wildcards.
		likeSeed := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "like literals", "tags": []string{"abcd", "ab_x"},
		})
		if likeSeed.Code != http.StatusCreated {
			t.Fatalf("seed like tags: %d %s", likeSeed.Code, likeSeed.Body.String())
		}
		pct := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape("sm%")+"&limit=20", roTok.Secret, nil)
		if pct.Code != http.StatusOK {
			t.Fatalf("q=sm%%: %d %s", pct.Code, pct.Body.String())
		}
		if strings.Contains(pct.Body.String(), `"smoke"`) {
			t.Fatalf("q=sm%% must not wildcard-match smoke: %s", pct.Body.String())
		}
		us := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape("ab_")+"&limit=20", roTok.Secret, nil)
		if us.Code != http.StatusOK {
			t.Fatalf("q=ab_: %d %s", us.Code, us.Body.String())
		}
		usBody := us.Body.String()
		if !strings.Contains(usBody, `"ab_x"`) {
			t.Fatalf("q=ab_ should match ab_x: %s", usBody)
		}
		if strings.Contains(usBody, `"abcd"`) {
			t.Fatalf("q=ab_ must not wildcard-match abcd: %s", usBody)
		}
		bs := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape(`smoke\`)+"&limit=20", roTok.Secret, nil)
		if bs.Code != http.StatusOK {
			t.Fatalf(`q=smoke\: %d %s`, bs.Code, bs.Body.String())
		}
		if strings.Contains(bs.Body.String(), `"smoke"`) {
			t.Fatalf(`q=smoke\ must not match smoke: %s`, bs.Body.String())
		}

		// Over-max limit clamps to 200 (not silently 50). Seed >50 distinct tags.
		const wantDistinct = 55
		for batch := 0; batch < 2; batch++ {
			tags := make([]string, 0, 28)
			for i := 0; i < 28 && batch*28+i < wantDistinct; i++ {
				tags = append(tags, fmt.Sprintf("lim%03d", batch*28+i))
			}
			seed := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
				"title": fmt.Sprintf("limit clamp batch %d", batch), "tags": tags,
			})
			if seed.Code != http.StatusCreated {
				t.Fatalf("seed limit tags batch %d: %d %s", batch, seed.Code, seed.Body.String())
			}
		}
		over := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?limit=201", roTok.Secret, nil)
		if over.Code != http.StatusOK {
			t.Fatalf("limit=201: %d %s", over.Code, over.Body.String())
		}
		overBytes := over.Body.Bytes()
		mustDecode(t, over.Body, &body)
		if len(body.Items) <= 50 {
			t.Fatalf("limit=201 must not clamp to 50; got %d items", len(body.Items))
		}
		if len(body.Items) > 200 {
			t.Fatalf("limit=201 must clamp to at most 200; got %d", len(body.Items))
		}
		session := mcpConnect(t, srv.URL, roTok.Secret)
		defer session.Close()
		mcpOver := mcpCallOK(t, session, "list_tags", map[string]any{
			"project_key": "TMS", "limit": 201,
		})
		assertJSONEqual(t, "list_tags limit=201", overBytes, mcpOver)

		ciDeny := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags", ciTok.Secret, nil)
		if ciDeny.Code != http.StatusForbidden {
			t.Fatalf("ci:ingest tags: %d", ciDeny.Code)
		}
		scopedDeny := mustJSON(t, mux, http.MethodGet, "/v1/projects/ANDR/tags", projScoped.Secret, nil)
		if scopedDeny.Code != http.StatusNotFound {
			t.Fatalf("scoped ANDR tags: %d", scopedDeny.Code)
		}
	})

	t.Run("revision_snapshot", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.revision_snapshot")
		created := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "rev tags", "tags": []string{"rev1"},
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", created.Code, created.Body.String())
		}
		var c struct {
			Code    string `json:"code"`
			Version int    `json:"version"`
		}
		mustDecode(t, created.Body, &c)
		patched := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+c.Code, rwTok.Secret, map[string]any{
			"version": c.Version, "tags": []string{"rev2"},
		})
		if patched.Code != http.StatusOK {
			t.Fatalf("patch: %d %s", patched.Code, patched.Body.String())
		}
		revs := mustJSON(t, mux, http.MethodGet, "/v1/test-cases/"+c.Code+"/revisions", roTok.Secret, nil)
		if revs.Code != http.StatusOK {
			t.Fatalf("revisions: %d %s", revs.Code, revs.Body.String())
		}
		raw := revs.Body.String()
		if !strings.Contains(raw, `"rev1"`) || !strings.Contains(raw, `"rev2"`) {
			t.Fatalf("revision snapshots missing tags: %s", raw)
		}
	})

	t.Run("tenant_isolation", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.tenant_isolation")
		rwB := createToken(t, mux, adminB.Secret, map[string]any{
			"name": "rw-b", "actor_type": "agent", "scopes": []string{"agent:rw"},
		})
		roB := createToken(t, mux, adminB.Secret, map[string]any{
			"name": "ro-b", "actor_type": "agent", "scopes": []string{"agent:ro"},
		})
		secretTag := "tenant-secret-tag-" + uuid.NewString()[:8]
		created := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwB.Secret, map[string]any{
			"title": "other tenant", "tags": []string{secretTag},
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create B: %d %s", created.Code, created.Body.String())
		}
		leakList := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape(secretTag), roTok.Secret, nil)
		if leakList.Code != http.StatusOK || strings.Contains(leakList.Body.String(), secretTag) {
			t.Fatalf("tenant A saw B tag: %d %s", leakList.Code, leakList.Body.String())
		}
		own := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape(secretTag), roB.Secret, nil)
		if own.Code != http.StatusOK || !strings.Contains(own.Body.String(), secretTag) {
			t.Fatalf("tenant B missing own tag: %d %s", own.Code, own.Body.String())
		}
	})

	t.Run("mcp_rest_parity", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.mcp_rest_parity")
		session := mcpConnect(t, srv.URL, rwTok.Secret)
		defer session.Close()

		rest := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q=alpha&limit=20", rwTok.Secret, nil)
		if rest.Code != http.StatusOK {
			t.Fatalf("rest tags: %d %s", rest.Code, rest.Body.String())
		}
		mcpTags := mcpCallOK(t, session, "list_tags", map[string]any{
			"project_key": "TMS", "q": "alpha", "limit": 20,
		})
		assertJSONEqual(t, "list_tags", rest.Body.Bytes(), mcpTags)

		restSearch := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?project=TMS&tags=alpha&tags=beta&limit=50", rwTok.Secret, nil)
		if restSearch.Code != http.StatusOK {
			t.Fatalf("rest search: %d %s", restSearch.Code, restSearch.Body.String())
		}
		mcpSearch := mcpCallOK(t, session, "search_test_cases", map[string]any{
			"project": "TMS", "tags": []string{"alpha", "beta"}, "limit": 50,
		})
		assertJSONEqual(t, "search_test_cases tags", restSearch.Body.Bytes(), mcpSearch)

		listed, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		names := make([]string, 0, len(listed.Tools))
		for _, tool := range listed.Tools {
			names = append(names, tool.Name)
		}
		found := false
		for _, n := range names {
			if n == "list_tags" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("list_tags missing from tools: %v", names)
		}
	})

	t.Run("soft_delete_excluded", func(t *testing.T) {
		declareAutomationKey(t, "e2e.tags.soft_delete_excluded")
		unique := "softdel-" + uuid.NewString()[:8]
		created := mustJSON(t, mux, http.MethodPost, "/v1/projects/TMS/test-cases", rwTok.Secret, map[string]any{
			"title": "soft delete tags", "tags": []string{unique},
		})
		if created.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", created.Code, created.Body.String())
		}
		var c struct {
			Code string `json:"code"`
		}
		mustDecode(t, created.Body, &c)
		before := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape(unique), roTok.Secret, nil)
		if before.Code != http.StatusOK || !strings.Contains(before.Body.String(), unique) {
			t.Fatalf("before delete: %d %s", before.Code, before.Body.String())
		}
		del := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+c.Code, rwTok.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("delete: %d %s", del.Code, del.Body.String())
		}
		after := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/tags?q="+url.QueryEscape(unique), roTok.Secret, nil)
		if after.Code != http.StatusOK || strings.Contains(after.Body.String(), unique) {
			t.Fatalf("soft-deleted tag still listed: %d %s", after.Code, after.Body.String())
		}
		listed := mustJSON(t, mux, http.MethodGet, "/v1/projects/TMS/test-cases?tags="+url.QueryEscape(unique), roTok.Secret, nil)
		if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), c.Code) {
			t.Fatalf("soft-deleted case still in tag filter: %d %s", listed.Code, listed.Body.String())
		}
	})
}
