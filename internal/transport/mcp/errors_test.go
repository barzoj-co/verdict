package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/barzoj-co/verdict/internal/service"
)

func TestMapServiceError(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		want string
	}{
		{service.ErrUnauthorized, "Unauthorized"},
		{service.ErrForbidden, "Forbidden"},
		{service.ErrNotFound, "Not Found"},
		{service.ErrInvalid, "Bad Request"},
		{service.ErrConflict, "Conflict"},
		{service.ErrPrecondition, "Precondition Failed"},
		{service.ErrPayloadTooLarge, "Payload Too Large"},
	}
	for _, tc := range cases {
		res, out, err := mapServiceError(tc.err)
		if err != nil || out != nil || res == nil || !res.IsError {
			t.Fatalf("%v -> %#v out=%v err=%v", tc.err, res, out, err)
		}
		if !toolTextContains(res, tc.want) {
			t.Fatalf("%v text=%v want %q", tc.err, res.Content, tc.want)
		}
	}

	res, _, err := mapServiceError(&service.AmbiguousProvidersError{Candidates: []string{"github", "jira"}})
	if err != nil || res == nil || !toolTextContains(res, "Conflict") {
		t.Fatalf("ambiguous: %#v err=%v", res, err)
	}

	res, _, err = mapServiceError(nil)
	if err != nil || res != nil {
		t.Fatalf("nil err: res=%v err=%v", res, err)
	}

	unknown := errors.New("boom")
	res, _, err = mapServiceError(unknown)
	if !errors.Is(err, unknown) || res != nil {
		t.Fatalf("unknown: res=%v err=%v", res, err)
	}
}

func toolTextContains(res *mcp.CallToolResult, needle string) bool {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok && strings.Contains(tc.Text, needle) {
			return true
		}
	}
	return false
}
