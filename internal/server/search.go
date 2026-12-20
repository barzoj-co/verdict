package server

import (
	"context"
	"errors"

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
	if request.Params.Tag != nil {
		in.Tag = *request.Params.Tag
	}
	if request.Params.Cursor != nil {
		in.Cursor = *request.Params.Cursor
	}
	if request.Params.Limit != nil {
		in.Limit = int(*request.Params.Limit)
	}

	items, next, err := a.Search.SearchTestCases(ctx, p, in)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.SearchTestCases401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.SearchTestCases403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.SearchTestCases400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.SearchTestCases404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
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
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.SearchSuites401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.SearchSuites403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.SearchSuites400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.SearchSuites404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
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
