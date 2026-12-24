package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/issueprovider"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// SearchStore is the persistence surface for faceted search.
type SearchStore interface {
	SearchTestCases(ctx context.Context, tenantID uuid.UUID, p postgres.SearchTestCasesParams) ([]postgres.TestCase, string, error)
	SearchSuites(ctx context.Context, tenantID uuid.UUID, p postgres.SearchSuitesParams) ([]postgres.TestSuite, string, error)
	GetProjectByKey(ctx context.Context, tenantID uuid.UUID, key string, includeDeleted bool) (*postgres.Project, error)
	GetProjectByID(ctx context.Context, tenantID, projectID uuid.UUID, includeDeleted bool) (*postgres.Project, error)
	ResolveSuiteRef(ctx context.Context, tenantID uuid.UUID, projectID *uuid.UUID, ref string, includeDeleted bool) (*postgres.TestSuite, error)
}

// SearchService implements full-text and faceted catalog search.
type SearchService struct {
	Store SearchStore
}

// SearchTestCasesInput is the decoded search request.
type SearchTestCasesInput struct {
	Q                  string
	Project            string
	Suite              string
	IncludeDescendants *bool
	Status             string
	IssueKey           string
	Provider           string
	Tags               []string
	HasAutomation      *bool
	Limit              int
	Cursor             string
}

// SearchSuitesInput is the decoded suite search request.
type SearchSuitesInput struct {
	Q       string
	Project string
	Limit   int
	Cursor  string
}

// SearchTestCases runs tenant-scoped faceted case search.
func (s *SearchService) SearchTestCases(ctx context.Context, p *auth.Principal, in SearchTestCasesInput) ([]postgres.TestCase, string, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, "", err
	}

	tags, err := normalizeFilterTags(in.Tags)
	if err != nil {
		return nil, "", err
	}
	params := postgres.SearchTestCasesParams{
		Q:                  strings.TrimSpace(in.Q),
		Status:             strings.TrimSpace(in.Status),
		IssueKey:           strings.TrimSpace(in.IssueKey),
		Provider:           strings.TrimSpace(in.Provider),
		Tags:               tags,
		HasAutomation:      in.HasAutomation,
		Limit:              in.Limit,
		Cursor:             strings.TrimSpace(in.Cursor),
		IncludeDescendants: true,
	}
	if in.IncludeDescendants != nil {
		params.IncludeDescendants = *in.IncludeDescendants
	}
	if params.Status != "" {
		if _, ok := validStatuses[params.Status]; !ok {
			return nil, "", fmt.Errorf("%w: invalid status", ErrInvalid)
		}
	}
	if params.Provider != "" {
		if err := issueprovider.ValidateProviderSlug(params.Provider); err != nil {
			return nil, "", fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}

	projectID, err := s.resolveProjectFilter(ctx, p, in.Project)
	if err != nil {
		return nil, "", err
	}
	params.ProjectID = projectID

	if ref := strings.TrimSpace(in.Suite); ref != "" {
		suite, err := s.Store.ResolveSuiteRef(ctx, p.TenantID, projectID, ref, false)
		if err != nil {
			return nil, "", mapStoreErr(err)
		}
		if !p.AllowedProject(suite.ProjectID) {
			return nil, "", ErrNotFound
		}
		if err := s.requireLiveProject(ctx, p, suite.ProjectID); err != nil {
			return nil, "", err
		}
		params.SuiteID = &suite.ID
	}

	params.Restrict = p.ProjectIDs != nil
	params.AllowedIDs = p.ProjectIDs

	items, next, err := s.Store.SearchTestCases(ctx, p.TenantID, params)
	return items, next, mapStoreErr(err)
}

// SearchSuites runs tenant-scoped suite search by code/name.
func (s *SearchService) SearchSuites(ctx context.Context, p *auth.Principal, in SearchSuitesInput) ([]postgres.TestSuite, string, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, "", err
	}

	params := postgres.SearchSuitesParams{
		Q:      strings.TrimSpace(in.Q),
		Limit:  in.Limit,
		Cursor: strings.TrimSpace(in.Cursor),
	}
	projectID, err := s.resolveProjectFilter(ctx, p, in.Project)
	if err != nil {
		return nil, "", err
	}
	params.ProjectID = projectID
	params.Restrict = p.ProjectIDs != nil
	params.AllowedIDs = p.ProjectIDs

	items, next, err := s.Store.SearchSuites(ctx, p.TenantID, params)
	return items, next, mapStoreErr(err)
}

func (s *SearchService) resolveProjectFilter(ctx context.Context, p *auth.Principal, project string) (*uuid.UUID, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return nil, nil
	}
	if id, err := uuid.Parse(project); err == nil {
		proj, err := s.Store.GetProjectByID(ctx, p.TenantID, id, false)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		if !p.AllowedProject(proj.ID) {
			return nil, ErrNotFound
		}
		return &proj.ID, nil
	}
	if !projectKeyPattern.MatchString(project) {
		return nil, fmt.Errorf("%w: invalid project filter", ErrInvalid)
	}
	proj, err := s.Store.GetProjectByKey(ctx, p.TenantID, project, false)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return nil, ErrNotFound
	}
	return &proj.ID, nil
}

func (s *SearchService) requireLiveProject(ctx context.Context, p *auth.Principal, projectID uuid.UUID) error {
	proj, err := s.Store.GetProjectByID(ctx, p.TenantID, projectID, false)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(proj.ID) {
		return ErrNotFound
	}
	_ = proj
	return nil
}
