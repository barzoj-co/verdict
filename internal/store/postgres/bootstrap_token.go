package postgres

import (
	"context"
	"fmt"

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
	var n int
	err := s.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&n)
	})
	if err != nil {
		return "", fmt.Errorf("postgres: count default tenant tokens: %w", err)
	}
	if n > 0 {
		return "", nil
	}
	secret, err := auth.GenerateSecret()
	if err != nil {
		return "", err
	}
	if _, err := s.OperatorCreateTenant(ctx, slug, slug, auth.HashSecret(secret), "initial-admin"); err != nil {
		return "", fmt.Errorf("postgres: issue single-mode admin token: %w", err)
	}
	return secret, nil
}
