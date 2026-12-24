package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMCPRepliesAreReadFromJSONOrTheLastSSEEvent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		payload, code, message string
	}{
		{`{"result":{"content":[{"text":"ok"}]}}`, "", ""},
		{"event: message\ndata: {\"error\":{\"code\":-32603,\"message\":\"boom\"}}\n\n", "rpc_-32603", "boom"},
		{"data: {}\ndata: {\"result\":{\"isError\":true,\"content\":[{\"text\":\"bad query\"}]}}", "tool_error", "bad query"},
		{`{"result":{"isError":true}}`, "tool_error", ""},
		{`{"jsonrpc":"2.0"}`, "no_result", ""},
		{`<html>`, "unreadable", "<html>"},
	}
	for _, c := range cases {
		if code, message := rpcFailure([]byte(c.payload)); code != c.code || message != c.message {
			t.Errorf("rpcFailure(%q) = %q, %q", c.payload, code, message)
		}
	}
	if !shedByServer(reply{status: 503, body: []byte(busyReply)}) || shedByServer(reply{status: 503}) {
		t.Errorf("shedByServer is wrong")
	}
	if rot := mcpRotation(dashboardInfo{id: "d1"}); len(rot) != 4 || rot[3].args["dashboard_id"] != "d1" {
		t.Errorf("rotation = %+v", rot)
	}
}

func mcpFixture(clients, inFlight int, replicas []string) *mcpRun {
	m := &mcpRun{
		e:        &env{cfg: &config{mcpClients: clients, mcpInFlight: inFlight, replicas: replicas}},
		rotation: mcpRotation(dashboardInfo{}),
		tools:    map[string]*recorder{},
		rpc:      newRecorder(),
		shed:     newRecorder(),
		errs:     newErrorLog(),
	}
	for _, c := range m.rotation {
		m.tools[c.tool] = newRecorder()
	}
	return m
}

func TestTheMCPSummaryGatesOnErrorsAndShedding(t *testing.T) {
	t.Parallel()
	m := mcpFixture(10, 4, []string{"a", "b"})
	m.tools["get_dashboard"].Observe(time.Millisecond)
	m.tools["list_datasources"].Observe(time.Millisecond)
	m.shed.Fail(503, "busy")
	m.rpc.Fail(200, "tool_error")
	m.errs.Add("get_dashboard", "tool_error", "x")
	res := m.summarize()
	byName := map[string]string{}
	for _, mt := range res.sections[0].Metrics {
		byName[mt.Name] = mt.text()
	}
	for name, want := range map[string]string{"clients": "10", "mcp shed share of all requests": "33.3%", "mcp error tool_error": "1", "get_dashboard calls": "1"} {
		if byName[name] != want {
			t.Errorf("%s = %q, want %q", name, byName[name], want)
		}
	}
	var gates []string
	for _, g := range res.gates {
		gates = append(gates, gateWord(g.Pass)+" "+g.Name+": "+g.Detail)
	}
	want := []string{
		"pass no 5xx or transport errors in mcp: 0 of 2 requests",
		"pass 4xx other than 429 under 0.1% in mcp: 0 of 2 requests",
		"FAIL no JSON-RPC or tool errors in mcp: 1 errors",
		"FAIL no mcp call shed while each server's share fits its cap: 20 calls in flight per server, cap 32; 1 shed",
	}
	if !reflect.DeepEqual(gates, want) || len(res.sections[0].Errors) != 1 {
		t.Errorf("gates = %q", gates)
	}
	if g := mcpFixture(10, 4, nil).shedGate(5); !g.Pass || g.Detail != "40 calls in flight per server exceed the cap of 32; 5 shed is expected" {
		t.Errorf("over cap gate = %+v", g)
	}
	if share(1, 0) != 0 || share(1, 4) != 25 {
		t.Errorf("share is wrong")
	}
}

func TestStreamFanOutCountsDelaysLossesAndDuplicates(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writes := []written{{"a", t0}, {"b", t0.Add(time.Second)}}
	d1 := delivery{arrived: map[string]time.Time{}, opened: true}
	d1.arrive("a", t0.Add(50*time.Millisecond))
	d1.arrive("a", t0.Add(60*time.Millisecond))
	d1.arrive("b", t0.Add(900*time.Millisecond))
	d2 := delivery{arrived: map[string]time.Time{}, opened: true}
	d2.arrive("b", t0.Add(1200*time.Millisecond))
	closed := delivery{arrived: map[string]time.Time{}}
	delays, lost := fanOut([]delivery{d1, d2, closed}, writes)
	if want := []time.Duration{50 * time.Millisecond, 0, 200 * time.Millisecond}; !reflect.DeepEqual(delays, want) || lost != 1 || d1.dups != 1 {
		t.Errorf("delays %v lost %d dups %d", delays, lost, d1.dups)
	}
	for data, want := range map[string][2]string{
		`{"type":"annotation.created","target":{"id":"x"}}`: {"annotation.created", "x"},
		`not json`: {"", ""},
	} {
		if typ, id := parseActivity(data); typ != want[0] || id != want[1] {
			t.Errorf("parseActivity(%s) = %q, %q", data, typ, id)
		}
	}
	s := &streamRun{e: &env{cfg: &config{streams: 3}}, results: []delivery{d1, d2, closed}, rec: newRecorder()}
	s.rec.Fail(429, "")
	before := [][]sample{{{name: rssMetric, value: 1000}}}
	after := [][]sample{{{name: rssMetric, value: 3000}}}
	res := s.summarize(before, after, writes, newRecorder())
	var gates []string
	for _, g := range res.gates {
		gates = append(gates, gateWord(g.Pass)+" "+g.Detail)
	}
	if want := []string{"FAIL 1 lost of 4 expected", "FAIL 1 duplicated", "FAIL 2 of 3 opened, 1 refused or dropped", "pass 0 of 1 requests", "pass 0 of 1 requests"}; !reflect.DeepEqual(gates, want) {
		t.Errorf("gates = %q", gates)
	}
	for _, m := range res.sections[0].Metrics {
		if m.Name == "server memory per stream" && m.text() != "1000 B" {
			t.Errorf("memory per stream = %s", m.text())
		}
	}
}

func TestAgentAndViewerSummariesReadTheScrapes(t *testing.T) {
	t.Parallel()
	if got := (buildOutcome{}).failureCode(); got != "unknown" {
		t.Errorf("failureCode = %q", got)
	}
	outcomes := []buildOutcome{{ok: true}, {failure: ""}, {failure: "timeout"}, {failure: "later"}}
	if got := failureDetail(outcomes, 1, 4); got != "1 of 4 succeeded; first failure: timeout" {
		t.Errorf("failureDetail = %q", got)
	}
	if got := failureDetail(outcomes[:2], 1, 2); got != "1 of 2 succeeded" {
		t.Errorf("failureDetail = %q", got)
	}
	e := &env{scrapers: []scraper{{}, {}}}
	tracker := newGaugeMax()
	tracker.observe("pool#0", 7)
	tracker.observe("slots#1", 3)
	hist := func(le string, v float64) sample {
		return sample{name: "observebase_http_request_duration_seconds_bucket", labels: map[string]string{"route": panelRoute, "status": "200", "le": le}, value: v}
	}
	before := [][]sample{{
		{name: "observebase_db_pool_empty_acquires_total", value: 1},
		{name: "observebase_proxy_cache_total", labels: map[string]string{"result": "hit"}, value: 10},
		{name: "observebase_proxy_cache_total", labels: map[string]string{"result": "miss"}, value: 10},
		hist("0.1", 0), hist("+Inf", 0),
	}}
	after := [][]sample{{
		{name: "observebase_db_pool_empty_acquires_total", value: 4},
		{name: "observebase_db_pool_max_connections", value: 20},
		{name: "observebase_datasource_slots_limit", labels: map[string]string{"datasource": "prom"}, value: 8},
		{name: "observebase_proxy_cache_total", labels: map[string]string{"result": "hit"}, value: 40},
		{name: "observebase_proxy_cache_total", labels: map[string]string{"result": "miss"}, value: 20},
		hist("0.1", 10), hist("+Inf", 10),
	}, nil}
	var got []string
	for _, m := range e.poolSection(tracker, before, after).Metrics {
		got = append(got, m.Name+"="+m.text())
	}
	for _, m := range e.slotMetrics(tracker, after) {
		got = append(got, m.Name+"="+m.text())
	}
	for _, m := range e.serverTime(before, after) {
		got = append(got, m.Name+"="+m.text()+" "+m.Result)
	}
	got = append(got, e.cacheShare(before, after).text(), e.cacheShare(after, after).text())
	want := []string{
		"server 1 connections acquired, max=7", "server 1 pool size=20", "server 2 connections acquired, max=0",
		"acquires that waited for a connection=3",
		"server 1 prom slots in use, max=0", "server 1 prom slots limit=8", "server 2 prom slots in use, max=3",
		"panel data server time p50=50 ms ", "panel data server time p95=95 ms met",
		"75.0%", "n/a",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(string(viewersSpec), `"panels"`) {
		t.Errorf("the embedded viewers dashboard has no panels")
	}
}
