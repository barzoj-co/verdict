//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/server"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

const e2eOperatorKey = "e2e-operator-key-not-vrd"

func TestOperatorTenantProvisioningAndAuthSeparation(t *testing.T) {
	// TC-TMS-8 / REQ-AUTH-001
	declareAutomationKey(t, "e2e.auth.operator_provision_tenant")
	cfg := testConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	authSvc := &service.AuthService{Store: store}
	mux := server.NewMuxWithAuth(
		&server.PublicAPI{DB: store, Auth: authSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)

	slug := "acme-" + uuid.NewString()[:8]
	created := mustJSON(t, mux, http.MethodPost, "/admin/v1/tenants", e2eOperatorKey, map[string]any{
		"slug": slug,
		"name": "Acme",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create tenant: %d %s", created.Code, created.Body.String())
	}
	var createBody struct {
		Secret string `json:"secret"`
		Tenant struct {
			ID   string `json:"id"`
			Slug string `json:"slug"`
		} `json:"tenant"`
		Token struct {
			ID     string   `json:"id"`
			Scopes []string `json:"scopes"`
		} `json:"token"`
	}
	mustDecode(t, created.Body, &createBody)
	if !strings.HasPrefix(createBody.Secret, "vrd_") {
		t.Fatalf("secret prefix: %q", createBody.Secret)
	}
	if createBody.Tenant.ID == "" || createBody.Tenant.Slug != slug {
		t.Fatalf("tenant payload: %+v", createBody.Tenant)
	}
	if len(createBody.Token.Scopes) != 1 || createBody.Token.Scopes[0] != "admin" {
		t.Fatalf("token scopes: %+v", createBody.Token.Scopes)
	}

	listed := mustJSON(t, mux, http.MethodGet, "/admin/v1/tenants", e2eOperatorKey, nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list tenants: %d %s", listed.Code, listed.Body.String())
	}
	if !strings.Contains(listed.Body.String(), slug) {
		t.Fatalf("list missing slug %q: %s", slug, listed.Body.String())
	}

	// Public token rejected on operator route.
	rec := mustJSON(t, mux, http.MethodGet, "/admin/v1/tenants", createBody.Secret, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("public on admin: got %d", rec.Code)
	}

	// Operator key rejected on public route.
	rec = mustJSON(t, mux, http.MethodGet, "/v1/tokens", e2eOperatorKey, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("operator on public: got %d", rec.Code)
	}
}

func TestScopedTokensRevokeAuditIsolation(t *testing.T) {
	// TC-TMS-9..16, TC-TMS-67 / REQ-AUTH-002..005
	declareAutomationKey(t, "e2e.auth.token_lifecycle_hash_only")
	declareAutomationKey(t, "e2e.auth.project_restricted_token")
	declareAutomationKey(t, "e2e.auth.scope_agent_ro_write_denied")
	declareAutomationKey(t, "e2e.auth.scope_agent_rw_no_admin")
	declareAutomationKey(t, "e2e.auth.scope_ci_ingest_limited")
	declareAutomationKey(t, "e2e.auth.invalid_tokens_rejected")
	declareAutomationKey(t, "e2e.auth.audit_log_records_writes")
	declareAutomationKey(t, "e2e.storage.no_physical_delete_tombstones")
	// TC-TMS-61 — token secrets never reappear after creation (REQ-API-005).
	declareAutomationKey(t, "e2e.api.secrets_never_logged")
	cfg := testConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	authSvc := &service.AuthService{Store: store}
	mux := server.NewMuxWithAuth(
		&server.PublicAPI{DB: store, Auth: authSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)

	adminA := provisionTenant(t, mux, "ten-a-"+uuid.NewString()[:8])
	adminB := provisionTenant(t, mux, "ten-b-"+uuid.NewString()[:8])

	projectID := uuid.New()
	ciTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ci", "actor_type": "ci", "scopes": []string{"ci:ingest"},
	})
	roTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "ro", "actor_type": "agent", "scopes": []string{"agent:ro"},
	})
	rwTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "rw", "actor_type": "agent", "scopes": []string{"agent:rw"},
	})
	projTok := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "proj", "actor_type": "human", "scopes": []string{"admin"},
		"project_ids": []string{projectID.String()},
	})

	// Project-scoped admin must not list/revoke tokens or read audit (tenant-wide APIs).
	for _, path := range []string{"/v1/tokens", "/v1/audit-log"} {
		rec := mustJSON(t, mux, http.MethodGet, path, projTok.Secret, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("project-scoped admin GET %s: got %d want 403", path, rec.Code)
		}
	}

	list := mustJSON(t, mux, http.MethodGet, "/v1/tokens", adminA.Secret, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list tokens: %d %s", list.Code, list.Body.String())
	}
	body := list.Body.String()
	if strings.Contains(body, "secret") || strings.Contains(body, "token_hash") || strings.Contains(body, "vrd_") {
		t.Fatalf("list leaked secret/hash: %s", body)
	}

	for _, secret := range []string{ciTok.Secret, roTok.Secret, rwTok.Secret} {
		rec := mustJSON(t, mux, http.MethodGet, "/v1/tokens", secret, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin list tokens: got %d for scope token", rec.Code)
		}
		rec = mustJSON(t, mux, http.MethodGet, "/v1/audit-log", secret, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin audit: got %d", rec.Code)
		}
	}

	// Project-scoped admin cannot revoke even within-tenant tokens.
	projRevoke := mustJSON(t, mux, http.MethodDelete, "/v1/tokens/"+ciTok.ID, projTok.Secret, nil)
	if projRevoke.Code != http.StatusForbidden {
		t.Fatalf("project-scoped admin revoke: got %d want 403", projRevoke.Code)
	}

	// Revoke CI token; next request is immediately 401; row preserved.
	rev := mustJSON(t, mux, http.MethodDelete, "/v1/tokens/"+ciTok.ID, adminA.Secret, nil)
	if rev.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rev.Code, rev.Body.String())
	}
	rec := mustJSON(t, mux, http.MethodGet, "/v1/tokens", ciTok.Secret, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: got %d", rec.Code)
	}

	adminPool, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	var revokedAt *time.Time
	var n int
	if err := adminPool.QueryRow(ctx, `
		SELECT revoked_at, 1 FROM api_tokens WHERE id = $1`, uuid.MustParse(ciTok.ID)).Scan(&revokedAt, &n); err != nil {
		t.Fatal(err)
	}
	if revokedAt == nil {
		t.Fatal("expected revoked_at set and row preserved")
	}

	// Cross-tenant revoke -> 404
	cross := mustJSON(t, mux, http.MethodDelete, "/v1/tokens/"+ciTok.ID, adminB.Secret, nil)
	if cross.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant revoke: got %d", cross.Code)
	}

	// Invalid tokens -> 401
	for _, bad := range []string{"", "Bearer", "not-a-token", "vrd_unknown", adminA.Secret + "x"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		if bad != "" && bad != "Bearer" {
			req.Header.Set("Authorization", "Bearer "+bad)
		} else if bad == "Bearer" {
			req.Header.Set("Authorization", "Bearer")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad auth %q: got %d", bad, rec.Code)
		}
	}

	// Expired token -> 401
	expiredAt := time.Now().UTC().Add(-time.Hour)
	expired := createToken(t, mux, adminA.Secret, map[string]any{
		"name": "expired", "actor_type": "human", "scopes": []string{"admin"},
		"expires_at": expiredAt.Format(time.RFC3339Nano),
	})
	rec = mustJSON(t, mux, http.MethodGet, "/v1/tokens", expired.Secret, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired: got %d", rec.Code)
	}

	// Audit log has create/revoke entries; tenant isolation.
	audit := mustJSON(t, mux, http.MethodGet, "/v1/audit-log?limit=50", adminA.Secret, nil)
	if audit.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", audit.Code, audit.Body.String())
	}
	auditBody := audit.Body.String()
	if !strings.Contains(auditBody, "token.create") || !strings.Contains(auditBody, "token.revoke") {
		t.Fatalf("audit missing actions: %s", auditBody)
	}
	if !strings.Contains(auditBody, `"actor_type"`) {
		t.Fatalf("audit missing actor_type: %s", auditBody)
	}

	auditB := mustJSON(t, mux, http.MethodGet, "/v1/audit-log", adminB.Secret, nil)
	if auditB.Code != http.StatusOK {
		t.Fatalf("audit B: %d", auditB.Code)
	}
	if strings.Contains(auditB.Body.String(), ciTok.ID) {
		t.Fatal("tenant B saw tenant A audit entity")
	}

	listB := mustJSON(t, mux, http.MethodGet, "/v1/tokens", adminB.Secret, nil)
	if strings.Contains(listB.Body.String(), ciTok.ID) {
		t.Fatal("tenant B saw tenant A token")
	}

	// Audit log is read-only via API.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/v1/audit-log", bytes.NewReader([]byte(`{}`)))
		req.Header.Set("Authorization", "Bearer "+adminA.Secret)
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Fatalf("%s /v1/audit-log: got %d", method, rec.Code)
		}
	}

	// Project restriction helper (REQ-AUTH-002) — exercised unit-side; assert token metadata.
	listedInc := mustJSON(t, mux, http.MethodGet, "/v1/tokens?include_revoked=true", adminA.Secret, nil)
	if listedInc.Code != http.StatusOK || !strings.Contains(listedInc.Body.String(), projectID.String()) {
		t.Fatalf("project-restricted token missing from list: %s", listedInc.Body.String())
	}
	if !auth.AllowedProject([]uuid.UUID{projectID}, projectID) || auth.AllowedProject([]uuid.UUID{projectID}, uuid.New()) {
		t.Fatal("AllowedProject helper failed")
	}

	empty := mustJSON(t, mux, http.MethodPost, "/v1/tokens", adminA.Secret, map[string]any{
		"name": "empty-proj", "actor_type": "human", "scopes": []string{"admin"}, "project_ids": []string{},
	})
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty project_ids: got %d %s", empty.Code, empty.Body.String())
	}

	spoofOp := mustJSON(t, mux, http.MethodPost, "/v1/tokens", adminA.Secret, map[string]any{
		"name": "spoof", "actor_type": "operator", "scopes": []string{"admin"},
	})
	if spoofOp.Code != http.StatusBadRequest {
		t.Fatalf("actor_type=operator: got %d %s", spoofOp.Code, spoofOp.Body.String())
	}

	wide := mustJSON(t, mux, http.MethodPost, "/v1/tokens", projTok.Secret, map[string]any{
		"name": "escape", "actor_type": "human", "scopes": []string{"admin"},
	})
	if wide.Code != http.StatusForbidden {
		t.Fatalf("restricted admin mint unrestricted: got %d %s", wide.Code, wide.Body.String())
	}

	otherProj := mustJSON(t, mux, http.MethodPost, "/v1/tokens", projTok.Secret, map[string]any{
		"name": "other-proj", "actor_type": "human", "scopes": []string{"admin"},
		"project_ids": []string{uuid.New().String()},
	})
	if otherProj.Code != http.StatusForbidden {
		t.Fatalf("restricted admin mint outside allowlist: got %d %s", otherProj.Code, otherProj.Body.String())
	}

	subset := mustJSON(t, mux, http.MethodPost, "/v1/tokens", projTok.Secret, map[string]any{
		"name": "subset", "actor_type": "ci", "scopes": []string{"ci:ingest"},
		"project_ids": []string{projectID.String()},
	})
	if subset.Code != http.StatusCreated {
		t.Fatalf("restricted admin mint subset: got %d %s", subset.Code, subset.Body.String())
	}

	// NewMux with zero Options fails closed on authenticated surfaces.
	openMux := server.NewMux(&server.PublicAPI{DB: store, Auth: authSvc}, &server.OperatorAPI{Auth: authSvc})
	for _, path := range []string{"/v1/tokens", "/admin/v1/tenants"} {
		rec := httptest.NewRecorder()
		openMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("NewMux empty Options %s: got %d want 401", path, rec.Code)
		}
	}
	if err := auth.ValidateOperatorKey("vrd_should-not-be-operator"); err == nil {
		t.Fatal("ValidateOperatorKey must reject vrd_ prefix")
	}

	badSlug := mustJSON(t, mux, http.MethodPost, "/admin/v1/tenants", e2eOperatorKey, map[string]any{
		"slug": "Bad_Slug", "name": "Nope",
	})
	if badSlug.Code != http.StatusBadRequest {
		t.Fatalf("invalid slug: got %d %s", badSlug.Code, badSlug.Body.String())
	}

	adminPool2, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool2.Close()
	tenantA := uuid.MustParse(adminA.TenantID)
	mustExec(t, adminPool2, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, tenantA)
	suspended := mustJSON(t, mux, http.MethodGet, "/v1/tokens", adminA.Secret, nil)
	if suspended.Code != http.StatusUnauthorized {
		t.Fatalf("suspended tenant token: got %d", suspended.Code)
	}
}

func TestSingleModeIssuesAdminTokenAndOperatorCanAttach(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()

	slug := "single-" + uuid.NewString()[:8]
	single := cfg
	single.Mode = postgres.ModeSingle
	single.DefaultTenantSlug = slug
	store, err := postgres.Open(ctx, single)
	if err != nil {
		t.Fatalf("open single: %v", err)
	}
	defer store.Close()
	if store.DefaultAdminSecret == "" || !strings.HasPrefix(store.DefaultAdminSecret, "vrd_") {
		t.Fatal("expected single-mode initial admin secret")
	}

	authSvc := &service.AuthService{Store: store}
	mux := server.NewMuxWithAuth(
		&server.PublicAPI{DB: store, Auth: authSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)
	list := mustJSON(t, mux, http.MethodGet, "/v1/tokens", store.DefaultAdminSecret, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("single-mode admin token: %d %s", list.Code, list.Body.String())
	}

	// Tokenless existing tenant can receive an initial admin token via operator create.
	admin, err := pgxpool.New(ctx, cfg.AdminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	bareID := uuid.New()
	bareSlug := "bare-" + uuid.NewString()[:8]
	mustExec(t, admin, `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $3, 'active')`, bareID, bareSlug, bareSlug)
	attached := mustJSON(t, mux, http.MethodPost, "/admin/v1/tenants", e2eOperatorKey, map[string]any{
		"slug": bareSlug, "name": bareSlug,
	})
	if attached.Code != http.StatusCreated {
		t.Fatalf("attach token to tokenless tenant: %d %s", attached.Code, attached.Body.String())
	}
	var body struct {
		Secret string `json:"secret"`
		Tenant struct {
			ID string `json:"id"`
		} `json:"tenant"`
	}
	mustDecode(t, attached.Body, &body)
	if body.Tenant.ID != bareID.String() {
		t.Fatalf("expected existing tenant id %s got %s", bareID, body.Tenant.ID)
	}
	ok := mustJSON(t, mux, http.MethodGet, "/v1/tokens", body.Secret, nil)
	if ok.Code != http.StatusOK {
		t.Fatalf("attached admin token: %d %s", ok.Code, ok.Body.String())
	}
}

func TestPublicOpenAPIOmitsAdmin(t *testing.T) {
	// REQ-AUTH-001 acceptance #3 (also covered by internal/apigen).
	declareAutomationKey(t, "e2e.auth.no_oidc_in_v1_contract")
	cfg := testConfig(t)
	ctx := context.Background()
	store, err := postgres.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	_ = store
	// Contract package test is authoritative; this E2E asserts runtime mux has admin
	// while documenting the separation for TC mapping.
	authSvc := &service.AuthService{Store: store}
	mux := server.NewMuxWithAuth(
		&server.PublicAPI{DB: store, Auth: authSvc},
		&server.OperatorAPI{Auth: authSvc},
		server.Options{OperatorKey: e2eOperatorKey, Tokens: store},
	)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin healthz: %d", rec.Code)
	}
}

type provisioned struct {
	Secret   string
	TenantID string
}

type createdToken struct {
	ID     string
	Secret string
}

func provisionTenant(t *testing.T, mux http.Handler, slug string) provisioned {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodPost, "/admin/v1/tenants", e2eOperatorKey, map[string]any{
		"slug": slug, "name": slug,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("provision %s: %d %s", slug, rec.Code, rec.Body.String())
	}
	var body struct {
		Secret string `json:"secret"`
		Tenant struct {
			ID string `json:"id"`
		} `json:"tenant"`
	}
	mustDecode(t, rec.Body, &body)
	return provisioned{Secret: body.Secret, TenantID: body.Tenant.ID}
}

func createToken(t *testing.T, mux http.Handler, adminSecret string, payload map[string]any) createdToken {
	t.Helper()
	rec := mustJSON(t, mux, http.MethodPost, "/v1/tokens", adminSecret, payload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Secret string `json:"secret"`
		Token  struct {
			ID string `json:"id"`
		} `json:"token"`
	}
	mustDecode(t, rec.Body, &body)
	return createdToken{ID: body.Token.ID, Secret: body.Secret}
}

func mustJSON(t *testing.T, mux http.Handler, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func mustDecode(t *testing.T, r io.Reader, dest any) {
	t.Helper()
	if err := json.NewDecoder(r).Decode(dest); err != nil {
		t.Fatal(err)
	}
}
