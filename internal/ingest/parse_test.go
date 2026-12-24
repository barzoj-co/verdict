package ingest_test

import (
	"strings"
	"testing"

	"github.com/barzoj-co/verdict/internal/ingest"
)

func TestParseJUnitVariantsAndStatusMapping(t *testing.T) {
	payload := `<?xml version="1.0"?>
<testsuites>
  <testsuite name="suite">
    <testcase classname="pkg.Class" name="ok" time="0.5"/>
    <testcase classname="pkg.Class" name="fail" time="1.25">
      <failure message="boom">stack</failure>
    </testcase>
    <testcase name="solo_error">
      <error message="panic">trace</error>
    </testcase>
    <testcase classname="pkg.Class" name="skip">
      <skipped message="pending"/>
    </testcase>
  </testsuite>
</testsuites>`
	res, err := ingest.ParseJUnit([]byte(payload), ingest.KeyRuleClassnameName)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]ingest.Entry{}
	for _, e := range res.Entries {
		byKey[e.AutomationKey] = e
	}
	if e := byKey["pkg.Class.ok"]; e.Status != "passed" || e.DurationMs == nil || *e.DurationMs != 500 {
		t.Fatalf("passed: %+v", e)
	}
	if e := byKey["pkg.Class.fail"]; e.Status != "failed" || e.ErrorMessage == nil || !strings.Contains(*e.ErrorMessage, "boom") {
		t.Fatalf("failed: %+v", e)
	}
	if e := byKey["solo_error"]; e.Status != "error" || e.AutomationKey != "solo_error" {
		t.Fatalf("error without classname: %+v", e)
	}
	if e := byKey["pkg.Class.skip"]; e.Status != "skipped" {
		t.Fatalf("skipped: %+v", e)
	}

	rootSuite := `<testsuite name="root"><testcase classname="A" name="b" time="2"/></testsuite>`
	res2, err := ingest.ParseJUnit([]byte(rootSuite), ingest.KeyRuleName)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Entries) != 1 || res2.Entries[0].AutomationKey != "b" {
		t.Fatalf("root suite + name rule: %+v", res2.Entries)
	}
}

func TestParseRobotLongNameAndStatus(t *testing.T) {
	payload := `<?xml version="1.0"?>
<robot>
  <suite name="Root">
    <suite name="Sub">
      <test name="Login">
        <status status="PASS" elapsed="0.01"/>
      </test>
      <test name="Broken">
        <status status="FAIL" elapsed="1.5">AssertionError</status>
      </test>
      <test name="Later">
        <status status="SKIP">not ready</status>
      </test>
      <test name="Deferred">
        <status status="NOT_RUN"/>
      </test>
      <test name="Weird">
        <status status="UNKNOWN"/>
      </test>
    </suite>
  </suite>
</robot>`
	res, err := ingest.ParseRobot([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]ingest.Entry{}
	for _, e := range res.Entries {
		byKey[e.AutomationKey] = e
	}
	if e := byKey["Root.Sub.Login"]; e.Status != "passed" {
		t.Fatalf("pass: %+v", e)
	}
	if e := byKey["Root.Sub.Broken"]; e.Status != "failed" || e.ErrorMessage == nil {
		t.Fatalf("fail: %+v", e)
	}
	if e := byKey["Root.Sub.Later"]; e.Status != "skipped" {
		t.Fatalf("skip: %+v", e)
	}
	if e := byKey["Root.Sub.Deferred"]; e.Status != "skipped" {
		t.Fatalf("not_run: %+v", e)
	}
	if e := byKey["Root.Sub.Weird"]; e.Status != "failed" {
		t.Fatalf("unknown status defaults to failed: %+v", e)
	}
}

func TestParseRobotStatusMappingCaseInsensitive(t *testing.T) {
	payload := `<?xml version="1.0"?>
<robot>
  <suite name="S">
    <test name="a"><status status="pass"/></test>
    <test name="b"><status status="Fail"/></test>
    <test name="c"><status status="skip"/></test>
    <test name="d"><status status="not_run"/></test>
    <test name="e"><status status=""/></test>
  </suite>
</robot>`
	res, err := ingest.ParseRobot([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"S.a": "passed",
		"S.b": "failed",
		"S.c": "skipped",
		"S.d": "skipped",
		"S.e": "failed",
	}
	for _, e := range res.Entries {
		if got := e.Status; got != want[e.AutomationKey] {
			t.Fatalf("%s: status=%q want %q", e.AutomationKey, got, want[e.AutomationKey])
		}
	}
}

func TestParseRobotDurationElapsedAndElapsedtime(t *testing.T) {
	payload := `<?xml version="1.0"?>
<robot>
  <suite name="Dur">
    <test name="modern"><status status="PASS" elapsed="1.5"/></test>
    <test name="legacy"><status status="PASS" elapsedtime="2500"/></test>
    <test name="prefer_elapsed"><status status="PASS" elapsed="0.25" elapsedtime="9999"/></test>
    <test name="zero_elapsed"><status status="PASS" elapsed="0"/></test>
    <test name="zero_elapsedtime"><status status="PASS" elapsedtime="0"/></test>
    <test name="empty_both"><status status="PASS" elapsed="" elapsedtime=""/></test>
    <test name="bad_elapsed_good_legacy"><status status="PASS" elapsed="not-a-number" elapsedtime="120"/></test>
    <test name="bad_elapsedtime"><status status="PASS" elapsedtime="1.5ms"/></test>
    <test name="negative_elapsed"><status status="PASS" elapsed="-2"/></test>
    <test name="negative_elapsed_with_legacy"><status status="PASS" elapsed="-2" elapsedtime="120"/></test>
    <test name="negative_elapsedtime"><status status="PASS" elapsedtime="-50"/></test>
    <test name="no_duration"><status status="SKIP"/></test>
    <test name="nan_alone"><status status="PASS" elapsed="NaN"/></test>
    <test name="inf_alone"><status status="PASS" elapsed="Inf"/></test>
    <test name="pinf_alone"><status status="PASS" elapsed="+Inf"/></test>
    <test name="ninf_alone"><status status="PASS" elapsed="-Inf"/></test>
    <test name="huge_alone"><status status="PASS" elapsed="1e20"/></test>
    <test name="junk_alone"><status status="PASS" elapsed="1.5 junk"/></test>
    <test name="nan_fallback"><status status="PASS" elapsed="NaN" elapsedtime="100"/></test>
    <test name="inf_fallback"><status status="PASS" elapsed="Inf" elapsedtime="100"/></test>
    <test name="pinf_fallback"><status status="PASS" elapsed="+Inf" elapsedtime="100"/></test>
    <test name="ninf_fallback"><status status="PASS" elapsed="-Inf" elapsedtime="100"/></test>
    <test name="huge_fallback"><status status="PASS" elapsed="1e20" elapsedtime="100"/></test>
    <test name="junk_fallback"><status status="PASS" elapsed="1.5 junk" elapsedtime="100"/></test>
  </suite>
</robot>`
	res, err := ingest.ParseRobot([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]ingest.Entry{}
	for _, e := range res.Entries {
		byKey[e.AutomationKey] = e
	}

	assertDur := func(key string, want int64) {
		t.Helper()
		e := byKey[key]
		if e.DurationMs == nil || *e.DurationMs != want {
			t.Fatalf("%s: duration=%v want %d", key, e.DurationMs, want)
		}
	}
	assertNoDur := func(key string) {
		t.Helper()
		e := byKey[key]
		if e.DurationMs != nil {
			t.Fatalf("%s: expected nil duration, got %d", key, *e.DurationMs)
		}
	}

	assertDur("Dur.modern", 1500)
	assertDur("Dur.legacy", 2500)
	assertDur("Dur.prefer_elapsed", 250) // elapsed wins over elapsedtime
	assertDur("Dur.zero_elapsed", 0)
	assertDur("Dur.zero_elapsedtime", 0)
	assertNoDur("Dur.empty_both")
	assertDur("Dur.bad_elapsed_good_legacy", 120) // fall back when elapsed is unusable
	assertNoDur("Dur.bad_elapsedtime")
	assertDur("Dur.negative_elapsed", 0)             // negative elapsed clamps to 0
	assertDur("Dur.negative_elapsed_with_legacy", 0) // clamp is usable; no fallback
	assertDur("Dur.negative_elapsedtime", 0)
	assertNoDur("Dur.no_duration")
	assertNoDur("Dur.nan_alone")
	assertNoDur("Dur.inf_alone")
	assertNoDur("Dur.pinf_alone")
	assertNoDur("Dur.ninf_alone")
	assertNoDur("Dur.huge_alone")
	assertNoDur("Dur.junk_alone")
	assertDur("Dur.nan_fallback", 100)
	assertDur("Dur.inf_fallback", 100)
	assertDur("Dur.pinf_fallback", 100)
	assertDur("Dur.ninf_fallback", 100)
	assertDur("Dur.huge_fallback", 100)
	assertDur("Dur.junk_fallback", 100)
}

func TestCollapseDuplicatesWorstWins(t *testing.T) {
	entries := []ingest.Entry{
		{AutomationKey: "a", Status: "passed", RawName: "a"},
		{AutomationKey: "a", Status: "failed", RawName: "a", ErrorMessage: strPtr("x")},
		{AutomationKey: "a", Status: "error", RawName: "a", ErrorMessage: strPtr("y")},
		{AutomationKey: "b", Status: "skipped", RawName: "b"},
	}
	out := ingest.CollapseDuplicates(entries)
	if len(out) != 2 {
		t.Fatalf("len=%d", len(out))
	}
	var a ingest.Entry
	for _, e := range out {
		if e.AutomationKey == "a" {
			a = e
		}
	}
	if a.Status != "error" || !a.Duplicate || a.OccurrenceCount != 3 {
		t.Fatalf("dup collapse: %+v", a)
	}
}

func TestParseJUnitDeclaredCharsetAfterJSONDecode(t *testing.T) {
	payload := []byte(`<?xml version="1.0" encoding="ISO-8859-1"?>
<testsuite name="root"><testcase classname="pkg.Class" name="ok" time="0.01"/></testsuite>`)
	res, err := ingest.ParseJUnit(payload, ingest.KeyRuleClassnameName)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 1 || res.Entries[0].AutomationKey != "pkg.Class.ok" {
		t.Fatalf("declared charset: %+v", res.Entries)
	}

	robot := []byte(`<?xml version="1.0" encoding="windows-1252"?>
<robot>
  <suite name="Root">
    <test name="Login"><status status="PASS"/></test>
  </suite>
</robot>`)
	rres, err := ingest.ParseRobot(robot)
	if err != nil {
		t.Fatal(err)
	}
	if len(rres.Entries) != 1 || rres.Entries[0].AutomationKey != "Root.Login" {
		t.Fatalf("robot charset: %+v", rres.Entries)
	}
}

func TestRejectXXEAndOversize(t *testing.T) {
	xxe := []byte(`<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><testsuite></testsuite>`)
	if err := ingest.RejectUnsafeXML(xxe); err == nil {
		t.Fatal("expected XXE rejection")
	}
	if _, err := ingest.ParseJUnit(xxe, ""); err == nil {
		t.Fatal("expected parse XXE rejection")
	}
	if err := ingest.CheckSize(100, 10); err == nil {
		t.Fatal("expected too large")
	}
	if err := ingest.CheckSize(10, 10); err != nil {
		t.Fatal(err)
	}
}

func TestDeclaredCharsetPassthroughAfterUTF8Decode(t *testing.T) {
	charsets := []string{"ISO-8859-1", "windows-1252", "UTF-16"}
	for _, enc := range charsets {
		junit := []byte(`<?xml version="1.0" encoding="` + enc + `"?>
<testsuites><testsuite><testcase classname="pkg.Class" name="ok" time="0.1"/></testsuite></testsuites>`)
		res, err := ingest.ParseJUnit(junit, ingest.KeyRuleClassnameName)
		if err != nil {
			t.Fatalf("junit encoding=%s: %v", enc, err)
		}
		if len(res.Entries) != 1 || res.Entries[0].AutomationKey != "pkg.Class.ok" {
			t.Fatalf("junit encoding=%s entries: %+v", enc, res.Entries)
		}

		robot := []byte(`<?xml version="1.0" encoding="` + enc + `"?>
<robot>
  <suite name="Root">
    <test name="Login"><status status="PASS" elapsed="0.01"/></test>
  </suite>
</robot>`)
		rres, err := ingest.ParseRobot(robot)
		if err != nil {
			t.Fatalf("robot encoding=%s: %v", enc, err)
		}
		if len(rres.Entries) != 1 || rres.Entries[0].AutomationKey != "Root.Login" {
			t.Fatalf("robot encoding=%s entries: %+v", enc, rres.Entries)
		}
	}

	// XXE / DTD rejection must still win over charset passthrough.
	xxe := []byte(`<?xml version="1.0" encoding="ISO-8859-1"?><!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><testsuites><testsuite><testcase name="x"/></testsuite></testsuites>`)
	if _, err := ingest.ParseJUnit(xxe, ""); err == nil {
		t.Fatal("expected XXE rejection with declared charset")
	}
}

func strPtr(s string) *string { return &s }
