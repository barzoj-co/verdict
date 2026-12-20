package apiencode

import (
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func MapUnmappedResult(r postgres.UnmappedResult) publicapi.VerdictCommonUnmappedResult {
	occ := r.OccurrenceCount
	if occ < 1 {
		occ = 1
	}
	out := publicapi.VerdictCommonUnmappedResult{
		Id:              r.ID,
		RunId:           r.RunID,
		AutomationKey:   r.AutomationKey,
		RawName:         r.RawName,
		Status:          publicapi.VerdictCommonTestResultStatus(r.Status),
		DurationMs:      r.DurationMs,
		ErrorMessage:    r.ErrorMessage,
		Duplicate:       r.Duplicate,
		OccurrenceCount: occ,
		IsCurrent:       r.IsCurrent,
		CreatedAt:       r.CreatedAt,
	}
	if r.SupersededBy != nil {
		id := *r.SupersededBy
		out.SupersededBy = &id
	}
	return out
}
