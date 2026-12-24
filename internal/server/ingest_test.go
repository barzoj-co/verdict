package server

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	publicapi "github.com/barzoj-co/verdict/gen/go/publicapi"
	"github.com/barzoj-co/verdict/internal/auth"
	"github.com/barzoj-co/verdict/internal/service"
	"github.com/barzoj-co/verdict/internal/store/postgres"
)

func TestIngestHandlersErrorMapping(t *testing.T) {
	t.Parallel()
	runID := uuid.New()
	projectID := uuid.New()
	store := &runHandlerStore{run: &postgres.TestRun{
		ID: runID, ProjectID: projectID, ProjectKey: "TMS", Name: "r", Source: "ci",
		Status: "running", ScopeKind: "project", StartedAt: time.Now().UTC(),
		Summary: postgres.TestRunSummary{Expected: 1, Untested: 1, NotRun: 1},
	}}
	svc := &service.RunService{Store: store}
	api := &PublicAPI{Runs: svc, IngestMaxBytes: 32}
	ci := &auth.Principal{
		TenantID: uuid.New(), Name: "ci", ActorType: auth.ActorCI,
		Scopes: []auth.Scope{auth.ScopeCIIngest},
	}
	ro := &auth.Principal{
		TenantID: ci.TenantID, Name: "ro", ActorType: auth.ActorAgent,
		Scopes: []auth.Scope{auth.ScopeAgentRO},
	}
	ctxCI := auth.WithPrincipal(context.Background(), ci)
	ctxRO := auth.WithPrincipal(context.Background(), ro)

	xml := `<testsuites><testsuite><testcase classname="a" name="b"/></testsuite></testsuites>`
	nf := true
	body := publicapi.IngestReportRequest{Format: publicapi.Junit, Xml: xml}

	t.Run("project_ingest_forbidden_ro", func(t *testing.T) {
		resp, err := api.IngestProjectReport(ctxRO, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &body,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport403JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})

	t.Run("project_ingest_413", func(t *testing.T) {
		big := publicapi.IngestReportRequest{Format: publicapi.Junit, Xml: xml + "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}
		resp, err := api.IngestProjectReport(ctxCI, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &big,
		})
		if err != nil {
			t.Fatal(err)
		}
		got, ok := resp.(publicapi.IngestProjectReport413JSONResponse)
		if !ok {
			t.Fatalf("got %T", resp)
		}
		if got.Detail == nil || *got.Detail != "max 32 bytes" {
			t.Fatalf("detail %#v want %q", got.Detail, "max 32 bytes")
		}
	})

	t.Run("project_ingest_ok", func(t *testing.T) {
		apiBig := &PublicAPI{Runs: svc, IngestMaxBytes: 1 << 20}
		resp, err := apiBig.IngestProjectReport(ctxCI, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &body,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})

	t.Run("run_ingest_and_list_unmapped", func(t *testing.T) {
		apiBig := &PublicAPI{Runs: svc, IngestMaxBytes: 1 << 20}
		falseNF := false
		resp, err := apiBig.IngestRunReport(ctxCI, publicapi.IngestRunReportRequestObject{
			RunId: runID, Params: publicapi.IngestRunReportParams{NonFatal: &falseNF}, Body: &body,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestRunReport200JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
		list, err := apiBig.ListUnmappedResults(ctxRO, publicapi.ListUnmappedResultsRequestObject{
			RunId: runID, Params: publicapi.ListUnmappedResultsParams{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := list.(publicapi.ListUnmappedResults200JSONResponse); !ok {
			t.Fatalf("got %T", list)
		}
		deny := auth.WithPrincipal(context.Background(), ci)
		forbidden, err := apiBig.ListUnmappedResults(deny, publicapi.ListUnmappedResultsRequestObject{
			RunId: runID, Params: publicapi.ListUnmappedResultsParams{},
		})
		if err != nil {
			t.Fatal(err)
		}
		// ci:ingest cannot read catalog → 403 from requireRunRead
		if _, ok := forbidden.(publicapi.ListUnmappedResults403JSONResponse); !ok {
			t.Fatalf("ci list unmapped: got %T", forbidden)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		resp, err := api.IngestProjectReport(context.Background(), publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Body: &body,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport401JSONResponse); !ok {
			t.Fatalf("got %T", resp)
		}
	})

	t.Run("invalid_format_and_key_rule_400_with_non_fatal", func(t *testing.T) {
		apiBig := &PublicAPI{Runs: svc, IngestMaxBytes: 1 << 20}
		badFormat := publicapi.IngestReportRequest{Format: publicapi.VerdictCommonIngestFormat("tap"), Xml: xml}
		resp, err := apiBig.IngestProjectReport(ctxCI, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &badFormat,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport400JSONResponse); !ok {
			t.Fatalf("invalid format: got %T", resp)
		}
		badRule := publicapi.VerdictCommonAutomationKeyRule("classname_only")
		badKey := publicapi.IngestReportRequest{Format: publicapi.Junit, Xml: xml, KeyRule: &badRule}
		resp, err = apiBig.IngestProjectReport(ctxCI, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &badKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport400JSONResponse); !ok {
			t.Fatalf("invalid key_rule: got %T", resp)
		}
		robotXML := `<robot><suite name="Root"><test name="T"><status status="PASS"/></test></suite></robot>`
		badRobot := publicapi.IngestReportRequest{Format: publicapi.Robot, Xml: robotXML, KeyRule: &badRule}
		resp, err = apiBig.IngestProjectReport(ctxCI, publicapi.IngestProjectReportRequestObject{
			ProjectKey: "TMS", Params: publicapi.IngestProjectReportParams{NonFatal: &nf}, Body: &badRobot,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := resp.(publicapi.IngestProjectReport400JSONResponse); !ok {
			t.Fatalf("invalid key_rule with robot: got %T", resp)
		}
	})
}
