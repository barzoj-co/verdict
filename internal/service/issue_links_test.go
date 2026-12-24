package service_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/issueprovider"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type fakeIssueStore struct {
	tc          *postgres.TestCase
	createIn    postgres.CreateIssueLinkInput
	createRes   *postgres.CreateIssueLinkResult
	providers   []string
	coverage    *postgres.IssueCoverage
	list        []postgres.IssueLink
	err         error
	createCalls int
}

func (f *fakeIssueStore) ListIssueLinks(ctx context.Context, tenantID uuid.UUID, caseRef string, linkType string) ([]postgres.IssueLink, error) {
	return f.list, f.err
}
func (f *fakeIssueStore) CreateIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, in postgres.CreateIssueLinkInput, actor, actorType string) (*postgres.CreateIssueLinkResult, error) {
	f.createCalls++
	f.createIn = in
	if f.err != nil {
		return nil, f.err
	}
	return f.createRes, nil
}
func (f *fakeIssueStore) DeleteIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, linkID uuid.UUID, actor, actorType string) error {
	return f.err
}
func (f *fakeIssueStore) DistinctProvidersForIssue(ctx context.Context, tenantID uuid.UUID, issueKey string, linkType string, acID *string, restrict bool, allowedIDs []uuid.UUID) ([]string, error) {
	return f.providers, f.err
}
func (f *fakeIssueStore) GetIssueCoverage(ctx context.Context, tenantID uuid.UUID, p postgres.IssueCoverageParams) (*postgres.IssueCoverage, error) {
	return f.coverage, f.err
}
func (f *fakeIssueStore) GetTestCaseByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error) {
	if f.tc == nil {
		return nil, postgres.ErrNotFound
	}
	return f.tc, nil
}

func TestCreateIssueLinkValidationAndVerification(t *testing.T) {
	tc := &postgres.TestCase{ID: uuid.New(), ProjectID: uuid.New(), Code: "TC-ANDR-1"}
	reg := issueprovider.NewRegistry()
	reg.Register(issueprovider.NewAdapter("jira", regexp.MustCompile(`^[A-Z][A-Z0-9]+-[0-9]+$`), func(_ context.Context, key string) (issueprovider.VerificationResult, error) {
		if key == "MISS-1" {
			return issueprovider.VerificationResult{Status: issueprovider.StatusNotFound}, nil
		}
		if key == "BOOM-1" {
			return issueprovider.VerificationResult{}, errors.New("down")
		}
		return issueprovider.VerificationResult{Status: issueprovider.StatusVerified}, nil
	}))
	store := &fakeIssueStore{
		tc: tc,
		createRes: &postgres.CreateIssueLinkResult{
			Created: true,
			Link: postgres.IssueLink{
				ID: uuid.New(), TestCaseID: tc.ID, TestCaseCode: tc.Code,
				Provider: "jira", IssueKey: "OK-1", VerificationStatus: "verified",
				CreatedAt: time.Now().UTC(), CreatedBy: "rw",
			},
		},
	}
	svc := &service.IssueLinkService{Store: store, Registry: reg}
	p := &auth.Principal{
		TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}

	_, err := svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "bad", LinkType: "requirement",
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("bad key: %v", err)
	}

	empty := ""
	store.createRes.Link.IssueKey = "OK-1"
	res, err := svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "OK-1", LinkType: "requirement", ACID: &empty, URL: strPtr("https://example.test/x"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || store.createIn.ACID != nil {
		t.Fatalf("empty ac_id should be nil: %+v in=%+v", res, store.createIn)
	}
	if store.createIn.VerificationStatus != "verified" {
		t.Fatalf("status=%s", store.createIn.VerificationStatus)
	}

	store.createRes.Link.IssueKey = "MISS-1"
	_, err = svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "MISS-1", LinkType: "requirement",
	})
	if err != nil {
		t.Fatalf("not_found must not fail: %v", err)
	}
	if store.createIn.VerificationStatus != "not_found" {
		t.Fatalf("got %s", store.createIn.VerificationStatus)
	}

	_, err = svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "jira", IssueKey: "BOOM-1", LinkType: "requirement",
	})
	if err != nil {
		t.Fatalf("outage must not fail: %v", err)
	}
	if store.createIn.VerificationStatus != "unverified" {
		t.Fatalf("got %s", store.createIn.VerificationStatus)
	}
}

func TestGetIssueCoverageAmbiguousAndScopes(t *testing.T) {
	store := &fakeIssueStore{
		providers: []string{"asana", "custom"},
	}
	svc := &service.IssueLinkService{Store: store}
	p := &auth.Principal{
		TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI,
		Scopes: []auth.Scope{auth.ScopeCIIngest},
	}
	_, err := svc.GetIssueCoverage(context.Background(), p, "SHARED-1", nil, nil, nil, nil, nil)
	var amb *service.AmbiguousProvidersError
	if !errors.As(err, &amb) || len(amb.Candidates) != 2 {
		t.Fatalf("expected ambiguous: %v", err)
	}

	roDeny := &auth.Principal{TenantID: p.TenantID, Scopes: nil, Name: "x", ActorType: auth.ActorAgent}
	_, err = svc.GetIssueCoverage(context.Background(), roDeny, "X", nil, nil, nil, nil, nil)
	if !errors.Is(err, service.ErrForbidden) && !errors.Is(err, service.ErrUnauthorized) {
		// empty scopes -> forbidden
		if !errors.Is(err, service.ErrForbidden) {
			t.Fatalf("got %v", err)
		}
	}
}

func TestIssueLinkListDeleteAndCoveragePaths(t *testing.T) {
	projectID := uuid.New()
	tc := &postgres.TestCase{ID: uuid.New(), ProjectID: projectID, Code: "TC-ANDR-1"}
	store := &fakeIssueStore{
		tc:   tc,
		list: []postgres.IssueLink{{ID: uuid.New(), Provider: "jira", IssueKey: "BCKND-1"}},
		coverage: &postgres.IssueCoverage{
			Provider: "jira", IssueKey: "BCKND-1",
			Cases: []postgres.IssueCoverageCase{{LatestStatus: "passed"}},
		},
	}
	svc := &service.IssueLinkService{Store: store}
	rw := &auth.Principal{TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRW}}
	ro := &auth.Principal{TenantID: rw.TenantID, Name: "ro", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRO}}

	items, err := svc.ListIssueLinks(context.Background(), ro, tc.Code, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %#v", err, items)
	}
	if err := svc.DeleteIssueLink(context.Background(), rw, tc.Code, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteIssueLink(context.Background(), ro, tc.Code, uuid.New()); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("ro delete: %v", err)
	}

	_, err = svc.CreateIssueLink(context.Background(), rw, tc.Code, service.CreateIssueLinkInput{
		Provider: "custom", IssueKey: "ANY-1", LinkType: "requirement", URL: strPtr("ftp://example.test/x"),
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("bad url: %v", err)
	}

	restricted := &auth.Principal{
		TenantID: rw.TenantID, Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO}, ProjectIDs: []uuid.UUID{uuid.New()},
	}
	if _, err := svc.ListIssueLinks(context.Background(), restricted, tc.Code, ""); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("restricted list: %v", err)
	}

	emptyAllow := &auth.Principal{
		TenantID: rw.TenantID, Name: "ci", ActorType: auth.ActorCI,
		Scopes: []auth.Scope{auth.ScopeCIIngest}, ProjectIDs: []uuid.UUID{},
	}
	out, err := svc.GetIssueCoverage(context.Background(), emptyAllow, "BCKND-1", nil, nil, nil, nil, nil)
	if err != nil || len(out.Cases) != 0 {
		t.Fatalf("empty allowlist: %v %#v", err, out)
	}

	store.providers = nil
	out, err = svc.GetIssueCoverage(context.Background(), ro, "NONE", nil, nil, nil, strPtr("main"), nil)
	if err != nil || len(out.Cases) != 0 || out.Branch != "main" {
		t.Fatalf("empty coverage: %v %#v", err, out)
	}

	store.providers = []string{"jira"}
	n := 2
	prov := "jira"
	ac := "AC2"
	out, err = svc.GetIssueCoverage(context.Background(), ro, "BCKND-1", &prov, nil, &ac, strPtr("feat"), &n)
	if err != nil || out.Provider != "jira" {
		t.Fatalf("explicit provider: %v %#v", err, out)
	}
	badN := 99
	_, err = svc.GetIssueCoverage(context.Background(), ro, "BCKND-1", &prov, nil, nil, nil, &badN)
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("last_n: %v", err)
	}
	badProv := "Bad"
	_, err = svc.GetIssueCoverage(context.Background(), ro, "BCKND-1", &badProv, nil, nil, nil, nil)
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("bad provider: %v", err)
	}
	_, err = svc.GetIssueCoverage(context.Background(), ro, "  ", nil, nil, nil, nil, nil)
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("empty key: %v", err)
	}
}

func TestAmbiguousProvidersError(t *testing.T) {
	err := &service.AmbiguousProvidersError{Candidates: []string{"asana", "custom"}}
	if err.Error() == "" {
		t.Fatal("empty error string")
	}
	if !errors.Is(err, service.ErrConflict) {
		t.Fatal("expected ErrConflict via Is")
	}
}

func TestCreateIssueLinkRequiresLinkType(t *testing.T) {
	tc := &postgres.TestCase{ID: uuid.New(), ProjectID: uuid.New(), Code: "TC-ANDR-1"}
	store := &fakeIssueStore{
		tc: tc,
		createRes: &postgres.CreateIssueLinkResult{
			Created: true,
			Link: postgres.IssueLink{
				ID: uuid.New(), TestCaseID: tc.ID, TestCaseCode: tc.Code,
				Provider: "custom", IssueKey: "X-1", LinkType: "bug",
				VerificationStatus: "unverified", CreatedAt: time.Now().UTC(), CreatedBy: "rw",
			},
		},
	}
	svc := &service.IssueLinkService{Store: store}
	p := &auth.Principal{
		TenantID: uuid.New(), Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}

	_, err := svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "custom", IssueKey: "X-1",
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("missing link_type: %v", err)
	}

	_, err = svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "custom", IssueKey: "X-1", LinkType: "story",
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid link_type: %v", err)
	}

	res, err := svc.CreateIssueLink(context.Background(), p, tc.Code, service.CreateIssueLinkInput{
		Provider: "custom", IssueKey: "X-1", LinkType: "bug",
	})
	if err != nil || !res.Created || store.createIn.LinkType != "bug" {
		t.Fatalf("bug create: %#v err=%v in=%+v", res, err, store.createIn)
	}

	items, err := svc.ListIssueLinks(context.Background(), p, tc.Code, "story")
	if !errors.Is(err, service.ErrInvalid) || items != nil {
		t.Fatalf("bad list filter: %v %#v", err, items)
	}

	lt := "bug"
	out, err := svc.GetIssueCoverage(context.Background(), p, "X-1", nil, &lt, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = out
}

func strPtr(s string) *string { return &s }
