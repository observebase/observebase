package scheduler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type metrics struct {
	mu     sync.Mutex
	events []string
}

func (m *metrics) JobRegistered(job string, outcomes []string) {
	m.add("registered " + job + " " + strings.Join(outcomes, ","))
}
func (m *metrics) JobStarted(job string)           { m.add("started " + job) }
func (m *metrics) JobFinished(job, outcome string) { m.add("finished " + job + " " + outcome) }
func (m *metrics) add(e string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, e)
}
func (m *metrics) list() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.events...)
}

type jobRow struct {
	leasedBy, outcome, lastError string
	leased, finished, started    bool
}

func readJob(t *testing.T, d *dbtest.Database, name string) jobRow {
	t.Helper()
	var r jobRow
	var lease, finished, started sql.NullTime
	var outcome, lastError sql.NullString
	err := d.SQLDB(t).QueryRow(`SELECT leased_by, lease_until, last_finished_at, last_started_at, last_outcome, last_error FROM jobs WHERE name = $1`, name).
		Scan(&r.leasedBy, &lease, &finished, &started, &outcome, &lastError)
	if err != nil {
		t.Fatalf("read job %s: %v", name, err)
	}
	r.leased, r.finished, r.started, r.outcome, r.lastError = lease.Valid, finished.Valid, started.Valid, outcome.String, lastError.String
	return r
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(15 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestStateOfReadsTheLeaseTheLastRunAndTheNextRunTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	before, after := now.Add(-time.Minute), now.Add(time.Minute)
	cases := []struct {
		name  string
		facts Facts
		want  State
	}{
		{"a live lease", Facts{Leased: true, LeaseUntil: after, NextRunAt: before}, StateRunning},
		{"an expired lease without a finish", Facts{Leased: true, LeaseUntil: before, Started: true, LastStartedAt: before, NextRunAt: after}, StateInterrupted},
		{"a finish before the last start", Facts{Started: true, LastStartedAt: before, Finished: true, LastFinishedAt: before.Add(-time.Second), NextRunAt: after}, StateInterrupted},
		{"a finished run that is due", Facts{Started: true, LastStartedAt: before, Finished: true, LastFinishedAt: before, NextRunAt: now}, StateDue},
		{"a run never started and ahead", Facts{NextRunAt: after}, StateWaiting},
	}
	for _, tc := range cases {
		tc.facts.Now = now
		if got := StateOf(tc.facts); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestRegisteredReportsTheJobsAlreadyRegistered(t *testing.T) {
	t.Parallel()
	s := New(slog.New(slog.DiscardHandler), nil, &metrics{}, "a")
	if !s.Registered(HeartbeatJob) || s.Registered("later") {
		t.Fatal("Registered does not match the heartbeat job alone")
	}
	s.Register("later", time.Hour, nil)
	if !s.Registered("later") {
		t.Error("a registered job is not reported")
	}
}

func TestRegisterRefusesPartSecondsAndASecondJobOfTheSameName(t *testing.T) {
	t.Parallel()
	s := New(slog.New(slog.DiscardHandler), nil, &metrics{}, "a")
	for _, every := range []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register every %v did not panic", every)
				}
			}()
			s.Register("j", every, nil)
		}()
	}
	defer func() {
		if p := recover(); p != "scheduler: job "+HeartbeatJob+" is registered twice" {
			t.Errorf("panic = %v", p)
		}
	}()
	s.Register(HeartbeatJob, time.Second, nil)
}

func TestRunNowRecordsEachOutcomeAndItsAuditEvent(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	m := &metrics{}
	s := New(logger, d.DB, m, "server-a")
	s.Register("ok", time.Hour, func(context.Context) error { return nil })
	s.Register("fails", time.Hour, func(context.Context) error { return errors.New("dial tcp 10.0.0.1: refused") })
	s.Register("panics", time.Hour, func(context.Context) error { panic(42) })
	by := &audit.By{Actor: audit.Actor{Kind: audit.ActorUser, ID: uuid.NullUUID{UUID: uuid.New(), Valid: true}, Name: "Ada"}, Origin: audit.Origin{Kind: audit.OriginAPI}}

	if err := s.RunNow(t.Context(), "missing", by); !errors.Is(err, ErrUnknownJob) {
		t.Fatalf("unknown job = %v", err)
	}
	for _, name := range []string{"ok", "fails", "panics"} {
		if err := s.RunNow(t.Context(), name, by); err != nil {
			t.Fatalf("RunNow(%s) = %v", name, err)
		}
	}
	for name, want := range map[string]string{"ok": OutcomeSucceeded, "fails": OutcomeFailed, "panics": OutcomeFailed} {
		row := readJob(t, d, name)
		if row.outcome != want || row.leased || row.leasedBy != "" || !row.finished {
			t.Errorf("%s row = %+v, want %s and no lease", name, row, want)
		}
	}
	if got := readJob(t, d, "panics").lastError; !strings.Contains(got, "panic_type=int") {
		t.Errorf("panic summary = %q", got)
	}
	if got := readJob(t, d, "fails").lastError; strings.Contains(got, "10.0.0.1") {
		t.Errorf("failure summary keeps the error text: %q", got)
	}
	events := d.AuditEvents(t, "job.run")
	var got []string
	for _, e := range events {
		got = append(got, e.TargetID+" "+e.Outcome+" "+e.Reason+" "+e.Data["trigger"].(string))
	}
	want := []string{"ok success  manual", "fails failed job_failed manual", "panics failed panic manual"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	var failures []map[string]any
	for _, r := range logs.Records(t) {
		if r["msg"] == "scheduled job failed" {
			logs.AssertSafeFailure(t, r, "job_failed", "10.0.0.1")
			failures = append(failures, r)
		}
	}
	if len(failures) != 2 || failures[1]["panic_type"] != "int" {
		t.Errorf("failure records = %v", failures)
	}
	if want := []string{"started ok", "finished ok succeeded"}; !reflect.DeepEqual(m.list()[4:6], want) {
		t.Errorf("metrics = %q", m.list())
	}
}

func TestRunNowRefusesAJobLeasedElsewhere(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	s := New(slog.New(slog.DiscardHandler), d.DB, &metrics{}, "server-a")
	d.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at, leased_by, lease_until) VALUES ($1, 300, now(), 'server-b', now() + interval '1 minute')`, HeartbeatJob)
	if err := s.RunNow(t.Context(), HeartbeatJob, nil); !errors.Is(err, ErrJobLeased) {
		t.Errorf("err = %v", err)
	}
}

func TestAScheduledRunWritesNoAuditEventUnlessItFails(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	s := New(slog.New(slog.DiscardHandler), d.DB, &metrics{}, "server-a")
	ran := make(chan struct{}, 1)
	s.Register("tick", time.Hour, func(context.Context) error { ran <- struct{}{}; return nil })
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	<-ran
	eventually(t, "the run to finish", func() bool { return readJob(t, d, "tick").finished })
	cancel()
	<-done
	if row := readJob(t, d, "tick"); row.outcome != OutcomeSucceeded {
		t.Errorf("row = %+v", row)
	}
	if row := readJob(t, d, HeartbeatJob); row.outcome != OutcomeSucceeded {
		t.Errorf("heartbeat row = %+v", row)
	}
	if events := d.AuditEvents(t, "job.run"); len(events) != 0 {
		t.Errorf("events = %v", events)
	}
}

func TestAJobStoppedByShutdownGivesItsLeaseBack(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	s := New(logger, d.DB, &metrics{}, "server-a")
	started := make(chan struct{})
	s.Register("slow", time.Hour, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	<-started
	d.Exec(t, `UPDATE jobs SET next_run_at = now() + interval '1 hour' WHERE name = 'slow'`)
	cancel()
	<-done
	row := readJob(t, d, "slow")
	if row.leased || row.leasedBy != "" || row.finished || !row.started {
		t.Errorf("row = %+v, want the lease given back and no finish", row)
	}
	if r := logs.Find(t, "scheduled job interrupted"); r["job"] != "slow" {
		t.Errorf("record = %v", r)
	}
}

func TestAJobThatLostItsLeaseIsReported(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	s := New(logger, d.DB, &metrics{}, "server-a")
	s.Register("taken", time.Hour, func(context.Context) error {
		d.Exec(t, `UPDATE jobs SET leased_by = 'server-b' WHERE name = 'taken'`)
		return nil
	})
	if err := s.RunNow(t.Context(), "taken", nil); err != nil {
		t.Fatal(err)
	}
	if r := logs.Find(t, "scheduled job lost its lease"); r["outcome"] != OutcomeSucceeded {
		t.Errorf("record = %v", r)
	}
	if row := readJob(t, d, "taken"); row.leasedBy != "server-b" || row.finished {
		t.Errorf("row = %+v, want the other server's lease untouched", row)
	}
}

func TestAJobWhoseAuditEventFailsStillFinishes(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	d.Exec(t, `CREATE TRIGGER refuse BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION refuse()`)
	logger, logs := logtest.New()
	s := New(logger, d.DB, &metrics{}, "server-a")
	s.Register("broken", time.Hour, func(context.Context) error { return errors.New("boom") })
	if err := s.RunNow(t.Context(), "broken", nil); err != nil {
		t.Fatal(err)
	}
	if row := readJob(t, d, "broken"); row.outcome != OutcomeFailed || row.leased {
		t.Errorf("row = %+v", row)
	}
	logs.AssertSafeFailure(t, logs.Find(t, "record scheduled job outcome"), "job_record_failed")
}

func TestStoreFailuresAreLoggedAndRetriedAtTheNextTick(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	s := New(logger, d.DB, &metrics{}, "server-a")
	d.Exec(t, `ALTER TABLE jobs RENAME TO jobs_away`)
	if s.sync(t.Context()) {
		t.Fatal("sync succeeded without a jobs table")
	}
	var running sync.WaitGroup
	s.runDue(t.Context(), &running)
	running.Wait()
	logs.AssertSafeFailure(t, logs.Find(t, "register scheduled job"), "job_register_failed")
	logs.AssertSafeFailure(t, logs.Find(t, "claim scheduled job"), "job_claim_failed")
	if err := s.RunNow(t.Context(), HeartbeatJob, nil); err == nil {
		t.Error("RunNow succeeded without a jobs table")
	}
	d.Exec(t, `ALTER TABLE jobs_away RENAME TO jobs`)
	d.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at) VALUES ($1, 300, now())`, HeartbeatJob)
	d.Exec(t, `UPDATE jobs SET last_started_at = now(), lease_until = now() - interval '1 second', leased_by = 'gone'`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !s.sync(t.Context()) || s.sync(ctx) {
		t.Fatal("sync does not follow the database and the context")
	}
	s.runDue(ctx, &running)
	if err := s.RunNow(t.Context(), HeartbeatJob, nil); err != nil {
		t.Fatal(err)
	}
	job, err := d.Queries().GetJob(t.Context(), HeartbeatJob)
	if err != nil || job.LastOutcome != OutcomeSucceeded || RowState(job, time.Now()) != StateWaiting {
		t.Errorf("an expired lease is not taken over: %+v, %v", job, err)
	}
}

func router(t *testing.T, d *dbtest.Database, role auth.Role) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		p := auth.Principal{Kind: auth.KindUser, ID: uuid.NewString(), Name: "Ada", Role: role}
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewHandler(d.DB, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(g))
	return r
}

func get(h http.Handler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/jobs", nil))
	return rec
}

func TestListJobsShowsAdminsEveryJobWithItsState(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at) VALUES ('a_waiting', 60, now() + interval '1 hour')`)
	d.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at, leased_by, lease_until, last_started_at, last_finished_at, last_outcome, last_error)
		VALUES ('b_running', 60, now(), 's', now() + interval '1 minute', now(), now() - interval '1 hour', 'failed', 'error_code=x')`)
	if rec := get(router(t, d, auth.RoleEditor)); rec.Code != http.StatusForbidden {
		t.Errorf("editor = %d", rec.Code)
	}
	rec := get(router(t, d, auth.RoleAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Jobs []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Jobs) != 2 {
		t.Fatalf("jobs = %v", body.Jobs)
	}
	waiting, running := body.Jobs[0], body.Jobs[1]
	if waiting["state"] != "waiting" || waiting["last_started_at"] != nil || waiting["last_outcome"] != nil || waiting["every_seconds"] != 60.0 {
		t.Errorf("waiting = %v", waiting)
	}
	if running["state"] != "running" || running["last_outcome"] != "failed" || running["last_error"] != "error_code=x" || running["last_started_at"] == nil {
		t.Errorf("running = %v", running)
	}
	d.Exec(t, `ALTER TABLE jobs RENAME TO jobs_away`)
	if rec := get(router(t, d, auth.RoleAdmin)); rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) {
		t.Errorf("broken store = %d %s", rec.Code, rec.Body)
	}
}

func TestRunNowReturnsAClaimFailureThatIsNotALeasedJob(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	s := New(slog.New(slog.DiscardHandler), d.DB, &metrics{}, "server-a")
	d.Exec(t, `ALTER TABLE jobs RENAME COLUMN last_started_at TO last_started_away`)
	if err := s.RunNow(t.Context(), HeartbeatJob, nil); err == nil || errors.Is(err, ErrJobLeased) {
		t.Errorf("err = %v, want the failure of the claim", err)
	}
}

func TestAJobWhoseFinishCannotBeWrittenIsReportedAndKeepsItsLease(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `CREATE FUNCTION refuse_finish() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	d.Exec(t, `CREATE TRIGGER refuse_finish BEFORE UPDATE ON jobs FOR EACH ROW WHEN (OLD.leased_by <> '' AND NEW.leased_by = '') EXECUTE FUNCTION refuse_finish()`)
	logger, logs := logtest.New()
	s := New(logger, d.DB, &metrics{}, "server-a")
	s.Register("stuck", time.Hour, func(context.Context) error { return nil })
	if err := s.RunNow(t.Context(), "stuck", nil); err != nil {
		t.Fatal(err)
	}
	logs.AssertSafeFailure(t, logs.Find(t, "record scheduled job outcome"), "job_record_failed")
	if row := readJob(t, d, "stuck"); !row.leased || row.finished {
		t.Errorf("row = %+v, want the lease kept and no finish", row)
	}
}

func TestListJobsForAClientThatWentAwayAnswersWithoutAnError(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	rec := httptest.NewRecorder()
	router(t, d, auth.RoleAdmin).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/jobs", nil).WithContext(gone))
	if rec.Code != clientgone.Status {
		t.Errorf("status = %d, want %d", rec.Code, clientgone.Status)
	}
}
