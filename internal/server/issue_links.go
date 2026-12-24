package server

import (
	"context"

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
	linkType := ""
	if request.Params.LinkType != nil {
		linkType = string(*request.Params.LinkType)
	}
	items, err := a.IssueLinks.ListIssueLinks(ctx, p, request.CaseRef, linkType)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 400:
				return publicapi.ListIssueLinks400JSONResponse(m.Public()), nil
			case 401:
				return publicapi.ListIssueLinks401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListIssueLinks403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListIssueLinks404JSONResponse(m.Public()), nil
			}
		}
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
		LinkType: string(request.Body.LinkType),
		ACID:     request.Body.AcId,
		URL:      request.Body.Url,
	}
	result, err := a.IssueLinks.CreateIssueLink(ctx, p, request.CaseRef, in)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.CreateIssueLink401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.CreateIssueLink403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.CreateIssueLink400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.CreateIssueLink404JSONResponse(m.Public()), nil
			}
		}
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

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.DeleteIssueLink401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.DeleteIssueLink403JSONResponse(m.Public()), nil
			case 404:
				return publicapi.DeleteIssueLink404JSONResponse(m.Public()), nil
			}
		}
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
	var linkType *string
	if request.Params.LinkType != nil {
		s := string(*request.Params.LinkType)
		linkType = &s
	}
	var lastN *int
	if request.Params.LastN != nil {
		n := int(*request.Params.LastN)
		lastN = &n
	}
	out, err := a.IssueLinks.GetIssueCoverage(ctx, p, request.Params.IssueKey, provider, linkType, request.Params.AcId, request.Params.Branch, lastN)

	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.GetIssueCoverage401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.GetIssueCoverage403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.GetIssueCoverage400JSONResponse(m.Public()), nil
			case 409:
				return publicapi.GetIssueCoverage409JSONResponse{
					Type:               "about:blank",
					Title:              m.Title,
					Status:             409,
					CandidateProviders: append([]string(nil), m.CandidateProviders...),
				}, nil
			}
		}
		return nil, err
	}
	return publicapi.GetIssueCoverage200JSONResponse(apiencode.MapIssueCoverage(*out)), nil
}
