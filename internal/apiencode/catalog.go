package apiencode

import (
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/service"
)

func MapTestRun(r service.TestRun) publicapi.VerdictCommonTestRun {
	out := publicapi.VerdictCommonTestRun{
		Id:          r.ID,
		ProjectId:   r.ProjectID,
		ProjectKey:  r.ProjectKey,
		ScopeKind:   publicapi.VerdictCommonTestRunScopeKind(r.ScopeKind),
		Name:        r.Name,
		Source:      publicapi.VerdictCommonTestRunSource(r.Source),
		Status:      publicapi.VerdictCommonTestRunStatus(r.Status),
		StartedAt:   r.StartedAt,
		CreatedBy:   r.CreatedBy,
		Branch:      r.Branch,
		CommitSha:   r.CommitSHA,
		Release:     r.Release,
		PipelineUrl: r.PipelineURL,
		FinishedAt:  r.FinishedAt,
		Summary: publicapi.VerdictCommonTestRunSummary{
			Expected:      r.Summary.Expected,
			Passed:        r.Summary.Passed,
			Failed:        r.Summary.Failed,
			Skipped:       r.Summary.Skipped,
			Blocked:       r.Summary.Blocked,
			Error:         r.Summary.Error,
			Untested:      r.Summary.Untested,
			NotRun:        r.Summary.NotRun,
			UnmappedCount: r.Summary.UnmappedCount,
			UntestedCases: MapUntestedCases(r.Summary.UntestedCases),
		},
	}
	if r.SuiteID != nil {
		id := *r.SuiteID
		out.SuiteId = &id
	}
	if len(r.ScopeFilter) > 0 {
		f := publicapi.VerdictCommonTestRunScopeFilter{}
		if tags, ok := r.ScopeFilter["tags"].([]any); ok {
			ss := make([]string, 0, len(tags))
			for _, t := range tags {
				if s, ok := t.(string); ok {
					ss = append(ss, s)
				}
			}
			if len(ss) > 0 {
				f.Tags = &ss
			}
		} else if tags, ok := r.ScopeFilter["tags"].([]string); ok && len(tags) > 0 {
			cp := append([]string(nil), tags...)
			f.Tags = &cp
		}
		if st, ok := r.ScopeFilter["status"].(string); ok && st != "" {
			v := publicapi.VerdictCommonTestCaseStatus(st)
			f.Status = &v
		}
		out.ScopeFilter = &f
	}
	return out
}

func MapTestResult(r service.TestResult) publicapi.VerdictCommonTestResult {
	occ := r.OccurrenceCount
	if occ < 1 {
		occ = 1
	}
	out := publicapi.VerdictCommonTestResult{
		Id:              r.ID,
		RunId:           r.RunID,
		CaseId:          r.CaseID,
		CaseCode:        r.CaseCode,
		Status:          publicapi.VerdictCommonTestResultStatus(r.Status),
		DurationMs:      r.DurationMs,
		Notes:           r.Notes,
		ErrorMessage:    r.ErrorMessage,
		ArtifactUrl:     r.ArtifactURL,
		Reporter:        publicapi.VerdictCommonTestResultReporter(r.Reporter),
		Duplicate:       r.Duplicate,
		OccurrenceCount: occ,
		IsCurrent:       r.IsCurrent,
		CreatedAt:       r.CreatedAt,
	}
	if r.SupersededBy != nil {
		id := *r.SupersededBy
		out.SupersededBy = &id
	}
	if len(r.StepResults) > 0 {
		steps := make([]publicapi.VerdictCommonTestStepResult, 0, len(r.StepResults))
		for _, m := range r.StepResults {
			st := publicapi.VerdictCommonTestStepResult{}
			if v, ok := m["index"].(float64); ok {
				st.Index = int32(v)
			} else if v, ok := m["index"].(int32); ok {
				st.Index = v
			} else if v, ok := m["index"].(int); ok {
				st.Index = int32(v) // #nosec G115
			}
			if v, ok := m["status"].(string); ok {
				st.Status = publicapi.VerdictCommonTestResultStatus(v)
			}
			if v, ok := m["notes"].(string); ok {
				n := v
				st.Notes = &n
			}
			steps = append(steps, st)
		}
		out.StepResults = &steps
	}
	return out
}

func MapProject(p service.Project) publicapi.VerdictCommonProject {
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

func MapSuite(s service.TestSuite) publicapi.VerdictCommonTestSuite {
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

func MapProjectTag(t service.ProjectTag) publicapi.VerdictCommonProjectTag {
	return publicapi.VerdictCommonProjectTag{
		Name:  t.Name,
		Count: int32(t.Count), // #nosec G115 -- usage counts stay within int32
	}
}

func MapTestCase(c service.TestCase) publicapi.VerdictCommonTestCase {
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

func MapRevision(r service.TestCaseRevision) publicapi.VerdictCommonTestCaseRevision {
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

func MapUntestedCases(items []service.UntestedCase) []publicapi.VerdictCommonUntestedCase {
	out := make([]publicapi.VerdictCommonUntestedCase, 0, len(items))
	for _, u := range items {
		out = append(out, publicapi.VerdictCommonUntestedCase{
			CaseId:   u.CaseID,
			CaseCode: u.CaseCode,
		})
	}
	return out
}

func MapCaseHistoryEntry(e service.CaseHistoryEntry) publicapi.VerdictCommonCaseHistoryEntry {
	return publicapi.VerdictCommonCaseHistoryEntry{
		RunId:      e.RunID,
		Source:     publicapi.VerdictCommonTestRunSource(e.Source),
		Branch:     e.Branch,
		CommitSha:  e.CommitSHA,
		Status:     publicapi.VerdictCommonTestResultStatus(e.Status),
		Reporter:   publicapi.VerdictCommonTestResultReporter(e.Reporter),
		RecordedAt: e.RecordedAt,
	}
}

func MapFailingTestCase(e service.FailingTestCase) publicapi.VerdictCommonFailingTestCase {
	return publicapi.VerdictCommonFailingTestCase{
		CaseId:       e.CaseID,
		CaseCode:     e.CaseCode,
		Title:        e.Title,
		LatestStatus: publicapi.VerdictCommonTestResultStatus(e.LatestStatus),
		RunId:        e.RunID,
		Branch:       e.Branch,
		RecordedAt:   e.RecordedAt,
	}
}

func MapFlakyTestCase(e service.FlakyTestCase) publicapi.VerdictCommonFlakyTestCase {
	statuses := make([]publicapi.VerdictCommonTestResultStatus, 0, len(e.Statuses))
	for _, st := range e.Statuses {
		statuses = append(statuses, publicapi.VerdictCommonTestResultStatus(st))
	}
	return publicapi.VerdictCommonFlakyTestCase{
		CaseId:      e.CaseID,
		CaseCode:    e.CaseCode,
		Title:       e.Title,
		Window:      e.Window,
		PassedCount: e.PassedCount,
		FailedCount: e.FailedCount,
		Statuses:    statuses,
	}
}
