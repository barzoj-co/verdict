package server

import (
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func mapProject(p postgres.Project) publicapi.VerdictCommonProject {
	out := publicapi.VerdictCommonProject{
		Id:          p.ID,
		Key:         p.Key,
		Name:        p.Name,
		Description: p.Description,
		CreatedAt:   p.CreatedAt,
		CreatedBy:   p.CreatedBy,
		UpdatedAt:   p.UpdatedAt,
		UpdatedBy:   p.UpdatedBy,
		DeletedAt:   p.DeletedAt,
		DeletedBy:   p.DeletedBy,
	}
	return out
}

func mapSuite(s postgres.TestSuite) publicapi.VerdictCommonTestSuite {
	out := publicapi.VerdictCommonTestSuite{
		Id:          s.ID,
		ProjectId:   s.ProjectID,
		ProjectKey:  s.ProjectKey,
		Code:        s.Code,
		Name:        s.Name,
		Description: s.Description,
		CreatedAt:   s.CreatedAt,
		CreatedBy:   s.CreatedBy,
		UpdatedAt:   s.UpdatedAt,
		UpdatedBy:   s.UpdatedBy,
		DeletedAt:   s.DeletedAt,
		DeletedBy:   s.DeletedBy,
	}
	if s.ParentID != nil {
		id := *s.ParentID
		out.ParentId = &id
	}
	return out
}

func mapTestCase(c postgres.TestCase) publicapi.VerdictCommonTestCase {
	steps := make([]publicapi.VerdictCommonTestStep, 0, len(c.Steps))
	for _, st := range c.Steps {
		steps = append(steps, publicapi.VerdictCommonTestStep{Action: st.Action, Expected: st.Expected})
	}
	tags := c.Tags
	if tags == nil {
		tags = []string{}
	}
	out := publicapi.VerdictCommonTestCase{
		Id:             c.ID,
		ProjectId:      c.ProjectID,
		ProjectKey:     c.ProjectKey,
		Code:           c.Code,
		Title:          c.Title,
		Description:    c.Description,
		Preconditions:  c.Preconditions,
		Steps:          steps,
		ExpectedResult: c.ExpectedResult,
		Priority:       publicapi.VerdictCommonTestCasePriority(c.Priority),
		Status:         publicapi.VerdictCommonTestCaseStatus(c.Status),
		Tags:           tags,
		Version:        int32(c.Version), // #nosec G115 -- revision counters stay within int32
		CreatedAt:      c.CreatedAt,
		CreatedBy:      c.CreatedBy,
		UpdatedAt:      c.UpdatedAt,
		UpdatedBy:      c.UpdatedBy,
		DeletedAt:      c.DeletedAt,
		DeletedBy:      c.DeletedBy,
		AutomationKey:  c.AutomationKey,
	}
	if c.SuiteID != nil {
		id := *c.SuiteID
		out.SuiteId = &id
	}
	return out
}

func mapRevision(r postgres.TestCaseRevision) publicapi.VerdictCommonTestCaseRevision {
	snap := r.Snapshot
	if snap == nil {
		snap = map[string]any{}
	}
	return publicapi.VerdictCommonTestCaseRevision{
		Id:           r.ID,
		TestCaseId:   r.TestCaseID,
		Revision:     int32(r.Revision), // #nosec G115 -- revision counters stay within int32
		Snapshot:     snap,
		ChangedAt:    r.ChangedAt,
		ChangedBy:    r.ChangedBy,
		ChangeReason: r.ChangeReason,
	}
}
