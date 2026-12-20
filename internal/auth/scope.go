package auth

import (
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// Scope is a bearer token privilege.
type Scope string

const (
	ScopeCIIngest Scope = "ci:ingest"
	ScopeAgentRO  Scope = "agent:ro"
	ScopeAgentRW  Scope = "agent:rw"
	ScopeAdmin    Scope = "admin"
)

// ValidScopes is the closed set of scopes accepted in v1.
var ValidScopes = []Scope{ScopeCIIngest, ScopeAgentRO, ScopeAgentRW, ScopeAdmin}

// ActorType classifies who a token represents.
type ActorType string

const (
	ActorHuman    ActorType = "human"
	ActorAgent    ActorType = "agent"
	ActorCI       ActorType = "ci"
	ActorOperator ActorType = "operator"
)

// ValidActorTypes is the closed set of actor types.
var ValidActorTypes = []ActorType{ActorHuman, ActorAgent, ActorCI, ActorOperator}

// ParseScope validates a scope string.
func ParseScope(raw string) (Scope, error) {
	s := Scope(raw)
	if !slices.Contains(ValidScopes, s) {
		return "", fmt.Errorf("auth: unknown scope %q", raw)
	}
	return s, nil
}

// ParseActorType validates an actor type string.
func ParseActorType(raw string) (ActorType, error) {
	a := ActorType(raw)
	if !slices.Contains(ValidActorTypes, a) {
		return "", fmt.Errorf("auth: unknown actor_type %q", raw)
	}
	return a, nil
}

// HasScope reports whether scopes includes want (admin implies all).
func HasScope(scopes []Scope, want Scope) bool {
	for _, s := range scopes {
		if s == ScopeAdmin || s == want {
			return true
		}
	}
	return false
}

// HasAnyScope reports whether scopes includes any of wants (admin implies all).
func HasAnyScope(scopes []Scope, wants ...Scope) bool {
	for _, w := range wants {
		if HasScope(scopes, w) {
			return true
		}
	}
	return false
}

// AllowedProject reports whether projectID is permitted for a token.
// Nil projectIDs means unrestricted. A non-nil empty slice means no projects
// are allowed. Outside the set returns false so callers can map to 404
// (REQ-AUTH-002).
func AllowedProject(projectIDs []uuid.UUID, projectID uuid.UUID) bool {
	if projectIDs == nil {
		return true
	}
	return slices.Contains(projectIDs, projectID)
}

// CanReadCatalog is true for agent:ro, agent:rw, and admin.
func CanReadCatalog(scopes []Scope) bool {
	return HasAnyScope(scopes, ScopeAgentRO, ScopeAgentRW, ScopeAdmin)
}

// CanWriteCatalog is true for agent:rw and admin (not agent:ro, not ci:ingest alone).
func CanWriteCatalog(scopes []Scope) bool {
	return HasAnyScope(scopes, ScopeAgentRW, ScopeAdmin)
}

// CanIngestRuns is true for ci:ingest, agent:rw, and admin.
func CanIngestRuns(scopes []Scope) bool {
	return HasAnyScope(scopes, ScopeCIIngest, ScopeAgentRW, ScopeAdmin)
}

// CanAdminTenant is true only for admin.
func CanAdminTenant(scopes []Scope) bool {
	return HasScope(scopes, ScopeAdmin)
}
