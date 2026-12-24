package postgres

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Project is a tenant-owned project row.
type Project struct {
	TenantID    uuid.UUID
	ID          uuid.UUID
	Key         string
	Name        string
	Description string
	CreatedAt   time.Time
	CreatedBy   string
	UpdatedAt   time.Time
	UpdatedBy   string
	DeletedAt   *time.Time
	DeletedBy   *string
}

// TestSuite is a nestable suite row.
type TestSuite struct {
	TenantID    uuid.UUID
	ID          uuid.UUID
	ProjectID   uuid.UUID
	ProjectKey  string
	ParentID    *uuid.UUID
	Code        string
	Name        string
	Description string
	CreatedAt   time.Time
	CreatedBy   string
	UpdatedAt   time.Time
	UpdatedBy   string
	DeletedAt   *time.Time
	DeletedBy   *string
}

// TestStep is one ordered step in a test case.
type TestStep struct {
	Action   string `json:"action"`
	Expected string `json:"expected"`
}

// TestCase is a catalog case row.
type TestCase struct {
	TenantID       uuid.UUID
	ID             uuid.UUID
	ProjectID      uuid.UUID
	ProjectKey     string
	SuiteID        *uuid.UUID
	Code           string
	Title          string
	Description    string
	Preconditions  string
	Steps          []TestStep
	ExpectedResult string
	Priority       string
	Status         string
	AutomationKey  *string
	Tags           []string
	Version        int
	CreatedAt      time.Time
	CreatedBy      string
	UpdatedAt      time.Time
	UpdatedBy      string
	DeletedAt      *time.Time
	DeletedBy      *string
}

// TestCaseRevision is an append-only revision snapshot.
type TestCaseRevision struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	TestCaseID   uuid.UUID
	Revision     int
	Snapshot     map[string]any
	ChangedAt    time.Time
	ChangedBy    string
	ChangeReason string
}

// CreateProjectInput is the create-project payload.
type CreateProjectInput struct {
	Key         string
	Name        string
	Description string
	CreatedBy   string
}

// UpdateProjectInput is the patch-project payload.
type UpdateProjectInput struct {
	Name        *string
	Description *string
	UpdatedBy   string
}

// CreateSuiteInput is the create-suite payload.
type CreateSuiteInput struct {
	ProjectID   uuid.UUID
	ParentID    *uuid.UUID
	Name        string
	Description string
	CreatedBy   string
}

// UpdateSuiteInput is the patch-suite payload.
type UpdateSuiteInput struct {
	Name        *string
	Description *string
	ParentID    **uuid.UUID // nil = leave; non-nil pointer to nil = clear; non-nil pointer to value = set
	UpdatedBy   string
}

// CreateTestCaseInput is the create-case payload.
type CreateTestCaseInput struct {
	ProjectID      uuid.UUID
	SuiteID        *uuid.UUID
	Title          string
	Description    string
	Preconditions  string
	Steps          []TestStep
	ExpectedResult string
	Priority       string
	Status         string
	AutomationKey  *string
	Tags           []string
	CreatedBy      string
}

// UpdateTestCaseInput is the patch-case payload.
type UpdateTestCaseInput struct {
	ExpectedVersion int
	Title           *string
	SuiteID         **uuid.UUID
	Description     *string
	Preconditions   *string
	Steps           *[]TestStep
	ExpectedResult  *string
	Priority        *string
	Status          *string
	AutomationKey   **string // nil leave; *nil clear; *string set
	Tags            *[]string
	UpdatedBy       string
	ChangeReason    string
}

// ListSuitesParams filters suite listing.
type ListSuitesParams struct {
	ParentID           *uuid.UUID
	FilterParent       bool // when true, filter by ParentID (nil = roots)
	IncludeDescendants bool
	IncludeDeleted     bool
}

// ListTestCasesParams filters case listing.
type ListTestCasesParams struct {
	SuiteID            *uuid.UUID
	IncludeDescendants bool
	Status             string
	Tags               []string // AND: case must contain all tags (exact, after service normalize)
	AutomationKey      string
	IncludeDeleted     bool
	Limit              int
	Cursor             string
}

// ProjectTag is a distinct tag name with usage count in a project.
type ProjectTag struct {
	Name  string
	Count int
}

// ListProjectTagsParams filters project tag catalog listing.
type ListProjectTagsParams struct {
	Q     string // case-insensitive prefix (service lowercases before store)
	Limit int
}

// ErrInvalidRef indicates a bad parent/suite/case reference (map to 400).
var ErrInvalidRef = errors.New("postgres: invalid reference")
