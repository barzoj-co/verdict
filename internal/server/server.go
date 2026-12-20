package server

import (
	"context"
	"net/http"
	"time"

	operatorapi "github.com/barzoj-co/verdict/gen/go/operatorapi"
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	mcptport "github.com/barzoj-co/verdict/internal/transport/mcp"
)

// DBPinger is satisfied by the Postgres store for readiness checks.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// PublicAPI implements the generated public strict-server interface.
type PublicAPI struct {
	DB         DBPinger
	Auth       *service.AuthService
	Catalog    *service.CatalogService
	IssueLinks *service.IssueLinkService
	Search     *service.SearchService
	Runs       *service.RunService
	// IngestMaxBytes caps CI report XML payload size (default 10 MiB when <= 0).
	IngestMaxBytes int64
}

// OperatorAPI implements the generated operator strict-server interface.
type OperatorAPI struct {
	Auth *service.AuthService
}

// GetHealthz returns process liveness.
func (a *PublicAPI) GetHealthz(ctx context.Context, _ publicapi.GetHealthzRequestObject) (publicapi.GetHealthzResponseObject, error) {
	_ = ctx
	return publicapi.GetHealthz200JSONResponse{Status: publicapi.Ok}, nil
}

// GetReadyz returns readiness based on database connectivity.
func (a *PublicAPI) GetReadyz(ctx context.Context, _ publicapi.GetReadyzRequestObject) (publicapi.GetReadyzResponseObject, error) {
	if a.DB == nil {
		return publicapi.GetReadyz503JSONResponse{Status: publicapi.NotReady}, nil
	}
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := a.DB.Ping(pingCtx); err != nil {
		return publicapi.GetReadyz503JSONResponse{Status: publicapi.NotReady}, nil
	}
	return publicapi.GetReadyz200JSONResponse{Status: publicapi.Ready}, nil
}

// GetAdminHealthz returns operator-surface liveness.
func (a *OperatorAPI) GetAdminHealthz(ctx context.Context, _ operatorapi.GetAdminHealthzRequestObject) (operatorapi.GetAdminHealthzResponseObject, error) {
	_ = ctx
	return operatorapi.GetAdminHealthz200JSONResponse{Status: operatorapi.Ok}, nil
}

// Options configures HTTP mounting including auth middleware.
type Options struct {
	OperatorKey string
	Tokens      auth.TokenLookup
}

// MountPublic registers public strict handlers on mux.
func MountPublic(mux publicapi.ServeMux, public *PublicAPI) {
	publicapi.HandlerFromMux(publicapi.NewStrictHandlerWithOptions(public, nil, publicapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestErrorHandler,
		ResponseErrorHandlerFunc: responseErrorHandler,
	}), mux)
}

// MountOperator registers operator strict handlers on mux.
func MountOperator(mux operatorapi.ServeMux, operator *OperatorAPI) {
	operatorapi.HandlerFromMux(operatorapi.NewStrictHandlerWithOptions(operator, nil, operatorapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestErrorHandler,
		ResponseErrorHandlerFunc: responseErrorHandler,
	}), mux)
}

// NewPublicMux mounts public strict handlers on a stdlib ServeMux.
func NewPublicMux(public *PublicAPI) *http.ServeMux {
	mux := http.NewServeMux()
	MountPublic(mux, public)
	return mux
}

// NewOperatorMux mounts operator strict handlers on a stdlib ServeMux.
func NewOperatorMux(operator *OperatorAPI) *http.ServeMux {
	mux := http.NewServeMux()
	MountOperator(mux, operator)
	return mux
}

// NewMux mounts public and operator strict handlers on a stdlib ServeMux.
func NewMux(public *PublicAPI, operator *OperatorAPI) http.Handler {
	return NewMuxWithAuth(public, operator, Options{})
}

// NewMuxWithAuth mounts handlers and wraps them with bearer/operator auth.
// Auth middleware always wraps the mux so zero-initialized Options fails closed
// (unauthenticated /v1/*, /mcp, and /admin/* requests get 401; health probes stay open).
func NewMuxWithAuth(public *PublicAPI, operator *OperatorAPI, opts Options) http.Handler {
	mux := http.NewServeMux()
	MountPublic(mux, public)
	MountOperator(mux, operator)
	MountMCP(mux, public)
	return auth.Middleware(auth.MiddlewareConfig{
		OperatorKey: opts.OperatorKey,
		Tokens:      opts.Tokens,
	})(mux)
}

// MountMCP registers the Streamable HTTP MCP handler at /mcp.
func MountMCP(mux *http.ServeMux, public *PublicAPI) {
	deps := mcptport.Deps{}
	if public != nil {
		deps.Catalog = public.Catalog
		deps.IssueLinks = public.IssueLinks
		deps.Search = public.Search
		deps.Runs = public.Runs
	}
	h := mcptport.NewHandler(deps)
	mux.Handle("/mcp", h)
	mux.Handle("/mcp/", h)
}

// NewServer builds an http.Server with sane timeouts.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}
