// Package mcp exposes Verdict domain workflows as Streamable HTTP MCP tools at /mcp.
package mcp

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/barzoj-co/verdict/internal/service"
)

// Deps are the domain services shared with the REST surface.
type Deps struct {
	Catalog    *service.CatalogService
	IssueLinks *service.IssueLinkService
	Search     *service.SearchService
	Runs       *service.RunService
}

// NewHandler builds a Streamable HTTP MCP handler for the given services.
// Auth is expected from the surrounding bearer middleware (Principal on context).
func NewHandler(deps Deps) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "verdict",
		Version: "1.0.0",
	}, nil)
	registerTools(server, deps)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
}
