package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrInvalidCursor indicates a non-empty pagination cursor that cannot be
// decoded or does not resolve to a row visible under the caller's tenant RLS.
var ErrInvalidCursor = errors.New("postgres: invalid cursor")

// ResolveUUIDCursor parses a non-empty UUID cursor and scans columns from
// lookupQuery (which must take the cursor id as $1).
// An empty cursor returns ok=false with no error.
// A malformed UUID or missing/invisible row returns ErrInvalidCursor.
func ResolveUUIDCursor(ctx context.Context, tx pgx.Tx, cursor, lookupQuery string, dest ...any) (id uuid.UUID, ok bool, err error) {
	if cursor == "" {
		return uuid.Nil, false, nil
	}
	id, err = uuid.Parse(cursor)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("%w", ErrInvalidCursor)
	}
	err = tx.QueryRow(ctx, lookupQuery, id).Scan(dest...)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, false, fmt.Errorf("%w", ErrInvalidCursor)
		}
		return uuid.Nil, false, err
	}
	return id, true, nil
}

// RequireVisibleID verifies that id is visible under the current tenant RLS
// via lookupQuery (SELECT … WHERE id = $1). Missing/invisible → ErrInvalidCursor.
func RequireVisibleID(ctx context.Context, tx pgx.Tx, lookupQuery string, id uuid.UUID) error {
	var seen uuid.UUID
	err := tx.QueryRow(ctx, lookupQuery, id).Scan(&seen)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w", ErrInvalidCursor)
		}
		return err
	}
	return nil
}
