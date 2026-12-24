package server

import (
	"context"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// SearchTestCases handles GET /v1/search/test-cases.
func (a *PublicAPI) SearchTestCases(ctx context.Context, request publicapi.SearchTestCasesRequestObject) (publicapi.SearchTestCasesResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.SearchTestCases401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Search == nil {
		return publicapi.SearchTestCases403JSONResponse(problem("Forbidden", 403)), nil
	}

	in := service.SearchTestCasesInput{
		IncludeDescendants: request.Params.IncludeDescendants,
		HasAutomation:      request.Params.HasAutomation,
	}
	if request.Params.Q != nil {
		in.Q = *request.Params.Q
	}
	if request.Params.Project != nil {
		in.Project = *request.Params.Project
	}
	if request.Params.Suite != nil {
		in.Suite = *request.Params.Suite
	}
	if request.Params.Status != nil {
		in.Status = string(*request.Params.Status)
	}
	if request.Params.IssueKey != nil {
		in.IssueKey = *request.Params.IssueKey
	}
	if request.Params.Provider != nil {
		in.Provider = *request.Params.Provider
	}
	if request.Params.Tags != nil {
		in.Tags = append([]string(nil), (*request.Params.Tags)...)
	}
	if request.Params.Cursor != nil {
		in.Cursor = *request.Params.Cursor
	}
	if request.Params.Limit != nil {
		in.Limit = int(*request.Params.Limit)
	}

	items, next, err := a.Search.SearchTestCases(ctx, p, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.SearchTestCases401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.SearchTestCases403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.SearchTestCases400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.SearchTestCases404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}

	out := make([]publicapi.VerdictCommonTestCase, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapTestCase(it))
	}
	resp := publicapi.SearchTestCases200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}

// SearchSuites handles GET /v1/search/suites.
func (a *PublicAPI) SearchSuites(ctx context.Context, request publicapi.SearchSuitesRequestObject) (publicapi.SearchSuitesResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.SearchSuites401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Search == nil {
		return publicapi.SearchSuites403JSONResponse(problem("Forbidden", 403)), nil
	}

	in := service.SearchSuitesInput{}
	if request.Params.Q != nil {
		in.Q = *request.Params.Q
	}
	if request.Params.Project != nil {
		in.Project = *request.Params.Project
	}
	if request.Params.Cursor != nil {
		in.Cursor = *request.Params.Cursor
	}
	if request.Params.Limit != nil {
		in.Limit = int(*request.Params.Limit)
	}

	items, next, err := a.Search.SearchSuites(ctx, p, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.SearchSuites401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.SearchSuites403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.SearchSuites400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.SearchSuites404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}

	out := make([]publicapi.VerdictCommonTestSuite, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapSuite(it))
	}
	resp := publicapi.SearchSuites200JSONResponse{Items: out}
	if next != "" {
		resp.NextCursor = &next
	}
	return resp, nil
}
