package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type catalogFakeStore struct {
	project             postgres.Project
	suite               postgres.TestSuite
	tc                  postgres.TestCase
	revs                []postgres.TestCaseRevision
	conflictCreate      bool
	conflictUpdate      bool
	deleteSuiteConflict bool
	invalidRef          bool
}

func (f *catalogFakeStore) CreateProject(_ context.Context, tenantID uuid.UUID, in postgres.CreateProjectInput, _, _ string) (*postgres.Project, error) {
	if f.conflictCreate {
		return nil, postgres.ErrConflict
	}
	f.project = postgres.Project{
		TenantID: tenantID, ID: uuid.New(), Key: in.Key, Name: in.Name, Description: in.Description,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	return &f.project, nil
}
func (f *catalogFakeStore) ListProjects(_ context.Context, _ uuid.UUID, _, restrict bool, allowed []uuid.UUID) ([]postgres.Project, error) {
	if f.project.ID == uuid.Nil {
		return nil, nil
	}
	if restrict {
		for _, id := range allowed {
			if id == f.project.ID {
				return []postgres.Project{f.project}, nil
			}
		}
		return nil, nil
	}
	return []postgres.Project{f.project}, nil
}
func (f *catalogFakeStore) GetProjectByKey(_ context.Context, _ uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error) {
	if f.project.Key != key || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *catalogFakeStore) GetProjectByID(_ context.Context, _ uuid.UUID, id uuid.UUID, includeDeleted bool) (*postgres.Project, error) {
	if f.project.ID != id || (!includeDeleted && f.project.DeletedAt != nil) {
		return nil, postgres.ErrNotFound
	}
	p := f.project
	return &p, nil
}
func (f *catalogFakeStore) UpdateProject(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateProjectInput, _, _ string) (*postgres.Project, error) {
	if f.project.ID != id || f.project.DeletedAt != nil {
		return nil, postgres.ErrNotFound
	}
	if in.Name != nil {
		f.project.Name = *in.Name
	}
	if in.Description != nil {
		f.project.Description = *in.Description
	}
	return &f.project, nil
}
func (f *catalogFakeStore) DeleteProject(_ context.Context, _ uuid.UUID, id uuid.UUID, actor, _ string) error {
	if f.project.ID != id || f.project.DeletedAt != nil {
		return postgres.ErrNotFound
	}
	now := time.Now().UTC()
	f.project.DeletedAt = &now
	f.project.DeletedBy = &actor
	return nil
}
func (f *catalogFakeStore) CreateSuite(_ context.Context, tenantID uuid.UUID, in postgres.CreateSuiteInput, _, _ string) (*postgres.TestSuite, error) {
	if f.invalidRef {
		return nil, postgres.ErrInvalidRef
	}
	f.suite = postgres.TestSuite{
		TenantID: tenantID, ID: uuid.New(), ProjectID: in.ProjectID, ProjectKey: f.project.Key,
		ParentID: in.ParentID, Code: "TS-" + f.project.Key + "-1", Name: in.Name, Description: in.Description,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	return &f.suite, nil
}
func (f *catalogFakeStore) ListSuites(context.Context, uuid.UUID, uuid.UUID, postgres.ListSuitesParams) ([]postgres.TestSuite, error) {
	return []postgres.TestSuite{f.suite}, nil
}
func (f *catalogFakeStore) GetSuiteByRef(_ context.Context, _ uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}
func (f *catalogFakeStore) GetSuiteSubtree(context.Context, uuid.UUID, uuid.UUID, bool) ([]postgres.TestSuite, []postgres.TestCase, error) {
	return []postgres.TestSuite{f.suite}, []postgres.TestCase{f.tc}, nil
}
func (f *catalogFakeStore) UpdateSuite(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateSuiteInput, _, _ string) (*postgres.TestSuite, error) {
	if f.suite.ID != id {
		return nil, postgres.ErrNotFound
	}
	if f.invalidRef {
		return nil, postgres.ErrInvalidRef
	}
	if in.Name != nil {
		f.suite.Name = *in.Name
	}
	if in.Description != nil {
		f.suite.Description = *in.Description
	}
	if in.ParentID != nil {
		f.suite.ParentID = *in.ParentID
	}
	return &f.suite, nil
}
func (f *catalogFakeStore) DeleteSuite(_ context.Context, _, id uuid.UUID, _, _ string) error {
	if f.suite.ID != id {
		return postgres.ErrNotFound
	}
	if f.deleteSuiteConflict {
		return postgres.ErrConflict
	}
	return nil
}
func (f *catalogFakeStore) ResolveSuiteRef(_ context.Context, _ uuid.UUID, projectID *uuid.UUID, ref string, _ bool) (*postgres.TestSuite, error) {
	if f.suite.Code != ref && f.suite.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if projectID != nil && f.suite.ProjectID != *projectID {
		return nil, postgres.ErrNotFound
	}
	s := f.suite
	return &s, nil
}
func (f *catalogFakeStore) CreateTestCase(_ context.Context, tenantID uuid.UUID, in postgres.CreateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	if f.conflictCreate {
		return nil, postgres.ErrConflict
	}
	if f.invalidRef {
		return nil, postgres.ErrInvalidRef
	}
	if in.AutomationKey != nil && f.tc.AutomationKey != nil && *in.AutomationKey == *f.tc.AutomationKey {
		return nil, postgres.ErrConflict
	}
	f.tc = postgres.TestCase{
		TenantID: tenantID, ID: uuid.New(), ProjectID: in.ProjectID, ProjectKey: f.project.Key,
		SuiteID: in.SuiteID, Code: "TC-" + f.project.Key + "-1", Title: in.Title, Description: in.Description,
		Preconditions: in.Preconditions, Steps: in.Steps, ExpectedResult: in.ExpectedResult,
		Priority: in.Priority, Status: in.Status, AutomationKey: in.AutomationKey, Tags: in.Tags, Version: 1,
		CreatedAt: time.Now().UTC(), CreatedBy: in.CreatedBy, UpdatedAt: time.Now().UTC(), UpdatedBy: in.CreatedBy,
	}
	if f.tc.Steps == nil {
		f.tc.Steps = []postgres.TestStep{}
	}
	if f.tc.Tags == nil {
		f.tc.Tags = []string{}
	}
	f.revs = []postgres.TestCaseRevision{{ID: uuid.New(), TestCaseID: f.tc.ID, Revision: 1, Snapshot: map[string]any{"title": f.tc.Title}, ChangedAt: time.Now().UTC(), ChangedBy: in.CreatedBy}}
	return &f.tc, nil
}
func (f *catalogFakeStore) ListProjectTags(context.Context, uuid.UUID, uuid.UUID, postgres.ListProjectTagsParams) ([]postgres.ProjectTag, error) {
	return []postgres.ProjectTag{}, nil
}

func (f *catalogFakeStore) ListTestCases(context.Context, uuid.UUID, uuid.UUID, postgres.ListTestCasesParams) ([]postgres.TestCase, string, error) {
	return []postgres.TestCase{f.tc}, "next", nil
}
func (f *catalogFakeStore) GetTestCaseByRef(_ context.Context, _ uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error) {
	if f.tc.Code != ref && f.tc.ID.String() != ref {
		return nil, postgres.ErrNotFound
	}
	if !includeDeleted && f.tc.DeletedAt != nil {
		return nil, postgres.ErrNotFound
	}
	c := f.tc
	return &c, nil
}
func (f *catalogFakeStore) ListTestCaseRevisions(context.Context, uuid.UUID, string) ([]postgres.TestCaseRevision, error) {
	return f.revs, nil
}
func (f *catalogFakeStore) UpdateTestCase(_ context.Context, _ uuid.UUID, id uuid.UUID, in postgres.UpdateTestCaseInput, _, _ string) (*postgres.TestCase, error) {
	if f.tc.ID != id {
		return nil, postgres.ErrNotFound
	}
	if f.conflictUpdate || f.tc.Version != in.ExpectedVersion {
		return nil, postgres.ErrVersionConflict
	}
	if f.invalidRef {
		return nil, postgres.ErrInvalidRef
	}
	if in.Title != nil {
		f.tc.Title = *in.Title
	}
	if in.AutomationKey != nil {
		f.tc.AutomationKey = *in.AutomationKey
	}
	if in.SuiteID != nil {
		f.tc.SuiteID = *in.SuiteID
	}
	if in.Tags != nil {
		f.tc.Tags = *in.Tags
	}
	if in.Steps != nil {
		f.tc.Steps = *in.Steps
	}
	if in.Status != nil {
		f.tc.Status = *in.Status
	}
	if in.Priority != nil {
		f.tc.Priority = *in.Priority
	}
	f.tc.Version++
	return &f.tc, nil
}
func (f *catalogFakeStore) DeleteTestCase(_ context.Context, _, id uuid.UUID, actor, _ string) error {
	if f.tc.ID != id {
		return postgres.ErrNotFound
	}
	now := time.Now().UTC()
	f.tc.DeletedAt = &now
	f.tc.DeletedBy = &actor
	return nil
}

func TestCatalogServiceFull(t *testing.T) {
	t.Parallel()
	store := &catalogFakeStore{}
	svc := &CatalogService{Store: store}
	admin := &auth.Principal{
		TenantID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}
	rw := &auth.Principal{
		TenantID: admin.TenantID, Name: "rw", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRW},
	}
	ro := &auth.Principal{
		TenantID: admin.TenantID, Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO},
	}
	ci := &auth.Principal{
		TenantID: admin.TenantID, Name: "ci", ActorType: auth.ActorCI,
		Scopes: []auth.Scope{auth.ScopeCIIngest},
	}
	ctx := context.Background()

	if _, err := svc.CreateProject(ctx, nil, "TMS", "n", nil); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("nil principal: %v", err)
	}
	if _, err := svc.CreateProject(ctx, ro, "TMS", "n", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ro create project: %v", err)
	}
	if _, err := svc.CreateProject(ctx, admin, "bad", "n", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad key: %v", err)
	}
	if _, err := svc.CreateProject(ctx, admin, "TMS", "  ", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	desc := "d"
	p, err := svc.CreateProject(ctx, admin, "TMS", "Test", &desc)
	if err != nil {
		t.Fatal(err)
	}
	store.conflictCreate = true
	if _, err := svc.CreateProject(ctx, admin, "ANDR", "x", nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	store.conflictCreate = false

	items, err := svc.ListProjects(ctx, rw, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %#v err=%v", items, err)
	}
	if _, err := svc.ListProjects(ctx, ro, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ro include_deleted: %v", err)
	}
	got, err := svc.GetProject(ctx, ro, "TMS", false)
	if err != nil || got.ID != p.ID {
		t.Fatalf("get: %#v err=%v", got, err)
	}
	restricted := &auth.Principal{
		TenantID: admin.TenantID, Name: "r", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin}, ProjectIDs: []uuid.UUID{uuid.New()},
	}
	if _, err := svc.CreateProject(ctx, restricted, "WEB", "Web", nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("project-scoped create project: %v", err)
	}
	if _, err := svc.GetProject(ctx, restricted, "TMS", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restricted: %v", err)
	}
	name := "TMS2"
	upd, err := svc.UpdateProject(ctx, admin, "TMS", &name, &desc)
	if err != nil || upd.Name != "TMS2" {
		t.Fatalf("update: %#v err=%v", upd, err)
	}
	empty := "  "
	if _, err := svc.UpdateProject(ctx, admin, "TMS", &empty, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty update name: %v", err)
	}

	if _, err := svc.CreateSuite(ctx, ci, "TMS", "Root", nil, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ci suite: %v", err)
	}
	if _, err := svc.CreateSuite(ctx, rw, "TMS", "  ", nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty suite name: %v", err)
	}
	suiteDesc := "sd"
	suite, err := svc.CreateSuite(ctx, rw, "TMS", "Root", &suiteDesc, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := suite.Code
	store.invalidRef = true
	if _, err := svc.CreateSuite(ctx, rw, "TMS", "Bad", nil, &parent); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid parent: %v", err)
	}
	store.invalidRef = false

	suites, err := svc.ListSuites(ctx, ro, "TMS", nil, false, false)
	if err != nil || len(suites) == 0 {
		t.Fatalf("list suites: %#v err=%v", suites, err)
	}
	emptyParent := ""
	_, err = svc.ListSuites(ctx, ro, "TMS", &emptyParent, false, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ListSuites(ctx, ro, "TMS", &parent, true, false)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := svc.GetSuite(ctx, ro, suite.Code, true, false)
	if err != nil || detail.Suite.ID != suite.ID {
		t.Fatalf("get suite: %#v err=%v", detail, err)
	}
	sName := "Root2"
	us, err := svc.UpdateSuite(ctx, rw, suite.Code, &sName, &suiteDesc, nil)
	if err != nil || us.Name != "Root2" {
		t.Fatalf("update suite: %#v err=%v", us, err)
	}
	clearParent := ""
	_, err = svc.UpdateSuite(ctx, rw, suite.Code, nil, nil, &clearParent)
	if err != nil {
		t.Fatal(err)
	}
	store.deleteSuiteConflict = true
	if err := svc.DeleteSuite(ctx, rw, suite.Code); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete conflict: %v", err)
	}
	store.deleteSuiteConflict = false

	if _, err := svc.CreateTestCase(ctx, ro, "TMS", CreateTestCaseInput{Title: "x"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ro case: %v", err)
	}
	if _, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "  "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty title: %v", err)
	}
	bad := "nope"
	if _, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "x", Status: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad status: %v", err)
	}
	if _, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "x", Priority: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad priority: %v", err)
	}
	pri, st := "high", "draft"
	auto := "k1"
	d, pre, er := "d", "p", "e"
	tc, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{
		Title: "Case", SuiteRef: &suite.Code, Description: &d, Preconditions: &pre, ExpectedResult: &er,
		Priority: &pri, Status: &st, AutomationKey: &auto, Tags: []string{" a ", "a", ""},
		Steps: []postgres.TestStep{{Action: "a", Expected: "b"}},
	})
	if err != nil || tc.Code == "" || len(tc.Tags) != 1 {
		t.Fatalf("create case: %#v err=%v", tc, err)
	}

	cases, next, err := svc.ListTestCases(ctx, ro, "TMS", postgres.ListTestCasesParams{Tags: []string{"a"}}, &suite.Code)
	if err != nil || len(cases) == 0 || next == "" {
		t.Fatalf("list cases: %#v next=%q err=%v", cases, next, err)
	}
	gotCase, err := svc.GetTestCase(ctx, ro, tc.Code, false)
	if err != nil || gotCase.ID != tc.ID {
		t.Fatalf("get case: %#v err=%v", gotCase, err)
	}
	revs, err := svc.ListTestCaseRevisions(ctx, ro, tc.Code)
	if err != nil || len(revs) == 0 {
		t.Fatalf("revs: %#v err=%v", revs, err)
	}

	ver := tc.Version
	newTitle := "Case2"
	clear := ""
	draft := "active"
	med := "medium"
	steps := []postgres.TestStep{{Action: "x", Expected: "y"}}
	tags := []string{"z"}
	updCase, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{
		Version: &ver, Title: &newTitle, AutomationKey: &clear, Status: &draft, Priority: &med,
		Steps: &steps, Tags: &tags, SuiteRef: &clear, Description: &d, Preconditions: &pre, ExpectedResult: &er,
	})
	if err != nil || updCase.Version != ver+1 || updCase.AutomationKey != nil {
		t.Fatalf("update case: %#v err=%v", updCase, err)
	}
	stale := 1
	if _, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{Version: &stale, Title: &newTitle}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale body: %v", err)
	}
	ifMatch := `"1"`
	if _, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{IfMatch: &ifMatch, Title: &newTitle}); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("stale if-match: %v", err)
	}
	store.conflictUpdate = true
	cur := updCase.Version
	curMatch := fmt.Sprintf(`"%d"`, cur)
	if _, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{IfMatch: &curMatch, Title: &newTitle}); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("if-match race: %v", err)
	}
	if _, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{Version: &cur, Title: &newTitle}); !errors.Is(err, ErrConflict) {
		t.Fatalf("version race: %v", err)
	}
	store.conflictUpdate = false
	if _, err := svc.UpdateTestCase(ctx, rw, tc.Code, UpdateTestCaseInput{Title: &newTitle}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing version: %v", err)
	}

	if err := svc.DeleteTestCase(ctx, rw, tc.Code); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteProject(ctx, admin, "TMS"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSuite(ctx, admin, suite.Code, false, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("suite after project delete: %v", err)
	}
	if _, err := svc.GetTestCase(ctx, admin, tc.Code, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("case after project delete: %v", err)
	}
	if _, err := svc.ListTestCaseRevisions(ctx, admin, tc.Code); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revisions after project delete: %v", err)
	}
	if _, err := svc.GetSuite(ctx, admin, suite.Code, false, true); err != nil {
		t.Fatalf("admin include_deleted suite: %v", err)
	}

	if tags, err := normalizeTags([]string{" a ", "", "b", "a", "A"}); err != nil || len(tags) != 2 || tags[0] != "a" || tags[1] != "b" {
		t.Fatalf("tags: %+v err=%v", tags, err)
	}
	if et := ETagForVersion(3); et != `"3"` {
		t.Fatalf("etag: %s", et)
	}
	if !ValidSuiteRef("TS-TMS-1") || !ValidSuiteRef(uuid.New().String()) || ValidSuiteRef("nope") {
		t.Fatal("ValidSuiteRef")
	}
	if !ValidCaseRef("TC-TMS-1") || !ValidCaseRef(uuid.New().String()) || ValidCaseRef("nope") {
		t.Fatal("ValidCaseRef")
	}
	v, fromHeader, err := resolveExpectedVersion(nil, strPtr(`"3"`))
	if err != nil || v != 3 || !fromHeader {
		t.Fatalf("if-match: %d %v %v", v, fromHeader, err)
	}
	bodyVer := 3
	if _, _, err := resolveExpectedVersion(&bodyVer, strPtr(`"4"`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("disagree: %v", err)
	}
}

func TestNormalizeAutomationKey(t *testing.T) {
	t.Parallel()
	if got := normalizeAutomationKey(nil); got != nil {
		t.Fatalf("nil in: %#v", got)
	}
	empty := ""
	if got := normalizeAutomationKey(&empty); got != nil {
		t.Fatalf("empty: %#v", got)
	}
	ws := "  \t "
	if got := normalizeAutomationKey(&ws); got != nil {
		t.Fatalf("whitespace: %#v", got)
	}
	padded := "  key.v1  "
	got := normalizeAutomationKey(&padded)
	if got == nil || *got != "key.v1" {
		t.Fatalf("trim: %#v", got)
	}
}

func TestCatalogAutomationKeyTrim(t *testing.T) {
	store := &catalogFakeStore{}
	svc := &CatalogService{Store: store}
	ctx := context.Background()
	admin := &auth.Principal{TenantID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAdmin}}
	rw := &auth.Principal{TenantID: admin.TenantID, Name: "rw", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRW}}
	if _, err := svc.CreateProject(ctx, admin, "TMS", "TMS", nil); err != nil {
		t.Fatal(err)
	}
	ws := "  \t  "
	created, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "ws", AutomationKey: &ws})
	if err != nil || created.AutomationKey != nil {
		t.Fatalf("create whitespace → NULL: %#v err=%v", created, err)
	}
	ver := created.Version
	padded := "  keep.me  "
	upd, err := svc.UpdateTestCase(ctx, rw, created.Code, UpdateTestCaseInput{Version: &ver, AutomationKey: &padded})
	if err != nil || upd.AutomationKey == nil || *upd.AutomationKey != "keep.me" {
		t.Fatalf("update trim: %#v err=%v", upd, err)
	}
	ver2 := upd.Version
	cleared, err := svc.UpdateTestCase(ctx, rw, created.Code, UpdateTestCaseInput{Version: &ver2, AutomationKey: &ws})
	if err != nil || cleared.AutomationKey != nil {
		t.Fatalf("update whitespace → NULL: %#v err=%v", cleared, err)
	}
}

func TestCatalogAutomationKeyPaddedConflictsWithExisting(t *testing.T) {
	t.Parallel()
	store := &catalogFakeStore{}
	svc := &CatalogService{Store: store}
	ctx := context.Background()
	admin := &auth.Principal{TenantID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAdmin}}
	rw := &auth.Principal{TenantID: admin.TenantID, Name: "rw", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRW}}
	if _, err := svc.CreateProject(ctx, admin, "TMS", "TMS", nil); err != nil {
		t.Fatal(err)
	}
	key := "key"
	if _, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "first", AutomationKey: &key}); err != nil {
		t.Fatal(err)
	}
	padded := " key "
	if _, err := svc.CreateTestCase(ctx, rw, "TMS", CreateTestCaseInput{Title: "second", AutomationKey: &padded}); !errors.Is(err, ErrConflict) {
		t.Fatalf("\" key \" after trim should conflict with \"key\": %v", err)
	}
}

func strPtr(s string) *string { return &s }
