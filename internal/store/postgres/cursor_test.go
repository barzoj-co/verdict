package postgres

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestResolveUUIDCursorEmpty(t *testing.T) {
	t.Parallel()
	id, ok, err := ResolveUUIDCursor(t.Context(), nil, "", `SELECT 1`, new(int))
	if err != nil || ok || id != uuid.Nil {
		t.Fatalf("empty cursor: id=%v ok=%v err=%v", id, ok, err)
	}
}

func TestResolveUUIDCursorMalformed(t *testing.T) {
	t.Parallel()
	_, ok, err := ResolveUUIDCursor(t.Context(), nil, "not-a-uuid", `SELECT 1`, new(int))
	if ok || !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("malformed: ok=%v err=%v", ok, err)
	}
}
