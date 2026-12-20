package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type handlerFakeStore struct {
	tenant postgres.Tenant
	token  postgres.APIToken
	secret string
}

func (f *handlerFakeStore) OperatorCreateTenant(_ context.Context, slug, name, _, _ string) (*postgres.CreateTenantResult, error) {
	f.tenant = postgres.Tenant{ID: uuid.New(), Slug: slug, Name: name, Status: "active", CreatedAt: time.Now().UTC()}
	f.token = postgres.APIToken{ID: uuid.New(), TenantID: f.tenant.ID, Name: "initial-admin", ActorType: "operator", Scopes: []string{"admin"}, CreatedAt: f.tenant.CreatedAt}
	return &postgres.CreateTenantResult{Tenant: f.tenant, Token: f.token}, nil
}
func (f *handlerFakeStore) OperatorListTenants(context.Context, bool) ([]postgres.Tenant, error) {
	return []postgres.Tenant{f.tenant}, nil
}
func (f *handlerFakeStore) OperatorGetTenant(_ context.Context, id uuid.UUID) (*postgres.Tenant, error) {
	if id != f.tenant.ID {
		return nil, postgres.ErrNotFound
	}
	t := f.tenant
	return &t, nil
}
func (f *handlerFakeStore) CreateToken(_ context.Context, tenantID uuid.UUID, in postgres.CreateTokenInput, _, _ string) (*postgres.APIToken, error) {
	tok := postgres.APIToken{
		ID: uuid.New(), TenantID: tenantID, Name: in.Name, ActorType: in.ActorType,
		Scopes: in.Scopes, ProjectIDs: in.ProjectIDs, CreatedAt: time.Now().UTC(), ExpiresAt: in.ExpiresAt,
	}
	f.token = tok
	return &tok, nil
}
func (f *handlerFakeStore) ListTokens(_ context.Context, tenantID uuid.UUID, _ bool) ([]postgres.APIToken, error) {
	t := f.token
	t.TenantID = tenantID
	return []postgres.APIToken{t}, nil
}
func (f *handlerFakeStore) RevokeToken(_ context.Context, _, tokenID uuid.UUID, _, _ string) error {
	if tokenID != f.token.ID {
		return postgres.ErrNotFound
	}
	now := time.Now().UTC()
	f.token.RevokedAt = &now
	return nil
}
func (f *handlerFakeStore) ListAuditLog(_ context.Context, tenantID uuid.UUID, _ postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error) {
	return []postgres.AuditEntry{{
		ID: uuid.New(), TenantID: tenantID, Actor: "admin", ActorType: "human",
		Action: "token.create", EntityType: "api_token", EntityID: f.token.ID.String(), CreatedAt: time.Now().UTC(),
	}}, "", nil
}

type handlerTokenLookup struct {
	rec *auth.TokenRecord
}

func (h *handlerTokenLookup) LookupTokenByHash(context.Context, string) (*auth.TokenRecord, error) {
	return h.rec, nil
}
func (h *handlerTokenLookup) TouchTokenLastUsed(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return nil
}

func TestAuthHTTPHandlers(t *testing.T) {
	t.Parallel()
	store := &handlerFakeStore{}
	authSvc := &service.AuthService{Store: store}
	const opKey = "handler-operator-key"
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	tenantID := uuid.New()
	tokenID := uuid.New()
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: tenantID, ID: tokenID, Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}}
	store.token = postgres.APIToken{ID: tokenID, TenantID: tenantID, Name: "admin", ActorType: "human", Scopes: []string{"admin"}, CreatedAt: time.Now().UTC()}
	store.tenant = postgres.Tenant{ID: tenantID, Slug: "acme", Name: "Acme", Status: "active", CreatedAt: time.Now().UTC()}
	store.secret = secret

	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Auth: authSvc},
		&OperatorAPI{Auth: authSvc},
		Options{OperatorKey: opKey, Tokens: lookup},
	)

	// Create tenant via operator key.
	body := bytes.NewBufferString(`{"slug":"acme","name":"Acme"}`)
	req := httptest.NewRequest(http.MethodPost, "/admin/v1/tenants", body)
	req.Header.Set("Authorization", "Bearer "+opKey)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create tenant: %d %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created["secret"].(string), "vrd_") {
		t.Fatalf("secret: %#v", created["secret"])
	}

	// List tenants
	req = httptest.NewRequest(http.MethodGet, "/admin/v1/tenants", nil)
	req.Header.Set("Authorization", "Bearer "+opKey)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list tenants: %d", rec.Code)
	}

	// Get tenant
	req = httptest.NewRequest(http.MethodGet, "/admin/v1/tenants/"+store.tenant.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer "+opKey)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get tenant: %d %s", rec.Code, rec.Body.String())
	}

	// Point lookup at the admin secret used for public calls.
	lookup.rec = &auth.TokenRecord{
		TenantID: store.tenant.ID, ID: store.token.ID, Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}
	// Middleware hashes the bearer — wire Lookup to accept any hash by using a custom lookup.
	mux = NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Auth: authSvc},
		&OperatorAPI{Auth: authSvc},
		Options{OperatorKey: opKey, Tokens: &acceptingLookup{rec: lookup.rec}},
	)

	req = httptest.NewRequest(http.MethodPost, "/v1/tokens", bytes.NewBufferString(`{"name":"ci","actor_type":"ci","scopes":["ci:ingest"]}`))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "token_hash") {
		t.Fatalf("list tokens: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/audit-log?limit=10", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/v1/tokens/"+store.token.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}

	// Forbidden for non-admin
	mux = NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Auth: authSvc},
		&OperatorAPI{Auth: authSvc},
		Options{OperatorKey: opKey, Tokens: &acceptingLookup{rec: &auth.TokenRecord{
			TenantID: store.tenant.ID, ID: uuid.New(), Name: "ro", ActorType: auth.ActorAgent,
			Scopes: []auth.Scope{auth.ScopeAgentRO},
		}}},
	)
	req = httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ro list tokens: %d", rec.Code)
	}
}

type acceptingLookup struct {
	rec *auth.TokenRecord
}

func (a *acceptingLookup) LookupTokenByHash(context.Context, string) (*auth.TokenRecord, error) {
	return a.rec, nil
}
func (a *acceptingLookup) TouchTokenLastUsed(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return nil
}
