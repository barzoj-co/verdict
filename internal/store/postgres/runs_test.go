package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestCreateRunFrozenSubtreeAndResults(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "run-"+uuid.NewString()[:8], "Runs", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "Root", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "Child", ParentID: &root.ID, CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	c1, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &root.ID, Title: "One", Status: "active", Priority: "medium", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &child.ID, Title: "Two", Status: "active", Priority: "medium",
		Tags: []string{"smoke"}, CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &root.ID, Title: "Draft", Status: "draft", Priority: "medium", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, SuiteID: &root.ID, ScopeKind: "suite", Name: "r1", Source: "manual",
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	if run.Summary.Expected != 2 {
		t.Fatalf("expected 2, got %d", run.Summary.Expected)
	}

	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &child.ID, Title: "Late", Status: "active", Priority: "medium", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.GetTestRun(ctx, tenantID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Summary.Expected != 2 {
		t.Fatalf("late case leaked: %d", again.Summary.Expected)
	}

	if _, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &c1.ID, Status: "failed", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); err != nil {
		t.Fatal(err)
	}
	second, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &c1.ID, Status: "passed", Reporter: "agent", Actor: actor, ActorType: actorType,
	}})
	if err != nil {
		t.Fatal(err)
	}
	hist, _, err := store.ListTestResults(ctx, tenantID, run.ID, postgres.ListTestResultsParams{IncludeSuperseded: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("history: %d", len(hist))
	}
	cur, _, err := store.ListTestResults(ctx, tenantID, run.ID, postgres.ListTestResultsParams{})
	if err != nil || len(cur) != 1 || cur[0].Status != "passed" || cur[0].ID != second[0].ID {
		t.Fatalf("current: %#v err=%v", cur, err)
	}

	if _, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &c2.ID, Status: "weird", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); !errors.Is(err, postgres.ErrInvalidResultStatus) {
		t.Fatalf("invalid status: %v", err)
	}

	outside := uuid.New()
	if _, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &outside, Status: "passed", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); !errors.Is(err, postgres.ErrOutsideSnapshot) {
		t.Fatalf("outside: %v", err)
	}

	finished, err := store.FinishTestRun(ctx, tenantID, run.ID, actor, actorType)
	if err != nil || finished.Status != "finished" || finished.FinishedAt == nil {
		t.Fatalf("finish: %#v err=%v", finished, err)
	}

	// Atomic batch failure leaves no rows for a fresh run.
	batchRun, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "cases", CaseIDs: []uuid.UUID{c1.ID, c2.ID}, Name: "batch", Source: "ci",
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitTestResults(ctx, tenantID, batchRun.ID, []postgres.SubmitTestResultInput{
		{CaseID: &c1.ID, Status: "passed", Reporter: "ci", Actor: actor, ActorType: "ci"},
		{CaseID: &c2.ID, Status: "nope", Reporter: "ci", Actor: actor, ActorType: "ci"},
	}); !errors.Is(err, postgres.ErrInvalidResultStatus) {
		t.Fatalf("batch invalid: %v", err)
	}
	empty, _, err := store.ListTestResults(ctx, tenantID, batchRun.ID, postgres.ListTestResultsParams{})
	if err != nil || len(empty) != 0 {
		t.Fatalf("batch atomicity: %#v err=%v", empty, err)
	}

	dupRun, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "cases", CaseIDs: []uuid.UUID{c1.ID}, Name: "dup-batch", Source: "manual",
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := store.SubmitTestResults(ctx, tenantID, dupRun.ID, []postgres.SubmitTestResultInput{
		{CaseID: &c1.ID, Status: "failed", Reporter: "agent", Actor: actor, ActorType: actorType},
		{CaseID: &c1.ID, Status: "passed", Reporter: "agent", Actor: actor, ActorType: actorType},
	})
	if err != nil || len(dup) != 2 {
		t.Fatalf("dup batch: %#v err=%v", dup, err)
	}
	if dup[0].IsCurrent || dup[0].SupersededBy == nil || *dup[0].SupersededBy != dup[1].ID || !dup[1].IsCurrent {
		t.Fatalf("dup batch flags: %#v", dup)
	}

	branch := "main"
	errRun, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "cases", CaseIDs: []uuid.UUID{c1.ID}, Name: "err-run", Source: "manual", Branch: &branch,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitTestResults(ctx, tenantID, errRun.ID, []postgres.SubmitTestResultInput{{
		CaseID: &c1.ID, Status: "error", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); err != nil {
		t.Fatal(err)
	}

	if err := store.DeleteProject(ctx, tenantID, proj.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetTestRun(ctx, tenantID, run.ID); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("deleted project get: %v", err)
	}
	if _, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &c1.ID, Status: "passed", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatalf("deleted project submit: %v", err)
	}
}
