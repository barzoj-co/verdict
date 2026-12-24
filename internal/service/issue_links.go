package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/issueprovider"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

// IssueLinkStore is the persistence surface for issue links and coverage.
type IssueLinkStore interface {
	ListIssueLinks(ctx context.Context, tenantID uuid.UUID, caseRef string, linkType string) ([]postgres.IssueLink, error)
	CreateIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, in postgres.CreateIssueLinkInput, actor, actorType string) (*postgres.CreateIssueLinkResult, error)
	DeleteIssueLink(ctx context.Context, tenantID uuid.UUID, caseRef string, linkID uuid.UUID, actor, actorType string) error
	DistinctProvidersForIssue(ctx context.Context, tenantID uuid.UUID, issueKey string, linkType string, acID *string, restrict bool, allowedIDs []uuid.UUID) ([]string, error)
	GetIssueCoverage(ctx context.Context, tenantID uuid.UUID, p postgres.IssueCoverageParams) (*postgres.IssueCoverage, error)
	GetTestCaseByRef(ctx context.Context, tenantID uuid.UUID, ref string, includeDeleted bool) (*postgres.TestCase, error)
}

// IssueLinkService implements tracker-agnostic issue links and coverage.
type IssueLinkService struct {
	Store    IssueLinkStore
	Registry *issueprovider.Registry
}

// AmbiguousProvidersError is returned when bare issue_key matches multiple providers.
type AmbiguousProvidersError struct {
	Candidates []string
}

func (e *AmbiguousProvidersError) Error() string {
	return "ambiguous issue providers"
}

func (e *AmbiguousProvidersError) Is(target error) bool {
	return target == ErrConflict
}

// CreateIssueLinkInput is the service create payload.
type CreateIssueLinkInput struct {
	Provider string
	IssueKey string
	LinkType string
	ACID     *string
	URL      *string
}

func requireCoverageRead(p *auth.Principal) error {
	if p == nil || p.Operator {
		return ErrUnauthorized
	}
	if !auth.HasAnyScope(p.Scopes, auth.ScopeAgentRO, auth.ScopeAgentRW, auth.ScopeAdmin, auth.ScopeCIIngest) {
		return ErrForbidden
	}
	return nil
}

func (s *IssueLinkService) registry() *issueprovider.Registry {
	if s.Registry != nil {
		return s.Registry
	}
	return issueprovider.NewRegistry()
}

func normalizeIssueLinkType(raw string, required bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if required {
			return "", fmt.Errorf("%w: link_type is required", ErrInvalid)
		}
		return "", nil
	}
	switch trimmed {
	case postgres.IssueLinkTypeRequirement, postgres.IssueLinkTypeBug:
		return trimmed, nil
	default:
		return "", fmt.Errorf("%w: link_type must be requirement or bug", ErrInvalid)
	}
}

// ListIssueLinks lists active links for a visible live test case.
// linkType may be empty (all roles) or requirement|bug.
func (s *IssueLinkService) ListIssueLinks(ctx context.Context, p *auth.Principal, caseRef string, linkType string) ([]postgres.IssueLink, error) {
	if err := requireCatalogRead(p); err != nil {
		return nil, err
	}
	if err := s.authorizeCase(ctx, p, caseRef); err != nil {
		return nil, err
	}
	normalized, err := normalizeIssueLinkType(linkType, false)
	if err != nil {
		return nil, err
	}
	items, err := s.Store.ListIssueLinks(ctx, p.TenantID, caseRef, normalized)
	return items, mapStoreErr(err)
}

// CreateIssueLink attaches a link (idempotent among active rows of the same link_type).
func (s *IssueLinkService) CreateIssueLink(ctx context.Context, p *auth.Principal, caseRef string, in CreateIssueLinkInput) (*postgres.CreateIssueLinkResult, error) {
	if err := requireCatalogWrite(p); err != nil {
		return nil, err
	}
	if err := s.authorizeCase(ctx, p, caseRef); err != nil {
		return nil, err
	}

	linkType, err := normalizeIssueLinkType(in.LinkType, true)
	if err != nil {
		return nil, err
	}

	provider := strings.TrimSpace(in.Provider)
	issueKey := strings.TrimSpace(in.IssueKey)
	reg := s.registry()
	if err := reg.ValidateKey(provider, issueKey); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	var acID *string
	if in.ACID != nil {
		trimmed := strings.TrimSpace(*in.ACID)
		if trimmed != "" {
			acID = &trimmed
		}
	}

	var linkURL *string
	if in.URL != nil {
		trimmed := strings.TrimSpace(*in.URL)
		if trimmed != "" {
			u, err := url.ParseRequestURI(trimmed)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, fmt.Errorf("%w: url must be absolute http(s)", ErrInvalid)
			}
			linkURL = &trimmed
		}
	}

	verification := reg.Verify(ctx, provider, issueKey)

	result, err := s.Store.CreateIssueLink(ctx, p.TenantID, caseRef, postgres.CreateIssueLinkInput{
		Provider:           provider,
		IssueKey:           issueKey,
		LinkType:           linkType,
		ACID:               acID,
		URL:                linkURL,
		VerificationStatus: string(verification.Status),
		CreatedBy:          p.Name,
	}, p.Name, string(p.ActorType))
	return result, mapStoreErr(err)
}

// DeleteIssueLink soft-unlinks a link belonging to caseRef.
func (s *IssueLinkService) DeleteIssueLink(ctx context.Context, p *auth.Principal, caseRef string, linkID uuid.UUID) error {
	if err := requireCatalogWrite(p); err != nil {
		return err
	}
	if err := s.authorizeCase(ctx, p, caseRef); err != nil {
		return err
	}
	return mapStoreErr(s.Store.DeleteIssueLink(ctx, p.TenantID, caseRef, linkID, p.Name, string(p.ActorType)))
}

// GetIssueCoverage returns cross-project coverage for an issue.
// When linkType is empty, defaults to requirement so bug backlinks are excluded.
func (s *IssueLinkService) GetIssueCoverage(ctx context.Context, p *auth.Principal, issueKey string, provider *string, linkType *string, acID *string, branch *string, lastN *int) (*postgres.IssueCoverage, error) {
	if err := requireCoverageRead(p); err != nil {
		return nil, err
	}
	issueKey = strings.TrimSpace(issueKey)
	if issueKey == "" {
		return nil, fmt.Errorf("%w: issue_key is required", ErrInvalid)
	}

	rawLinkType := ""
	if linkType != nil {
		rawLinkType = *linkType
	}
	resolvedLinkType, err := normalizeIssueLinkType(rawLinkType, false)
	if err != nil {
		return nil, err
	}
	if resolvedLinkType == "" {
		resolvedLinkType = postgres.IssueLinkTypeRequirement
	}

	var acFilter *string
	if acID != nil {
		trimmed := strings.TrimSpace(*acID)
		if trimmed != "" {
			acFilter = &trimmed
		}
	}

	restrict := p.ProjectIDs != nil
	allowed := p.ProjectIDs
	if restrict && len(allowed) == 0 {
		// Explicit empty allowlist: nothing visible.
		return &postgres.IssueCoverage{
			IssueKey: issueKey,
			LinkType: resolvedLinkType,
			ACID:     acFilter,
			Cases:    []postgres.IssueCoverageCase{},
		}, nil
	}

	resolvedProvider := ""
	if provider != nil && strings.TrimSpace(*provider) != "" {
		resolvedProvider = strings.TrimSpace(*provider)
		if err := issueprovider.ValidateProviderSlug(resolvedProvider); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	} else {
		candidates, err := s.Store.DistinctProvidersForIssue(ctx, p.TenantID, issueKey, resolvedLinkType, acFilter, restrict, allowed)
		if err != nil {
			return nil, mapStoreErr(err)
		}
		switch len(candidates) {
		case 0:
			branchVal := ""
			if branch != nil {
				branchVal = strings.TrimSpace(*branch)
			}
			return &postgres.IssueCoverage{
				IssueKey: issueKey,
				LinkType: resolvedLinkType,
				ACID:     acFilter,
				Branch:   branchVal,
				Cases:    []postgres.IssueCoverageCase{},
			}, nil
		case 1:
			resolvedProvider = candidates[0]
		default:
			return nil, &AmbiguousProvidersError{Candidates: candidates}
		}
	}

	params := postgres.IssueCoverageParams{
		IssueKey:   issueKey,
		Provider:   resolvedProvider,
		LinkType:   resolvedLinkType,
		ACID:       acFilter,
		Restrict:   restrict,
		AllowedIDs: allowed,
	}
	if branch != nil {
		params.Branch = strings.TrimSpace(*branch)
	}
	if lastN != nil {
		if *lastN < 1 || *lastN > 50 {
			return nil, fmt.Errorf("%w: last_n must be between 1 and 50", ErrInvalid)
		}
		params.LastN = *lastN
	}

	out, err := s.Store.GetIssueCoverage(ctx, p.TenantID, params)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	return out, nil
}

func (s *IssueLinkService) authorizeCase(ctx context.Context, p *auth.Principal, caseRef string) error {
	tc, err := s.Store.GetTestCaseByRef(ctx, p.TenantID, caseRef, false)
	if err != nil {
		return mapStoreErr(err)
	}
	if !p.AllowedProject(tc.ProjectID) {
		return ErrNotFound
	}
	// Hide children of soft-deleted projects.
	// GetTestCaseByRef does not always filter project tombstones; list/create/delete
	// store methods enforce live project via loadLiveCaseByRef.
	return nil
}
