package mcp

import (
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/barzoj-co/verdict/internal/service"
)

func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}

func mapServiceError(err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		return nil, nil, nil
	}
	switch {
	case errors.Is(err, service.ErrUnauthorized):
		return toolError("Unauthorized"), nil, nil
	case errors.Is(err, service.ErrForbidden):
		return toolError("Forbidden"), nil, nil
	case errors.Is(err, service.ErrNotFound):
		return toolError("Not Found"), nil, nil
	case errors.Is(err, service.ErrInvalid):
		return toolError("Bad Request"), nil, nil
	case errors.Is(err, service.ErrConflict):
		return toolError("Conflict"), nil, nil
	case errors.Is(err, service.ErrPrecondition):
		return toolError("Precondition Failed"), nil, nil
	case errors.Is(err, service.ErrPayloadTooLarge):
		return toolError("Payload Too Large"), nil, nil
	}
	var ambiguous *service.AmbiguousProvidersError
	if errors.As(err, &ambiguous) {
		return toolError(fmt.Sprintf("Conflict: ambiguous providers %v", ambiguous.Candidates)), nil, nil
	}
	return nil, nil, err
}
