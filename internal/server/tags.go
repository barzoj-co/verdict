package server

import (
	"context"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/apiencode"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
)

// ListProjectTags lists distinct tags with usage counts in a project.
func (a *PublicAPI) ListProjectTags(ctx context.Context, request publicapi.ListProjectTagsRequestObject) (publicapi.ListProjectTagsResponseObject, error) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Operator {
		return publicapi.ListProjectTags401JSONResponse(problem("Unauthorized", 401)), nil
	}
	if a.Catalog == nil {
		return publicapi.ListProjectTags403JSONResponse(problem("Forbidden", 403)), nil
	}
	in := service.ListProjectTagsInput{}
	if request.Params.Q != nil {
		in.Q = *request.Params.Q
	}
	if request.Params.Limit != nil {
		in.Limit = int(*request.Params.Limit)
	}
	items, err := a.Catalog.ListProjectTags(ctx, p, request.ProjectKey, in)
	if err != nil {
		if m, ok := MapError(err); ok {
			switch m.Status {
			case 401:
				return publicapi.ListProjectTags401JSONResponse(m.Public()), nil
			case 403:
				return publicapi.ListProjectTags403JSONResponse(m.Public()), nil
			case 400:
				return publicapi.ListProjectTags400JSONResponse(m.Public()), nil
			case 404:
				return publicapi.ListProjectTags404JSONResponse(m.Public()), nil
			}
		}
		return nil, err
	}
	out := make([]publicapi.VerdictCommonProjectTag, 0, len(items))
	for _, it := range items {
		out = append(out, apiencode.MapProjectTag(it))
	}
	return publicapi.ListProjectTags200JSONResponse{Items: out}, nil
}
