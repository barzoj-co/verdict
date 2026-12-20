package postgres_test

import (
	"context"
	"errors"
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

func TestIngestFinishRequiresStoredEntries(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "ingf-"+uuid.NewString()[:8], "IngestFinish", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: "admin",
	}, "admin", "human")
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "empty-finish", Source: "ci",
	}, "ci", "ci")
	if err != nil {
		t.Fatal(err)
	}

	res, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte("empty"), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Finish: true, Entries: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finished {
		t.Fatal("finish with 0 valid entries must return finished=false")
	}
	got, err := store.GetTestRun(ctx, tenantID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "running" || got.FinishedAt != nil {
		t.Fatalf("run should stay running: %+v", got)
	}
}

func TestIngestFinishWithOnlyUnchanged(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "ingu-"+uuid.NewString()[:8], "IngestUnchangedFinish", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: "admin",
	}, "admin", "human")
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "project", Name: "unchanged-finish", Source: "ci",
	}, "ci", "ci")
	if err != nil {
		t.Fatal(err)
	}

	entries := []postgres.IngestEntry{
		{AutomationKey: "ghost.x", RawName: "x", Status: "passed", OccurrenceCount: 1},
	}
	first, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte("payload-1"), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Finish: false, Entries: entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Finished || first.UnmappedCount != 1 {
		t.Fatalf("first ingest: %+v", first)
	}

	second, err := store.IngestReport(ctx, tenantID, postgres.IngestReportInput{
		RunID: run.ID, Format: "junit", Payload: []byte("payload-2"), Reporter: "ci", Actor: "ci", ActorType: "ci",
		Finish: true, Entries: entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Finished {
		t.Fatalf("finish with only unchanged must mark finished: %+v", second)
	}
	if second.UnchangedCount == 0 || second.MatchedCount != 0 || second.UnmappedCount != 0 {
		t.Fatalf("expected unchanged-only second ingest: %+v", second)
	}
	got, err := store.GetTestRun(ctx, tenantID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "finished" || got.FinishedAt == nil {
		t.Fatalf("run should be finished: %+v", got)
	}
}

func TestCreateTestRunAndIngestReportAtomicRollback(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "inga-"+uuid.NewString()[:8], "IngestAtomic", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "TMS", Name: "TMS", CreatedBy: "admin",
	}, "admin", "human")
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = store.CreateTestRunAndIngestReport(ctx, tenantID,
		postgres.CreateTestRunInput{
			ProjectID: proj.ID, ScopeKind: "project", Name: "orphan-check", Source: "ci",
		},
		postgres.IngestReportInput{
			Format: "junit", Payload: []byte("bad"), Reporter: "ci", Actor: "ci", ActorType: "ci",
			Entries: []postgres.IngestEntry{
				{AutomationKey: "ghost", RawName: "ghost", Status: "not-a-status", OccurrenceCount: 1},
			},
		},
		"ci", "ci",
	)
	if !errors.Is(err, postgres.ErrInvalidResultStatus) {
		t.Fatalf("expected invalid status rollback: %v", err)
	}

	runs, _, err := store.ListTestRuns(ctx, tenantID, proj.ID, postgres.ListTestRunsParams{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.Name == "orphan-check" {
			t.Fatalf("orphaned empty run left behind: %+v", r)
		}
	}
}
