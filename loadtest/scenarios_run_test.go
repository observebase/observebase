package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func executeFake(t *testing.T, cfg *config) (int, report) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := execute(context.Background(), cfg, &stdout, &stderr)
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr.String())
	}
	return code, readReport(t, stdout.String())
}

func checkReport(t *testing.T, r report, metrics map[string]string, gates map[string]bool) {
	t.Helper()
	got := metricsOf(r)
	for name, want := range metrics {
		if got[name] != want {
			t.Errorf("%s = %q, want %q", name, got[name], want)
		}
	}
	passed := gatesOf(r)
	for name, want := range gates {
		if pass, ok := passed[name]; !ok || pass != want {
			t.Errorf("gate %s = %v (present %v), want %v", name, pass, ok, want)
		}
	}
}

func TestViewersOpenTheDashboardUntilTheirPhaseEnds(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, createdDashboard("d1", 10))
	code, r := executeFake(t, fakeConfig(t, f, "--viewers", "2", "--panel-concurrency", "10", "--duration", "200ms", "--refresh", "1h", "viewers"))
	if code != 0 {
		t.Errorf("exit %d", code)
	}
	checkReport(t, r, map[string]string{
		"Viewers, shared range: viewers":                            "2",
		"Viewers, distinct ranges: server 1 prom slots in use, max": "2",
		"Viewers, distinct ranges: viewer 5xx or transport errors":  "0",
	}, map[string]bool{"no 5xx or transport errors in Viewers, shared range": true})
}

func TestStreamsCountWhatOpenedWhatArrivedAndWhatBroke(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, createdDashboard("d1", 1))
	code, r := executeFake(t, fakeConfig(t, f, "--streams", "25", "--events", "3", "--event-every", "10ms", "streams"))
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	checkReport(t, r, map[string]string{
		"Activity streams: streams opened":                                 "10",
		"Activity streams: streams refused or dropped":                     "20",
		"Activity streams: annotations written":                            "1",
		"Activity streams: events lost":                                    "5",
		"Activity streams: events duplicated":                              "0",
		"Activity streams: stream and annotation error code stream_closed": "5",
		"Activity streams: stream and annotation error code internal":      "1",
	}, map[string]bool{"no lost events in streams": false, "no duplicated events in streams": true, "every stream opened and stayed open": false})
}

func TestAStreamToADashboardIDThatIsNoURLFailsToOpen(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, createdDashboard("d\x01", 1))
	code, r := executeFake(t, fakeConfig(t, f, "--streams", "1", "--events", "0", "streams"))
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	checkReport(t, r, map[string]string{"Activity streams: streams opened": "0", "Activity streams: streams refused or dropped": "1"}, nil)
}

func TestMCPClientsRecordShedFailedAndRefusedCalls(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, createdDashboard("d1", 1))
	code, r := executeFake(t, fakeConfig(t, f, "--mcp-clients", "1", "--mcp-in-flight", "1", "--duration", "300ms", "mcp"))
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	checkReport(t, r, map[string]string{
		"MCP tool calls: get_dashboard calls":              "1",
		"MCP tool calls: list_metrics calls":               "2",
		"MCP tool calls: list_datasources calls":           "0",
		"MCP tool calls: mcp shed by the server, 503 busy": "2",
		"MCP tool calls: mcp error tool_error":             "2",
	}, map[string]bool{"no 5xx or transport errors in mcp": false, "no JSON-RPC or tool errors in mcp": false, "no mcp call shed while each server's share fits its cap": false})
	var errs []string
	for _, e := range r.Sections[0].Errors {
		errs = append(errs, fmt.Sprintf("%s %s %d %q", e.Tool, e.Code, e.Count, e.Messages))
	}
	want := `list_datasources busy 2 ["server is busy"]|list_metrics internal 2 ["{\"code\":\"internal\"}"]|query_instant tool_error 2 ["bad query"]`
	if got := strings.Join(errs, "|"); got != want {
		t.Errorf("errors = %s\nwant %s", got, want)
	}
}

func TestAgentBuildsReportEachWayABuildCanEnd(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, "")
	code, r := executeFake(t, fakeConfig(t, f, "--builds", "6", "--build-timeout", "3500ms", "agent"))
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	checkReport(t, r, map[string]string{
		"Agent builds, 6 at once: builds submitted":               "6",
		"Agent builds, 6 at once: builds succeeded":               "1",
		"Agent builds, 6 at once: builds that ran more than once": "1",
		"Database pool during agent builds: server 1 pool size":   "0",
	}, map[string]bool{"every build succeeds in agent builds, 6 at once": false, "every build runs once in agent builds, 6 at once": false})
	var errs []string
	for _, e := range r.Sections[0].Errors {
		errs = append(errs, e.Code+" "+strings.Join(e.Messages, ";"))
	}
	want := "500 {\"code\":\"internal\"} \n" +
		"model_error key obk_[redacted] refused\n" +
		"the accepted build carries no id \n" +
		"the build did not finish before the timeout \n" +
		"the build was not accepted before the timeout "
	if strings.Join(errs, "\n") != want {
		t.Errorf("errors = %q", errs)
	}
}

func TestAScenarioWithoutItsDashboardFailsToRun(t *testing.T) {
	t.Parallel()
	for _, created := range []string{"", `{"dashboard":{"id":"d1"},"version":{"spec":{"panels":[]}}}`} {
		f := newFakeTarget(t, created)
		cfg := fakeConfig(t, f, "viewers")
		var stdout, stderr bytes.Buffer
		args := []string{"--target", f.srv.URL, "--label", "fake", "--out", cfg.out, "--viewer-keys", keyFile(t, cfg.out, "v", "obk_v0\n"), "--editor-keys", keyFile(t, cfg.out, "e", "obk_e0\n"), "viewers"}
		if code := run(args, &stdout, &stderr); code != 1 || !strings.HasSuffix(stdout.String(), "FAIL  viewers ran to the end\n") {
			t.Errorf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
		e := newEnv(cfg)
		for _, sc := range []func(context.Context, *env) (result, error){runViewers, runStreams, runMCP} {
			if _, err := sc(context.Background(), e); err == nil || !strings.Contains(err.Error(), "dashboard") {
				t.Errorf("err = %v", err)
			}
		}
	}
}

func TestScenariosStopAtOnceWhenTheirContextIsCanceled(t *testing.T) {
	t.Parallel()
	f := newFakeTarget(t, createdDashboard("d1", 1))
	e := newEnv(fakeConfig(t, f, "--ramp", "1h", "--viewers", "2", "--mcp-in-flight", "2", "--streams", "20", "all"))
	if _, err := e.dashboard(context.Background()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for _, sc := range []func(context.Context, *env) (result, error){runViewers, runStreams, runMCP} {
		if _, err := sc(canceled(), e); err != nil {
			t.Errorf("err = %v", err)
		}
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("canceled scenarios took %v", took)
	}
}

func TestStreamsStopWritingWhenCanceledBetweenAnnotations(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newFakeTarget(t, createdDashboard("d1", 1))
	f.annotating = cancel
	e := newEnv(fakeConfig(t, f, "--streams", "1", "--events", "2", "--event-every", "1h", "streams"))
	res, err := runStreams(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if got := metricsOf(report{Sections: res.sections})["Activity streams: streams opened"]; got != "1" {
		t.Errorf("streams opened = %q", got)
	}
}

func TestTheAPIClientReportsABodyCutShort(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n{"))
		_ = conn.Close()
	}))
	defer srv.Close()
	if r := newAPIClient(srv.URL, time.Second).get(context.Background(), "k", "/"); r.err == nil || r.failureCode() != "transport" {
		t.Errorf("a cut body = %+v", r)
	}
}
