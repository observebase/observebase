package trail

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
)

type installEnv struct {
	t                *testing.T
	d                *dbtest.Database
	rec              *audit.Recorder
	srv              *httptest.Server
	now              time.Time
	installSuperuser atomic.Bool
}

func newInstallEnv(t *testing.T) *installEnv {
	t.Helper()
	d := dbtest.New(t)
	d.Exec(t, `SELECT audit_events_add_partition((now() AT TIME ZONE 'UTC')::date - n) FROM generate_series(1, 3) n`)
	rec := audit.New(audit.Config{DB: d.DB, Multi: true})
	audit.Install(rec)
	t.Cleanup(func() { audit.Install(nil) })
	logger, _ := logtest.New()
	e := &installEnv{t: t, d: d, rec: rec, now: time.Now().UTC().Truncate(time.Minute)}
	e.installSuperuser.Store(true)
	mw, err := rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(mw, func(c *gin.Context) {
		p := auth.Principal{Kind: auth.KindUser, ID: uuid.NewString(), Name: "Ada", Role: auth.RoleAdmin, ManagesInstall: e.installSuperuser.Load()}
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	})
	NewInstallHandler(NewInstallReader(d.DB, logger), logger).Register(auth.NewRoutes(r.Group("/api/v1")))
	e.srv = httptest.NewServer(r)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *installEnv) insert(at time.Time, action, target string) string {
	e.t.Helper()
	id := trailtest.IDAt(at).String()
	e.d.Exec(e.t, `INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, status, actor_kind, actor_name, initiator, origin, target_name, server_id, server_version)
VALUES (NULL, 'install', $1, $2, 'admin', $3, 'success', 200, 'user', 'Ada', 'user', 'web', nullif($4, ''), 'test', 'test')`, id, at, action, target)
	return id
}

func (e *installEnv) get(path string, query ...string) (int, string) {
	e.t.Helper()
	v := url.Values{}
	for i := 0; i+1 < len(query); i += 2 {
		v.Set(query[i], query[i+1])
	}
	resp, err := http.Get(e.srv.URL + "/api/v1/install/audit" + path + "?" + v.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func (e *installEnv) recorded(scope string) []string {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.rec.Run(ctx)
	rows, err := e.d.SQLDB(e.t).QueryContext(e.t.Context(),
		`SELECT outcome || ' ' || coalesce(reason, '-') || ' ' || coalesce(data->>'view', '-') FROM audit_events WHERE scope = $1 AND action = 'audit.install_search' ORDER BY occurred_at, seq`, scope)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestAnInstallSuperuserReadsOnlyTheInstallTrail(t *testing.T) {
	e := newInstallEnv(t)
	created := e.insert(e.now.Add(-2*time.Minute), "workspace.create", "payments")
	e.insert(e.now.Add(-time.Minute), "auth.login", "")
	inWorkspace := trailtest.Insert(t, e.d, trailtest.Event{At: e.now.Add(-time.Minute), TargetName: "payments"})[0]

	status, body := e.get("/events", "q", "payments")
	if status != http.StatusOK {
		t.Fatalf("search = %d %s", status, body)
	}
	page := decode[SearchJSON](t, body)
	if len(page.Events) != 1 || page.Events[0].ID != created || page.Events[0].Action != "workspace.create" {
		t.Errorf("a free-text search of the install trail = %s", body)
	}
	if all := decode[SearchJSON](t, func() string { _, b := e.get("/events"); return b }()); len(all.Events) != 2 {
		t.Errorf("the install trail holds %d events, want 2", len(all.Events))
	}

	if status, body := e.get("/events/" + created); status != http.StatusOK || decode[DetailJSON](t, body).Event.ID != created {
		t.Errorf("an install event = %d %s", status, body)
	}
	if status, body := e.get("/events/" + inWorkspace); status != http.StatusNotFound {
		t.Errorf("a workspace's event read through the install trail = %d %s", status, body)
	}

	e.installSuperuser.Store(false)
	if status, body := e.get("/events"); status != http.StatusForbidden {
		t.Errorf("a workspace Admin who is no Superuser = %d %s", status, body)
	}

	want := []string{"success - events", "success - events", "success - event", "failed not_found event", "denied forbidden_role -"}
	if got := e.recorded("install"); !slices.Equal(got, want) {
		t.Errorf("install trail recorded %q, want %q", got, want)
	}
	if got := e.recorded("workspace"); len(got) != 0 {
		t.Errorf("a workspace's trail recorded %q", got)
	}
}
