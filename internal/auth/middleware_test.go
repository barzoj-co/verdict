package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
)

type memTokens struct {
	byHash   map[string]*auth.TokenRecord
	err      error
	touchErr error
	touched  int
}

func (m *memTokens) LookupTokenByHash(_ context.Context, tokenHash string) (*auth.TokenRecord, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.byHash[tokenHash], nil
}

func (m *memTokens) TouchTokenLastUsed(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	m.touched++
	return m.touchErr
}

func TestMiddlewareOperatorAndPublicSeparation(t *testing.T) {
	t.Parallel()
	secret, err := auth.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	tenantID := uuid.New()
	tokenID := uuid.New()
	tokens := &memTokens{byHash: map[string]*auth.TokenRecord{
		auth.HashSecret(secret): {
			TenantID:  tenantID,
			ID:        tokenID,
			Name:      "admin",
			ActorType: auth.ActorHuman,
			Scopes:    []auth.Scope{auth.ScopeAdmin},
		},
	}}
	const opKey = "test-operator-key-not-a-token"
	h := auth.Middleware(auth.MiddlewareConfig{
		OperatorKey: opKey,
		Tokens:      tokens,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Reset shared fixture state so subtests do not depend on prior mutations.
	resetFixture := func() {
		tokens.byHash[auth.HashSecret(secret)] = &auth.TokenRecord{
			TenantID:  tenantID,
			ID:        tokenID,
			Name:      "admin",
			ActorType: auth.ActorHuman,
			Scopes:    []auth.Scope{auth.ScopeAdmin},
		}
		tokens.err = nil
		tokens.touchErr = nil
	}

	t.Run("healthz_open", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("public_token_on_admin_401", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/v1/tenants", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("operator_key_on_public_401", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+opKey)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("operator_key_ok", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/v1/tenants", nil)
		req.Header.Set("Authorization", "Bearer "+opKey)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("public_token_ok", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("mcp_token_ok", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("mcp_missing_token_401", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("mcp_operator_key_401", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+opKey)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("revoked_401", func(t *testing.T) {
		resetFixture()
		now := time.Now()
		revoked := now.Add(-time.Minute)
		tokens.byHash[auth.HashSecret(secret)].RevokedAt = &revoked
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("lookup_error_503", func(t *testing.T) {
		resetFixture()
		tokens.err = errors.New("db down")
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("touch_error_still_200", func(t *testing.T) {
		resetFixture()
		tokens.touchErr = errors.New("touch failed")
		before := tokens.touched
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d", rec.Code)
		}
		if tokens.touched != before+1 {
			t.Fatalf("expected touch attempt, touched=%d", tokens.touched)
		}
	})

	t.Run("unknown_token_401", func(t *testing.T) {
		resetFixture()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer vrd_unknown_token_value")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})

	t.Run("expired_401", func(t *testing.T) {
		resetFixture()
		past := time.Now().Add(-time.Hour)
		tokens.byHash[auth.HashSecret(secret)].ExpiresAt = &past
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d", rec.Code)
		}
	})
}

func TestMiddlewareRejectsVrdPrefixedOperatorKey(t *testing.T) {
	t.Parallel()
	for _, badOp := range []string{
		"vrd_misconfigured-operator-key",
		"  vrd_padded-misconfigured-operator-key  ",
	} {
		h := auth.Middleware(auth.MiddlewareConfig{
			OperatorKey: badOp,
			Tokens:      &memTokens{byHash: map[string]*auth.TokenRecord{}},
		})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/v1/tenants", nil)
		req.Header.Set("Authorization", "Bearer "+badOp)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("vrd_ operator key %q on admin: got %d", badOp, rec.Code)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/tokens", nil)
		req.Header.Set("Authorization", "Bearer "+badOp)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("vrd_ operator key %q on public: got %d", badOp, rec.Code)
		}
	}
}
