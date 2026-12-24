package apiencode

import (
	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/service"
)

func MapIssueLink(l service.IssueLink) publicapi.VerdictCommonIssueLink {
	return publicapi.VerdictCommonIssueLink{
		Id:                 l.ID,
		TestCaseId:         l.TestCaseID,
		TestCaseCode:       l.TestCaseCode,
		Provider:           l.Provider,
		IssueKey:           l.IssueKey,
		LinkType:           publicapi.VerdictCommonIssueLinkType(l.LinkType),
		AcId:               l.ACID,
		Url:                l.URL,
		VerificationStatus: publicapi.VerdictCommonVerificationStatus(l.VerificationStatus),
		CreatedAt:          l.CreatedAt,
		CreatedBy:          l.CreatedBy,
	}
}

func MapIssueCoverage(c service.IssueCoverage) publicapi.VerdictCommonIssueCoverage {
	out := publicapi.VerdictCommonIssueCoverage{
		IssueKey: c.IssueKey,
		LinkType: publicapi.VerdictCommonIssueLinkType(c.LinkType),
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
