package auth

import (
	"context"

	"github.com/google/uuid"
)

type ctxKey int

const principalKey ctxKey = 1

// Principal is the authenticated caller bound to a request.
type Principal struct {
	TenantID   uuid.UUID
	TokenID    uuid.UUID
	Name       string
	ActorType  ActorType
	Scopes     []Scope
	ProjectIDs []uuid.UUID // nil = unrestricted; non-nil empty = no projects
	Operator   bool        // true when authenticated with VERDICT_OPERATOR_KEY
}

// WithPrincipal stores p on ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

// PrincipalFromContext returns the authenticated principal, if any.
func PrincipalFromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey).(*Principal)
	return p, ok && p != nil
}

// AllowedProject checks project restriction for this principal (REQ-AUTH-002).
func (p *Principal) AllowedProject(projectID uuid.UUID) bool {
	if p == nil {
		return false
	}
	return AllowedProject(p.ProjectIDs, projectID)
}

// HasScope checks scopes for this principal.
func (p *Principal) HasScope(want Scope) bool {
	if p == nil {
		return false
	}
	if p.Operator {
		return false // operator key is not a public token with scopes
	}
	return HasScope(p.Scopes, want)
}

// CanAdminTenant is true when the principal has the admin scope (non-operator).
// Project-scoped admins still return true; tenant-wide token list/revoke and
// audit-log reads use CanAdminTenantWide instead.
func (p *Principal) CanAdminTenant() bool {
	return p != nil && !p.Operator && CanAdminTenant(p.Scopes)
}

// ProjectRestricted is true when the token carries a project_ids allowlist.
// Nil ProjectIDs means unrestricted; non-nil (including empty) means restricted.
func (p *Principal) ProjectRestricted() bool {
	return p != nil && p.ProjectIDs != nil
}

// CanAdminTenantWide is true for an unrestricted tenant admin
// (admin scope and ProjectIDs == nil). Project-scoped admin tokens fail closed.
func (p *Principal) CanAdminTenantWide() bool {
	return p.CanAdminTenant() && !p.ProjectRestricted()
}
