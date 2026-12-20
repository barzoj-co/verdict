package server

import (
	"context"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.CreateSuite401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.CreateSuite403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.CreateSuite400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.CreateSuite404JSONResponse(m.Public()), nil
			}
		}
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListSuites401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListSuites403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListSuites404JSONResponse(m.Public()), nil
			}
		}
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.GetSuite401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.GetSuite403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.GetSuite404JSONResponse(m.Public()), nil
			}
		}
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.UpdateSuite401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.UpdateSuite403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.UpdateSuite400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.UpdateSuite404JSONResponse(m.Public()), nil
			}
		}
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.DeleteSuite401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.DeleteSuite403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.DeleteSuite404JSONResponse(m.Public()), nil
			case 409:
				return publicapi.DeleteSuite409JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	return publicapi.DeleteSuite204Response{}, nil
}
