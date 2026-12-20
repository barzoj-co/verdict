package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// ListIssueLinks lists active issue links for a test case.
func (a *PublicAPI) ListIssueLinks(ctx context.Context, request publicapi.ListIssueLinksRequestObject) (publicapi.ListIssueLinksResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListIssueLinks401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.IssueLinks == nil {
		return publicapi.ListIssueLinks403JSONResponse(problem("Forbidden", 403)), nil
	}
	items, err := a.IssueLinks.ListIssueLinks(ctx, p, request.CaseRef)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.ListIssueLinks401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.ListIssueLinks403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.ListIssueLinks404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]publicapi.VerdictCommonIssueLink, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapIssueLink(it))
	}
	return publicapi.ListIssueLinks200JSONResponse{Items: out}, nil
}

// CreateIssueLink attaches an issue link (idempotent among active rows).
func (a *PublicAPI) CreateIssueLink(ctx context.Context, request publicapi.CreateIssueLinkRequestObject) (publicapi.CreateIssueLinkResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.CreateIssueLink401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.IssueLinks == nil || request.Body == nil {
		return publicapi.CreateIssueLink400JSONResponse(problemWithDetail("Bad Request", 400, "request body is required")), nil
	}
	in := service.CreateIssueLinkInput{
		Provider: request.Body.Provider,
		IssueKey: request.Body.IssueKey,
		ACID:     request.Body.AcId,
		URL:      request.Body.Url,
	}
	result, err := a.IssueLinks.CreateIssueLink(ctx, p, request.CaseRef, in)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.CreateIssueLink401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.CreateIssueLink403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.CreateIssueLink400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.CreateIssueLink404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	mapped := apiencode.MapIssueLink(result.Link)
	if result.Created {
		return publicapi.CreateIssueLink201JSONResponse(mapped), nil
	}
	return publicapi.CreateIssueLink200JSONResponse(mapped), nil
}

// DeleteIssueLink soft-unlinks an issue link.
func (a *PublicAPI) DeleteIssueLink(ctx context.Context, request publicapi.DeleteIssueLinkRequestObject) (publicapi.DeleteIssueLinkResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.DeleteIssueLink401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.IssueLinks == nil {
		return publicapi.DeleteIssueLink403JSONResponse(problem("Forbidden", 403)), nil
	}
	err := a.IssueLinks.DeleteIssueLink(ctx, p, request.CaseRef, request.LinkId)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.DeleteIssueLink401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.DeleteIssueLink403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrNotFound) {
		return publicapi.DeleteIssueLink404JSONResponse(problem("Not Found", 404)), nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.DeleteIssueLink204Response{}, nil
}

// GetIssueCoverage returns cross-project coverage for an external issue.
func (a *PublicAPI) GetIssueCoverage(ctx context.Context, request publicapi.GetIssueCoverageRequestObject) (publicapi.GetIssueCoverageResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.GetIssueCoverage401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.IssueLinks == nil {
		return publicapi.GetIssueCoverage403JSONResponse(problem("Forbidden", 403)), nil
	}
	var provider *string
	if request.Params.Provider != nil {
		s := *request.Params.Provider
		provider = &s
	}
	var lastN *int
	if request.Params.LastN != nil {
		n := int(*request.Params.LastN)
		lastN = &n
	}
	out, err := a.IssueLinks.GetIssueCoverage(ctx, p, request.Params.IssueKey, provider, request.Params.AcId, request.Params.Branch, lastN)
	if errors.Is(err, service.ErrUnauthorized) {
		return publicapi.GetIssueCoverage401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if errors.Is(err, service.ErrForbidden) {
		return publicapi.GetIssueCoverage403JSONResponse(problem("Forbidden", 403)), nil
	}
	if errors.Is(err, service.ErrInvalid) {
		return publicapi.GetIssueCoverage400JSONResponse(problemDetail("Bad Request", 400, err)), nil
	}
	var ambiguous *service.AmbiguousProvidersError
	if errors.As(err, &ambiguous) {
		return publicapi.GetIssueCoverage409JSONResponse{
			Type:               "about:blank",
			Title:              "Conflict",
			Status:             409,
			CandidateProviders: append([]string(nil), ambiguous.Candidates...),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return publicapi.GetIssueCoverage200JSONResponse(apiencode.MapIssueCoverage(*out)), nil
}
