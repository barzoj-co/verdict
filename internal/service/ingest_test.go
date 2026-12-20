package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestIngestProjectReportNonFatalAndScopes(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	runID := uuid.New()
	store := &runFakeStore{
		project: &postgres.Project{ID: projectID, Key: "TMS"},
		run:     &postgres.TestRun{ID: runID, ProjectID: projectID, ProjectKey: "TMS", Source: "ci", Status: "running"},
	}
	svc := &service.RunService{Store: store}
	ci := &auth.Principal{TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI, Scopes: []auth.Scope{auth.ScopeCIIngest}}
	ro := &auth.Principal{TenantID: ci.TenantID, Name: "ro", ActorType: auth.ActorAgent, Scopes: []auth.Scope{auth.ScopeAgentRO}}

	xml := `<testsuites><testsuite><testcase classname="a" name="b"/></testsuite></testsuites>`
	if _, err := svc.IngestProjectReport(ctx, ro, "TMS", service.IngestReportInput{
		Format: "junit", XML: xml, NonFatal: true,
	}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("agent:ro: %v", err)
	}

	out, err := svc.IngestProjectReport(ctx, ci, "MISSING", service.IngestReportInput{
		Format: "junit", XML: xml, NonFatal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Errors) == 0 || out.Errors[0].Code != "unknown_project" {
		t.Fatalf("non-fatal unknown project: %+v", out.Errors)
	}

	_, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "junit", XML: xml, MaxBytes: 4, NonFatal: true,
	})
	if !errors.Is(err, service.ErrPayloadTooLarge) {
		t.Fatalf("oversize: %v", err)
	}

	out, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "junit", XML: `<?xml version="1.0"?><!DOCTYPE x [<!ENTITY y "z">]><testsuites/>`, NonFatal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Errors) == 0 || out.Errors[0].Code != "xxe_rejected" {
		t.Fatalf("xxe: %+v", out.Errors)
	}

	_, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "tap", XML: xml, NonFatal: true,
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid format with non_fatal: %v", err)
	}
	_, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "junit", KeyRule: "classname_only", XML: xml, NonFatal: true,
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid key_rule with non_fatal: %v", err)
	}

	robotXML := `<robot><suite name="Root"><test name="T"><status status="PASS"/></test></suite></robot>`
	_, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "robot", KeyRule: "classname_only", XML: robotXML, NonFatal: true,
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid key_rule with robot+non_fatal: %v", err)
	}
	out, err = svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "robot", KeyRule: "classname_name", XML: robotXML, NonFatal: true,
	})
	if err != nil {
		t.Fatalf("valid key_rule ignored for robot: %v", err)
	}
	if out == nil {
		t.Fatal("expected ingest outcome for robot with valid key_rule")
	}

	_, err = svc.IngestProjectReport(ctx, ci, "MISSING", service.IngestReportInput{
		Format: "csv", XML: xml, NonFatal: true,
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid format must precede unknown project: %v", err)
	}
	_, err = svc.IngestRunReport(ctx, ci, uuid.New(), service.IngestReportInput{
		Format: "junit", XML: xml, KeyRule: "title", NonFatal: true,
	})
	if !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid key_rule must precede unknown run: %v", err)
	}
}

func TestIngestProjectReportAtomicPersistenceFailure(t *testing.T) {
	ctx := context.Background()
	projectID := uuid.New()
	store := &runFakeStore{
		project:   &postgres.Project{ID: projectID, Key: "TMS"},
		run:       &postgres.TestRun{ID: uuid.New(), ProjectID: projectID, ProjectKey: "TMS", Source: "ci", Status: "running"},
		ingestErr: errors.New("forced persistence failure"),
	}
	svc := &service.RunService{Store: store}
	ci := &auth.Principal{TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI, Scopes: []auth.Scope{auth.ScopeCIIngest}}
	xml := `<testsuites><testsuite><testcase classname="a" name="b"/></testsuite></testsuites>`
	_, err := svc.IngestProjectReport(ctx, ci, "TMS", service.IngestReportInput{
		Format: "junit", XML: xml, NonFatal: true,
	})
	if err == nil {
		t.Fatal("expected persistence error")
	}
}
