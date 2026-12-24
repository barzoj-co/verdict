package postgres_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestIssueLinkStoreLifecycleAndCoverage(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "iss-"+uuid.NewString()[:8], "Issues", auth.HashSecret(secret), "admin")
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
	suite, err := store.CreateSuite(ctx, tenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, Name: "Core", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: &suite.ID, Title: "Login", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	ac := "AC2"
	url := "https://example.test/browse/BCKND-426"
	created, err := store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "BCKND-426", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac, URL: &url,
		VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || !created.Created {
		t.Fatalf("create: %#v err=%v", created, err)
	}

	dup, err := store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "BCKND-426", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac, VerificationStatus: "verified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || dup.Created || dup.Link.ID != created.Link.ID {
		t.Fatalf("idempotent: %#v err=%v", dup, err)
	}

	listed, err := store.ListIssueLinks(ctx, tenantID, tc.ID.String(), "")
	if err != nil || len(listed) != 1 {
		t.Fatalf("list: %#v err=%v", listed, err)
	}

	if err := store.DeleteIssueLink(ctx, tenantID, tc.Code, created.Link.ID, actor, actorType); err != nil {
		t.Fatal(err)
	}
	listed, err = store.ListIssueLinks(ctx, tenantID, tc.Code, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("list after unlink: %#v err=%v", listed, err)
	}
	active, total, err := store.CountIssueLinksIncludingDeleted(ctx, tenantID, tc.ID)
	if err != nil || active != 0 || total != 1 {
		t.Fatalf("counts active=%d total=%d err=%v", active, total, err)
	}

	relink, err := store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "BCKND-426", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac, VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil || !relink.Created || relink.Link.ID == created.Link.ID {
		t.Fatalf("relink: %#v err=%v", relink, err)
	}

	_, err = store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "github", IssueKey: "acme-co/core#42", LinkType: postgres.IssueLinkTypeRequirement, VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	providers, err := store.DistinctProvidersForIssue(ctx, tenantID, "BCKND-426", postgres.IssueLinkTypeRequirement, &ac, false, nil)
	if err != nil || len(providers) != 1 || providers[0] != "jira" {
		t.Fatalf("providers: %v err=%v", providers, err)
	}

	empty, err := store.GetIssueCoverage(ctx, tenantID, postgres.IssueCoverageParams{
		IssueKey: "NONE-1", Provider: "custom", LinkType: postgres.IssueLinkTypeRequirement,
	})
	if err != nil || len(empty.Cases) != 0 {
		t.Fatalf("empty coverage: %#v err=%v", empty, err)
	}

	cov, err := store.GetIssueCoverage(ctx, tenantID, postgres.IssueCoverageParams{
		IssueKey: "BCKND-426", Provider: "jira", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac, LastN: 2,
	})
	if err != nil || len(cov.Cases) != 1 || cov.Cases[0].LatestStatus != "not-run" {
		t.Fatalf("coverage not-run: %#v err=%v", cov, err)
	}

	ac3 := "AC3"
	if _, err := store.CreateIssueLink(ctx, tenantID, tc.Code, postgres.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "BCKND-426", LinkType: postgres.IssueLinkTypeRequirement, ACID: &ac3, VerificationStatus: "unverified", CreatedBy: actor,
	}, actor, actorType); err != nil {
		t.Fatal(err)
	}
	multi, err := store.GetIssueCoverage(ctx, tenantID, postgres.IssueCoverageParams{
		IssueKey: "BCKND-426", Provider: "jira", LinkType: postgres.IssueLinkTypeRequirement,
	})
	if err != nil || len(multi.Cases) != 1 || multi.Summary.TotalCases != 1 || multi.Cases[0].ACID != nil {
		t.Fatalf("multi-ac coverage: %#v err=%v", multi, err)
	}

	restricted, err := store.GetIssueCoverage(ctx, tenantID, postgres.IssueCoverageParams{
		IssueKey: "BCKND-426", Provider: "jira", LinkType: postgres.IssueLinkTypeRequirement, Restrict: true, AllowedIDs: []uuid.UUID{uuid.New()},
	})
	if err != nil || len(restricted.Cases) != 0 {
		t.Fatalf("restricted coverage: %#v err=%v", restricted, err)
	}

	branch := "main"
	run, err := store.CreateTestRun(ctx, tenantID, postgres.CreateTestRunInput{
		ProjectID: proj.ID, ScopeKind: "cases", CaseIDs: []uuid.UUID{tc.ID}, Name: "cov-error", Source: "manual", Branch: &branch,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitTestResults(ctx, tenantID, run.ID, []postgres.SubmitTestResultInput{{
		CaseID: &tc.ID, Status: "error", Reporter: "agent", Actor: actor, ActorType: actorType,
	}}); err != nil {
		t.Fatal(err)
	}
	errCov, err := store.GetIssueCoverage(ctx, tenantID, postgres.IssueCoverageParams{
		IssueKey: "BCKND-426", Provider: "jira", LinkType: postgres.IssueLinkTypeRequirement, Branch: branch,
	})
	if err != nil || len(errCov.Cases) != 1 || errCov.Cases[0].LatestStatus != "error" || errCov.Summary.Error != 1 || errCov.Summary.NotRun != 0 {
		t.Fatalf("coverage error: %#v err=%v", errCov, err)
	}

	if err := store.DeleteIssueLink(ctx, tenantID, tc.Code, uuid.New(), actor, actorType); err == nil {
		t.Fatal("expected not found for missing link")
	}
	if _, err := store.ListIssueLinks(ctx, tenantID, "TC-TMS-999", ""); err == nil {
		t.Fatal("expected not found for missing case")
	}
}

func TestIssueLinkConcurrentAttachDuringUnlink(t *testing.T) {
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
	ten, err := store.OperatorCreateTenant(ctx, "race-"+uuid.NewString()[:8], "Race", auth.HashSecret(secret), "admin")
	if err != nil {
		t.Fatal(err)
	}
	tenantID := ten.Tenant.ID
	actor, actorType := "admin", "human"

	proj, err := store.CreateProject(ctx, tenantID, postgres.CreateProjectInput{
		Key: "RACE", Name: "Race", Description: "d", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := store.CreateTestCase(ctx, tenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, Title: "Attach", Priority: "medium", Status: "active", CreatedBy: actor,
	}, actor, actorType)
	if err != nil {
		t.Fatal(err)
	}

	in := postgres.CreateIssueLinkInput{
		Provider: "custom", IssueKey: "RACE-1", LinkType: postgres.IssueLinkTypeRequirement,
		VerificationStatus: "unverified", CreatedBy: actor,
	}
	for i := 0; i < 40; i++ {
		created, err := store.CreateIssueLink(ctx, tenantID, tc.Code, in, actor, actorType)
		if err != nil {
			t.Fatalf("seed create: %v", err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 3)
		wg.Add(3)
		go func() {
			defer wg.Done()
			errs <- store.DeleteIssueLink(ctx, tenantID, tc.Code, created.Link.ID, actor, actorType)
		}()
		go func() {
			defer wg.Done()
			_, err := store.CreateIssueLink(ctx, tenantID, tc.Code, in, actor, actorType)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := store.CreateIssueLink(ctx, tenantID, tc.Code, in, actor, actorType)
			errs <- err
		}()
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil && err != postgres.ErrNotFound {
				t.Fatalf("iteration %d: %v", i, err)
			}
		}
		listed, err := store.ListIssueLinks(ctx, tenantID, tc.Code, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range listed {
			if err := store.DeleteIssueLink(ctx, tenantID, tc.Code, link.ID, actor, actorType); err != nil {
				t.Fatal(err)
			}
		}
	}
}
