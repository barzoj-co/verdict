package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Mode selects single-tenant or multi-tenant deployment without code changes.
type Mode string

const (
	// ModeMulti is the default hosted multi-tenant deployment.
	ModeMulti Mode = "multi"
	// ModeSingle runs one logical tenant configured by DefaultTenantSlug.
	ModeSingle Mode = "single"
)

// ParseMode maps VERDICT_MODE to a Mode. Empty defaults to multi; unknown values error.
func ParseMode(raw string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ModeMulti):
		return ModeMulti, nil
	case string(ModeSingle):
		return ModeSingle, nil
	default:
		return "", fmt.Errorf("postgres: unknown VERDICT_MODE %q (want multi or single)", strings.TrimSpace(raw))
	}
}

// DefaultTenantID returns the deterministic UUID used for a single-tenant slug.
func DefaultTenantID(slug string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("verdict.tenant."+slug))
}

// EnsureDefaultTenant upserts the configured single-tenant row using the app role.
// No-op when Mode != ModeSingle.
func (s *Store) EnsureDefaultTenant(ctx context.Context, mode Mode, slug string) (uuid.UUID, error) {
	if mode != ModeSingle {
		return uuid.Nil, nil
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return uuid.Nil, fmt.Errorf("postgres: VERDICT_DEFAULT_TENANT_SLUG is required in single mode")
	}
	if s == nil || s.pool == nil {
		return uuid.Nil, fmt.Errorf("postgres: store is not open")
	}

	tenantID := DefaultTenantID(slug)
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO tenants (id, slug, name, status)
			VALUES ($1, $2, $3, 'active')
			ON CONFLICT (id) DO UPDATE
			SET slug = EXCLUDED.slug,
			    name = EXCLUDED.name,
			    status = 'active',
			    deleted_at = NULL,
			    deleted_by = NULL`,
			tenantID, slug, slug)
		return err
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("postgres: ensure default tenant: %w", err)
	}
	return tenantID, nil
}
