package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type fakeStore struct {
	createTenantFn func(ctx context.Context, slug, name, tokenHash, tokenName string) (*postgres.CreateTenantResult, error)
	listTenantsFn  func(ctx context.Context, includeDeleted bool) ([]postgres.Tenant, error)
	getTenantFn    func(ctx context.Context, tenantID uuid.UUID) (*postgres.Tenant, error)
	createTokenFn  func(ctx context.Context, tenantID uuid.UUID, in postgres.CreateTokenInput, actor, actorType string) (*postgres.APIToken, error)
	listTokensFn   func(ctx context.Context, tenantID uuid.UUID, includeRevoked bool) ([]postgres.APIToken, error)
	revokeTokenFn  func(ctx context.Context, tenantID, tokenID uuid.UUID, actor, actorType string) error
	listAuditFn    func(ctx context.Context, tenantID uuid.UUID, p postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error)
}

func (f *fakeStore) OperatorCreateTenant(ctx context.Context, slug, name, tokenHash, tokenName string) (*postgres.CreateTenantResult, error) {
	return f.createTenantFn(ctx, slug, name, tokenHash, tokenName)
}
func (f *fakeStore) OperatorListTenants(ctx context.Context, includeDeleted bool) ([]postgres.Tenant, error) {
	return f.listTenantsFn(ctx, includeDeleted)
}
func (f *fakeStore) OperatorGetTenant(ctx context.Context, tenantID uuid.UUID) (*postgres.Tenant, error) {
	return f.getTenantFn(ctx, tenantID)
}
func (f *fakeStore) CreateToken(ctx context.Context, tenantID uuid.UUID, in postgres.CreateTokenInput, actor, actorType string) (*postgres.APIToken, error) {
	return f.createTokenFn(ctx, tenantID, in, actor, actorType)
}
func (f *fakeStore) ListTokens(ctx context.Context, tenantID uuid.UUID, includeRevoked bool) ([]postgres.APIToken, error) {
	return f.listTokensFn(ctx, tenantID, includeRevoked)
}
func (f *fakeStore) RevokeToken(ctx context.Context, tenantID, tokenID uuid.UUID, actor, actorType string) error {
	return f.revokeTokenFn(ctx, tenantID, tokenID, actor, actorType)
}
func (f *fakeStore) ListAuditLog(ctx context.Context, tenantID uuid.UUID, p postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error) {
	return f.listAuditFn(ctx, tenantID, p)
}

func TestAuthServiceCreateTenantAndToken(t *testing.T) {
	t.Parallel()
	tenantID := uuid.New()
	tokenID := uuid.New()
	now := time.Now().UTC()
	store := &fakeStore{
		createTenantFn: func(_ context.Context, slug, name, tokenHash, tokenName string) (*postgres.CreateTenantResult, error) {
			if slug == "" || name == "" || tokenHash == "" || tokenName == "" {
				t.Fatal("missing args")
			}
			return &postgres.CreateTenantResult{
				Tenant: postgres.Tenant{ID: tenantID, Slug: slug, Name: name, Status: "active", CreatedAt: now},
				Token:  postgres.APIToken{ID: tokenID, TenantID: tenantID, Name: tokenName, ActorType: "operator", Scopes: []string{"admin"}, CreatedAt: now},
			}, nil
		},
		createTokenFn: func(_ context.Context, tid uuid.UUID, in postgres.CreateTokenInput, actor, actorType string) (*postgres.APIToken, error) {
			if tid != tenantID || actor == "" || actorType == "" || in.TokenHash == "" {
				t.Fatal("bad create token args")
			}
			return &postgres.APIToken{
				ID: uuid.New(), TenantID: tid, Name: in.Name, ActorType: in.ActorType,
				Scopes: in.Scopes, ProjectIDs: in.ProjectIDs, CreatedAt: now, ExpiresAt: in.ExpiresAt,
			}, nil
		},
		listTokensFn: func(_ context.Context, tid uuid.UUID, _ bool) ([]postgres.APIToken, error) {
			return []postgres.APIToken{{ID: tokenID, TenantID: tid, Name: "admin", ActorType: "human", Scopes: []string{"admin"}, CreatedAt: now}}, nil
		},
		revokeTokenFn: func(_ context.Context, tid, id uuid.UUID, _, _ string) error {
			if tid != tenantID || id != tokenID {
				return postgres.ErrNotFound
			}
			return nil
		},
		listAuditFn: func(_ context.Context, tid uuid.UUID, _ postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error) {
			return []postgres.AuditEntry{{ID: uuid.New(), TenantID: tid, Actor: "admin", ActorType: "human", Action: "token.create", EntityType: "api_token", EntityID: tokenID.String(), CreatedAt: now}}, "", nil
		},
		listTenantsFn: func(context.Context, bool) ([]postgres.Tenant, error) {
			return []postgres.Tenant{{ID: tenantID, Slug: "acme", Name: "Acme", Status: "active", CreatedAt: now}}, nil
		},
		getTenantFn: func(_ context.Context, id uuid.UUID) (*postgres.Tenant, error) {
			if id != tenantID {
				return nil, postgres.ErrNotFound
			}
			return &postgres.Tenant{ID: tenantID, Slug: "acme", Name: "Acme", Status: "active", CreatedAt: now}, nil
		},
	}
	svc := &service.AuthService{Store: store}

	created, err := svc.CreateTenant(context.Background(), service.CreateTenantInput{Slug: "acme", Name: "Acme"})
	if err != nil || created.Secret == "" || !auth.LooksLikeAPIToken(created.Secret) {
		t.Fatalf("create tenant: %#v err=%v", created, err)
	}
	if _, err := svc.CreateTenant(context.Background(), service.CreateTenantInput{}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := svc.CreateTenant(context.Background(), service.CreateTenantInput{Slug: "Bad_Slug", Name: "Acme"}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid slug, got %v", err)
	}

	admin := &auth.Principal{TenantID: tenantID, Name: "admin", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAdmin}}
	ro := &auth.Principal{TenantID: tenantID, Name: "ro", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRO}}

	tok, err := svc.CreateToken(context.Background(), admin, service.CreateTokenInput{
		Name: "ci", ActorType: "ci", Scopes: []string{"ci:ingest", "ci:ingest"},
	})
	if err != nil || tok.Secret == "" {
		t.Fatalf("create token: %#v err=%v", tok, err)
	}
	if _, err := svc.CreateToken(context.Background(), ro, service.CreateTokenInput{Name: "x", ActorType: "human", Scopes: []string{"admin"}}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), admin, service.CreateTokenInput{Name: "x", ActorType: "nope", Scopes: []string{"admin"}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid actor, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), admin, service.CreateTokenInput{Name: "x", ActorType: "human", Scopes: nil}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid scopes, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), admin, service.CreateTokenInput{Name: "x", ActorType: "operator", Scopes: []string{"admin"}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid actor_type operator, got %v", err)
	}
	empty := []uuid.UUID{}
	if _, err := svc.CreateToken(context.Background(), admin, service.CreateTokenInput{Name: "x", ActorType: "human", Scopes: []string{"admin"}, ProjectIDs: &empty}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("expected invalid empty project_ids, got %v", err)
	}
	proj := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	other := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	restricted := &auth.Principal{TenantID: tenantID, Name: "proj-admin", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAdmin}, ProjectIDs: []uuid.UUID{proj}}
	if _, err := svc.CreateToken(context.Background(), restricted, service.CreateTokenInput{Name: "wide", ActorType: "human", Scopes: []string{"admin"}}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("restricted admin must not mint unrestricted token, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), restricted, service.CreateTokenInput{Name: "other", ActorType: "human", Scopes: []string{"admin"}, ProjectIDs: &[]uuid.UUID{other}}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("restricted admin must not mint token for other project, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), restricted, service.CreateTokenInput{Name: "same", ActorType: "human", Scopes: []string{"ci:ingest"}, ProjectIDs: &[]uuid.UUID{proj}}); err != nil {
		t.Fatalf("restricted admin may mint subset token: %v", err)
	}
	emptyAllowlist := &auth.Principal{TenantID: tenantID, Name: "empty-admin", ActorType: auth.ActorHuman, Scopes: []auth.Scope{auth.ScopeAdmin}, ProjectIDs: []uuid.UUID{}}
	if _, err := svc.CreateToken(context.Background(), emptyAllowlist, service.CreateTokenInput{Name: "wide", ActorType: "human", Scopes: []string{"admin"}}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("empty-allowlist admin must not mint unrestricted token, got %v", err)
	}
	if _, err := svc.CreateToken(context.Background(), emptyAllowlist, service.CreateTokenInput{Name: "any", ActorType: "human", Scopes: []string{"admin"}, ProjectIDs: &[]uuid.UUID{proj}}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("empty-allowlist admin must not mint any project token, got %v", err)
	}

	items, err := svc.ListTokens(context.Background(), admin, false)
	if err != nil || len(items) != 1 {
		t.Fatalf("list tokens: %v %#v", err, items)
	}
	if _, err := svc.ListTokens(context.Background(), restricted, false); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("project-scoped admin list tokens: got %v", err)
	}
	if _, err := svc.ListTokens(context.Background(), emptyAllowlist, false); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("empty-allowlist admin list tokens: got %v", err)
	}
	if err := svc.RevokeToken(context.Background(), admin, tokenID); err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeToken(context.Background(), ro, tokenID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("expected forbidden revoke, got %v", err)
	}
	if err := svc.RevokeToken(context.Background(), restricted, tokenID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("project-scoped admin revoke: got %v", err)
	}
	entries, _, err := svc.ListAuditLog(context.Background(), admin, postgres.ListAuditLogParams{Limit: 10})
	if err != nil || len(entries) != 1 {
		t.Fatalf("audit: %v %#v", err, entries)
	}
	if _, _, err := svc.ListAuditLog(context.Background(), restricted, postgres.ListAuditLogParams{Limit: 10}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("project-scoped admin audit: got %v", err)
	}
	tenants, err := svc.ListTenants(context.Background(), false)
	if err != nil || len(tenants) != 1 {
		t.Fatal(err)
	}
	got, err := svc.GetTenant(context.Background(), tenantID)
	if err != nil || got.Slug != "acme" {
		t.Fatal(err)
	}
}
