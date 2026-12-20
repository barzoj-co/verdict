package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/barzoj-co/verdict/internal/auth"
)

// ensureSingleModeAdminToken issues an initial admin token when the default
// tenant has none. The returned secret is empty when a token already exists.
func (s *Store) ensureSingleModeAdminToken(ctx context.Context, tenantID uuid.UUID, slug string) (string, error) {
	if s == nil || s.pool == nil {
		return "", fmt.Errorf("postgres: store is not open")
	}
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return "", fmt.Errorf("postgres: VERDICT_DEFAULT_TENANT_SLUG is required in single mode")
	}

	n, err := s.countTenantTokens(ctx, tenantID)
	if err != nil {
		return "", err
	}
	if n > 0 {
		return "", nil
	}
	secret, err := auth.GenerateSecret()
	if err != nil {
		return "", err
	}
	if _, err := s.OperatorCreateTenant(ctx, slug, slug, auth.HashSecret(secret), "initial-admin"); err != nil {
		if errors.Is(err, ErrConflict) {
			// Another starter won the race and already issued the initial token.
			n, countErr := s.countTenantTokens(ctx, tenantID)
			if countErr != nil {
				return "", countErr
			}
			if n > 0 {
				return "", nil
			}
		}
		return "", fmt.Errorf("postgres: issue single-mode admin token: %w", err)
	}
	return secret, nil
}

func (s *Store) countTenantTokens(ctx context.Context, tenantID uuid.UUID) (int, error) {
	var n int
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&n)
	})
	if err != nil {
		return 0, fmt.Errorf("postgres: count default tenant tokens: %w", err)
	}
	return n, nil
}
