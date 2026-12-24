package health_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/scheduler"
)

const unknownID = "0190a5c0-0000-7000-8000-00000000abcd"

type jobs struct {
	mu   sync.Mutex
	err  error
	runs []string
}

func (j *jobs) RunNow(_ context.Context, name string, _ *audit.By) error {
	j.mu.Lock()
	j.runs = append(j.runs, name)
	j.mu.Unlock()
	return j.err
}

type problemJSON struct {
	Kind       string  `json:"kind"`
	PanelID    *string `json:"panel_id"`
	PanelTitle *string `json:"panel_title"`
	Variable   *string `json:"variable"`
	Code       *string `json:"code"`
	Message    *string `json:"message"`
}

type itemJSON struct {
	ID             string        `json:"id"`
	Title          string        `json:"title"`
	URL            string        `json:"url"`
	CanEdit        bool          `json:"can_edit"`
	State          string        `json:"state"`
	CheckedVersion *int          `json:"checked_version"`
	CheckedAt      *string       `json:"checked_at"`
	LastViewedAt   *string       `json:"last_viewed_at"`
	Skipped        *string       `json:"skipped"`
	Problems       []problemJSON `json:"problems"`
	Repair         *struct {
		State     string  `json:"state"`
		Outcome   string  `json:"outcome"`
		RequestID string  `json:"request_id"`
		Version   *int    `json:"version"`
		Error     *string `json:"error"`
	} `json:"repair"`
}

type listJSON struct {
	Dashboards []itemJSON `json:"dashboards"`
	NextCursor *string    `json:"next_cursor"`
	Summary    *struct {
		Dashboards      int `json:"dashboards"`
		Failing         int `json:"failing"`
		QueryFailed     int `json:"query_failed"`
		VariableFailed  int `json:"variable_failed"`
		NoData          int `json:"no_data"`
		DuplicateTitles int `json:"duplicate_titles"`
		Unopened        int `json:"unopened"`
	} `json:"summary"`
	Job struct {
		LastStartedAt  *string `json:"last_started_at"`
		LastFinishedAt *string `json:"last_finished_at"`
		LastOutcome    *string `json:"last_outcome"`
		Running        bool    `json:"running"`
	} `json:"job"`
}

type env struct {
	*world
	api     *client
	svc     *health.Service
	handler *health.Handler
	jobs    *jobs
	logs    *logtest.Capture
	editor  auth.Principal
	admin   auth.Principal
	healthy pgtype.UUID
	broken  pgtype.UUID
	mine    pgtype.UUID
	hidden  pgtype.UUID
	secret  pgtype.UUID
}

func panel(id, query string, y int) string {
	return fmt.Sprintf(`{"id":%q,"type":"timeseries","title":"Panel %s","gridPos":{"x":0,"y":%d,"w":12,"h":4},"datasource":"prom","queries":[{"query":%q}]}`, id, id, y*4, query)
}

func (e *env) imported(t *testing.T, by auth.Principal, folder pgtype.UUID, title, variables string, panels ...string) pgtype.UUID {
	t.Helper()
	raw := `{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"variables":[` + variables + `],"panels":[` + strings.Join(panels, ",") + `]}`
	d, _, _, _, err := e.dash.CreateImported(ctxAs(t, by), by, folder, []byte(raw), "", pgtype.UUID{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.ParseUUID(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

var withAgent = revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true })

func newEnv(t *testing.T, opts ...revisions.Option) *env {
	t.Helper()
	w := newWorld(t)
	logger, logs := logtest.New()
	e := &env{world: w, logs: logs, jobs: &jobs{}}
	e.svc = health.New(health.Deps{DB: w.db.DB, Runner: w.runner, Access: w.access, Links: links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false), Logger: logger, Job: "dashboard_health"})
	e.handler = health.NewHandler(t.Context(), e.svc, health.NewRepairs(e.svc, revisions.NewService(w.db.DB, slog.New(slog.DiscardHandler), opts...)), e.jobs)
	e.editor = w.user(t, "ed", auth.RoleEditor)
	e.admin = w.user(t, "root", auth.RoleAdmin)
	e.healthy = e.imported(t, e.editor, w.general, "Healthy", "", panel("ok", "vector(1)", 0))
	e.broken = e.imported(t, e.editor, w.general, "Broken",
		`{"name":"job","type":"query","datasource":"prom","query":"label_values(nothing_here_total, job)"}`,
		panel("ok", "vector(1)", 0), panel("bad", "sum(", 1), panel("empty", "absent(vector(1))", 2))
	e.mine = e.imported(t, e.editor, w.general, "Mine", "", panel("me", `vector(1) * count(up{user="${__user.login}"})`, 0))
	e.secret = foldertest.Restricted(t, w.db, "Secret", "sre")
	e.hidden = e.imported(t, e.admin, e.secret, "Hidden", "", panel("bad", "sum(", 0))
	e.api = newClient(e.handler.Register)
	e.api.as("editor", e.editor)
	e.api.as("admin", e.admin)
	e.api.as("viewer", w.user(t, "vi", auth.RoleViewer))
	e.api.as("key", w.key(t, "bot", auth.RoleViewer))
	t.Cleanup(e.handler.Wait)
	return e
}

func (e *env) list(t *testing.T, as, query string) listJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodGet, "/api/v1/dashboard-health"+query, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[listJSON](t, rec)
}

func byTitle(l listJSON) map[string]itemJSON {
	out := map[string]itemJSON{}
	for _, d := range l.Dashboards {
		out[d.Title] = d
	}
	return out
}

func kinds(it itemJSON) string {
	var out []string
	for _, p := range it.Problems {
		target := ""
		switch {
		case p.PanelID != nil:
			target = *p.PanelID
		case p.Variable != nil:
			target = *p.Variable
		}
		out = append(out, p.Kind+":"+target)
	}
	return strings.Join(out, ",")
}

func TestARunChecksEveryDashboardOnceAndRecordsItsProblems(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	before := e.list(t, "admin", "")
	if before.Summary == nil || before.Summary.Dashboards != 0 || len(before.Dashboards) != 0 {
		t.Errorf("nothing is a problem before a check: %+v", before)
	}
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	record := e.logs.Find(t, "dashboard health run finished")
	if record["checked"] != float64(4) || record["unhealthy"] != float64(2) || record["skipped"] != float64(1) || record["failed"] != float64(0) {
		t.Errorf("run = %v", record)
	}
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboards WHERE health_checked_at IS NOT NULL`); n != 4 {
		t.Errorf("health rows = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboards WHERE health_version = latest_version AND health_checked_at IS NOT NULL AND jsonb_typeof(health_issues) = 'array'`); n != 4 {
		t.Errorf("dashboards with a typed health record at their latest version = %d, want 4", n)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboards WHERE health_skipped = $1 AND health_issues = '[]'`, health.SkippedDependsOnViewer); n != 1 {
		t.Errorf("skipped dashboards = %d, want 1", n)
	}
	got := e.list(t, "admin", "")
	items := byTitle(got)
	if len(got.Dashboards) != 2 {
		t.Errorf("listed = %+v", got.Dashboards)
	}
	broken := items["Broken"]
	if broken.State != "failing" || broken.CheckedVersion == nil || *broken.CheckedVersion != 1 || broken.CheckedAt == nil || !broken.CanEdit ||
		kinds(broken) != "variable_failed:job,query_failed:bad,no_data:empty" && kinds(broken) != "query_failed:bad,no_data:empty,variable_failed:job" {
		t.Errorf("broken = %+v (%s)", broken, kinds(broken))
	}
	for _, p := range broken.Problems {
		if p.Kind == "query_failed" && (p.PanelTitle == nil || *p.PanelTitle != "Panel bad" || p.Code == nil || p.Message == nil) {
			t.Errorf("problem = %+v", p)
		}
	}
	if mine := byTitle(e.list(t, "editor", "?dashboard_id="+e.mine.String()))["Mine"]; mine.State != "skipped" || mine.Skipped == nil || *mine.Skipped != health.SkippedDependsOnViewer {
		t.Errorf("mine = %+v", mine)
	}
	if hidden := items["Hidden"]; hidden.State != "failing" {
		t.Errorf("hidden = %+v", hidden)
	}
	if _, ok := items["Healthy"]; ok {
		t.Error("a healthy dashboard is listed")
	}
	if s := got.Summary; s.Dashboards != 2 || s.Failing != 2 || s.QueryFailed != 2 || s.VariableFailed != 1 || s.NoData != 1 {
		t.Errorf("summary = %+v", s)
	}
	editor := e.list(t, "editor", "")
	if _, ok := byTitle(editor)["Hidden"]; ok || editor.Summary.Dashboards != 1 {
		t.Errorf("an editor sees only their folders: %+v", editor)
	}
	every := e.list(t, "editor", "?dashboard_id="+e.healthy.String()+"&dashboard_id="+e.healthy.String()+"&dashboard_id="+e.broken.String())
	if len(every.Dashboards) != 2 || every.Summary != nil || byTitle(every)["Healthy"].State != "healthy" {
		t.Errorf("requested ids are listed even when healthy: %+v", every)
	}
	noData := e.list(t, "editor", "?kind=no_data")
	if len(noData.Dashboards) != 1 || kinds(noData.Dashboards[0]) != "no_data:empty" {
		t.Errorf("no_data = %+v", noData)
	}
	first := e.list(t, "admin", "?limit=1")
	if len(first.Dashboards) != 1 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := e.list(t, "admin", "?limit=1&cursor="+*first.NextCursor)
	if len(second.Dashboards) != 1 || second.Dashboards[0].ID == first.Dashboards[0].ID || second.Summary != nil || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
	if folder := e.list(t, "admin", "?folder_id="+e.secret.String()); len(folder.Dashboards) != 1 || folder.Dashboards[0].Title != "Hidden" {
		t.Errorf("folder = %+v", folder)
	}
}

func TestAChangedDashboardIsOutdatedAndNotRepairedUntilTheNextCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT spec::text FROM dashboard_versions WHERE dashboard_id = $1`, e.broken).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(raw, `"title": "Broken"`, `"title": "Broken again"`, 1)
	if _, err := e.dash.Save(ctxAs(t, e.editor), e.editor, dashboards.SaveInput{DashboardID: e.broken, Parent: 1, Spec: []byte(next), Summary: "Rename", Partial: true}); err != nil {
		t.Fatal(err)
	}
	if got := byTitle(e.list(t, "editor", ""))["Broken again"]; got.State != "outdated" || got.CheckedVersion == nil || *got.CheckedVersion != 1 {
		t.Errorf("item = %+v", got)
	}
	rec := e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+e.broken.String()+`"]}`)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"reason":"nothing_to_repair"`) {
		t.Errorf("repair of an unchecked version = %d %s", rec.Code, rec.Body)
	}
}

func TestAFailingDashboardGetsOneRepairWhosePromptNamesItsProblems(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+e.broken.String()+`","`+e.healthy.String()+`","`+e.hidden.String()+`","`+e.mine.String()+`"]}`)
	wantStatus(t, rec, http.StatusAccepted)
	out := decode[struct {
		Queued []struct {
			DashboardID string `json:"dashboard_id"`
			RequestID   string `json:"request_id"`
		} `json:"queued"`
		Skipped []struct {
			DashboardID string `json:"dashboard_id"`
			Reason      string `json:"reason"`
		} `json:"skipped"`
	}](t, rec)
	if len(out.Queued) != 1 || out.Queued[0].DashboardID != e.broken.String() {
		t.Fatalf("queued = %s", rec.Body)
	}
	var reasons []string
	for _, s := range out.Skipped {
		reasons = append(reasons, s.Reason)
	}
	if strings.Join(reasons, ",") != "nothing_to_repair,not_found,nothing_to_repair" {
		t.Errorf("skipped = %s", rec.Body)
	}
	var prompt string
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT run_prompt(input, message_id) FROM runs WHERE id = $1`, out.Queued[0].RequestID).Scan(&prompt); err != nil {
		t.Fatal(err)
	}
	if !repairprompt.Is(prompt) || !strings.Contains(prompt, `- panel bad ("Panel bad") fails`) || !strings.Contains(prompt, `- panel empty ("Panel empty") returns no data`) || !strings.Contains(prompt, "- variable job resolves to nothing") {
		t.Errorf("prompt = %q", prompt)
	}
	item := byTitle(e.list(t, "editor", ""))["Broken"]
	if item.Repair == nil || item.Repair.RequestID != out.Queued[0].RequestID || item.Repair.Outcome != "queued" || item.Repair.State != "queued" {
		t.Errorf("repair = %+v", item.Repair)
	}
	outcome := func() string {
		t.Helper()
		return byTitle(e.list(t, "editor", "?dashboard_id="+e.broken.String()))["Broken"].Repair.Outcome
	}
	run := out.Queued[0].RequestID
	e.db.Exec(t, `UPDATE runs SET state = 'running' WHERE id = $1`, run)
	if got := outcome(); got != "running" {
		t.Errorf("running outcome = %s", got)
	}
	e.db.Exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	e.db.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, ref_version, body) SELECT workspace_id, id, 1, 'version', 'dashboard', dashboard_id, 1, '{}' FROM runs WHERE id = $1`, run)
	e.db.Exec(t, `UPDATE runs SET committed_kind = 'version', committed_version = 1, committed_dashboard_id = dashboard_id, result_version = 1 WHERE id = $1`, run)
	if got := outcome(); got != "still_failing" {
		t.Errorf("a version the check still fails on = %s", got)
	}
	e.db.Exec(t, `UPDATE run_outputs SET kind = 'proposal', ref_kind = 'proposal', ref_id = gen_random_uuid(), ref_version = NULL WHERE run_id = $1`, run)
	e.db.Exec(t, `UPDATE runs SET committed_kind = 'proposal', committed_version = NULL, committed_dashboard_id = NULL, result_version = NULL WHERE id = $1`, run)
	if got := outcome(); got != "proposed" {
		t.Errorf("proposal outcome = %s", got)
	}
	e.db.Exec(t, `DELETE FROM run_outputs WHERE run_id = $1`, run)
	e.db.Exec(t, `UPDATE runs SET state = 'failed', error = 'boom', committed_kind = NULL WHERE id = $1`, run)
	item = byTitle(e.list(t, "editor", "?dashboard_id="+e.broken.String()))["Broken"]
	if item.Repair.Outcome != "failed" || item.Repair.Error == nil || *item.Repair.Error != "boom" {
		t.Errorf("failed repair = %+v", item.Repair)
	}
}

func TestARepairRequestOfTheWrongShapeIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	many := strings.TrimSuffix(strings.Repeat(`"`+unknownID+`",`, 51), ",")
	for _, body := range []string{`{}`, `{"dashboard_ids":[]}`, `{"dashboard_ids":["x"]}`, `{"dashboard_ids":[` + many + `]}`} {
		wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", body), 400, "invalid_request", "send dashboard_ids with 1 to 50 dashboard UUIDs")
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+unknownID+`"]}`), 503, "agent_unavailable", revisions.ErrUnavailable.Error())
	wantError(t, e.api.do(t, "viewer", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+unknownID+`"]}`), 403, "forbidden_role", "")
}

func TestTheListRefusesBadParameters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	many := strings.Repeat("&dashboard_id="+unknownID, 51)
	for query, message := range map[string]string{
		"?folder_id=x":    "folder_id must be a UUID",
		"?dashboard_id=x": "dashboard_id must be 1 to 50 dashboard UUIDs",
		"?x=1" + many:     "dashboard_id must be 1 to 50 dashboard UUIDs",
		"?kind=broken":    "kind must be no_data, query_failed, variable_failed, duplicate_title or unopened",
		"?cursor=%21":     "invalid cursor",
		"?cursor=e30":     "invalid cursor",
		"?limit=0":        "",
	} {
		wantError(t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/dashboard-health"+query, ""), 400, "invalid_request", message)
	}
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/dashboard-health?folder_id="+e.secret.String(), ""), 404, "not_found", "folder not found")
}

func TestDuplicateTitlesAndUnopenedDashboardsAreComputedOnRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	twin := e.imported(t, e.editor, e.general, "Healthy", "", panel("ok", "vector(1)", 0))
	e.db.Exec(t, `UPDATE dashboards SET created_at = now() - interval '100 days' WHERE id = $1`, e.healthy)
	got := byTitle(e.list(t, "editor", "?dashboard_id="+e.healthy.String()+"&dashboard_id="+twin.String()))
	if len(got) != 1 {
		t.Fatalf("both twins share a title: %+v", got)
	}
	all := e.list(t, "editor", "?kind=duplicate_title")
	if len(all.Dashboards) != 2 {
		t.Errorf("duplicates = %+v", all)
	}
	old := e.list(t, "editor", "?kind=unopened")
	if len(old.Dashboards) != 1 || old.Dashboards[0].ID != e.healthy.String() || kinds(old.Dashboards[0]) != "unopened:" {
		t.Errorf("unopened = %+v", old)
	}
	wantStatus(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboards/"+e.healthy.String()+"/views", ""), http.StatusNoContent)
	if old := e.list(t, "editor", "?kind=unopened"); len(old.Dashboards) != 0 {
		t.Errorf("a viewed dashboard is still unopened: %+v", old)
	}
	if s := e.list(t, "editor", "").Summary; s.DuplicateTitles != 2 || s.Unopened != 0 {
		t.Errorf("summary = %+v", s)
	}
}

func TestOnlyUsersRecordViewsAndAnyViewerReadsTheCount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	path := "/api/v1/dashboards/" + e.healthy.String() + "/views"
	for _, as := range []string{"editor", "viewer", "editor", "key"} {
		wantStatus(t, e.api.do(t, as, http.MethodPost, path, ""), http.StatusNoContent)
	}
	rec := e.api.do(t, "viewer", http.MethodGet, path, "")
	got := decode[map[string]int](t, rec)
	if rec.Code != 200 || got["view_count"] != 2 || got["window_days"] != 30 {
		t.Errorf("views = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/dashboards/"+e.hidden.String()+"/views", ""), 404, "not_found", "dashboard not found")
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboards/"+unknownID+"/views", ""), 404, "not_found", "dashboard not found")
	if err := e.svc.RecordView(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "nope"}, e.healthy); err == nil {
		t.Error("a malformed viewer id was recorded")
	}
	if err := e.svc.RecordView(t.Context(), e.editor, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}); err != nil {
		t.Errorf("a view of a deleted dashboard is dropped: %v", err)
	}
}

func TestAnAdminStartsARunAndAFailedStartIsLogged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wantStatus(t, e.api.do(t, "admin", http.MethodPost, "/api/v1/dashboard-health/run", ""), http.StatusAccepted)
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/run", ""), 403, "forbidden_role", "")
	e.handler.Wait()
	e.jobs.err = scheduler.ErrJobLeased
	e.handler.StartRun(t.Context())
	e.handler.Wait()
	e.jobs.err = errors.New("secret scheduler failure")
	e.handler.StartRun(t.Context())
	e.handler.Wait()
	if strings.Join(e.jobs.runs, ",") != "dashboard_health,dashboard_health,dashboard_health" {
		t.Errorf("runs = %v", e.jobs.runs)
	}
	e.logs.Find(t, "dashboard health run is already running")
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "start a dashboard health run"), "health_run_failed", "secret scheduler failure")
	if n := len(e.logs.Records(t)); n < 4 {
		t.Errorf("each refused start is recorded or its record failure logged: %d records", n)
	}
}

func TestTheJobStatusIsShownWithTheList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.db.Exec(t, `INSERT INTO jobs (name, every_seconds, next_run_at, leased_by, lease_until, last_started_at, last_finished_at, last_outcome)
		VALUES ('dashboard_health', 3600, now() + interval '1 hour', 'server-1', now() + interval '5 minutes', now() - interval '1 minute', now() - interval '1 hour', 'succeeded')`)
	job := e.list(t, "viewer", "").Job
	if !job.Running || job.LastStartedAt == nil || job.LastFinishedAt == nil || job.LastOutcome == nil || *job.LastOutcome != "succeeded" {
		t.Errorf("job = %+v", job)
	}
}

func TestAStoreFailureAnswersInternal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.db.Exec(t, `ALTER TABLE dashboard_views RENAME TO dashboard_views_gone`)
	e.db.Exec(t, `ALTER TABLE jobs RENAME TO jobs_gone`)
	wantError(t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/dashboard-health", ""), 500, "internal", "internal error")
	wantError(t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/dashboards/"+e.healthy.String()+"/views", ""), 500, "internal", "internal error")
	wantStatus(t, e.api.do(t, "viewer", http.MethodPost, "/api/v1/dashboards/"+e.healthy.String()+"/views", ""), http.StatusNoContent)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "record dashboard view"), "internal", "does not exist")
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "prune dashboard view days"), "prune_views_failed", "does not exist")
}

func TestAStoredSpecThatDoesNotDecodeIsRecordedAsAFailedCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.db.Exec(t, `UPDATE dashboard_versions SET spec = jsonb_set(spec, '{panels}', '"none"') WHERE dashboard_id = $1`, e.healthy)
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	item := byTitle(e.list(t, "editor", "?dashboard_id="+e.healthy.String()))["Healthy"]
	if item.State != "failing" || len(item.Problems) != 1 || *item.Problems[0].Code != "check_failed" || *item.Problems[0].Message != "the health check could not run; the server log has the cause" {
		t.Errorf("item = %+v", item)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "dashboard health check failed"), "check_failed", "cannot unmarshal")
}

func TestARepairPromptDropsUnprintableCharactersAndCapsLongTitles(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withAgent)
	odd := e.imported(t, e.editor, e.general, "Odd", "", panel("bad", "sum(", 0))
	e.db.Exec(t, `UPDATE dashboard_versions SET spec = jsonb_set(spec, '{panels,0,title}', to_jsonb($2::text)) WHERE dashboard_id = $1`, odd, "Bell\a "+strings.Repeat("é", 90))
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+odd.String()+`"]}`)
	wantStatus(t, rec, http.StatusAccepted)
	var prompt string
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT run_prompt(input, message_id) FROM runs WHERE dashboard_id = $1`, odd).Scan(&prompt); err != nil {
		t.Fatal(err)
	}
	want := `- panel bad ("Bell ` + strings.Repeat("é", 75) + `") fails`
	if !strings.Contains(prompt, want) || strings.ContainsRune(prompt, '\a') {
		t.Errorf("prompt = %q, want a line %q", prompt, want)
	}
}

func TestACostLimitQueuesNoRepairOnAModelWithoutAPrice(t *testing.T) {
	t.Parallel()
	limited := catalogue.New(catalogue.Input{Provider: "prov-aaaaaaaa", Record: true, Models: []string{"llama"}, PricedOnly: true})
	e := newEnv(t, withAgent, revisions.WithCatalogue(limited))
	if err := e.svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/dashboard-health/repairs", `{"dashboard_ids":["`+e.broken.String()+`"]}`), 400, "model_unpriced", "")
}
