package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestIngestReportMatchedUnmappedIdempotent(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "ing-"+uuid.NewString()[:8], "Ingest", auth.HashSecret(secret), "admin")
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
	suite, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "S", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	key := "a.b"
	_, err = store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &suite.ID, Title: "OK", Status: "active", Priority: "medium",
		AutomationKey: &key, CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "ci", Source: "ci",
	}, "ci", "ci")
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte(`junit-payload`)
	in := postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: payload, Reporter: "ci", Actor: "ci", ActorType: "ci",
		Entries: []postgres.IngestEntry{
			{AutomationKey: "a.b", RawName: "b", Status: "passed", OccurrenceCount: 1},
			{AutomationKey: "ghost.x", RawName: "x", Status: "failed", Duplicate: true, OccurrenceCount: 2},
		},
	}
	first, err := store.IngestReport(ctx, tenantID, in)
	if err != nil {
		t.Fatal(err)
	}
	if first.MatchedCount != 1 || first.UnmappedCount != 1 || first.CurrentMatched != 1 || first.CurrentUnmapped != 1 {
		t.Fatalf("first: %+v", first)
	}

	second, err := store.IngestReport(ctx, tenantID, in)
	if err != nil {
		t.Fatal(err)
	}
	if second.MatchedCount != 0 || second.UnmappedCount != 0 || second.UnchangedCount != 2 {
		t.Fatalf("second idempotent: %+v", second)
	}
	if second.CurrentMatched != 1 || second.CurrentUnmapped != 1 {
		t.Fatalf("current counts drifted: %+v", second)
	}

	listed, _, err := store.ListUnmappedResults(ctx, tenantID, run.ID, postgres.ListUnmappedResultsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].AutomationKey != "ghost.x" || !listed[0].Duplicate || listed[0].OccurrenceCount != 2 {
		t.Fatalf("list unmapped: %+v", listed)
	}

	run2, err := store.GetTestRun(ctx, tenantID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run2.Summary.UnmappedCount != 1 || run2.Summary.Passed != 1 {
		t.Fatalf("summary: %+v", run2.Summary)
	}

	emptyFinish, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte(`empty`), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Entries: nil, Finish: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if emptyFinish.Finished {
		t.Fatal("finish must not close a run when no entries were stored or retained")
	}
	still, err := store.GetTestRun(ctx, tenantID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Status != "running" {
		t.Fatalf("run closed without stored entries: %s", still.Status)
	}

	idemFinish := in
	idemFinish.Finish = true
	finished, err := store.IngestReport(ctx, tenantID, idemFinish)
	if err != nil {
		t.Fatal(err)
	}
	if !finished.Finished || finished.UnchangedCount != 2 {
		t.Fatalf("idempotent finish: %+v", finished)
	}
}

func TestCreateCIRunAndIngestRollsBackOnPersistFailure(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "ingr-"+uuid.NewString()[:8], "Ingest", auth.HashSecret(secret), "admin")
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

	_, _, err = store.CreateCIRunAndIngest(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "ci-atomic", Source: "ci",
	}, "ci", "ci", postgres.IngestReportInput{
		Format: "junit", Payload: []byte(`bad-status`), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Entries: []postgres.IngestEntry{
			{AutomationKey: "ghost.x", RawName: "x", Status: "not-a-status", OccurrenceCount: 1},
		},
	})
	if err == nil {
		t.Fatal("expected persist failure")
	}

	runs, _, err := store.ListTestRuns(ctx, tenantID, proj.ID, postgres.ListTestRunsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("failed project ingest left %d run(s)", len(runs))
	}
}
