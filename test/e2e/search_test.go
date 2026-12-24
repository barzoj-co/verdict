//go:build e2e

package e2e_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func searchMux(t *testing.T) http.Handler {
	t.Helper()
	return catalogMux(t)
}

func TestSearchFullTextFacets(t *testing.T) {
	// TC-TMS-48..52 / REQ-SRCH-001..006
	mux := searchMux(t)
	adminA := provisionTenant(t, mux, "srch-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "srch-b-"+uuid.NewString()[:8])

	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})

	mustCreateProject(t, mux, adminA.Secret, "TMS", "Search TMS")
	mustCreateProject(t, mux, adminA.Secret, "ANDR", "Android")
	mustCreateProject(t, mux, adminB.Secret, "TMS", "Other tenant TMS")

	suite1 := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Root", nil)
	suite2 := mustCreateSuite(t, mux, rwTok.Secret, "TMS", "Auth flows", &suite1.Code)
	_ = mustCreateSuite(t, mux, createToken(t, mux, adminB.Secret, map[string]any{
		"name": "brw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	}).Secret, "TMS", "Other root", nil)

	titleCase := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Регистрация user signup flow", "status": "active",
		"tags": []string{"smoke", "auth"}, "suite_ref": suite2.Code,
		"automation_key":  "e2e.signup_onboarding_step2",
		"preconditions":   "user is logged out",
		"expected_result": "account created",
		"steps": []map[string]string{
			{"action": "open signup", "expected": "form visible"},
		},
	})
	stepsOnly := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "Unrelated title", "status": "draft",
		"steps": []map[string]string{
			{"action": "mention signup buried in steps only", "expected": "ok"},
		},
	})
	issueCase := mustCreateCase(t, mux, rwTok.Secret, "ANDR", map[string]any{
		"title": "Android login", "status": "active",
		"automation_key": "e2e.android.login",
	})
	var codeCollision searchCase
	for i := 0; i < 30; i++ {
		c := mustCreateCase(t, mux, rwTok.Secret, "ANDR", map[string]any{
			"title": fmt.Sprintf("andr filler %d", i), "status": "active",
		})
		if c.Code == "TC-ANDR-17" {
			codeCollision = c
			break
		}
	}
	if codeCollision.Code == "" {
		t.Fatal("failed to create TC-ANDR-17 for anti-collision")
	}
	identCase := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
		"title": "backend ticket", "status": "deprecated",
		"automation_key": "BCKND-426",
		"tags":           []string{"backend"},
	})
	_ = mustCreateCase(t, mux, createToken(t, mux, adminB.Secret, map[string]any{
		"name": "brw2", "actor_type": "agent", "scopes": []string{"agent:rw"},
	}).Secret, "TMS", map[string]any{
		"title": "Регистрация user signup flow", "status": "active",
		"automation_key": "e2e.signup_onboarding_step2",
	})

	linkRec := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+issueCase.Code+"/issue-links", rwTok.Secret, map[string]any{
		"provider": "jira", "issue_key": "ANDR-17", "link_type": "requirement",
	})
	if linkRec.Code != http.StatusCreated && linkRec.Code != http.StatusOK {
		t.Fatalf("link ANDR-17: %d %s", linkRec.Code, linkRec.Body.String())
	}

	projScoped := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "scoped", "actor_type": "agent", "scopes": []string{"agent:ro"},
		"project_ids": []string{projectID(t, mux, adminA.Secret, "TMS")},
	})

	t.Run("TC-TMS-48_ranking_and_isolation", func(t *testing.T) {
		declareAutomationKey(t, "e2e.search.fulltext_ranking")
		// REQ-SRCH-001: title/identifier ranks above steps-only; cross-tenant isolation.
		items := searchCases(t, mux, roTok.Secret, url.Values{"q": {"signup"}})
		if len(items) < 2 {
			t.Fatalf("expected >=2 signup hits, got %d", len(items))
		}
		if items[0].Code != titleCase.Code {
			t.Fatalf("title match should rank first: got %s then %v", items[0].Code, codes(items))
		}
		foundSteps := false
		for _, it := range items {
			if it.Code == stepsOnly.Code {
				foundSteps = true
			}
			if strings.HasPrefix(it.Code, "TC-") && it.ProjectKey == "TMS" && it.Title == "Регистрация user signup flow" && it.Code != titleCase.Code {
				t.Fatalf("leaked other-tenant case %s", it.Code)
			}
		}
		if !foundSteps {
			t.Fatal("expected steps-only case in results")
		}
		idxTitle, idxSteps := -1, -1
		for i, it := range items {
			if it.Code == titleCase.Code {
				idxTitle = i
			}
			if it.Code == stepsOnly.Code {
				idxSteps = i
			}
		}
		if idxTitle < 0 || idxSteps < 0 || idxTitle >= idxSteps {
			t.Fatalf("ranking title(%d) should beat steps(%d)", idxTitle, idxSteps)
		}

		ci := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?q=signup", ciTok.Secret, nil)
		if ci.Code != http.StatusForbidden {
			t.Fatalf("ci:ingest want 403 got %d", ci.Code)
		}

		bItems := searchCases(t, mux, adminB.Secret, url.Values{"q": {"signup"}})
		for _, it := range bItems {
			if it.ID == titleCase.ID {
				t.Fatal("tenant B saw tenant A case")
			}
		}
	})

	t.Run("TC-TMS-49_simple_tokenization", func(t *testing.T) {
		declareAutomationKey(t, "e2e.search.mixed_en_ru_issue_key_partial_key")
		// REQ-SRCH-002: mixed RU/EN + whole identifiers.
		ru := searchCases(t, mux, roTok.Secret, url.Values{"q": {"регистрация"}})
		if !containsCode(ru, titleCase.Code) {
			t.Fatalf("ru query missed title case: %v", codes(ru))
		}
		en := searchCases(t, mux, roTok.Secret, url.Values{"q": {"signup"}})
		if !containsCode(en, titleCase.Code) {
			t.Fatalf("en query missed title case: %v", codes(en))
		}
		bcknd := searchCases(t, mux, roTok.Secret, url.Values{"q": {"BCKND-426"}})
		if !containsCode(bcknd, identCase.Code) {
			t.Fatalf("BCKND-426 missed: %v", codes(bcknd))
		}
		auto := searchCases(t, mux, roTok.Secret, url.Values{"q": {"signup_onboarding"}})
		if !containsCode(auto, titleCase.Code) {
			t.Fatalf("signup_onboarding missed: %v", codes(auto))
		}
	})

	t.Run("TC-TMS-50_substring_prefix_anti_collision", func(t *testing.T) {
		// REQ-SRCH-003 is covered by catalog case TC-TMS-49 (partial key / substring);
		// declareAutomationKey for that key lives only on TC-TMS-49_simple_tokenization.
		frag := searchCases(t, mux, roTok.Secret, url.Values{"q": {"onboarding_ste"}})
		if !containsCode(frag, titleCase.Code) {
			t.Fatalf("onboarding_ste missed: %v", codes(frag))
		}

		// titleCase is first TMS case (TC-TMS-1); create through TC-TMS-12 for prefix coverage.
		if titleCase.Code != "TC-TMS-1" {
			t.Fatalf("expected first TMS case TC-TMS-1, got %s", titleCase.Code)
		}
		var gotTC12 bool
		for i := 0; i < 20 && !gotTC12; i++ {
			extra := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
				"title": fmt.Sprintf("prefix filler %d", i), "status": "active",
			})
			if extra.Code == "TC-TMS-12" {
				gotTC12 = true
			}
		}
		if !gotTC12 {
			t.Fatal("failed to create TC-TMS-12 for prefix test")
		}
		prefixHits := searchCases(t, mux, roTok.Secret, url.Values{"q": {"TC-TMS-1"}})
		if !containsCode(prefixHits, "TC-TMS-1") || !containsCode(prefixHits, "TC-TMS-12") {
			t.Fatalf("TC-TMS-1 prefix missed TC-TMS-1/12: %v", codes(prefixHits))
		}

		suites := searchSuites(t, mux, roTok.Secret, url.Values{"q": {"TS-TMS-2"}})
		if !containsSuiteCode(suites, suite2.Code) {
			t.Fatalf("TS-TMS-2 missed suite: %v", suiteCodes(suites))
		}

		andr := searchCases(t, mux, roTok.Secret, url.Values{"q": {"ANDR-17"}})
		if !containsCode(andr, issueCase.Code) {
			t.Fatalf("ANDR-17 should hit issue-linked case: %v", codes(andr))
		}
		if containsCode(andr, codeCollision.Code) {
			t.Fatalf("ANDR-17 falsely matched case code %s", codeCollision.Code)
		}
	})

	t.Run("TC-TMS-51_facets_and_pagination", func(t *testing.T) {
		declareAutomationKey(t, "e2e.search.facets_and_pagination")
		// REQ-SRCH-004
		byProject := searchCases(t, mux, roTok.Secret, url.Values{"project": {"ANDR"}})
		for _, it := range byProject {
			if it.ProjectKey != "ANDR" {
				t.Fatalf("project facet leaked %s", it.Code)
			}
		}
		bySuite := searchCases(t, mux, roTok.Secret, url.Values{"suite": {suite2.Code}})
		if !containsCode(bySuite, titleCase.Code) {
			t.Fatalf("suite facet missed: %v", codes(bySuite))
		}
		byStatus := searchCases(t, mux, roTok.Secret, url.Values{"status": {"draft"}})
		if !containsCode(byStatus, stepsOnly.Code) {
			t.Fatalf("status facet missed: %v", codes(byStatus))
		}
		byIssue := searchCases(t, mux, roTok.Secret, url.Values{"issue_key": {"ANDR-17"}, "provider": {"jira"}})
		if !containsCode(byIssue, issueCase.Code) || len(byIssue) != 1 {
			t.Fatalf("issue/provider facet: %v", codes(byIssue))
		}
		byTag := searchCases(t, mux, roTok.Secret, url.Values{"tags": {"smoke"}})
		if !containsCode(byTag, titleCase.Code) {
			t.Fatalf("tag facet missed: %v", codes(byTag))
		}
		hasAuto := searchCases(t, mux, roTok.Secret, url.Values{"has_automation": {"true"}, "project": {"TMS"}})
		for _, it := range hasAuto {
			if it.AutomationKey == nil || *it.AutomationKey == "" {
				t.Fatalf("has_automation true leaked %s", it.Code)
			}
		}
		noAuto := searchCases(t, mux, roTok.Secret, url.Values{"has_automation": {"false"}, "project": {"TMS"}})
		for _, it := range noAuto {
			if it.AutomationKey != nil && *it.AutomationKey != "" {
				t.Fatalf("has_automation false leaked %s", it.Code)
			}
		}
		combined := searchCases(t, mux, roTok.Secret, url.Values{
			"q": {"signup"}, "project": {"TMS"}, "status": {"active"}, "tags": {"auth"},
		})
		if len(combined) != 1 || combined[0].Code != titleCase.Code {
			t.Fatalf("combined facets: %v", codes(combined))
		}

		page1 := searchCasesPage(t, mux, roTok.Secret, url.Values{"project": {"TMS"}, "limit": {"2"}})
		if len(page1.Items) != 2 || page1.NextCursor == nil || *page1.NextCursor == "" {
			t.Fatalf("pagination page1: items=%d cursor=%v", len(page1.Items), page1.NextCursor)
		}
		page2 := searchCasesPage(t, mux, roTok.Secret, url.Values{
			"project": {"TMS"}, "limit": {"2"}, "cursor": {*page1.NextCursor},
		})
		if len(page2.Items) == 0 {
			t.Fatal("expected page2 items")
		}
		if page2.Items[0].Code == page1.Items[0].Code {
			t.Fatal("cursor did not advance")
		}

		scoped := searchCases(t, mux, projScoped.Secret, url.Values{})
		for _, it := range scoped {
			if it.ProjectKey != "TMS" {
				t.Fatalf("project-scoped token saw %s", it.ProjectKey)
			}
		}
	})

	t.Run("TC-TMS-52_read_your_writes_and_safety", func(t *testing.T) {
		declareAutomationKey(t, "e2e.search.read_your_writes")
		declareAutomationKey(t, "e2e.search.special_characters_safe")
		// REQ-SRCH-005 / REQ-SRCH-006
		created := mustCreateCase(t, mux, rwTok.Secret, "TMS", map[string]any{
			"title": "Immediate searchable zebraquill", "status": "active",
		})
		immediate := searchCases(t, mux, roTok.Secret, url.Values{"q": {"zebraquill"}})
		if !containsCode(immediate, created.Code) {
			t.Fatalf("create not searchable: %v", codes(immediate))
		}

		patch := mustJSON(t, mux, http.MethodPatch, "/v1/test-cases/"+created.Code, rwTok.Secret, map[string]any{
			"version": created.Version, "title": "Immediate searchable narwhalblob",
		})
		if patch.Code != http.StatusOK {
			t.Fatalf("patch: %d %s", patch.Code, patch.Body.String())
		}
		afterPatch := searchCases(t, mux, roTok.Secret, url.Values{"q": {"narwhalblob"}})
		if !containsCode(afterPatch, created.Code) {
			t.Fatalf("update not searchable: %v", codes(afterPatch))
		}

		link := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+created.Code+"/issue-links", rwTok.Secret, map[string]any{
			"provider": "jira", "issue_key": "ZEBRA-9", "link_type": "requirement",
		})
		if link.Code != http.StatusCreated && link.Code != http.StatusOK {
			t.Fatalf("link: %d %s", link.Code, link.Body.String())
		}
		var createdLink struct {
			ID string `json:"id"`
		}
		mustDecode(t, link.Body, &createdLink)
		afterLink := searchCases(t, mux, roTok.Secret, url.Values{"q": {"ZEBRA-9"}})
		if !containsCode(afterLink, created.Code) {
			t.Fatalf("link not searchable: %v", codes(afterLink))
		}

		del := mustJSON(t, mux, http.MethodDelete, "/v1/test-cases/"+created.Code+"/issue-links/"+createdLink.ID, rwTok.Secret, nil)
		if del.Code != http.StatusNoContent {
			t.Fatalf("unlink: %d %s", del.Code, del.Body.String())
		}
		afterUnlink := searchCases(t, mux, roTok.Secret, url.Values{"q": {"ZEBRA-9"}})
		if containsCode(afterUnlink, created.Code) {
			t.Fatalf("unlink still searchable: %v", codes(afterUnlink))
		}

		for _, q := range []string{`'"`, `%_\\`, `|&!:*()`} {
			rec := mustJSON(t, mux, http.MethodGet, "/v1/search/test-cases?q="+url.QueryEscape(q), roTok.Secret, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("special q %q: %d %s", q, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestSearchFuzzyTypoTolerance(t *testing.T) {
	// Regression for word-level pg_trgm (<%) wiring: tenat → tenant.
	mux := searchMux(t)
	admin := provisionTenant(t, mux, "srch-fz-"+uuid.NewString()[:8])
	roTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, admin.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})

	mustCreateProject(t, mux, admin.Secret, "FZ", "Fuzzy search")

	tenantCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "tenant isolation checks", "status": "active",
	})
	exactCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "tenat exact title", "status": "active",
	})
	quietCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "sunny landlord flow", "status": "active",
	})
	androidCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "Android login", "status": "active",
	})
	linkedCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "linked android coverage", "status": "active",
	})
	linkRec := mustJSON(t, mux, http.MethodPost, "/v1/test-cases/"+linkedCase.Code+"/issue-links", rwTok.Secret, map[string]any{
		"provider": "jira", "issue_key": "ANDR-17", "link_type": "requirement",
	})
	if linkRec.Code != http.StatusCreated && linkRec.Code != http.StatusOK {
		t.Fatalf("link ANDR-17: %d %s", linkRec.Code, linkRec.Body.String())
	}
	autoKey := "tenant_provision_flow"
	autoCase := mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
		"title": "unrelated automation title", "status": "active",
		"automation_key": autoKey,
	})

	t.Run("typo_matches_tenant", func(t *testing.T) {
		items := searchCases(t, mux, roTok.Secret, url.Values{"q": {"tenat"}})
		if !containsCode(items, tenantCase.Code) {
			t.Fatalf("q=tenat should match tenant title: %v", codes(items))
		}
		if !containsCode(items, autoCase.Code) {
			t.Fatalf("q=tenat should fuzzy-match automation_key: %v", codes(items))
		}
	})

	t.Run("issue_key_does_not_match_android_title", func(t *testing.T) {
		items := searchCases(t, mux, roTok.Secret, url.Values{"q": {"ANDR-17"}})
		if containsCode(items, androidCase.Code) {
			t.Fatalf("q=ANDR-17 must not match unlinked Android login: %v", codes(items))
		}
		if !containsCode(items, linkedCase.Code) {
			t.Fatalf("q=ANDR-17 should still match linked external_key: %v", codes(items))
		}
	})

	t.Run("exact_ranks_above_fuzzy", func(t *testing.T) {
		items := searchCases(t, mux, roTok.Secret, url.Values{"q": {"tenat"}})
		idxExact, idxFuzzy := -1, -1
		for i, it := range items {
			if it.Code == exactCase.Code {
				idxExact = i
			}
			if it.Code == tenantCase.Code {
				idxFuzzy = i
			}
		}
		if idxExact < 0 || idxFuzzy < 0 {
			t.Fatalf("missing exact/fuzzy hits: exact=%d fuzzy=%d codes=%v", idxExact, idxFuzzy, codes(items))
		}
		if idxExact >= idxFuzzy {
			t.Fatalf("exact ILIKE should rank above fuzzy: exact=%d fuzzy=%d", idxExact, idxFuzzy)
		}
	})

	t.Run("short_query_skips_fuzzy", func(t *testing.T) {
		items := searchCases(t, mux, roTok.Secret, url.Values{"q": {"te"}})
		if containsCode(items, quietCase.Code) {
			t.Fatalf("q=te must not fuzzy-hit sunny landlord: %v", codes(items))
		}
	})

	t.Run("fuzzy_cursor_stable", func(t *testing.T) {
		for i := 0; i < 4; i++ {
			_ = mustCreateCase(t, mux, rwTok.Secret, "FZ", map[string]any{
				"title":  fmt.Sprintf("tenant cursor %d %s", i, uuid.NewString()[:6]),
				"status": "active",
			})
		}
		seen := map[string]bool{}
		cursor := ""
		for page := 0; page < 5; page++ {
			q := url.Values{"q": {"tenat"}, "limit": {"2"}}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			pageRes := searchCasesPage(t, mux, roTok.Secret, q)
			if len(pageRes.Items) == 0 {
				break
			}
			for _, it := range pageRes.Items {
				if seen[it.Code] {
					t.Fatalf("cursor duplicated %s on page %d", it.Code, page)
				}
				seen[it.Code] = true
			}
			if pageRes.NextCursor == nil || *pageRes.NextCursor == "" {
				break
			}
			cursor = *pageRes.NextCursor
		}
		if len(seen) < 3 {
			t.Fatalf("expected multi-page fuzzy cursor walk, saw %d", len(seen))
		}
	})
}

type searchCase struct {
	ID            string  `json:"id"`
	Code          string  `json:"code"`
	Title         string  `json:"title"`
	ProjectKey    string  `json:"project_key"`
	Status        string  `json:"status"`
	AutomationKey *string `json:"automation_key"`
	Version       int     `json:"version"`
}

type searchSuite struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type searchPage struct {
	Items      []searchCase `json:"items"`
	NextCursor *string      `json:"next_cursor"`
}

type searchSuitePage struct {
	Items      []searchSuite `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

func searchCases(t *testing.T, mux http.Handler, secret string, q url.Values) []searchCase {
	t.Helper()
	return searchCasesPage(t, mux, secret, q).Items
}

func searchCasesPage(t *testing.T, mux http.Handler, secret string, q url.Values) searchPage {
	t.Helper()
	path := "/v1/search/test-cases"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	rec := mustJSON(t, mux, http.MethodGet, path, secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search cases %s: %d %s", path, rec.Code, rec.Body.String())
	}
	var page searchPage
	mustDecode(t, rec.Body, &page)
	if page.Items == nil {
		page.Items = []searchCase{}
	}
	return page
}

func searchSuites(t *testing.T, mux http.Handler, secret string, q url.Values) []searchSuite {
	t.Helper()
	path := "/v1/search/suites"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	rec := mustJSON(t, mux, http.MethodGet, path, secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search suites %s: %d %s", path, rec.Code, rec.Body.String())
	}
	var page searchSuitePage
	mustDecode(t, rec.Body, &page)
	return page.Items
}

func mustCreateProject(t *testing.T, mux http.Handler, secret, key, name string) {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodPost, "/v1/projects", secret, map[string]any{
		"key": key, "name": name,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project %s: %d %s", key, rec.Code, rec.Body.String())
	}
}

func mustCreateSuite(t *testing.T, mux http.Handler, secret, project, name string, parent *string) (out struct {
	Code string `json:"code"`
	ID   string `json:"id"`
}) {
	t.Helper()
	body := map[string]any{"name": name}
	if parent != nil {
		body["parent_ref"] = *parent
	}
	rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/"+project+"/suites", secret, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create suite: %d %s", rec.Code, rec.Body.String())
	}
	mustDecode(t, rec.Body, &out)
	return out
}

func mustCreateCase(t *testing.T, mux http.Handler, secret, project string, body map[string]any) searchCase {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodPost, "/v1/projects/"+project+"/test-cases", secret, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create case: %d %s", rec.Code, rec.Body.String())
	}
	var out searchCase
	mustDecode(t, rec.Body, &out)
	return out
}

func projectID(t *testing.T, mux http.Handler, secret, key string) string {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodGet, "/v1/projects/"+key, secret, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get project: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	mustDecode(t, rec.Body, &out)
	return out.ID
}

func codes(items []searchCase) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Code)
	}
	return out
}

func suiteCodes(items []searchSuite) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Code)
	}
	return out
}

func containsCode(items []searchCase, code string) bool {
	for _, it := range items {
		if it.Code == code {
			return true
		}
	}
	return false
}

func containsSuiteCode(items []searchSuite, code string) bool {
	for _, it := range items {
		if it.Code == code {
			return true
		}
	}
	return false
}
