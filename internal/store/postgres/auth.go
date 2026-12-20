package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/barzoj-co/verdict/internal/auth"
)

// ErrNotFound indicates a missing row within the caller's tenant.
var ErrNotFound = errors.New("postgres: not found")

// ErrConflict indicates a uniqueness conflict (e.g. tenant slug).
var ErrConflict = errors.New("postgres: conflict")

// ErrVersionConflict indicates a stale optimistic-concurrency version.
var ErrVersionConflict = errors.New("postgres: version conflict")

// Tenant is an operator-managed tenant registry row.
type Tenant struct {
	ID        uuid.UUID
	Slug      string
	Name      string
	Status    string
	CreatedAt time.Time
	DeletedAt *time.Time
}

// APIToken is api_tokens metadata (never includes secret or hash).
type APIToken struct {
	TenantID   uuid.UUID
	ID         uuid.UUID
	Name       string
	ActorType  string
	Scopes     []string
	ProjectIDs []uuid.UUID
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
}

// AuditEntry is an append-only audit_log row.
type AuditEntry struct {
	ID         uuid.UUID
	TenantID   uuid.UUID
	Actor      string
	ActorType  string
	Action     string
	EntityType string
	EntityID   string
	Details    map[string]any
	CreatedAt  time.Time
}

// CreateTenantResult is returned by OperatorCreateTenant.
type CreateTenantResult struct {
	Tenant Tenant
	Token  APIToken
}

// LookupTokenByHash uses the SECURITY DEFINER helper (works before app.tenant_id is set).
func (s *Store) LookupTokenByHash(ctx context.Context, tokenHash string) (*auth.TokenRecord, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("postgres: store is not open")
	}
	var (
		rec        auth.TokenRecord
		actorType  string
		scopes     []string
		projectIDs []uuid.UUID
	)
	err := s.pool.QueryRow(ctx, `
		SELECT tenant_id, id, name, actor_type, scopes, project_ids, expires_at, revoked_at
		FROM lookup_api_token_by_hash($1)`, tokenHash).Scan(
		&rec.TenantID,
		&rec.ID,
		&rec.Name,
		&actorType,
		&scopes,
		&projectIDs,
		&rec.ExpiresAt,
		&rec.RevokedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: lookup token: %w", err)
	}
	at, err := auth.ParseActorType(actorType)
	if err != nil {
		return nil, err
	}
	rec.ActorType = at
	for _, raw := range scopes {
		sc, err := auth.ParseScope(raw)
		if err != nil {
			return nil, err
		}
		rec.Scopes = append(rec.Scopes, sc)
	}
	// Preserve NULL vs empty: NULL stays nil (unrestricted); empty array stays non-nil.
	rec.ProjectIDs = projectIDs
	return &rec, nil
}

// TouchTokenLastUsed updates last_used_at inside a tenant-scoped transaction.
func (s *Store) TouchTokenLastUsed(ctx context.Context, tenantID, tokenID uuid.UUID, at time.Time) error {
	return s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE api_tokens
			SET last_used_at = $2
			WHERE id = $1 AND revoked_at IS NULL`, tokenID, at)
		return err
	})
}

// OperatorCreateTenant provisions a tenant and initial admin token via SECURITY DEFINER.
func (s *Store) OperatorCreateTenant(ctx context.Context, slug, name, tokenHash, tokenName string) (*CreateTenantResult, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("postgres: store is not open")
	}
	var (
		out            CreateTenantResult
		tokenScopes    []string
		tokenProjectID []uuid.UUID
	)
	err := s.pool.QueryRow(ctx, `
		SELECT
			tenant_id, tenant_slug, tenant_name, tenant_status, tenant_created_at, tenant_deleted_at,
			token_id, token_name, token_actor_type, token_scopes, token_project_ids,
			token_created_at, token_expires_at, token_revoked_at, token_last_used_at
		FROM operator_create_tenant($1, $2, $3, $4)`,
		slug, name, tokenHash, tokenName,
	).Scan(
		&out.Tenant.ID, &out.Tenant.Slug, &out.Tenant.Name, &out.Tenant.Status, &out.Tenant.CreatedAt, &out.Tenant.DeletedAt,
		&out.Token.ID, &out.Token.Name, &out.Token.ActorType, &tokenScopes, &tokenProjectID,
		&out.Token.CreatedAt, &out.Token.ExpiresAt, &out.Token.RevokedAt, &out.Token.LastUsedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("postgres: create tenant: %w", err)
	}
	out.Token.TenantID = out.Tenant.ID
	out.Token.Scopes = tokenScopes
	out.Token.ProjectIDs = tokenProjectID
	return &out, nil
}

// OperatorListTenants lists tenants via SECURITY DEFINER (cross-tenant).
func (s *Store) OperatorListTenants(ctx context.Context, includeDeleted bool) ([]Tenant, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("postgres: store is not open")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, slug, name, status, created_at, deleted_at
		FROM operator_list_tenants($1)`, includeDeleted)
	if err != nil {
		return nil, fmt.Errorf("postgres: list tenants: %w", err)
	}
	defer rows.Close()

	var out []Tenant
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Status, &t.CreatedAt, &t.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// OperatorGetTenant fetches one tenant via SECURITY DEFINER.
func (s *Store) OperatorGetTenant(ctx context.Context, tenantID uuid.UUID) (*Tenant, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("postgres: store is not open")
	}
	var t Tenant
	err := s.pool.QueryRow(ctx, `
		SELECT id, slug, name, status, created_at, deleted_at
		FROM operator_get_tenant($1)`, tenantID).Scan(
		&t.ID, &t.Slug, &t.Name, &t.Status, &t.CreatedAt, &t.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: get tenant: %w", err)
	}
	return &t, nil
}

// CreateTokenInput is the payload for CreateToken.
type CreateTokenInput struct {
	Name       string
	ActorType  string
	Scopes     []string
	ProjectIDs []uuid.UUID
	ExpiresAt  *time.Time
	TokenHash  string
	CreatedBy  string
}

// CreateToken inserts a token and audit row in one tenant transaction.
func (s *Store) CreateToken(ctx context.Context, tenantID uuid.UUID, in CreateTokenInput, actor string, actorType string) (*APIToken, error) {
	var out APIToken
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out.ID = uuid.New()
		out.TenantID = tenantID
		out.Name = in.Name
		out.ActorType = in.ActorType
		out.Scopes = in.Scopes
		out.ProjectIDs = in.ProjectIDs
		out.ExpiresAt = in.ExpiresAt
		err := tx.QueryRow(ctx, `
			INSERT INTO api_tokens (
				tenant_id, id, name, prefix, token_hash, scopes, actor_type,
				project_ids, created_at, created_by, expires_at
			) VALUES (
				$1, $2, $3, 'vrd_', $4, $5, $6, $7, now(), $8, $9
			)
			RETURNING created_at`,
			tenantID, out.ID, in.Name, in.TokenHash, in.Scopes, in.ActorType,
			nullableUUIDArray(in.ProjectIDs), in.CreatedBy, in.ExpiresAt,
		).Scan(&out.CreatedAt)
		if err != nil {
			return err
		}
		details, _ := json.Marshal(map[string]any{
			"name":        in.Name,
			"scopes":      in.Scopes,
			"actor_type":  in.ActorType,
			"project_ids": in.ProjectIDs,
		})
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_log (tenant_id, actor, actor_type, action, entity_type, entity_id, details)
			VALUES ($1, $2, $3, 'token.create', 'api_token', $4, $5::jsonb)`,
			tenantID, actor, actorType, out.ID.String(), string(details),
		)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: create token: %w", err)
	}
	return &out, nil
}

// ListTokens lists tokens for a tenant.
func (s *Store) ListTokens(ctx context.Context, tenantID uuid.UUID, includeRevoked bool) ([]APIToken, error) {
	var out []APIToken
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, name, actor_type, scopes, project_ids, created_at, expires_at, revoked_at, last_used_at
			FROM api_tokens
			WHERE ($1 OR revoked_at IS NULL)
			ORDER BY created_at ASC, id ASC`, includeRevoked)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t APIToken
			t.TenantID = tenantID
			if err := rows.Scan(
				&t.ID, &t.Name, &t.ActorType, &t.Scopes, &t.ProjectIDs,
				&t.CreatedAt, &t.ExpiresAt, &t.RevokedAt, &t.LastUsedAt,
			); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: list tokens: %w", err)
	}
	return out, nil
}

// RevokeToken soft-revokes a token and writes an audit entry.
func (s *Store) RevokeToken(ctx context.Context, tenantID, tokenID uuid.UUID, actor string, actorType string) error {
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE api_tokens
			SET revoked_at = now(), revoked_by = $2
			WHERE id = $1 AND revoked_at IS NULL`, tokenID, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// Distinguish missing vs already-revoked: either way API returns 404 for unknown,
			// but already-revoked in-tenant should still 204? Spec says soft-revoke; missing -> 404.
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM api_tokens WHERE id = $1)`, tokenID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			// Already revoked: treat as success (idempotent) without duplicate audit.
			return nil
		}
		details, _ := json.Marshal(map[string]any{"revoked_by": actor})
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_log (tenant_id, actor, actor_type, action, entity_type, entity_id, details)
			VALUES ($1, $2, $3, 'token.revoke', 'api_token', $4, $5::jsonb)`,
			tenantID, actor, actorType, tokenID.String(), string(details),
		)
		return err
	})
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("postgres: revoke token: %w", err)
	}
	return nil
}

// ListAuditLogParams filters and paginates audit entries.
type ListAuditLogParams struct {
	Limit      int
	Offset     int
	Cursor     string
	EntityType string
	Action     string
}

// ListAuditLog returns tenant-scoped audit entries (read-only).
func (s *Store) ListAuditLog(ctx context.Context, tenantID uuid.UUID, p ListAuditLogParams) ([]AuditEntry, string, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	var (
		out        []AuditEntry
		nextCursor string
	)
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		offset := p.Offset
		if p.Cursor != "" {
			if parsed, err := uuid.Parse(p.Cursor); err == nil {
				// Cursor is the last seen audit id; fetch rows after that created_at/id.
				var createdAt time.Time
				cerr := tx.QueryRow(ctx, `SELECT created_at FROM audit_log WHERE id = $1`, parsed).Scan(&createdAt)
				if cerr == nil {
					rows, err := tx.Query(ctx, `
						SELECT id, actor, actor_type, action, entity_type, entity_id, details, created_at
						FROM audit_log
						WHERE ($1 = '' OR entity_type = $1)
						  AND ($2 = '' OR action = $2)
						  AND (created_at, id) < ($3, $4)
						ORDER BY created_at DESC, id DESC
						LIMIT $5`,
						p.EntityType, p.Action, createdAt, parsed, p.Limit+1,
					)
					if err != nil {
						return err
					}
					defer rows.Close()
					return scanAuditRows(rows, p.Limit, &out, &nextCursor)
				}
			}
		}
		rows, err := tx.Query(ctx, `
			SELECT id, actor, actor_type, action, entity_type, entity_id, details, created_at
			FROM audit_log
			WHERE ($1 = '' OR entity_type = $1)
			  AND ($2 = '' OR action = $2)
			ORDER BY created_at DESC, id DESC
			OFFSET $3
			LIMIT $4`,
			p.EntityType, p.Action, offset, p.Limit+1,
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		return scanAuditRows(rows, p.Limit, &out, &nextCursor)
	})
	if err != nil {
		return nil, "", fmt.Errorf("postgres: list audit log: %w", err)
	}
	return out, nextCursor, nil
}

func scanAuditRows(rows pgx.Rows, limit int, out *[]AuditEntry, nextCursor *string) error {
	for rows.Next() {
		var e AuditEntry
		var details []byte
		if err := rows.Scan(&e.ID, &e.Actor, &e.ActorType, &e.Action, &e.EntityType, &e.EntityID, &details, &e.CreatedAt); err != nil {
			return err
		}
		if len(details) > 0 {
			_ = json.Unmarshal(details, &e.Details)
		}
		*out = append(*out, e)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(*out) > limit {
		last := (*out)[limit-1]
		*nextCursor = last.ID.String()
		*out = (*out)[:limit]
	}
	return nil
}

func nullableUUIDArray(ids []uuid.UUID) any {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
