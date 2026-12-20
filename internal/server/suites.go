package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// CreateSuite creates a nestable suite.
func (a *PublicAPI) CreateSuite(ctx context.Context, request publicapi.CreateSuiteRequestObject) (publicapi.CreateSuiteResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.CreateSuite400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	out, err := a.Catalog.CreateSuite(ctx, p, request.ProjectKey, request.Body.Name, request.Body.Description, request.Body.ParentRef)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.CreateSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.CreateSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.CreateSuite400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.CreateSuite404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.CreateSuite201JSONResponse(apiencode.MapSuite(*out)), nil
}

// ListSuites lists suites in a project.
func (a *PublicAPI) ListSuites(ctx context.Context, request publicapi.ListSuitesRequestObject) (publicapi.ListSuitesResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListSuites401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.ListSuites403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeDesc := request.Params.IncludeDescendants != nil && *request.Params.IncludeDescendants
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	items, err := a.Catalog.ListSuites(ctx, p, request.ProjectKey, request.Params.ParentRef, includeDesc, includeDeleted)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListSuites401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListSuites403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.ListSuites400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListSuites404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonTestSuite, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapSuite(it))
	}
	return publicapi.ListSuites200JSONResponse{Items: out}, nil
}

// GetSuite returns a suite by UUID or code.
func (a *PublicAPI) GetSuite(ctx context.Context, request publicapi.GetSuiteRequestObject) (publicapi.GetSuiteResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.GetSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.GetSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	includeDesc := request.Params.IncludeDescendants != nil && *request.Params.IncludeDescendants
	includeDeleted := request.Params.IncludeDeleted != nil && *request.Params.IncludeDeleted
	detail, err := a.Catalog.GetSuite(ctx, p, request.SuiteRef, includeDesc, includeDeleted)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.GetSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.GetSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.GetSuite404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	resp := publicapi.GetSuite200JSONResponse{Suite: apiencode.MapSuite(detail.Suite)}
	if includeDesc {
		desc := make([]publicapi.VerdictCommonTestSuite, 0, len(detail.Descendants))
		for _, s := range detail.Descendants {
			desc = append(desc, apiencode.MapSuite(s))
		}
		cases := make([]publicapi.VerdictCommonTestCase, 0, len(detail.Cases))
		for _, c := range detail.Cases {
			cases = append(cases, apiencode.MapTestCase(c))
		}
		resp.Descendants = &desc
		resp.Cases = &cases
	}
	return resp, nil
}

// UpdateSuite patches a suite.
func (a *PublicAPI) UpdateSuite(ctx context.Context, request publicapi.UpdateSuiteRequestObject) (publicapi.UpdateSuiteResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.UpdateSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil || request.Body == nil {
		return publicapi.UpdateSuite400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	out, err := a.Catalog.UpdateSuite(ctx, p, request.SuiteRef, request.Body.Name, request.Body.Description, request.Body.ParentRef)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.UpdateSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.UpdateSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.UpdateSuite400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.UpdateSuite404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.UpdateSuite200JSONResponse(apiencode.MapSuite(*out)), nil
}

// DeleteSuite soft-deletes an empty suite.
func (a *PublicAPI) DeleteSuite(ctx context.Context, request publicapi.DeleteSuiteRequestObject) (publicapi.DeleteSuiteResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.DeleteSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.DeleteSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	err := a.Catalog.DeleteSuite(ctx, p, request.SuiteRef)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.DeleteSuite401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.DeleteSuite403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.DeleteSuite404JSONResponse(problem("Not Found", 404)), nil
	}
	if errors.Is(err, service.ErrConflict) {
		return publicapi.DeleteSuite409JSONResponse(problemDetail("Conflict", 409, err)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.DeleteSuite204Response{}, nil
}
