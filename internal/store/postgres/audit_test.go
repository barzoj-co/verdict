package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type boomJSON struct{}

func (boomJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New("marshal boom")
}

func TestInsertAuditPropagatesMarshalError(t *testing.T) {
	t.Parallel()
	err := insertAudit(
		context.Background(),
		nil, // unused when marshal fails first
		uuid.New(),
		"actor",
		"human",
		"token.create",
		"api_token",
		uuid.New().String(),
		map[string]any{"bad": boomJSON{}},
	)
	if err == nil || !strings.Contains(err.Error(), "marshal boom") {
		t.Fatalf("expected marshal boom, got %v", err)
	}
}
