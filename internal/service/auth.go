package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

var tenantSlugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

// AuthStore is the persistence surface used by AuthService.
type AuthStore interface {
	OperatorCreateTenant(ctx context.Context, slug, name, tokenHash, tokenName string) (*postgres.CreateTenantResult, error)
	OperatorListTenants(ctx context.Context, includeDeleted bool) ([]postgres.Tenant, error)
	OperatorGetTenant(ctx context.Context, tenantID uuid.UUID) (*postgres.Tenant, error)
	CreateToken(ctx context.Context, tenantID uuid.UUID, in postgres.CreateTokenInput, actor string, actorType string) (*postgres.APIToken, error)
	ListTokens(ctx context.Context, tenantID uuid.UUID, includeRevoked bool) ([]postgres.APIToken, error)
	RevokeToken(ctx context.Context, tenantID, tokenID uuid.UUID, actor string, actorType string) error
	ListAuditLog(ctx context.Context, tenantID uuid.UUID, p postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error)
}

// AuthService implements tenant provisioning, token admin, and audit reads.
type AuthService struct {
	Store AuthStore
}

// CreateTenantInput is the operator create-tenant payload.
type CreateTenantInput struct {
	Slug string
	Name string
}

// CreateTenantResult includes the one-time secret.
type CreateTenantResult struct {
	Tenant postgres.Tenant
	Token  postgres.APIToken
	Secret string
}

// CreateTenant provisions a tenant and initial admin token.
func (s *AuthService) CreateTenant(ctx context.Context, in CreateTenantInput) (*CreateTenantResult, error) {
	slug := strings.TrimSpace(in.Slug)
	name := strings.TrimSpace(in.Name)
	if slug == "" || name == "" {
		return nil, fmt.Errorf("%w: slug and name are required", ErrInvalid)
	}
	if len(slug) > 64 || !tenantSlugPattern.MatchString(slug) {
		return nil, fmt.Errorf("%w: slug must match %s", ErrInvalid, tenantSlugPattern.String())
	}
	if len(name) > 256 {
		return nil, fmt.Errorf("%w: name exceeds 256 characters", ErrInvalid)
	}
	secret, err := auth.GenerateSecret()
	if err != nil {
		return nil, err
	}
	res, err := s.Store.OperatorCreateTenant(ctx, slug, name, auth.HashSecret(secret), "initial-admin")
	if err != nil {
		return nil, err
	}
	return &CreateTenantResult{Tenant: res.Tenant, Token: res.Token, Secret: secret}, nil
}

// ListTenants lists tenants for the operator.
func (s *AuthService) ListTenants(ctx context.Context, includeDeleted bool) ([]postgres.Tenant, error) {
	return s.Store.OperatorListTenants(ctx, includeDeleted)
}

// GetTenant fetches one tenant for the operator.
func (s *AuthService) GetTenant(ctx context.Context, tenantID uuid.UUID) (*postgres.Tenant, error) {
	return s.Store.OperatorGetTenant(ctx, tenantID)
}

// CreateTokenInput is the admin create-token payload.
type CreateTokenInput struct {
	Name       string
	ActorType  string
	Scopes     []string
	ProjectIDs *[]uuid.UUID // nil = unrestricted; non-nil empty is invalid
	ExpiresAt  *time.Time
}

// CreateTokenResult includes the one-time secret.
type CreateTokenResult struct {
	Token  postgres.APIToken
	Secret string
}

// CreateToken issues a scoped token for the caller's tenant.
func (s *AuthService) CreateToken(ctx context.Context, p *auth.Principal, in CreateTokenInput) (*CreateTokenResult, error) {
	if p == nil || !p.CanAdminTenant() {
		return nil, ErrForbidden
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if len(name) > 128 {
		return nil, fmt.Errorf("%w: name exceeds 128 characters", ErrInvalid)
	}
	var projectIDs []uuid.UUID
	if in.ProjectIDs != nil {
		if len(*in.ProjectIDs) == 0 {
			return nil, fmt.Errorf("%w: project_ids must be omitted, null, or a non-empty array", ErrInvalid)
		}
		projectIDs = append([]uuid.UUID(nil), (*in.ProjectIDs)...)
		// ProjectIDs != nil means restricted (including empty allowlist).
		if p.ProjectRestricted() {
			for _, id := range projectIDs {
				if !p.AllowedProject(id) {
					return nil, ErrForbidden
				}
			}
		}
	} else if p.ProjectRestricted() {
		return nil, ErrForbidden
	}
	actorType, err := auth.ParseActorType(in.ActorType)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if actorType == auth.ActorOperator {
		return nil, fmt.Errorf("%w: actor_type operator is not allowed on public token creation", ErrInvalid)
	}
	if len(in.Scopes) == 0 {
		return nil, fmt.Errorf("%w: scopes must be non-empty", ErrInvalid)
	}
	scopes := make([]string, 0, len(in.Scopes))
	seen := map[auth.Scope]struct{}{}
	for _, raw := range in.Scopes {
		sc, err := auth.ParseScope(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if _, ok := seen[sc]; ok {
			continue
		}
		seen[sc] = struct{}{}
		scopes = append(scopes, string(sc))
	}
	secret, err := auth.GenerateSecret()
	if err != nil {
		return nil, err
	}
	tok, err := s.Store.CreateToken(ctx, p.TenantID, postgres.CreateTokenInput{
		Name:       name,
		ActorType:  string(actorType),
		Scopes:     scopes,
		ProjectIDs: projectIDs,
		ExpiresAt:  in.ExpiresAt,
		TokenHash:  auth.HashSecret(secret),
		CreatedBy:  p.Name,
	}, p.Name, string(p.ActorType))
	if err != nil {
		return nil, err
	}
	return &CreateTokenResult{Token: *tok, Secret: secret}, nil
}

// ListTokens lists tokens for the caller's tenant.
// Requires an unrestricted tenant admin (ProjectIDs == nil).
func (s *AuthService) ListTokens(ctx context.Context, p *auth.Principal, includeRevoked bool) ([]postgres.APIToken, error) {
	if p == nil || !p.CanAdminTenantWide() {
		return nil, ErrForbidden
	}
	return s.Store.ListTokens(ctx, p.TenantID, includeRevoked)
}

// RevokeToken soft-revokes a token in the caller's tenant.
// Requires an unrestricted tenant admin (ProjectIDs == nil).
func (s *AuthService) RevokeToken(ctx context.Context, p *auth.Principal, tokenID uuid.UUID) error {
	if p == nil || !p.CanAdminTenantWide() {
		return ErrForbidden
	}
	return s.Store.RevokeToken(ctx, p.TenantID, tokenID, p.Name, string(p.ActorType))
}

// ListAuditLog returns audit entries for the caller's tenant.
// Requires an unrestricted tenant admin (ProjectIDs == nil).
func (s *AuthService) ListAuditLog(ctx context.Context, p *auth.Principal, params postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error) {
	if p == nil || !p.CanAdminTenantWide() {
		return nil, "", ErrForbidden
	}
	items, next, err := s.Store.ListAuditLog(ctx, p.TenantID, params)
	return items, next, mapStoreErr(err)
}
