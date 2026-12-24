package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestCatalogStoreProjectsSuitesCases(t *testing.T) {
	cfg := integrationConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	ten, err := store.OperatorCreateTenant(ctx, "cat-"+uuid.NewString()[:8], "Catalog", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", Description: "d", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "dup", CreatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrConflict) {
		t.Fatalf("dup project: %v", err)
	}

	listed, err := store.ListProjects(ctx, tenantID, false, false, nil)
	if err != nil || len(listed) == 0 {
		t.Fatalf("list projects: %v %#v", err, listed)
	}
	got, err := store.GetProjectByKey(ctx, tenantID, "TMS", false)
	if err != nil || got.ID != proj.ID {
		t.Fatalf("get project: %#v err=%v", got, err)
	}
	name := "TMS2"
	upd, err := store.UpdateProject(ctx, tenantID, proj.ID, postgres.UpdateProjectInput{
		Name: &name, UpdatedBy: actor,
	}, actor, actorType)
	if err != nil || upd.Name != "TMS2" {
		t.Fatalf("update project: %#v err=%v", upd, err)
	}

	other, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "ANDR", Name: "Android", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	restricted, err := store.ListProjects(ctx, tenantID, false, true, []uuid.UUID{other.ID})
	if err != nil || len(restricted) != 1 || restricted[0].Key != "ANDR" {
		t.Fatalf("restricted list: %#v err=%v", restricted, err)
	}
	empty, err := store.ListProjects(ctx, tenantID, false, true, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty restriction: %#v err=%v", empty, err)
	}

	root, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "Root", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || root.Code != "TS-TMS-1" {
		t.Fatalf("root suite: %#v err=%v", root, err)
	}
	child, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, ParentID: &root.ID, Name: "Child", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || child.Code != "TS-TMS-2" {
		t.Fatalf("child suite: %#v err=%v", child, err)
	}
	grand, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, ParentID: &child.ID, Name: "Grand", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	// cross-project parent
	_, err = store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: other.ID, ParentID: &root.ID, Name: "X", CreatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrInvalidRef) {
		t.Fatalf("cross project parent: %v", err)
	}

	byCode, err := store.GetSuiteByRef(ctx, tenantID, root.Code, false)
	if err != nil || byCode.ID != root.ID {
		t.Fatalf("get suite by code: %#v err=%v", byCode, err)
	}
	byID, err := store.GetSuiteByRef(ctx, tenantID, root.ID.String(), false)
	if err != nil || byID.Code != root.Code {
		t.Fatalf("get suite by id: %#v err=%v", byID, err)
	}

	desc, cases, err := store.GetSuiteSubtree(ctx, tenantID, root.ID, false)
	if err != nil || len(desc) < 2 {
		t.Fatalf("subtree: desc=%d cases=%d err=%v", len(desc), len(cases), err)
	}
	suites, err := store.ListSuites(ctx, tenantID, proj.ID, postgres.ListSuitesParams{
		FilterParent: true, ParentID: &root.ID, IncludeDescendants: true,
	})
	if err != nil || len(suites) < 2 {
		t.Fatalf("list descendants: %#v err=%v", suites, err)
	}
	roots, err := store.ListSuites(ctx, tenantID, proj.ID, postgres.ListSuitesParams{
		FilterParent: true, ParentID: nil,
	})
	if err != nil || len(roots) == 0 {
		t.Fatalf("list roots: %#v err=%v", roots, err)
	}

	// cycle
	parentPtr := &grand.ID
	_, err = store.UpdateSuite(ctx, tenantID, root.ID, postgres.UpdateSuiteInput{
		ParentID: &parentPtr, UpdatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrInvalidRef) {
		t.Fatalf("cycle: %v", err)
	}
	newName := "Root2"
	updatedSuite, err := store.UpdateSuite(ctx, tenantID, root.ID, postgres.UpdateSuiteInput{
		Name: &newName, UpdatedBy: actor,
	}, actor, actorType)
	if err != nil || updatedSuite.Name != "Root2" {
		t.Fatalf("update suite: %#v err=%v", updatedSuite, err)
	}

	if err := store.DeleteSuite(ctx, tenantID, root.ID, actor, actorType); !errors.Is(err, postgres.ErrConflict) {
		t.Fatalf("delete non-empty: %v", err)
	}
	if err := store.DeleteSuite(ctx, tenantID, grand.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	next, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, ParentID: &child.ID, Name: "Next", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || next.Code == grand.Code {
		t.Fatalf("code reuse: %#v err=%v", next, err)
	}

	steps := []postgres.TestStep{{Action: "a", Expected: "e"}, {Action: "b", Expected: "f"}}
	auto := "e2e.key"
	tc, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &child.ID, Title: "Case", Steps: steps,
		Priority: "high", Status: "active", AutomationKey: &auto, Tags: []string{"t1", "t2"},
		CreatedBy: actor,
	}, actor, actorType)
	if err != nil || tc.Code != "TC-TMS-1" || tc.Version != 1 || len(tc.Steps) != 2 {
		t.Fatalf("create case: %#v err=%v", tc, err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "dup", Priority: "medium", Status: "active",
		AutomationKey: &auto, CreatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrConflict) {
		t.Fatalf("dup automation_key: %v", err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: other.ID, Title: "other", Priority: "medium", Status: "active",
		AutomationKey: &auto, CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatalf("automation_key other project: %v", err)
	}

	gotCase, err := store.GetTestCaseByRef(ctx, tenantID, tc.Code, false)
	if err != nil || gotCase.ID != tc.ID {
		t.Fatalf("get case by code: %#v err=%v", gotCase, err)
	}
	listedCases, _, err := store.ListTestCases(ctx, tenantID, proj.ID, postgres.ListTestCasesParams{
		SuiteID: &child.ID, Tags: []string{"t1"}, Limit: 10,
	})
	if err != nil || len(listedCases) == 0 {
		t.Fatalf("list cases: %#v err=%v", listedCases, err)
	}
	listedDesc, _, err := store.ListTestCases(ctx, tenantID, proj.ID, postgres.ListTestCasesParams{
		SuiteID: &root.ID, IncludeDescendants: true, Limit: 10,
	})
	if err != nil || len(listedDesc) == 0 {
		t.Fatalf("list descendants cases: %#v err=%v", listedDesc, err)
	}

	// REQ-CAT-009 AC3: soft delete keeps automation_key reserved.
	heldKey := "e2e.reserved"
	held, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Held", Priority: "medium", Status: "active",
		AutomationKey: &heldKey, CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatalf("held case: %v", err)
	}
	if err := store.DeleteTestCase(ctx, tenantID, held.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Steal", Priority: "medium", Status: "active",
		AutomationKey: &heldKey, CreatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrConflict) {
		t.Fatalf("automation_key after soft delete: %v", err)
	}

	title := "Case v2"
	var clearKey *string
	updated, err := store.UpdateTestCase(ctx, tenantID, tc.ID, postgres.UpdateTestCaseInput{
		ExpectedVersion: 1, Title: &title, AutomationKey: &clearKey, UpdatedBy: actor,
	}, actor, actorType)
	if err != nil || updated.Version != 2 || updated.Title != "Case v2" || updated.AutomationKey != nil {
		t.Fatalf("update case: %#v err=%v", updated, err)
	}
	_, err = store.UpdateTestCase(ctx, tenantID, tc.ID, postgres.UpdateTestCaseInput{
		ExpectedVersion: 1, Title: &title, UpdatedBy: actor,
	}, actor, actorType)
	if !errors.Is(err, postgres.ErrVersionConflict) {
		t.Fatalf("stale update: %v", err)
	}

	revs, err := store.ListTestCaseRevisions(ctx, tenantID, tc.Code)
	if err != nil || len(revs) < 2 {
		t.Fatalf("revisions: %#v err=%v", revs, err)
	}

	if err := store.DeleteTestCase(ctx, tenantID, tc.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetTestCaseByRef(ctx, tenantID, tc.Code, false); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("deleted default get: %v", err)
	}
	deleted, err := store.GetTestCaseByRef(ctx, tenantID, tc.Code, true)
	if err != nil || deleted.DeletedAt == nil {
		t.Fatalf("include deleted: %#v err=%v", deleted, err)
	}

	unsuited, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Unsuited", Priority: "low", Status: "draft", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || unsuited.SuiteID != nil {
		t.Fatalf("unsuited case: %#v err=%v", unsuited, err)
	}

	andrSuite, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: other.ID, Name: "AndrRoot", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || andrSuite.Code != "TS-ANDR-1" {
		t.Fatalf("andr suite: %#v err=%v", andrSuite, err)
	}
	if err := store.DeleteProject(ctx, tenantID, other.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetProjectByKey(ctx, tenantID, "ANDR", false); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("deleted project: %v", err)
	}
	tomb, err := store.GetProjectByKey(ctx, tenantID, "ANDR", true)
	if err != nil || tomb.ID != other.ID || tomb.DeletedAt == nil {
		t.Fatalf("tombstone get: %#v err=%v", tomb, err)
	}
	if _, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: other.ID, Name: "late", CreatedBy: actor,
	}, actor, actorType); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("suite on deleted project: %v", err)
	}
	recreated, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "ANDR", Name: "Android again", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	live, err := store.GetProjectByKey(ctx, tenantID, "ANDR", true)
	if err != nil || live.ID != recreated.ID || live.DeletedAt != nil {
		t.Fatalf("prefer live project: %#v err=%v", live, err)
	}
	nextAndr, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: recreated.ID, Name: "AndrNext", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || nextAndr.Code != "TS-ANDR-2" {
		t.Fatalf("reused key suite code: %#v err=%v", nextAndr, err)
	}
	gotByID, err := store.GetProjectByID(ctx, tenantID, recreated.ID, false)
	if err != nil || gotByID.Key != "ANDR" {
		t.Fatalf("get by id: %#v err=%v", gotByID, err)
	}

	// concurrent case creates
	const n = 16
	codes := make([]string, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			c, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
				ProjectID: proj.ID, Title: fmt.Sprintf("c-%d", i), Priority: "medium", Status: "active", CreatedBy: actor,
			}, actor, actorType)
			if err != nil {
				t.Errorf("concurrent: %v", err)
				return
			}
			codes[i] = c.Code
		}()
	}
	wg.Wait()
	seen := map[string]struct{}{}
	for _, c := range codes {
		if c == "" {
			t.Fatal("empty concurrent code")
		}
		if _, ok := seen[c]; ok {
			t.Fatalf("duplicate code %s", c)
		}
		seen[c] = struct{}{}
	}

	resolved, err := store.ResolveSuiteRef(ctx, tenantID, &proj.ID, child.Code, false)
	if err != nil || resolved.ID != child.ID {
		t.Fatalf("resolve suite: %#v err=%v", resolved, err)
	}
}
