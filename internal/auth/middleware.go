package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TokenLookup resolves a hashed bearer secret to a token row (pre-tenant).
type TokenLookup interface {
	LookupTokenByHash(ctx context.Context, tokenHash string) (*TokenRecord, error)
	TouchTokenLastUsed(ctx context.Context, tenantID, tokenID uuid.UUID, at time.Time) error
}

// TokenRecord is the auth-relevant projection of an api_tokens row.
type TokenRecord struct {
	TenantID   uuid.UUID
	ID         uuid.UUID
	Name       string
	ActorType  ActorType
	Scopes     []Scope
	ProjectIDs []uuid.UUID
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
}

// MiddlewareConfig configures HTTP authentication.
type MiddlewareConfig struct {
	OperatorKey string
	Tokens      TokenLookup
	Now         func() time.Time
}

// Middleware authenticates public (/v1/*), MCP (/mcp), and operator (/admin/*) routes.
// Health probes stay unauthenticated. Public vrd_ tokens are rejected on
// operator routes and the operator key is rejected on public/MCP routes.
// OperatorKey must not use the vrd_ prefix (see ValidateOperatorKey); a
// vrd_-prefixed configured key authenticates neither surface.
func Middleware(cfg MiddlewareConfig) func(http.Handler) http.Handler {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	// Trim before prefix check/storage so whitespace-padded " vrd_..." cannot
	// slip past LooksLikeAPIToken and authenticate as an operator secret.
	opKey := strings.TrimSpace(cfg.OperatorKey)
	if LooksLikeAPIToken(opKey) {
		opKey = ""
	}
	opKeyBytes := []byte(opKey)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if isPublicHealth(path) || isOperatorHealth(path) {
				next.ServeHTTP(w, r)
				return
			}

			raw, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok {
				writeUnauthorized(w)
				return
			}

			switch {
			case strings.HasPrefix(path, "/admin/"):
				if LooksLikeAPIToken(raw) || len(opKeyBytes) == 0 || !constantTimeEqualString(raw, opKey) {
					writeUnauthorized(w)
					return
				}
				p := &Principal{Operator: true, Name: "operator", ActorType: ActorOperator}
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
				return

			case strings.HasPrefix(path, "/v1/"), isMCPPath(path):
				if !LooksLikeAPIToken(raw) || constantTimeEqualString(raw, opKey) {
					writeUnauthorized(w)
					return
				}
				if cfg.Tokens == nil {
					writeUnauthorized(w)
					return
				}
				rec, err := cfg.Tokens.LookupTokenByHash(r.Context(), HashSecret(raw))
				if err != nil {
					writeUnavailable(w)
					return
				}
				// Unknown, revoked, and expired tokens share this miss path: the SQL
				// helper returns no row for revoked/expired, matching unknown hashes.
				if rec == nil {
					writeUnauthorized(w)
					return
				}
				// Defense-in-depth for non-SQL TokenLookup implementations (unit tests).
				if rec.RevokedAt != nil || (rec.ExpiresAt != nil && !rec.ExpiresAt.After(now())) {
					writeUnauthorized(w)
					return
				}
				if err := cfg.Tokens.TouchTokenLastUsed(r.Context(), rec.TenantID, rec.ID, now().UTC()); err != nil {
					// Never log bearer secrets — only non-sensitive token metadata.
					slog.Warn("touch token last_used_at failed",
						"err", err,
						"token_id", rec.ID,
						"tenant_id", rec.TenantID,
					)
				}
				p := &Principal{
					TenantID:   rec.TenantID,
					TokenID:    rec.ID,
					Name:       rec.Name,
					ActorType:  rec.ActorType,
					Scopes:     rec.Scopes,
					ProjectIDs: rec.ProjectIDs,
				}
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
				return

			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

func isPublicHealth(path string) bool {
	return path == "/healthz" || path == "/readyz"
}

func isOperatorHealth(path string) bool {
	return path == "/admin/v1/healthz"
}

func isMCPPath(path string) bool {
	return path == "/mcp" || strings.HasPrefix(path, "/mcp/")
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if tok == "" {
		return "", false
	}
	return tok, true
}

func constantTimeEqualString(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	// Hash both sides so length differences do not short-circuit comparison.
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  "Unauthorized",
		"status": http.StatusUnauthorized,
	})
}

func writeUnavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  "Service Unavailable",
		"status": http.StatusServiceUnavailable,
	})
}

// WriteForbidden writes a 403 problem details body.
func WriteForbidden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  "Forbidden",
		"status": http.StatusForbidden,
	})
}
