package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

var (
	projectKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	suiteCodePattern  = regexp.MustCompile(`^TS-[A-Z][A-Z0-9]{1,9}-[1-9][0-9]*$`)
	caseCodePattern   = regexp.MustCompile(`^TC-[A-Z][A-Z0-9]{1,9}-[1-9][0-9]*$`)
)

var validPriorities = map[string]struct{}{
	"low": {}, "medium": {}, "high": {}, "critical": {},
}
var validStatuses = map[string]struct{}{
	"active": {}, "draft": {}, "deprecated": {},
}

// CatalogStore is the persistence surface used by CatalogService.
type CatalogStore interface {
	CreateProject(ctx context.Context, tenantID uuid.UUID, in postgres.CreateProjectInput, actor, actorType string) (*postgres.Project, error)
	ListProjects(ctx context.Context, tenantID uuid.UUID, includeDeleted, restrict bool, allowedIDs []uuid.UUID) ([]postgres.Project, error)
	GetProjectByKey(ctx context.Context, tenantID uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error)
	GetProjectByID(ctx context.Context, tenantID, projectID uuid.UUID, includeDeleted bool) (*postgres.Project, error)
	UpdateProject(ctx context.Context, tenantID, projectID uuid.UUID, in postgres.UpdateProjectInput, actor, actorType string) (*postgres.Project, error)
	DeleteProject(ctx context.Context, tenantID, projectID uuid.UUID, actor, actorType string) error

	CreateSuite(ctx context.Context, tenantID uuid.UUID, in postgres.CreateSuiteInput, actor, actorType string) (*postgres.TestSuite, error)
	ListSuites(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListSuitesParams) ([]postgres.TestSuite, error)
	GetSuiteByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*postgres.TestSuite, error)
	GetSuiteSubtree(ctx context.Context, tenantID, suiteID uuid.UUID, includeDeleted bool) ([]postgres.TestSuite, []postgres.TestCase, error)
	UpdateSuite(ctx context.Context, tenantID uuid.UUID, suiteID uuid.UUID, in postgres.UpdateSuiteInput, actor, actorType string) (*postgres.TestSuite, error)
	DeleteSuite(ctx context.Context, tenantID, suiteID uuid.UUID, actor, actorType string) error
	ResolveSuiteRef(ctx context.Context, tenantID uuid.UUID, projectID *uuid.UUID, ref string, includeDeleted bool) (*postgres.TestSuite, error)

	CreateTestCase(ctx context.Context, tenantID uuid.UUID, in postgres.CreateTestCaseInput, actor, actorType string) (*postgres.TestCase, error)
	ListTestCases(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListTestCasesParams) ([]postgres.TestCase, string, error)
	ListProjectTags(ctx context.Context, tenantID, projectID uuid.UUID, p postgres.ListProjectTagsParams) ([]postgres.ProjectTag, error)
	GetTestCaseByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error)
	ListTestCaseRevisions(ctx context.Context, tenantID uuid.UUID, caseRef string) ([]postgres.TestCaseRevision, error)
	UpdateTestCase(ctx context.Context, tenantID uuid.UUID, caseID uuid.UUID, in postgres.UpdateTestCaseInput, actor, actorType string) (*postgres.TestCase, error)
	DeleteTestCase(ctx context.Context, tenantID, caseID uuid.UUID, actor, actorType string) error
}

// CatalogService implements projects, suites, and test cases.
type CatalogService struct {
	Store CatalogStore
}

func requireCatalogRead(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !auth.CanReadCatalog(p.Scopes) {
		return ErrForbidden
	}
	return nil
}

func requireCatalogWrite(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !auth.CanWriteCatalog(p.Scopes) {
		return ErrForbidden
	}
	return nil
}

func requireAdmin(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !p.CanAdminTenant() {
		return ErrForbidden
	}
	return nil
}

func mapStoreErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, postgres.ErrConflict), errors.Is(err, postgres.ErrVersionConflict):
		return ErrConflict
	case errors.Is(err, postgres.ErrInvalidCursor):
		return fmt.Errorf("%w: invalid or unknown pagination cursor", ErrInvalid)
	case errors.Is(err, postgres.ErrInvalidRef):
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	default:
		return err
	}
}

// CreateProject creates a project (admin).
func (s *CatalogService) CreateProject(ctx context.Context, p *auth.Principal, key, name string, description *string) (*postgres.Project, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	if p.ProjectIDs != nil {
		return nil, ErrForbidden
	}
	key = strings.TrimSpace(key)
	name = strings.TrimSpace(name)
	if !projectKeyPattern.MatchString(key) {
		return nil, fmt.Errorf("%w: key must match %s", ErrInvalid, projectKeyPattern.String())
	}
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	desc := ""
	if description != nil {
		desc = *description
	}
	out, err := s.Store.CreateProject(ctx, p.TenantID, postgres.CreateProjectInput{
		Key: key, Name: name, Description: desc, CreatedBy: p.Name,
	}, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// ListProjects lists projects visible to the caller.
func (s *CatalogService) ListProjects(ctx context.Context, p *auth.Principal, includeDeleted bool) ([]postgres.Project, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if includeDeleted && !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	restrict := p.ProjectIDs != nil
	return s.Store.ListProjects(ctx, p.TenantID, includeDeleted, restrict, p.ProjectIDs)
}

// GetProject returns a project by key (404 if outside project_ids).
func (s *CatalogService) GetProject(ctx context.Context, p *auth.Principal, key string, includeDeleted bool) (*postgres.Project, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if includeDeleted && !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	key = strings.TrimSpace(key)
	if !projectKeyPattern.MatchString(key) {
		return nil, ErrNotFound
	}
	out, err := s.Store.GetProjectByKey(ctx, p.TenantID, key, includeDeleted)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(out.ID) {
		return nil, ErrNotFound
	}
	return out, nil
}

// UpdateProject patches a project (admin).
func (s *CatalogService) UpdateProject(ctx context.Context, p *auth.Principal, key string, name, description *string) (*postgres.Project, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if !projectKeyPattern.MatchString(key) {
		return nil, ErrNotFound
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, key, false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return nil, fmt.Errorf("%w: name is required", ErrInvalid)
		}
		name = &n
	}
	out, err := s.Store.UpdateProject(ctx, p.TenantID, proj.ID, postgres.UpdateProjectInput{
		Name: name, Description: description, UpdatedBy: p.Name,
	}, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// DeleteProject soft-deletes a project (admin).
func (s *CatalogService) DeleteProject(ctx context.Context, p *auth.Principal, key string) error {
	if err := requireAdmin(p); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !projectKeyPattern.MatchString(key) {
		return ErrNotFound
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, key, false)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return ErrNotFound
	}
	return mapStoreErr(s.Store.DeleteProject(ctx, p.TenantID, proj.ID, p.Name, string(p.ActorType)))
}

// CreateSuite creates a nestable suite.
func (s *CatalogService) CreateSuite(ctx context.Context, p *auth.Principal, projectKey, name string, description, parentRef *string) (*postgres.TestSuite, error) {
	if err := requireCatalogWrite(p); err != nil {
		return nil, err
	}
	proj, err := s.requireProject(ctx, p, projectKey, false)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	desc := ""
	if description != nil {
		desc = *description
	}
	var parentID *uuid.UUID
	if parentRef != nil && strings.TrimSpace(*parentRef) != "" {
		parent, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &proj.ID, strings.TrimSpace(*parentRef), false)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		parentID = &parent.ID
	}
	out, err := s.Store.CreateSuite(ctx, p.TenantID, postgres.CreateSuiteInput{
		ProjectID: proj.ID, ParentID: parentID, Name: name, Description: desc, CreatedBy: p.Name,
	}, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// ListSuites lists suites in a project.
func (s *CatalogService) ListSuites(ctx context.Context, p *auth.Principal, projectKey string, parentRef *string, includeDescendants, includeDeleted bool) ([]postgres.TestSuite, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if includeDeleted && !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	proj, err := s.requireProject(ctx, p, projectKey, includeDeleted)
	if err != nil {
		return nil, err
	}
	params := postgres.ListSuitesParams{
		IncludeDescendants: includeDescendants,
		IncludeDeleted:     includeDeleted,
	}
	if parentRef != nil {
		params.FilterParent = true
		ref := strings.TrimSpace(*parentRef)
		if ref != "" {
			parent, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &proj.ID, ref, includeDeleted)
			if err != nil {
				return nil, mapStoreErr(err)
			}
			params.ParentID = &parent.ID
		}
	}
	return s.Store.ListSuites(ctx, p.TenantID, proj.ID, params)
}

// SuiteDetail is get-suite payload with optional subtree.
type SuiteDetail struct {
	Suite       postgres.TestSuite
	Descendants []postgres.TestSuite
	Cases       []postgres.TestCase
}

// GetSuite returns a suite by UUID or code.
func (s *CatalogService) GetSuite(ctx context.Context, p *auth.Principal, suiteRef string, includeDescendants, includeDeleted bool) (*SuiteDetail, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if includeDeleted && !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	suite, err := s.Store.GetSuiteByRef(ctx, p.TenantID, strings.TrimSpace(suiteRef), includeDeleted)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(suite.ProjectID) {
		return nil, ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, suite.ProjectID, includeDeleted); err != nil {
		return nil, err
	}
	detail := &SuiteDetail{Suite: *suite}
	if includeDescendants {
		desc, cases, err := s.Store.GetSuiteSubtree(ctx, p.TenantID, suite.ID, includeDeleted)
		if err != nil {
			return nil, err
		}
		detail.Descendants = desc
		detail.Cases = cases
	}
	return detail, nil
}

// UpdateSuite patches a suite.
func (s *CatalogService) UpdateSuite(ctx context.Context, p *auth.Principal, suiteRef string, name, description, parentRef *string) (*postgres.TestSuite, error) {
	if err := requireCatalogWrite(p); err != nil {
		return nil, err
	}
	suite, err := s.Store.GetSuiteByRef(ctx, p.TenantID, strings.TrimSpace(suiteRef), false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(suite.ProjectID) {
		return nil, ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, suite.ProjectID, false); err != nil {
		return nil, err
	}
	in := postgres.UpdateSuiteInput{UpdatedBy: p.Name}
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return nil, fmt.Errorf("%w: name is required", ErrInvalid)
		}
		in.Name = &n
	}
	if description != nil {
		in.Description = description
	}
	if parentRef != nil {
		ref := strings.TrimSpace(*parentRef)
		var parentPtr *uuid.UUID
		if ref != "" {
			parent, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &suite.ProjectID, ref, false)
			if err != nil {
				return nil, mapStoreErr(err)
			}
			parentPtr = &parent.ID
		}
		in.ParentID = &parentPtr
	}
	out, err := s.Store.UpdateSuite(ctx, p.TenantID, suite.ID, in, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// DeleteSuite soft-deletes an empty suite.
func (s *CatalogService) DeleteSuite(ctx context.Context, p *auth.Principal, suiteRef string) error {
	if err := requireCatalogWrite(p); err != nil {
		return err
	}
	suite, err := s.Store.GetSuiteByRef(ctx, p.TenantID, strings.TrimSpace(suiteRef), false)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(suite.ProjectID) {
		return ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, suite.ProjectID, false); err != nil {
		return err
	}
	return mapStoreErr(s.Store.DeleteSuite(ctx, p.TenantID, suite.ID, p.Name, string(p.ActorType)))
}

// CreateTestCaseInput is the service create payload.
type CreateTestCaseInput struct {
	Title          string
	SuiteRef       *string
	Description    *string
	Preconditions  *string
	Steps          []TestStep
	ExpectedResult *string
	Priority       *string
	Status         *string
	AutomationKey  *string
	Tags           []string
}

// CreateTestCase creates a case with TC code and revision 1.
func (s *CatalogService) CreateTestCase(ctx context.Context, p *auth.Principal, projectKey string, in CreateTestCaseInput) (*postgres.TestCase, error) {
	if err := requireCatalogWrite(p); err != nil {
		return nil, err
	}
	proj, err := s.requireProject(ctx, p, projectKey, false)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	priority := "medium"
	if in.Priority != nil {
		priority = strings.TrimSpace(*in.Priority)
		if _, ok := validPriorities[priority]; !ok {
			return nil, fmt.Errorf("%w: invalid priority", ErrInvalid)
		}
	}
	status := "active"
	if in.Status != nil {
		status = strings.TrimSpace(*in.Status)
		if _, ok := validStatuses[status]; !ok {
			return nil, fmt.Errorf("%w: invalid status", ErrInvalid)
		}
	}
	var suiteID *uuid.UUID
	if in.SuiteRef != nil && strings.TrimSpace(*in.SuiteRef) != "" {
		suite, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &proj.ID, strings.TrimSpace(*in.SuiteRef), false)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		suiteID = &suite.ID
	}
	desc, pre, expected := "", "", ""
	if in.Description != nil {
		desc = *in.Description
	}
	if in.Preconditions != nil {
		pre = *in.Preconditions
	}
	if in.ExpectedResult != nil {
		expected = *in.ExpectedResult
	}
	autoKey := normalizeAutomationKey(in.AutomationKey)
	tags, err := normalizeTags(in.Tags)
	if err != nil {
		return nil, err
	}
	steps := in.Steps
	if steps == nil {
		steps = []TestStep{}
	}
	out, err := s.Store.CreateTestCase(ctx, p.TenantID, postgres.CreateTestCaseInput{
		ProjectID: proj.ID, SuiteID: suiteID, Title: title, Description: desc, Preconditions: pre,
		Steps: steps, ExpectedResult: expected, Priority: priority, Status: status,
		AutomationKey: autoKey, Tags: tags, CreatedBy: p.Name,
	}, p.Name, string(p.ActorType))
	return out, mapStoreErr(err)
}

// ListTestCases lists cases with filters.
func (s *CatalogService) ListTestCases(ctx context.Context, p *auth.Principal, projectKey string, params ListTestCasesParams, suiteRef *string) ([]TestCase, string, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, "", err
	}
	if params.IncludeDeleted && !p.CanAdminTenant() {
		return nil, "", ErrForbidden
	}
	proj, err := s.requireProject(ctx, p, projectKey, false)
	if err != nil {
		return nil, "", err
	}
	if suiteRef != nil && strings.TrimSpace(*suiteRef) != "" {
		suite, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &proj.ID, strings.TrimSpace(*suiteRef), params.IncludeDeleted)
		if err != nil {
			return nil, "", mapStoreErr(err)
		}
		params.SuiteID = &suite.ID
	}
	tags, err := normalizeFilterTags(params.Tags)
	if err != nil {
		return nil, "", err
	}
	params.Tags = tags
	if params.Status != "" {
		if _, ok := validStatuses[params.Status]; !ok {
			return nil, "", fmt.Errorf("%w: invalid status", ErrInvalid)
		}
	}
	items, next, err := s.Store.ListTestCases(ctx, p.TenantID, proj.ID, params)
	return items, next, mapStoreErr(err)
}

// ListProjectTagsInput is the decoded project tag catalog request.
type ListProjectTagsInput struct {
	Q     string
	Limit int
}

// ListProjectTags returns distinct tags with usage counts for a project.
func (s *CatalogService) ListProjectTags(ctx context.Context, p *auth.Principal, projectKey string, in ListProjectTagsInput) ([]ProjectTag, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	proj, err := s.requireProject(ctx, p, projectKey, false)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Q))
	items, err := s.Store.ListProjectTags(ctx, p.TenantID, proj.ID, postgres.ListProjectTagsParams{
		Q:     q,
		Limit: in.Limit,
	})
	return items, mapStoreErr(err)
}

// GetTestCase returns a case by UUID or code.
func (s *CatalogService) GetTestCase(ctx context.Context, p *auth.Principal, caseRef string, includeDeleted bool) (*postgres.TestCase, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if includeDeleted && !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	out, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, strings.TrimSpace(caseRef), includeDeleted)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(out.ProjectID) {
		return nil, ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, out.ProjectID, includeDeleted); err != nil {
		return nil, err
	}
	return out, nil
}

// ListTestCaseRevisions lists append-only revisions.
func (s *CatalogService) ListTestCaseRevisions(ctx context.Context, p *auth.Principal, caseRef string) ([]postgres.TestCaseRevision, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	tc, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, strings.TrimSpace(caseRef), true)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(tc.ProjectID) {
		return nil, ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, tc.ProjectID, false); err != nil {
		return nil, err
	}
	// Revision history remains readable after the case itself is soft-deleted.
	return s.Store.ListTestCaseRevisions(ctx, p.TenantID, strings.TrimSpace(caseRef))
}

// UpdateTestCaseInput is the service patch payload.
type UpdateTestCaseInput struct {
	Version        *int
	IfMatch        *string
	Title          *string
	SuiteRef       *string
	Description    *string
	Preconditions  *string
	Steps          *[]TestStep
	ExpectedResult *string
	Priority       *string
	Status         *string
	AutomationKey  *string
	Tags           *[]string
}

// UpdateTestCase applies optimistic-concurrency update.
func (s *CatalogService) UpdateTestCase(ctx context.Context, p *auth.Principal, caseRef string, in UpdateTestCaseInput) (*postgres.TestCase, error) {
	if err := requireCatalogWrite(p); err != nil {
		return nil, err
	}
	tc, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, strings.TrimSpace(caseRef), false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(tc.ProjectID) {
		return nil, ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, tc.ProjectID, false); err != nil {
		return nil, err
	}
	expected, fromHeader, err := resolveExpectedVersion(in.Version, in.IfMatch)
	if err != nil {
		return nil, err
	}
	if expected != tc.Version {
		if fromHeader {
			return nil, ErrPrecondition
		}
		return nil, ErrConflict
	}
	storeIn := postgres.UpdateTestCaseInput{
		ExpectedVersion: expected,
		UpdatedBy:       p.Name,
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return nil, fmt.Errorf("%w: title is required", ErrInvalid)
		}
		storeIn.Title = &t
	}
	if in.Description != nil {
		storeIn.Description = in.Description
	}
	if in.Preconditions != nil {
		storeIn.Preconditions = in.Preconditions
	}
	if in.ExpectedResult != nil {
		storeIn.ExpectedResult = in.ExpectedResult
	}
	if in.Steps != nil {
		storeIn.Steps = in.Steps
	}
	if in.Priority != nil {
		pr := strings.TrimSpace(*in.Priority)
		if _, ok := validPriorities[pr]; !ok {
			return nil, fmt.Errorf("%w: invalid priority", ErrInvalid)
		}
		storeIn.Priority = &pr
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if _, ok := validStatuses[st]; !ok {
			return nil, fmt.Errorf("%w: invalid status", ErrInvalid)
		}
		storeIn.Status = &st
	}
	if in.Tags != nil {
		tags, err := normalizeTags(*in.Tags)
		if err != nil {
			return nil, err
		}
		storeIn.Tags = &tags
	}
	if in.AutomationKey != nil {
		trimmed := normalizeAutomationKey(in.AutomationKey)
		storeIn.AutomationKey = &trimmed
	}
	if in.SuiteRef != nil {
		ref := strings.TrimSpace(*in.SuiteRef)
		var suitePtr *uuid.UUID
		if ref != "" {
			suite, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, &tc.ProjectID, ref, false)
			if err != nil {
				return nil, mapStoreErr(err)
			}
			suitePtr = &suite.ID
		}
		storeIn.SuiteID = &suitePtr
	}
	out, err := s.Store.UpdateTestCase(ctx, p.TenantID, tc.ID, storeIn, p.Name, string(p.ActorType))
	if errors.Is(err, postgres.ErrVersionConflict) {
		if fromHeader {
			return nil, ErrPrecondition
		}
		return nil, ErrConflict
	}
	return out, mapStoreErr(err)
}

// DeleteTestCase soft-deletes a case.
func (s *CatalogService) DeleteTestCase(ctx context.Context, p *auth.Principal, caseRef string) error {
	if err := requireCatalogWrite(p); err != nil {
		return err
	}
	tc, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, strings.TrimSpace(caseRef), false)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(tc.ProjectID) {
		return ErrNotFound
	}
	if err := s.requireLiveProject(ctx, p, tc.ProjectID, false); err != nil {
		return err
	}
	return mapStoreErr(s.Store.DeleteTestCase(ctx, p.TenantID, tc.ID, p.Name, string(p.ActorType)))
}

func (s *CatalogService) requireProject(ctx context.Context, p *auth.Principal, key string, includeDeleted bool) (*postgres.Project, error) {
	key = strings.TrimSpace(key)
	if !projectKeyPattern.MatchString(key) {
		return nil, ErrNotFound
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, key, includeDeleted)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}
	return proj, nil
}

func (s *CatalogService) requireLiveProject(ctx context.Context, p *auth.Principal, projectID uuid.UUID, includeDeleted bool) error {
	proj, err := s.Store.GetProjectByID(ctx, p.TenantID, projectID, includeDeleted)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return ErrNotFound
	}
	return nil
}

// normalizeAutomationKey trims whitespace; blank/whitespace-only becomes nil (NULL).
func normalizeAutomationKey(in *string) *string {
	if in == nil {
		return nil
	}
	k := strings.TrimSpace(*in)
	if k == "" {
		return nil
	}
	return &k
}

func resolveExpectedVersion(body *int, ifMatch *string) (int, bool, error) {
	var fromHeader bool
	var headerVer *int
	if ifMatch != nil {
		raw := strings.TrimSpace(*ifMatch)
		raw = strings.Trim(raw, `"`)
		if raw == "" {
			return 0, true, fmt.Errorf("%w: If-Match is empty", ErrInvalid)
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			return 0, true, fmt.Errorf("%w: If-Match must be a positive version", ErrInvalid)
		}
		headerVer = &v
		fromHeader = true
	}
	if body == nil && headerVer == nil {
		return 0, false, fmt.Errorf("%w: version or If-Match is required", ErrInvalid)
	}
	if body != nil && headerVer != nil && *body != *headerVer {
		return 0, false, fmt.Errorf("%w: version and If-Match disagree", ErrInvalid)
	}
	if headerVer != nil {
		return *headerVer, fromHeader, nil
	}
	if *body < 1 {
		return 0, false, fmt.Errorf("%w: version must be positive", ErrInvalid)
	}
	return *body, false, nil
}

// ETagForVersion formats an opaque ETag for a case version.
func ETagForVersion(version int) string {
	return fmt.Sprintf(`"%d"`, version)
}

// ValidSuiteRef reports whether ref looks like a UUID or suite code (for soft validation hints).
func ValidSuiteRef(ref string) bool {
	ref = strings.TrimSpace(ref)
	if _, err := uuid.Parse(ref); err == nil {
		return true
	}
	return suiteCodePattern.MatchString(ref)
}

// ValidCaseRef reports whether ref looks like a UUID or case code.
func ValidCaseRef(ref string) bool {
	ref = strings.TrimSpace(ref)
	if _, err := uuid.Parse(ref); err == nil {
		return true
	}
	return caseCodePattern.MatchString(ref)
}
