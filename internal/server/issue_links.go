package server

import (
	"context"
	"errors"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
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
		out = append(out, mapIssueLink(it))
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
	mapped := mapIssueLink(result.Link)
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
	return publicapi.GetIssueCoverage200JSONResponse(mapIssueCoverage(*out)), nil
}

func mapIssueLink(l postgres.IssueLink) publicapi.VerdictCommonIssueLink {
	return publicapi.VerdictCommonIssueLink{
		Id:                 l.ID,
		TestCaseId:         l.TestCaseID,
		TestCaseCode:       l.TestCaseCode,
		Provider:           l.Provider,
		IssueKey:           l.IssueKey,
		AcId:               l.ACID,
		Url:                l.URL,
		VerificationStatus: publicapi.VerdictCommonVerificationStatus(l.VerificationStatus),
		CreatedAt:          l.CreatedAt,
		CreatedBy:          l.CreatedBy,
	}
}

func mapIssueCoverage(c postgres.IssueCoverage) publicapi.VerdictCommonIssueCoverage {
	out := publicapi.VerdictCommonIssueCoverage{
		IssueKey: c.IssueKey,
		AcId:     c.ACID,
		Cases:    make([]publicapi.VerdictCommonIssueCoverageCase, 0, len(c.Cases)),
		Summary: publicapi.VerdictCommonIssueCoverageSummary{
			TotalCases: int32(c.Summary.TotalCases), // #nosec G115 -- coverage counts stay within int32
			Passed:     int32(c.Summary.Passed),     // #nosec G115 -- coverage counts stay within int32
			Failed:     int32(c.Summary.Failed),     // #nosec G115 -- coverage counts stay within int32
			Blocked:    int32(c.Summary.Blocked),    // #nosec G115 -- coverage counts stay within int32
			Skipped:    int32(c.Summary.Skipped),    // #nosec G115 -- coverage counts stay within int32
			Retest:     int32(c.Summary.Retest),     // #nosec G115 -- coverage counts stay within int32
			Error:      int32(c.Summary.Error),      // #nosec G115 -- coverage counts stay within int32
			NotRun:     int32(c.Summary.NotRun),     // #nosec G115 -- coverage counts stay within int32
		},
	}
	if c.Provider != "" {
		p := c.Provider
		out.Provider = &p
	}
	if c.Branch != "" {
		b := c.Branch
		out.Branch = &b
	}
	for _, it := range c.Cases {
		mapped := publicapi.VerdictCommonIssueCoverageCase{
			TestCaseId:   it.TestCaseID,
			TestCaseCode: it.TestCaseCode,
			ProjectKey:   it.ProjectKey,
			Provider:     it.Provider,
			IssueKey:     it.IssueKey,
			AcId:         it.ACID,
			LatestStatus: publicapi.VerdictCommonCoverageResultStatus(it.LatestStatus),
		}
		if len(it.LastNStatuses) > 0 {
			statuses := make([]publicapi.VerdictCommonCoverageResultStatus, 0, len(it.LastNStatuses))
			for _, st := range it.LastNStatuses {
				statuses = append(statuses, publicapi.VerdictCommonCoverageResultStatus(st))
			}
			mapped.LastNStatuses = &statuses
		}
		out.Cases = append(out.Cases, mapped)
	}
	return out
}
