package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

type stubDB struct {
	err error
}

func (s stubDB) Ping(ctx context.Context) error {
	_ = ctx
	return s.err
}

func TestNewServer(t *testing.T) {
	t.Parallel()
	srv := NewServer(":0", http.NewServeMux())
	if srv.Addr != ":0" {
		t.Fatalf("addr: %q", srv.Addr)
	}
	if srv.ReadHeaderTimeout == 0 || srv.WriteTimeout == 0 {
		t.Fatal("expected timeouts to be set")
	}
}

func TestHealthzAndReadyz(t *testing.T) {
	t.Parallel()

	mux := NewMux(&PublicAPI{DB: stubDB{}}, &OperatorAPI{})

	t.Run("healthz", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status: got %d", rec.Code)
		}
		var body publicapi.VerdictCommonHealthStatus
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Status != publicapi.Ok {
			t.Fatalf("status body: got %q", body.Status)
		}
	})

	t.Run("readyz_ok", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status: got %d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("readyz_down", func(t *testing.T) {
		t.Parallel()
		down := NewMux(&PublicAPI{DB: stubDB{err: errors.New("db down")}}, &OperatorAPI{})
		rec := httptest.NewRecorder()
		down.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status: got %d", rec.Code)
		}
	})

	t.Run("readyz_nil_db", func(t *testing.T) {
		t.Parallel()
		down := NewMux(&PublicAPI{DB: nil}, &OperatorAPI{})
		rec := httptest.NewRecorder()
		down.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status: got %d", rec.Code)
		}
	})

	t.Run("admin_healthz", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status: got %d", rec.Code)
		}
	})

	t.Run("empty_options_fails_closed", func(t *testing.T) {
		t.Parallel()
		// Zero Options still wraps auth middleware: unauthenticated API calls are 401.
		for _, path := range []string{"/v1/tokens", "/admin/v1/tenants", "/mcp"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s without auth: got %d want 401", path, rec.Code)
			}
		}
	})
}

type boomListProjectsStore struct {
	catalogHandlerStore
}

func (f *boomListProjectsStore) ListProjects(context.Context, uuid.UUID, bool, bool, []uuid.UUID) ([]postgres.Project, error) {
	return nil, errors.New(`postgres: relation "secret_table" does not exist (SQLSTATE 42P01)`)
}

func TestInternalErrorDoesNotLeakDriverDetails(t *testing.T) {
	t.Parallel()

	catalog := &service.CatalogService{Store: &boomListProjectsStore{}}
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: uuid.New(), ID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}}
	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Catalog: catalog},
		&OperatorAPI{},
		Options{OperatorKey: "op-key", Tokens: lookup},
	)

	req := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d want 500 body=%s", rec.Code, rec.Body.String())
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/problem+json") {
		t.Fatalf("Content-Type: got %q want application/problem+json", ct)
	}

	body := rec.Body.String()
	for _, leak := range []string{"postgres", "secret_table", "42P01"} {
		if strings.Contains(body, leak) {
			t.Fatalf("response leaked %q: %s", leak, body)
		}
	}

	var problem publicapi.VerdictCommonProblemDetails
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&problem); err != nil {
		t.Fatalf("decode ProblemDetails: %v body=%s", err, body)
	}
	if problem.Status != 500 {
		t.Fatalf("problem.status: got %d want 500", problem.Status)
	}
	if problem.Title != "Internal Server Error" {
		t.Fatalf("problem.title: got %q", problem.Title)
	}
	if problem.Type == "" {
		t.Fatal("problem.type must be set")
	}
	if problem.Detail == nil || strings.TrimSpace(*problem.Detail) == "" {
		t.Fatal("expected generic safe detail")
	}
	if strings.Contains(strings.ToLower(*problem.Detail), "postgres") {
		t.Fatalf("detail leaked internals: %q", *problem.Detail)
	}
}

func TestRequestErrorReturnsProblemDetails(t *testing.T) {
	t.Parallel()

	catalog := &service.CatalogService{Store: &catalogHandlerStore{}}
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	lookup := &handlerTokenLookup{rec: &auth.TokenRecord{
		TenantID: uuid.New(), ID: uuid.New(), Name: "admin", ActorType: auth.ActorHuman,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}}
	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}, Catalog: catalog},
		&OperatorAPI{},
		Options{OperatorKey: "op-key", Tokens: lookup},
	)

	req := httptest.NewRequest(http.MethodPost, "/v1/projects", strings.NewReader(`{"key":`))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: got %d want 400 body=%s", rec.Code, rec.Body.String())
	}
	ct := rec.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/problem+json") {
		t.Fatalf("Content-Type: got %q want application/problem+json", ct)
	}
	body := rec.Body.String()
	if strings.Contains(body, "can't decode") || strings.Contains(body, "invalid character") {
		t.Fatalf("response leaked raw decode error: %s", body)
	}
	var problem publicapi.VerdictCommonProblemDetails
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&problem); err != nil {
		t.Fatalf("decode ProblemDetails: %v body=%s", err, body)
	}
	if problem.Status != 400 || problem.Title != "Bad Request" {
		t.Fatalf("problem: %+v", problem)
	}
}

func TestWriteProblemDetailsShape(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	writeProblemDetails(rec, http.StatusInternalServerError, "Internal Server Error", "an unexpected error occurred")
	if rec.Code != 500 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), problemContentType) {
		t.Fatalf("ct %q", rec.Header().Get("Content-Type"))
	}
}

type boomAuthStore struct{}

func (boomAuthStore) OperatorCreateTenant(context.Context, string, string, string, string) (*postgres.CreateTenantResult, error) {
	return nil, errors.New("unused")
}
func (boomAuthStore) OperatorListTenants(context.Context, bool) ([]postgres.Tenant, error) {
	return nil, errors.New(`postgres: relation "secret_table" does not exist (SQLSTATE 42P01)`)
}
func (boomAuthStore) OperatorGetTenant(context.Context, uuid.UUID) (*postgres.Tenant, error) {
	return nil, errors.New("unused")
}
func (boomAuthStore) CreateToken(context.Context, uuid.UUID, postgres.CreateTokenInput, string, string) (*postgres.APIToken, error) {
	return nil, errors.New("unused")
}
func (boomAuthStore) ListTokens(context.Context, uuid.UUID, bool) ([]postgres.APIToken, error) {
	return nil, errors.New("unused")
}
func (boomAuthStore) RevokeToken(context.Context, uuid.UUID, uuid.UUID, string, string) error {
	return errors.New("unused")
}
func (boomAuthStore) ListAuditLog(context.Context, uuid.UUID, postgres.ListAuditLogParams) ([]postgres.AuditEntry, string, error) {
	return nil, "", errors.New("unused")
}

func TestOperatorInternalErrorDoesNotLeakDriverDetails(t *testing.T) {
	t.Parallel()

	mux := NewMuxWithAuth(
		&PublicAPI{DB: stubDB{}},
		&OperatorAPI{Auth: &service.AuthService{Store: boomAuthStore{}}},
		Options{OperatorKey: "op-secret-key"},
	)

	req := httptest.NewRequest(http.MethodGet, "/admin/v1/tenants", nil)
	req.Header.Set("Authorization", "Bearer op-secret-key")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d want 500 body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/problem+json") {
		t.Fatalf("Content-Type: got %q", rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, leak := range []string{"postgres", "secret_table", "42P01"} {
		if strings.Contains(body, leak) {
			t.Fatalf("operator response leaked %q: %s", leak, body)
		}
	}
}
