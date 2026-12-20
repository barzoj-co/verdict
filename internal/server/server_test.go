package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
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
