package auth_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
)

func TestGenerateSecret(t *testing.T) {
	t.Parallel()
	s, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, auth.TokenPrefix) {
		t.Fatalf("prefix: %q", s)
	}
	if len(s) < len(auth.TokenPrefix)+40 {
		t.Fatalf("secret too short: %q", s)
	}
	h1 := auth.HashSecret(s)
	h2 := auth.HashSecret(s)
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("hash unstable or wrong length: %q", h1)
	}
	if auth.HashSecret(s+"x") == h1 {
		t.Fatal("hash should change when secret changes")
	}
}

func TestScopeHelpers(t *testing.T) {
	t.Parallel()
	if !auth.HasScope([]auth.Scope{auth.ScopeAdmin}, auth.ScopeCIIngest) {
		t.Fatal("admin should imply ci:ingest")
	}
	if auth.CanWriteCatalog([]auth.Scope{auth.ScopeAgentRO}) {
		t.Fatal("agent:ro must not write catalog")
	}
	if !auth.CanWriteCatalog([]auth.Scope{auth.ScopeAgentRW}) {
		t.Fatal("agent:rw should write catalog")
	}
	if auth.CanAdminTenant([]auth.Scope{auth.ScopeAgentRW, auth.ScopeCIIngest}) {
		t.Fatal("non-admin must not admin tenant")
	}

	a := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	b := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	if !auth.AllowedProject(nil, a) {
		t.Fatal("nil project restriction is unrestricted")
	}
	if auth.AllowedProject([]uuid.UUID{}, a) {
		t.Fatal("empty non-nil restriction denies all projects")
	}
	if auth.AllowedProject([]uuid.UUID{a}, b) {
		t.Fatal("restricted token must deny outside project")
	}
	if !auth.AllowedProject([]uuid.UUID{a}, a) {
		t.Fatal("restricted token must allow listed project")
	}
}

func TestValidateOperatorKey(t *testing.T) {
	t.Parallel()
	if err := auth.ValidateOperatorKey(""); err == nil {
		t.Fatal("empty operator key must fail")
	}
	if err := auth.ValidateOperatorKey("   "); err == nil {
		t.Fatal("whitespace-only operator key must fail")
	}
	if err := auth.ValidateOperatorKey("vrd_looks-like-api-token"); err == nil {
		t.Fatal("vrd_-prefixed operator key must fail")
	}
	if err := auth.ValidateOperatorKey("  vrd_padded-like-api-token  "); err == nil {
		t.Fatal("whitespace-padded vrd_ operator key must fail")
	}
	if err := auth.ValidateOperatorKey("operator-key-not-a-token"); err != nil {
		t.Fatalf("valid operator key rejected: %v", err)
	}
	if err := auth.ValidateOperatorKey("  operator-key-not-a-token  "); err != nil {
		t.Fatalf("trimmed valid operator key rejected: %v", err)
	}
}

func TestPrincipalProjectRestrictedAndTenantWide(t *testing.T) {
	t.Parallel()
	admin := &auth.Principal{Scopes: []auth.Scope{auth.ScopeAdmin}}
	if admin.ProjectRestricted() || !admin.CanAdminTenantWide() {
		t.Fatal("nil ProjectIDs admin must be tenant-wide")
	}
	empty := &auth.Principal{Scopes: []auth.Scope{auth.ScopeAdmin}, ProjectIDs: []uuid.UUID{}}
	if !empty.ProjectRestricted() || empty.CanAdminTenantWide() {
		t.Fatal("empty ProjectIDs allowlist must be restricted and not tenant-wide")
	}
	proj := &auth.Principal{Scopes: []auth.Scope{auth.ScopeAdmin}, ProjectIDs: []uuid.UUID{uuid.New()}}
	if !proj.ProjectRestricted() || proj.CanAdminTenantWide() {
		t.Fatal("project-scoped admin must not be tenant-wide")
	}
	ro := &auth.Principal{Scopes: []auth.Scope{auth.ScopeAgentRO}}
	if ro.CanAdminTenantWide() {
		t.Fatal("non-admin must not be tenant-wide")
	}
}
