package metrics

import (
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/observebase/observebase/internal/ttlcache"
)

const unmatchedRoute = "unmatched"

var (
	agentQueueBuckets = prometheus.ExponentialBuckets(0.25, 2, 12)
	modelCallBuckets  = []float64{0.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300, 600}
	proxyQueryBuckets = []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
	knownMethods      = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true}
)

type Registry struct {
	registry *prometheus.Registry

	httpRequests     *prometheus.HistogramVec
	agentRuns        *prometheus.CounterVec
	agentQueueWait   *prometheus.HistogramVec
	repliesAbandoned *prometheus.CounterVec
	modelCalls       *prometheus.HistogramVec
	modelTokens      *prometheus.CounterVec
	proxyQueries     *prometheus.HistogramVec
	proxyCache       *prometheus.CounterVec
	schedulerJobs    *prometheus.CounterVec
	schedulerRunning *prometheus.GaugeVec
}

func New() *Registry {
	r := &Registry{
		registry: prometheus.NewRegistry(),
		httpRequests: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "observebase_http_request_duration_seconds",
			Help:    "Time to answer an HTTP request, by route template, method and status.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method", "status"}),
		agentRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_agent_runs_total",
			Help: "Agent runs that ended, by kind (create, revise, suggest, investigate or search) and outcome (succeeded or the failure code).",
		}, []string{"kind", "outcome"}),
		agentQueueWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "observebase_agent_queue_wait_seconds",
			Help:    "Time an agent request waited in the queue before a worker started it.",
			Buckets: agentQueueBuckets,
		}, []string{"source"}),
		repliesAbandoned: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_thread_replies_abandoned_total",
			Help: "Replies of finished agent runs that could not be posted in their comment thread within 24 hours and were given up.",
		}, nil),
		modelCalls: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "observebase_model_call_duration_seconds",
			Help:    "Time of one model call including its retries, by provider, model and outcome.",
			Buckets: modelCallBuckets,
		}, []string{"provider", "model", "outcome"}),
		modelTokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_model_tokens_total",
			Help: "Tokens the model provider reported, by direction (input, output, cache_read or cache_write).",
		}, []string{"direction"}),
		proxyQueries: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "observebase_proxy_query_duration_seconds",
			Help:    "Time of one datasource call from the query proxy, by datasource type and outcome (ok or the error code).",
			Buckets: proxyQueryBuckets,
		}, []string{"datasource_type", "outcome"}),
		proxyCache: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_proxy_cache_total",
			Help: "Panel data lookups in the query proxy's result cache, by result (hit or miss).",
		}, []string{"result"}),
		schedulerJobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_scheduler_jobs_total",
			Help: "Scheduled job runs that ended, by job and outcome.",
		}, []string{"job", "outcome"}),
		schedulerRunning: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "observebase_scheduler_job_running",
			Help: "Runs of a scheduled job in flight on this server.",
		}, []string{"job"}),
	}
	r.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		r.httpRequests, r.agentRuns, r.agentQueueWait, r.repliesAbandoned, r.modelCalls, r.modelTokens, r.proxyQueries, r.proxyCache, r.schedulerJobs, r.schedulerRunning,
	)
	return r
}

type HTTP struct{ requests *prometheus.HistogramVec }

func (r *Registry) HTTP() HTTP { return HTTP{requests: r.httpRequests} }

func (h HTTP) ObserveRequest(route, method string, status int, took time.Duration) {
	if route == "" {
		route = unmatchedRoute
	}
	if !knownMethods[method] {
		method = "other"
	}
	h.requests.WithLabelValues(route, method, strconv.Itoa(status)).Observe(took.Seconds())
}

type AgentRequests struct {
	runs             *prometheus.CounterVec
	wait             *prometheus.HistogramVec
	repliesAbandoned *prometheus.CounterVec
}

func (r *Registry) AgentRequests() AgentRequests {
	return AgentRequests{runs: r.agentRuns, wait: r.agentQueueWait, repliesAbandoned: r.repliesAbandoned}
}

func (a AgentRequests) AgentRun(kind, outcome string) {
	a.runs.WithLabelValues(kind, outcome).Inc()
}

func (a AgentRequests) RequestClaimed(source string, waited time.Duration) {
	a.wait.WithLabelValues(source).Observe(waited.Seconds())
}

func (a AgentRequests) ThreadRepliesAbandoned(replies int) {
	a.repliesAbandoned.WithLabelValues().Add(float64(replies))
}

type ModelCalls struct {
	calls  *prometheus.HistogramVec
	tokens *prometheus.CounterVec
}

func (r *Registry) ModelCalls() ModelCalls {
	return ModelCalls{calls: r.modelCalls, tokens: r.modelTokens}
}

type Tokens struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

func (m ModelCalls) ModelCall(provider, model, outcome string, took time.Duration, usage Tokens) {
	m.calls.WithLabelValues(provider, model, outcome).Observe(took.Seconds())
	for direction, n := range map[string]int64{
		"input":       usage.InputTokens,
		"output":      usage.OutputTokens,
		"cache_read":  usage.CacheReadTokens,
		"cache_write": usage.CacheWriteTokens,
	} {
		if n > 0 {
			m.tokens.WithLabelValues(direction).Add(float64(n))
		}
	}
}

type Proxy struct {
	queries *prometheus.HistogramVec
	cache   *prometheus.CounterVec
}

func (r *Registry) Proxy() Proxy { return Proxy{queries: r.proxyQueries, cache: r.proxyCache} }

func (p Proxy) ProxyQuery(datasourceType, outcome string, took time.Duration) {
	p.queries.WithLabelValues(datasourceType, outcome).Observe(took.Seconds())
}

func (p Proxy) ProxyCache(hit bool) {
	result := "miss"
	if hit {
		result = "hit"
	}
	p.cache.WithLabelValues(result).Inc()
}

type Scheduler interface {
	JobRegistered(job string, outcomes []string)
	JobStarted(job string)
	JobFinished(job, outcome string)
}

type schedulerMetrics struct {
	jobs    *prometheus.CounterVec
	running *prometheus.GaugeVec
}

func (r *Registry) Scheduler() Scheduler {
	return schedulerMetrics{jobs: r.schedulerJobs, running: r.schedulerRunning}
}

func (s schedulerMetrics) JobRegistered(job string, outcomes []string) {
	s.running.WithLabelValues(job).Set(0)
	for _, outcome := range outcomes {
		s.jobs.WithLabelValues(job, outcome).Add(0)
	}
}

func (s schedulerMetrics) JobStarted(job string) {
	s.running.WithLabelValues(job).Inc()
}

func (s schedulerMetrics) JobFinished(job, outcome string) {
	s.running.WithLabelValues(job).Dec()
	s.jobs.WithLabelValues(job, outcome).Inc()
}

func (r *Registry) Fleet(live func() int) {
	r.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "observebase_fleet_servers",
		Help: "Servers that heartbeat into this database in the last 30 seconds, this one included.",
	}, func() float64 { return float64(live()) }))
}

func (r *Registry) ServerPhase(phases []string, current func() string) {
	r.registry.MustRegister(phaseCollector{phases: phases, current: current})
}

var serverPhase = prometheus.NewDesc("observebase_server_phase", "The phase this server process is in: 1 for that phase and 0 for every other.", []string{"phase"}, nil)

type phaseCollector struct {
	phases  []string
	current func() string
}

func (phaseCollector) Describe(ch chan<- *prometheus.Desc) { ch <- serverPhase }

func (c phaseCollector) Collect(ch chan<- prometheus.Metric) {
	now := c.current()
	for _, phase := range c.phases {
		in := 0.0
		if phase == now {
			in = 1
		}
		ch <- prometheus.MustNewConstMetric(serverPhase, prometheus.GaugeValue, in, phase)
	}
}

type SlotUsage struct {
	Datasource string
	InUse      int
	Limit      int
}

func (r *Registry) DatasourceSlots(usage func() []SlotUsage) {
	r.registry.MustRegister(slotsCollector{usage: usage})
}

var (
	slotsInUse = prometheus.NewDesc("observebase_datasource_slots_in_use", "Queries running against a datasource on this server.", []string{"datasource"}, nil)
	slotsLimit = prometheus.NewDesc("observebase_datasource_slots_limit", "Queries this server allows against a datasource at once: its share of the datasource's maxConcurrentQueries.", []string{"datasource"}, nil)
)

type slotsCollector struct {
	usage func() []SlotUsage
}

func (slotsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- slotsInUse
	ch <- slotsLimit
}

func (c slotsCollector) Collect(ch chan<- prometheus.Metric) {
	for _, u := range c.usage() {
		ch <- prometheus.MustNewConstMetric(slotsInUse, prometheus.GaugeValue, float64(u.InUse), u.Datasource)
		ch <- prometheus.MustNewConstMetric(slotsLimit, prometheus.GaugeValue, float64(u.Limit), u.Datasource)
	}
}

var (
	cacheEntries   = prometheus.NewDesc("observebase_cache_entries", "Entries held by the in-memory caches of one name on this server.", []string{"cache"}, nil)
	cacheBytes     = prometheus.NewDesc("observebase_cache_bytes", "Bytes the in-memory caches of one name on this server count against their size limit.", []string{"cache"}, nil)
	cacheEvictions = prometheus.NewDesc("observebase_cache_evictions_total", "Entries an in-memory cache removed to stay within its size limit.", []string{"cache"}, nil)
)

type cacheCollector struct {
	usage func() []ttlcache.Usage
}

func (cacheCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- cacheEntries
	ch <- cacheBytes
	ch <- cacheEvictions
}

func (c cacheCollector) Collect(ch chan<- prometheus.Metric) {
	for _, u := range c.usage() {
		ch <- prometheus.MustNewConstMetric(cacheEntries, prometheus.GaugeValue, float64(u.Entries), u.Name)
		if u.Sized {
			ch <- prometheus.MustNewConstMetric(cacheBytes, prometheus.GaugeValue, float64(u.Bytes), u.Name)
		}
		ch <- prometheus.MustNewConstMetric(cacheEvictions, prometheus.CounterValue, float64(u.Evictions), u.Name)
	}
}

func (r *Registry) Caches(usage func() []ttlcache.Usage) {
	r.registry.MustRegister(cacheCollector{usage: usage})
}

var openStreams = prometheus.NewDesc("observebase_open_streams", "Event streams and live tails open on this server, by kind.", []string{"kind"}, nil)

type streamsCollector map[string]func() int

func (streamsCollector) Describe(ch chan<- *prometheus.Desc) { ch <- openStreams }

func (c streamsCollector) Collect(ch chan<- prometheus.Metric) {
	for kind, open := range c {
		ch <- prometheus.MustNewConstMetric(openStreams, prometheus.GaugeValue, float64(open()), kind)
	}
}

func (r *Registry) OpenStreams(byKind map[string]func() int) {
	r.registry.MustRegister(streamsCollector(byKind))
}

func (r *Registry) Pool(stat func() *pgxpool.Stat) {
	r.registry.MustRegister(poolCollector{stat: stat})
}

var (
	poolConnections = prometheus.NewDesc("observebase_db_pool_connections", "Database pool connections by state (acquired, idle or constructing).", []string{"state"}, nil)
	poolMax         = prometheus.NewDesc("observebase_db_pool_max_connections", "The most connections the database pool opens.", nil, nil)
	poolAcquires    = prometheus.NewDesc("observebase_db_pool_acquires_total", "Connections taken from the database pool.", nil, nil)
	poolEmpty       = prometheus.NewDesc("observebase_db_pool_empty_acquires_total", "Acquires that waited because the database pool had no idle connection.", nil, nil)
	poolWait        = prometheus.NewDesc("observebase_db_pool_acquire_wait_seconds_total", "Time spent waiting to acquire database pool connections.", nil, nil)
)

type poolCollector struct {
	stat func() *pgxpool.Stat
}

func (poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{poolConnections, poolMax, poolAcquires, poolEmpty, poolWait} {
		ch <- d
	}
}

func (c poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.stat()
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.ConstructingConns()), "constructing")
	ch <- prometheus.MustNewConstMetric(poolMax, prometheus.GaugeValue, float64(s.MaxConns()))
	ch <- prometheus.MustNewConstMetric(poolAcquires, prometheus.CounterValue, float64(s.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolEmpty, prometheus.CounterValue, float64(s.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWait, prometheus.CounterValue, s.AcquireDuration().Seconds())
}

var auditWriteBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type Audit struct {
	dropped        *prometheus.CounterVec
	writes         prometheus.Histogram
	buffered       prometheus.Gauge
	partitions     prometheus.Gauge
	exportLag      prometheus.Gauge
	exportRejected prometheus.Counter
	exportDropped  *prometheus.CounterVec
}

func (r *Registry) Audit() Audit {
	a := Audit{
		dropped: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_audit_dropped_total",
			Help: "Audit events or data keys not stored, by reason (buffer_full, write_failed or undeclared_key).",
		}, []string{"reason"}),
		writes: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "observebase_audit_write_seconds",
			Help:    "Time to write one batch of access events.",
			Buckets: auditWriteBuckets,
		}),
		buffered: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "observebase_audit_buffer_events",
			Help: "Access events waiting in this server's buffer at the last flush.",
		}),
		partitions: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "observebase_audit_partitions_ahead",
			Help: "Daily audit partitions attached after today, as of the last partition job.",
		}),
		exportLag: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "observebase_audit_export_lag_seconds",
			Help: "Seconds between the newest audit event and the last one exported over OTLP, read from the database every 15 seconds by every server that has the export set; a server without the export set exposes it at 0; 0 when caught up.",
		}),
		exportRejected: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "observebase_audit_export_rejected_total",
			Help: "Audit events the OTLP receiver accepted the request for but refused in its partial success answer; they are not sent again.",
		}),
		exportDropped: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "observebase_audit_export_dropped_total",
			Help: "Audit events the OTLP export gave up on, by reason: refused counts events the receiver refused on their own with 400, 413 or 422, retention counts gaps where events were deleted before they were exported.",
		}, []string{"reason"}),
	}
	for _, reason := range []string{"refused", "retention"} {
		a.exportDropped.WithLabelValues(reason)
	}
	r.registry.MustRegister(a.dropped, a.writes, a.buffered, a.partitions, a.exportLag, a.exportRejected, a.exportDropped)
	return a
}

func (a Audit) EventsDropped(reason string, n int) {
	a.dropped.WithLabelValues(reason).Add(float64(n))
}

func (a Audit) BatchWritten(took time.Duration) { a.writes.Observe(took.Seconds()) }

func (a Audit) BufferedEvents(n int) { a.buffered.Set(float64(n)) }

func (a Audit) PartitionsAhead(n int) { a.partitions.Set(float64(n)) }

func (a Audit) ExportLag(behind time.Duration) { a.exportLag.Set(behind.Seconds()) }

func (a Audit) ExportDropped(reason string, n int) {
	a.exportDropped.WithLabelValues(reason).Add(float64(n))
}

func (a Audit) ExportRejected(n int) { a.exportRejected.Add(float64(n)) }
