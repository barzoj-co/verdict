package postgres

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func insertAudit(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, actor, actorType, action, entityType, entityID string, details map[string]any) error {
	var detailsJSON any
	if details != nil {
		b, err := json.Marshal(details)
		if err != nil {
			return err
		}
		detailsJSON = string(b)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_log (tenant_id, actor, actor_type, action, entity_type, entity_id, details)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7::jsonb, '{}'::jsonb))`,
		tenantID, actor, actorType, action, entityType, entityID, detailsJSON,
	)
	return err
}
