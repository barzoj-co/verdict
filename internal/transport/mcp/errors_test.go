package mcp

import (
	"fmt"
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
		{fmt.Errorf("wrap: %w", service.ErrForbidden), "Forbidden"},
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
	if err != nil || res == nil || !res.IsError || !toolTextContains(res, "Conflict") {
		t.Fatalf("ambiguous: %#v err=%v", res, err)
	}
	if !toolTextContains(res, "github") || !toolTextContains(res, "jira") {
		t.Fatalf("ambiguous missing candidates: %#v", res)
	}

	res, _, err = mapServiceError(nil)
	if err != nil || res != nil {
		t.Fatalf("nil err: res=%v err=%v", res, err)
	}
}

func TestMapServiceErrorSanitizesInternalDriverErrors(t *testing.T) {
	t.Parallel()
	raw := fmt.Errorf(`postgres: create project: ERROR: relation "secret_tbl" (SQLSTATE 42P01)`)
	res, out, err := mapServiceError(raw)
	if err != nil {
		t.Fatalf("expected nil Go error to SDK, got %v", err)
	}
	if out != nil {
		t.Fatalf("expected nil structured output, got %#v", out)
	}
	if res == nil || !res.IsError {
		t.Fatalf("expected isError tool result, got %#v", res)
	}
	if !toolTextContains(res, "Internal Server Error") {
		t.Fatalf("expected sanitized Internal Server Error, got %#v", res.Content)
	}
	leaks := []string{"SQLSTATE", "secret_tbl", "postgres:", "relation", "42P01", "create project"}
	for _, leak := range leaks {
		if toolTextContains(res, leak) {
			t.Fatalf("client-facing MCP error leaked %q: %#v", leak, res.Content)
		}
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
