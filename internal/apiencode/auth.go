package apiencode

import (
	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func MapAPIToken(t postgres.APIToken) publicapi.VerdictCommonApiToken {
	out := publicapi.VerdictCommonApiToken{
		Id:         t.ID,
		Name:       t.Name,
		ActorType:  publicapi.VerdictCommonActorType(t.ActorType),
		CreatedAt:  t.CreatedAt,
		ExpiresAt:  t.ExpiresAt,
		RevokedAt:  t.RevokedAt,
		LastUsedAt: t.LastUsedAt,
		Scopes:     make([]publicapi.VerdictCommonTokenScope, 0, len(t.Scopes)),
	}
	for _, s := range t.Scopes {
		out.Scopes = append(out.Scopes, publicapi.VerdictCommonTokenScope(s))
	}
	if len(t.ProjectIDs) > 0 {
		ids := append([]publicapi.VerdictCommonUuid(nil), t.ProjectIDs...)
		out.ProjectIds = &ids
	}
	return out
}

func MapOperatorAPIToken(t postgres.APIToken) operatorapi.VerdictCommonApiToken {
	out := operatorapi.VerdictCommonApiToken{
		Id:         t.ID,
		Name:       t.Name,
		ActorType:  operatorapi.VerdictCommonActorType(t.ActorType),
		CreatedAt:  t.CreatedAt,
		ExpiresAt:  t.ExpiresAt,
		RevokedAt:  t.RevokedAt,
		LastUsedAt: t.LastUsedAt,
		Scopes:     make([]operatorapi.VerdictCommonTokenScope, 0, len(t.Scopes)),
	}
	for _, s := range t.Scopes {
		out.Scopes = append(out.Scopes, operatorapi.VerdictCommonTokenScope(s))
	}
	if len(t.ProjectIDs) > 0 {
		ids := append([]operatorapi.VerdictCommonUuid(nil), t.ProjectIDs...)
		out.ProjectIds = &ids
	}
	return out
}

func MapAuditEntry(e postgres.AuditEntry) publicapi.VerdictCommonAuditEntry {
	out := publicapi.VerdictCommonAuditEntry{
		Id:         e.ID,
		Actor:      e.Actor,
		ActorType:  publicapi.VerdictCommonActorType(e.ActorType),
		Action:     e.Action,
		EntityType: e.EntityType,
		EntityId:   e.EntityID,
		CreatedAt:  e.CreatedAt,
	}
	if e.Details != nil {
		d := e.Details
		out.Details = &d
	}
	return out
}

func MapOperatorTenant(t postgres.Tenant) operatorapi.VerdictCommonTenant {
	return operatorapi.VerdictCommonTenant{
		Id:        t.ID,
		Slug:      t.Slug,
		Name:      t.Name,
		Status:    operatorapi.VerdictCommonTenantStatus(t.Status),
		CreatedAt: t.CreatedAt,
		DeletedAt: t.DeletedAt,
	}
}
