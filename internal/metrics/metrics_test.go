package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/observebase/observebase/internal/ttlcache"
)

func scrape(t *testing.T, r *Registry, target string) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	body, _ := io.ReadAll(w.Body)
	return w.Code, string(body)
}

func TestEveryRecorderShowsUpInTheScrape(t *testing.T) {
	t.Parallel()
	r := New()
	r.HTTP().ObserveRequest("", "BREW", 200, time.Second)
	r.HTTP().ObserveRequest("/api/v1/dashboards/:id", "GET", 404, time.Millisecond)
	a := r.AgentRequests()
	a.AgentRun("create", "succeeded")
	a.RequestClaimed("web", 2*time.Second)
	a.ThreadRepliesAbandoned(3)
	r.ModelCalls().ModelCall("anthropic", "m", "ok", time.Second, Tokens{InputTokens: 10, CacheWriteTokens: 4})
	r.Proxy().ProxyQuery("prometheus", "ok", time.Second)
	r.Proxy().ProxyCache(true)
	r.Proxy().ProxyCache(false)
	s := r.Scheduler()
	s.JobRegistered("health", []string{"ok", "failed"})
	s.JobStarted("health")
	s.JobStarted("health")
	s.JobFinished("health", "ok")
	r.Fleet(func() int { return 3 })
	phase := "serving"
	r.ServerPhase([]string{"starting", "serving"}, func() string { return phase })
	r.DatasourceSlots(func() []SlotUsage { return []SlotUsage{{Datasource: "prom", InUse: 2, Limit: 8}} })
	pool, err := pgxpool.New(t.Context(), "postgres://u@127.0.0.1:1/db?pool_max_conns=4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r.Pool(pool.Stat)
	au := r.Audit()
	au.EventsDropped("buffer_full", 2)
	au.BatchWritten(time.Millisecond)
	au.BufferedEvents(5)
	au.PartitionsAhead(7)
	au.ExportLag(90 * time.Second)
	au.ExportDropped("refused", 4)
	au.ExportRejected(6)

	r.Caches(func() []ttlcache.Usage {
		return []ttlcache.Usage{
			{Name: "panel_data", Entries: 3, Sized: true, Bytes: 900, Evictions: 2},
			{Name: "dashboard_specs", Entries: 1},
		}
	})
	r.OpenStreams(map[string]func() int{"chat": func() int { return 2 }, "tail": func() int { return 0 }})

	code, body := scrape(t, r, "/metrics")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	for _, line := range []string{
		`observebase_http_request_duration_seconds_count{method="other",route="unmatched",status="200"} 1`,
		`observebase_http_request_duration_seconds_count{method="GET",route="/api/v1/dashboards/:id",status="404"} 1`,
		`observebase_agent_runs_total{kind="create",outcome="succeeded"} 1`,
		`observebase_agent_queue_wait_seconds_sum{source="web"} 2`,
		`observebase_thread_replies_abandoned_total 3`,
		`observebase_model_call_duration_seconds_count{model="m",outcome="ok",provider="anthropic"} 1`,
		`observebase_model_tokens_total{direction="input"} 10`,
		`observebase_model_tokens_total{direction="cache_write"} 4`,
		`observebase_proxy_query_duration_seconds_count{datasource_type="prometheus",outcome="ok"} 1`,
		`observebase_proxy_cache_total{result="hit"} 1`,
		`observebase_proxy_cache_total{result="miss"} 1`,
		`observebase_scheduler_jobs_total{job="health",outcome="failed"} 0`,
		`observebase_scheduler_jobs_total{job="health",outcome="ok"} 1`,
		`observebase_scheduler_job_running{job="health"} 1`,
		`observebase_fleet_servers 3`,
		`observebase_server_phase{phase="serving"} 1`,
		`observebase_server_phase{phase="starting"} 0`,
		`observebase_datasource_slots_in_use{datasource="prom"} 2`,
		`observebase_datasource_slots_limit{datasource="prom"} 8`,
		`observebase_db_pool_connections{state="idle"} 0`,
		`observebase_db_pool_max_connections 4`,
		`observebase_db_pool_acquire_wait_seconds_total 0`,
		`observebase_audit_dropped_total{reason="buffer_full"} 2`,
		`observebase_audit_write_seconds_count 1`,
		`observebase_audit_buffer_events 5`,
		`observebase_audit_partitions_ahead 7`,
		`observebase_audit_export_lag_seconds 90`,
		`observebase_audit_export_dropped_total{reason="refused"} 4`,
		`observebase_audit_export_dropped_total{reason="retention"} 0`,
		`observebase_audit_export_rejected_total 6`,
		`observebase_cache_entries{cache="panel_data"} 3`,
		`observebase_cache_bytes{cache="panel_data"} 900`,
		`observebase_cache_evictions_total{cache="panel_data"} 2`,
		`observebase_cache_entries{cache="dashboard_specs"} 1`,
		`observebase_cache_evictions_total{cache="dashboard_specs"} 0`,
		`observebase_open_streams{kind="chat"} 2`,
		`observebase_open_streams{kind="tail"} 0`,
		`go_goroutines `,
	} {
		if !strings.Contains(body, line) {
			t.Errorf("scrape lacks %q", line)
		}
	}
	for _, absent := range []string{`direction="output"`, `direction="cache_read"`, `observebase_cache_bytes{cache="dashboard_specs"}`} {
		if strings.Contains(body, absent) {
			t.Errorf("scrape has a zero token direction or bytes for a counted cache: %s", absent)
		}
	}
}

func TestAnEscapedPathIsNotServed(t *testing.T) {
	t.Parallel()
	if code, _ := scrape(t, New(), "/met%2Frics"); code != http.StatusNotFound {
		t.Errorf("status %d, want 404", code)
	}
}
