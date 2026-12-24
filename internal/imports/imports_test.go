package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/grafana"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	svc    *Service
	access *folders.Access
	dash   *dashboards.Service
	logs   *logtest.Capture
}

type source struct {
	uid     string
	aliases []string
}

func newEnv(t *testing.T, sources ...source) env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	var instances []datasource.Instance
	for _, s := range sources {
		instances = append(instances, datasource.Instance{
			UID: s.uid, Name: s.uid, GrafanaUIDs: s.aliases, Source: "file", Audience: datasource.AudienceEveryone,
			Datasource: datasource.NewUnavailable("prometheus", errors.New("upstream down")),
		})
	}
	reg, err := datasource.NewRegistry(logger, instances...)
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	dash := dashboards.New(d.DB, queryproxy.NewRunner(reg, logger), access, logger)
	return env{t: t, d: d, svc: New(d.DB, dash, access, reg, logger), access: access, dash: dash, logs: logs}
}

func (e env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e env) user(name string, role auth.Role, groups ...string) auth.Principal {
	e.t.Helper()
	id := e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('https://idp', $1, $1 || '@example.com', $1, coalesce($3, '{}'::text[])) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role), groups)
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Email: name + "@example.com", Role: role, Groups: groups}
}

func uuid(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type reply struct {
	code   int
	raw    string
	header http.Header
	body   map[string]any
}

func (e env) do(p auth.Principal, method, path string, body any) reply {
	e.t.Helper()
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(datasource.WithAccess(auth.WithPrincipal(c.Request.Context(), p), datasource.Access{By: p}))
	})
	NewHandler(e.svc, e.access).Register(auth.NewRoutes(g))
	raw, ok := body.(string)
	if !ok && body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(e.t.Context(), method, path, strings.NewReader(raw)))
	out := reply{code: w.Code, raw: w.Body.String(), header: w.Header()}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	return out
}

func grafanaJSON(uid, title, dsUID string) string {
	b, _ := json.Marshal(map[string]any{
		"uid": uid, "title": title, "schemaVersion": 41, "time": map[string]string{"from": "now-6h", "to": "now"},
		"x-original-only": "kept-only-in-the-original",
		"panels": []any{map[string]any{
			"id": 1, "type": "timeseries", "title": "Requests", "gridPos": map[string]int{"x": 0, "y": 0, "w": 12, "h": 8},
			"datasource": map[string]string{"type": "prometheus", "uid": dsUID},
			"targets":    []any{map[string]any{"refId": "A", "expr": "rate(up[5m])", "datasource": map[string]string{"type": "prometheus", "uid": dsUID}}},
		}},
	})
	return string(b)
}

func path(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func (e env) imports(p auth.Principal, query string) []map[string]any {
	e.t.Helper()
	r := e.do(p, http.MethodGet, "/api/v1/imports"+query, nil)
	if r.code != http.StatusOK {
		e.t.Fatalf("list %s = %d %s", query, r.code, r.raw)
	}
	var out []map[string]any
	for _, m := range r.body["imports"].([]any) {
		out = append(out, m.(map[string]any))
	}
	return out
}

func (e env) imported(p auth.Principal, body map[string]any) map[string]any {
	e.t.Helper()
	r := e.do(p, http.MethodPost, "/api/v1/imports", body)
	if r.code != http.StatusCreated {
		e.t.Fatalf("import = %d %s", r.code, r.raw)
	}
	return r.body
}

func TestAnImportSavesTheConvertedDashboardAndNeverReturnsTheOriginal(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	raw := grafanaJSON("g1", "Checkout", "prom")
	var bodies []string

	pv := e.do(eddie, http.MethodPost, "/api/v1/imports/preview", map[string]any{"json": raw})
	bodies = append(bodies, pv.raw)
	if pv.code != http.StatusOK || pv.body["ready"] != true || pv.body["existing"] != nil ||
		path(pv.body, "summary", "uid") != "g1" || path(pv.body, "report", "verified") != false || path(pv.body, "spec", "title") != "Checkout" {
		t.Fatalf("preview = %d %s", pv.code, pv.raw)
	}
	if ds := pv.body["datasources"].([]any)[0].(map[string]any); ds["match"] != "prom-a" || ds["matched_by"] != "only" {
		t.Errorf("preview datasource = %v", ds)
	}
	if got := e.one(`SELECT count(*)::text FROM dashboards`); got != "0" {
		t.Errorf("a preview saved %s dashboards", got)
	}

	cr := e.do(eddie, http.MethodPost, "/api/v1/imports", map[string]any{"json": raw})
	bodies = append(bodies, cr.raw)
	if cr.code != http.StatusCreated {
		t.Fatalf("import = %d %s", cr.code, cr.raw)
	}
	dashID := path(cr.body, "dashboard", "id").(string)
	imp := cr.body["import"].(map[string]any)
	if cr.header.Get("Location") != "/api/v1/dashboards/"+dashID || cr.body["folder_note"] != nil ||
		path(cr.body, "dashboard", "folder", "personal") != true || path(cr.body, "version", "summary") != `Imported "Checkout" from Grafana` {
		t.Errorf("import = %v %s", cr.header, cr.raw)
	}
	if imp["source"] != "grafana" || imp["grafana_uid"] != "g1" || imp["dashboard_id"] != dashID || imp["version"] != 1.0 ||
		path(imp, "created_by", "email") != "eddie@example.com" || path(imp, "actor", "label") != "eddie" || len(imp["mapping"].(map[string]any)) != 0 {
		t.Errorf("import record = %v", imp)
	}
	if path(imp, "report", "verified") != true || path(imp, "report", "counts", "unverified") != 1.0 ||
		path(imp, "report", "panels").([]any)[0].(map[string]any)["reasons"].([]any)[0] != "Query A failed on prom-a: internal error" {
		t.Errorf("report = %v", imp["report"])
	}
	if got := path(cr.body, "version", "unverified", "panels").([]any); len(got) != 1 || got[0].(map[string]any)["panel_id"] != "p1" {
		t.Errorf("unverified = %v, want the failing panel kept as unverified", got)
	}

	got := e.do(eddie, http.MethodGet, "/api/v1/dashboards/"+dashID+"/import", nil)
	bodies = append(bodies, got.raw, e.do(eddie, http.MethodGet, "/api/v1/imports", nil).raw)
	if got.code != http.StatusOK || got.body["id"] != imp["id"] || path(got.body, "report", "counts", "unverified") != 1.0 || path(got.body, "summary", "bytes") != float64(len(raw)) {
		t.Errorf("GET import = %d %s", got.code, got.raw)
	}

	if stored := e.one(`SELECT d.import::text FROM dashboards d WHERE d.import IS NOT NULL`); strings.Contains(stored, "kept-only-in-the-original") || strings.Contains(stored, `"original"`) {
		t.Errorf("the stored import keeps the uploaded JSON: %s", stored)
	}
	for _, b := range bodies {
		if strings.Contains(b, "kept-only-in-the-original") || strings.Contains(b, `"original"`) {
			t.Errorf("a response carries the original Grafana JSON: %s", b)
		}
	}
	rec := e.logs.Find(t, "dashboard imported")
	if rec["dashboard_id"] != dashID || rec["unverified"] != 1.0 || rec["replayed"] != false {
		t.Errorf("log = %v", rec)
	}
	e.logs.AssertAbsent(t, "upstream down", "rate(up[5m])")
}

var plainSpec = []byte(`{"specVersion":"0","title":"Plain","time":{"from":"now-15m","to":"now"},"panels":[{"id":"p1","type":"text","title":"Notes","gridPos":{"x":0,"y":0,"w":6,"h":4},"content":"hi"}]}`)

func apiJSON(uid, title, folder string) string {
	var inner map[string]any
	_ = json.Unmarshal([]byte(grafanaJSON(uid, title, "prom")), &inner)
	b, _ := json.Marshal(map[string]any{"dashboard": inner, "meta": map[string]any{"folderTitle": folder}})
	return string(b)
}

func TestTheGrafanaFolderBecomesTheTargetOrANoteSaysWhereTheDashboardWent(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	foldertest.AdminsOnly(t, e.d, "Finance")

	made := e.imported(eddie, map[string]any{"json": apiJSON("g1", "Checkout", "Payments")})
	if path(made, "dashboard", "folder", "title") != "Payments" || made["folder_note"] != nil || path(made, "import", "summary", "format") != "api" {
		t.Errorf("import into Payments = %v", made)
	}
	again := e.imported(eddie, map[string]any{"json": apiJSON("g2", "Cart", "payments")})
	if path(again, "dashboard", "folder", "id") != path(made, "dashboard", "folder", "id") {
		t.Errorf("second import went to %v, want the existing Payments folder", again["dashboard"])
	}
	named := e.imported(eddie, map[string]any{"json": apiJSON("g3", "Ledger", "Payments"), "folder": "  Finance "})
	if path(named, "dashboard", "folder", "title") != "My Dashboards" || named["folder_note"] != `Folder "Finance" is not available to you, so the dashboard went to "My Dashboards".` {
		t.Errorf("import into a hidden folder = %v %v", named["dashboard"], named["folder_note"])
	}
	general := e.imported(eddie, map[string]any{"json": apiJSON("g4", "Home", "General")})
	if path(general, "dashboard", "folder", "personal") != true {
		t.Errorf("a reserved folder title = %v, want the default folder", general["dashboard"])
	}
	if got := e.one(`SELECT string_agg(title, ',' ORDER BY title) FROM folders WHERE NOT personal AND NOT general`); got != "Finance,Payments" {
		t.Errorf("folders = %s", got)
	}
}

func TestEveryDatasourceNeedsAMatchBeforeImporting(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"}, source{uid: "prom-b", aliases: []string{"legacy"}})
	eddie := e.user("eddie", auth.RoleEditor)

	pv := e.do(eddie, http.MethodPost, "/api/v1/imports/preview", map[string]any{"json": grafanaJSON("g1", "Checkout", "prom")})
	ds := pv.body["datasources"].([]any)[0].(map[string]any)
	if pv.code != http.StatusOK || pv.body["ready"] != false || ds["match"] != nil || len(ds["candidates"].([]any)) != 2 {
		t.Fatalf("preview = %d %s", pv.code, pv.raw)
	}
	r := e.do(eddie, http.MethodPost, "/api/v1/imports", map[string]any{"json": grafanaJSON("g1", "Checkout", "prom")})
	if r.code != http.StatusUnprocessableEntity || r.body["code"] != "datasources_unresolved" || r.body["error"] != "every datasource needs a match before importing" ||
		r.body["datasources"].([]any)[0].(map[string]any)["key"] != "prom" {
		t.Errorf("unresolved import = %d %s", r.code, r.raw)
	}
	if got := e.one(`SELECT count(*)::text FROM dashboards`); got != "0" {
		t.Errorf("an unresolved import saved %s dashboards", got)
	}
	r = e.do(eddie, http.MethodPost, "/api/v1/imports", map[string]any{"json": grafanaJSON("g1", "Checkout", "prom"), "mapping": map[string]string{"prom": "nowhere"}})
	if r.code != http.StatusUnprocessableEntity || r.body["code"] != "invalid_mapping" {
		t.Errorf("mapping to an unknown datasource = %d %s", r.code, r.raw)
	}

	mapped := e.imported(eddie, map[string]any{"json": grafanaJSON("g1", "Checkout", "prom"), "mapping": map[string]string{"prom": "prom-b"}})
	if path(mapped, "import", "mapping", "prom") != "prom-b" || path(mapped, "version", "spec", "panels").([]any)[0].(map[string]any)["datasource"] != "prom-b" {
		t.Errorf("mapped import = %v", mapped["import"])
	}
	aliased := e.imported(eddie, map[string]any{"json": grafanaJSON("g2", "Legacy", "legacy")})
	if ds := path(aliased, "import", "datasources").([]any)[0].(map[string]any); ds["match"] != "prom-b" || ds["matched_by"] == "only" {
		t.Errorf("aliased datasource = %v", ds)
	}

	shared := map[string]string{"prom": "prom-a", "other": "prom-b", "legacy": "missing"}
	if got := e.svc.MappingFor(e.ctx(eddie), []byte(grafanaJSON("g3", "X", "prom")), shared); len(got) != 1 || got["prom"] != "prom-a" {
		t.Errorf("MappingFor = %v, want only the used key with a candidate target", got)
	}
	if got := e.svc.MappingFor(e.ctx(eddie), []byte("{"), shared); len(got) != 0 {
		t.Errorf("MappingFor on bad JSON = %v", got)
	}
	if got := e.svc.MappingFor(e.ctx(eddie), []byte(grafanaJSON("g3", "X", "prom")), nil); len(got) != 0 {
		t.Errorf("MappingFor without a shared mapping = %v", got)
	}
}

func (e env) ctx(p auth.Principal) context.Context {
	return datasource.WithAccess(auth.WithPrincipal(e.t.Context(), p), datasource.Access{By: p})
}

func TestAnAlreadyImportedDashboardIsNamedOnlyToThoseWhoCanSeeIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor, "ops")
	olga := e.user("olga", auth.RoleViewer, "ops")
	nina := e.user("nina", auth.RoleEditor)
	first := e.imported(eddie, map[string]any{"json": grafanaJSON("g1", "Checkout", "prom")})
	dashID := path(first, "dashboard", "id").(string)
	foldertest.Move(t, e.d, uuid(t, dashID), foldertest.Restricted(t, e.d, "Ops", "ops"))

	for _, tc := range []struct {
		who       auth.Principal
		canUpdate any
	}{{eddie, true}, {olga, false}, {nina, nil}} {
		pv := e.do(tc.who, http.MethodPost, "/api/v1/imports/preview", map[string]any{"json": grafanaJSON("g1", "Checkout v2", "prom")})
		if tc.canUpdate == nil {
			if pv.body["existing"] != nil {
				t.Errorf("%s sees existing %v of a dashboard they cannot see", tc.who.Name, pv.body["existing"])
			}
			continue
		}
		if path(pv.body, "existing", "dashboard_id") != dashID || path(pv.body, "existing", "title") != "Checkout" ||
			path(pv.body, "existing", "version") != 1.0 || path(pv.body, "existing", "can_update") != tc.canUpdate {
			t.Errorf("%s preview existing = %v", tc.who.Name, pv.body["existing"])
		}
	}

	r := e.do(olga, http.MethodPost, "/api/v1/imports", map[string]any{"json": grafanaJSON("g1", "Checkout", "prom"), "refuse_existing": true})
	if r.code != http.StatusConflict || r.body["code"] != "already_imported" || path(r.body, "existing", "dashboard_id") != dashID ||
		r.body["error"] != `this Grafana dashboard was already imported as "Checkout" (dashboard `+dashID+`, version 1)` {
		t.Errorf("refused import = %d %s", r.code, r.raw)
	}
	second := e.imported(nina, map[string]any{"json": grafanaJSON("g1", "Checkout", "prom"), "refuse_existing": true})
	if path(second, "dashboard", "id") == dashID {
		t.Errorf("nina's import reused a dashboard she cannot see")
	}
	if got := e.one(`SELECT string_agg(coalesce(import->>'grafana_uid', ''), ',' ORDER BY import->>'created_at') FROM dashboards WHERE import IS NOT NULL`); got != "g1," || path(second, "import", "grafana_uid") != "" {
		t.Errorf("grafana uids = %q, want only the first import to hold g1", got)
	}
}

func TestAnUpdateReplacesTheImportOfTheSameGrafanaDashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor, "ops")
	olga := e.user("olga", auth.RoleViewer, "ops")
	nina := e.user("nina", auth.RoleEditor)
	first := e.imported(eddie, map[string]any{"json": grafanaJSON("g1", "Checkout", "prom")})
	dashID := path(first, "dashboard", "id").(string)
	plain, _, err := e.dash.Create(e.ctx(eddie), eddie, pgtype.UUID{}, plainSpec, "made here")
	if err != nil {
		t.Fatal(err)
	}

	up := e.do(eddie, http.MethodPost, "/api/v1/imports", map[string]any{"json": grafanaJSON("g1", "Checkout v2", "prom"), "update_dashboard": dashID})
	if up.code != http.StatusOK || up.header.Get("Location") != "" || path(up.body, "version", "version") != 2.0 ||
		path(up.body, "version", "summary") != `Updated "Checkout v2" from Grafana` || path(up.body, "import", "version") != 2.0 ||
		path(up.body, "import", "title") != "Checkout v2" || path(up.body, "import", "id") != path(first, "import", "id") {
		t.Fatalf("update = %d %s", up.code, up.raw)
	}
	if got := e.one(`SELECT (import->>'version') || ' ' || (import->>'title') FROM dashboards WHERE import IS NOT NULL`); got != "2 Checkout v2" {
		t.Errorf("stored import = %s", got)
	}

	foldertest.Move(t, e.d, uuid(t, dashID), foldertest.Restricted(t, e.d, "Ops", "ops"))
	noUID := strings.Replace(grafanaJSON("", "Checkout", "prom"), `"uid":"",`, "", 1)
	for _, tc := range []struct {
		name string
		who  auth.Principal
		body map[string]any
		code int
		want string
	}{
		{"other uid", eddie, map[string]any{"json": grafanaJSON("g9", "X", "prom"), "update_dashboard": dashID}, http.StatusConflict,
			`dashboard ` + dashID + ` was imported from the Grafana dashboard with uid "g1", but this file has the uid "g9"; import the file as a new dashboard instead`},
		{"no uid", eddie, map[string]any{"json": noUID, "update_dashboard": dashID}, http.StatusConflict,
			`dashboard ` + dashID + ` was imported from the Grafana dashboard with uid "g1", but this file has no uid; import the file as a new dashboard instead`},
		{"view only", olga, map[string]any{"json": grafanaJSON("g1", "X", "prom"), "update_dashboard": dashID}, http.StatusForbidden, ""},
		{"hidden", nina, map[string]any{"json": grafanaJSON("g1", "X", "prom"), "update_dashboard": dashID}, http.StatusNotFound, ""},
		{"unknown", eddie, map[string]any{"json": grafanaJSON("g1", "X", "prom"), "update_dashboard": "00000000-0000-0000-0000-000000000001"}, http.StatusNotFound, ""},
		{"not imported", eddie, map[string]any{"json": grafanaJSON("g1", "X", "prom"), "update_dashboard": plain.ID}, http.StatusNotFound, "the dashboard was not imported"},
	} {
		r := e.do(tc.who, http.MethodPost, "/api/v1/imports", tc.body)
		if r.code != tc.code || (tc.want != "" && r.body["error"] != tc.want) {
			t.Errorf("%s: %d %s", tc.name, r.code, r.raw)
		}
	}
	if got := e.one(`SELECT latest_version::text FROM dashboards WHERE id = $1`, dashID); got != "2" {
		t.Errorf("latest version = %s after refused updates", got)
	}

	re, err := e.svc.Reimport(e.ctx(eddie), eddie, uuid(t, dashID), Request{JSON: []byte(grafanaJSON("g7", "Any uid", "prom"))})
	if err != nil || !re.Updated || re.Version.Number != 3 || re.Record.GrafanaUID != "g1" {
		t.Errorf("Reimport = %+v, %v", re.Record, err)
	}
}

func TestImportRequestsAreCheckedBeforeAnythingIsConverted(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: "00000000-0000-0000-0000-0000000000cc", Name: "ci", Role: auth.RoleViewer}
	tooMany := map[string]string{}
	for i := range MaxMappingEntries + 1 {
		tooMany[fmt.Sprint("k", i)] = "prom-a"
	}
	valid := grafanaJSON("g1", "Checkout", "prom")
	for _, tc := range []struct {
		name string
		body any
		code int
		want string
	}{
		{"not json", "{", http.StatusBadRequest, "invalid_request"},
		{"no json", map[string]any{}, http.StatusBadRequest, "invalid_request"},
		{"empty json", map[string]any{"json": ""}, http.StatusBadRequest, "invalid_request"},
		{"mapping too long", map[string]any{"json": valid, "mapping": tooMany}, http.StatusBadRequest, "invalid_request"},
		{"empty mapping value", map[string]any{"json": valid, "mapping": map[string]string{"prom": ""}}, http.StatusBadRequest, "invalid_request"},
		{"long mapping key", map[string]any{"json": valid, "mapping": map[string]string{strings.Repeat("k", 201): "prom-a"}}, http.StatusBadRequest, "invalid_request"},
		{"bad update id", map[string]any{"json": valid, "update_dashboard": "checkout"}, http.StatusBadRequest, "invalid_request"},
		{"blank folder", map[string]any{"json": valid, "folder": "  "}, http.StatusBadRequest, "invalid_request"},
		{"json is not json", map[string]any{"json": "nope"}, http.StatusUnprocessableEntity, "invalid_json"},
		{"no panels", map[string]any{"json": `{"title":"x","panels":[]}`}, http.StatusUnprocessableEntity, "not_a_dashboard"},
		{"v2", map[string]any{"json": `{"apiVersion":"dashboard.grafana.app/v2alpha1","kind":"Dashboard","spec":{"elements":{}}}`}, http.StatusUnprocessableEntity, ""},
	} {
		for _, route := range []string{"/api/v1/imports", "/api/v1/imports/preview"} {
			r := e.do(eddie, http.MethodPost, route, tc.body)
			if r.code != tc.code || (tc.want != "" && r.body["code"] != tc.want) {
				t.Errorf("%s %s = %d %s", tc.name, route, r.code, r.raw)
			}
		}
	}
	for _, route := range []string{"/api/v1/imports", "/api/v1/imports/preview"} {
		if r := e.do(key, http.MethodPost, route, map[string]any{"json": valid}); r.code != http.StatusForbidden || r.body["code"] != "forbidden_role" {
			t.Errorf("viewer key %s = %d %s", route, r.code, r.raw)
		}
	}
	if got := e.one(`SELECT count(*)::text FROM dashboards`); got != "0" {
		t.Errorf("refused requests saved %s dashboards", got)
	}

	big := Request{JSON: make([]byte, MaxBodyBytes+1)}
	var input *grafana.InputError
	if _, err := e.svc.Reimport(e.ctx(eddie), eddie, pgtype.UUID{}, big); !errors.As(err, &input) || input.Code != "too_large" {
		t.Errorf("Reimport of a large file = %v", err)
	}
	if _, err := e.svc.Preview(e.ctx(eddie), eddie, Request{JSON: []byte(valid), Mapping: tooMany}); !errors.As(err, &input) || input.Code != "invalid_mapping" {
		t.Errorf("Preview with a long mapping = %v", err)
	}
	if _, err := e.svc.Import(e.ctx(eddie), eddie, big); !errors.As(err, &input) || input.Code != "too_large" {
		t.Errorf("Import of a large file = %v", err)
	}
	if existing, err := e.svc.ExistingFor(e.ctx(eddie), eddie, ""); existing != nil || err != nil {
		t.Errorf("ExistingFor without a uid = %v, %v", existing, err)
	}
}

func TestTheImportListShowsOnlyVisibleImportsAPageAtATime(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	nina := e.user("nina", auth.RoleEditor)
	var ids []string
	for _, uid := range []string{"g1", "g2", "g3"} {
		ids = append(ids, path(e.imported(eddie, map[string]any{"json": grafanaJSON(uid, "Board "+uid, "prom")}), "dashboard", "id").(string))
	}
	e.imported(nina, map[string]any{"json": grafanaJSON("n1", "Nina", "prom")})

	page := e.do(eddie, http.MethodGet, "/api/v1/imports?limit=2", nil)
	items := page.body["imports"].([]any)
	if page.code != http.StatusOK || len(items) != 2 || page.body["next_cursor"] == nil {
		t.Fatalf("page 1 = %d %s", page.code, page.raw)
	}
	first := items[0].(map[string]any)
	if first["title"] != "Board g3" || first["dashboard_id"] != ids[2] || path(first, "counts", "total") != 1.0 ||
		path(first, "created_by", "name") != "eddie" || path(first, "created_by", "email") != nil || first["importer_version"] == nil {
		t.Errorf("newest import = %v", first)
	}
	rest := e.imports(eddie, "?limit=2&cursor="+page.body["next_cursor"].(string))
	if len(rest) != 1 || rest[0]["title"] != "Board g1" {
		t.Errorf("page 2 = %v", rest)
	}
	if got := e.do(eddie, http.MethodGet, "/api/v1/imports?limit=2&cursor="+page.body["next_cursor"].(string), nil); got.body["next_cursor"] != nil {
		t.Errorf("last page cursor = %v", got.body["next_cursor"])
	}
	if got := e.imports(nina, ""); len(got) != 1 || got[0]["title"] != "Nina" {
		t.Errorf("nina sees %v, want only her own personal folder's import", got)
	}
	if got := e.imports(nina, "?made_by=me&dashboard_id="+ids[0]); len(got) != 0 {
		t.Errorf("filtered by another's dashboard = %v", got)
	}
	if got := e.imports(eddie, "?made_by=me&dashboard_id="+ids[0]); len(got) != 1 || got[0]["dashboard_id"] != ids[0] {
		t.Errorf("filtered = %v", got)
	}
	for _, q := range []string{"?made_by=you", "?made_by=me&made_by=me", "?dashboard_id=x", "?cursor=!!!", "?limit=0"} {
		if r := e.do(eddie, http.MethodGet, "/api/v1/imports"+q, nil); r.code != http.StatusBadRequest || r.body["code"] != "invalid_request" {
			t.Errorf("%s = %d %s", q, r.code, r.raw)
		}
	}
}

func TestADashboardsImportIsReadOnlyByThoseWhoCanSeeIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	nina := e.user("nina", auth.RoleEditor)
	dashID := path(e.imported(eddie, map[string]any{"json": grafanaJSON("g1", "Checkout", "prom")}), "dashboard", "id").(string)
	plain, _, err := e.dash.Create(e.ctx(eddie), eddie, pgtype.UUID{}, plainSpec, "made here")
	if err != nil {
		t.Fatal(err)
	}
	hidden := e.do(nina, http.MethodGet, "/api/v1/dashboards/"+dashID+"/import", nil)
	unknown := e.do(nina, http.MethodGet, "/api/v1/dashboards/00000000-0000-0000-0000-000000000001/import", nil)
	if hidden.code != http.StatusNotFound || hidden.raw != unknown.raw {
		t.Errorf("hidden = %d %s, unknown = %d %s", hidden.code, hidden.raw, unknown.code, unknown.raw)
	}
	if r := e.do(eddie, http.MethodGet, "/api/v1/dashboards/"+plain.ID+"/import", nil); r.code != http.StatusNotFound || r.body["code"] != "not_imported" {
		t.Errorf("not imported = %d %s", r.code, r.raw)
	}
	if _, err := e.svc.ForDashboard(e.ctx(eddie), uuid(t, "00000000-0000-0000-0000-000000000001")); !errors.Is(err, dashboards.ErrNotFound) {
		t.Errorf("ForDashboard of an unknown dashboard = %v", err)
	}
}

func TestARepeatedRequestReplaysTheFirstImport(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	run := e.one(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state)
		VALUES ('00000000-0000-0000-0000-000000000001', 'build', 'ask', '{"prompt": "import checkout"}', 'user', $1, 'eddie', 'user', 'running') RETURNING id`, eddie.ID)
	req := Request{JSON: []byte(grafanaJSON("g1", "Checkout", "prom")), RequestID: uuid(t, run)}
	first, err := e.svc.Import(e.ctx(eddie), eddie, req)
	if err != nil || first.Replayed {
		t.Fatalf("first: replayed %v, %v", first.Replayed, err)
	}
	if first.Record.Actor.RunID != run || first.Record.CreatedBy.Name != "eddie" {
		t.Errorf("record = %+v", first.Record)
	}
	again, err := e.svc.Import(e.ctx(eddie), eddie, req)
	if err != nil || !again.Replayed || again.Dashboard.ID != first.Dashboard.ID || again.Record.ID != first.Record.ID {
		t.Errorf("again = %+v, %v", again, err)
	}
	if got := e.one(`SELECT count(*) || ' ' || (SELECT count(*) FROM dashboards) FROM dashboards WHERE import IS NOT NULL`); got != "1 1" {
		t.Errorf("imports and dashboards = %s", got)
	}
	held, found, err := e.svc.DashboardByGrafanaUID(e.ctx(eddie), "g1")
	if err != nil || !found || held.DashboardID.String() != first.Dashboard.ID {
		t.Errorf("DashboardByGrafanaUID = %+v %v %v", held, found, err)
	}
	if _, found, err := e.svc.DashboardByGrafanaUID(e.ctx(eddie), "nope"); found || err != nil {
		t.Errorf("unknown uid = %v %v", found, err)
	}
}

func TestImportsAndPreviewsTakeASlotPerCallerAndInstance(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("eddie", auth.RoleEditor)
	nina := e.user("nina", auth.RoleEditor)
	raw := []byte(grafanaJSON("g1", "Checkout", "prom"))
	var inner error
	_, err := e.svc.ImportFrom(e.ctx(eddie), eddie, func() (Request, error) {
		_, inner = e.svc.ImportFrom(e.ctx(eddie), eddie, fixed(Request{JSON: raw}))
		return Request{}, errAnswered
	})
	if !errors.Is(err, errAnswered) || !errors.Is(inner, ErrBusy) {
		t.Errorf("nested import = %v, inner %v", err, inner)
	}
	_, err = e.svc.Reimport(e.ctx(eddie), eddie, pgtype.UUID{}, Request{JSON: make([]byte, MaxBodyBytes+1)})
	if errors.Is(err, ErrBusy) {
		t.Errorf("a slot was not released")
	}
	_, err = e.svc.PreviewFrom(e.ctx(eddie), eddie, func() (Request, error) {
		_, inner = e.svc.Preview(e.ctx(nina), nina, Request{JSON: raw})
		return Request{JSON: raw}, nil
	})
	if err != nil || inner != nil {
		t.Errorf("previews by two callers = %v, %v", err, inner)
	}

	s := newSlots(2, 3)
	var releases []func()
	for _, key := range []string{"a", "a", "b"} {
		release, ok := s.acquire(key)
		if !ok {
			t.Fatalf("acquire %s refused", key)
		}
		releases = append(releases, release)
	}
	if _, ok := s.acquire("c"); ok {
		t.Errorf("the instance limit let a fourth in")
	}
	releases[2]()
	if _, ok := s.acquire("a"); ok {
		t.Errorf("the per-caller limit let a third in")
	}
	if release, ok := s.acquire("c"); !ok {
		t.Errorf("a freed slot was not reusable")
	} else {
		release()
	}
	releases[0]()
	releases[1]()
	if len(s.byKey) != 0 || s.inFlight != 0 {
		t.Errorf("slots left = %v %d", s.byKey, s.inFlight)
	}
}

func TestFailuresAnswerTheirCodeAndInternalOnesAreLoggedSafely(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	h := NewHandler(e.svc, e.access)
	for _, tc := range []struct {
		err  error
		code int
		want string
	}{
		{ErrBusy, http.StatusTooManyRequests, "too_many_imports"},
		{folders.ErrForbidden, http.StatusForbidden, "forbidden_role"},
		{dashboards.ErrFolderNotFound, http.StatusNotFound, "not_found"},
		{&dashboards.InvalidSpecError{}, http.StatusUnprocessableEntity, "invalid_spec"},
		{errors.New("dial tcp 10.0.0.1: secret-host refused"), http.StatusInternalServerError, "internal"},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(e.t.Context(), http.MethodGet, "/api/v1/dashboards/x/import", nil)
		c.Params = gin.Params{{Key: "id", Value: "00000000-0000-0000-0000-0000000000bb"}}
		h.fail(c, "get dashboard import", tc.err)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != tc.code || (tc.want != "" && body["code"] != tc.want) {
			t.Errorf("%v = %d %s", tc.err, w.Code, w.Body)
		}
	}
	rec := e.logs.Find(t, "get dashboard import")
	e.logs.AssertSafeFailure(t, rec, "internal", "secret-host")
	if rec["dashboard_id"] != "00000000-0000-0000-0000-0000000000bb" {
		t.Errorf("log = %v", rec)
	}
}

func TestVersionSummariesFitAndCutOnARuneBoundary(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 300)
	for _, tc := range []struct{ verb, title, want string }{
		{importedPrefix, "  ", "Imported from Grafana"},
		{updatedPrefix, " Checkout ", `Updated "Checkout" from Grafana`},
	} {
		if got := versionSummary(tc.verb, tc.title); got != tc.want {
			t.Errorf("versionSummary(%q) = %q", tc.title, got)
		}
	}
	got := versionSummary(importedPrefix, long)
	if len(got) > maxSummaryBytes || !utf8.ValidString(got) || !strings.HasSuffix(got, `é" from Grafana`) {
		t.Errorf("long summary = %d bytes %q", len(got), got)
	}
}

func TestNULBytesNeverReachTheStoredColumns(t *testing.T) {
	t.Parallel()
	reason := "bad\x00reason"
	report := grafana.Report{
		Panels: []grafana.PanelLine{{Reasons: []string{"a\x00b"}}},
		Notes:  []grafana.Note{{Reason: "n\x00"}},
		Blocks: []grafana.Block{{Title: "t\x00", Path: "p\x00", Reason: &reason, Options: []grafana.OptionLine{{Path: "o\x00", Reason: &reason}},
			Blocks: []grafana.Block{{Title: "inner\x00"}}}},
	}
	replaceNULInReport(&report)
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), `\u0000`) || !strings.Contains(string(raw), "inner�") {
		t.Errorf("report = %s", raw)
	}

	_, err := encodeColumns(Request{Mapping: map[string]string{"prom": "a\x00"}}, &grafana.Result{Summary: grafana.Summary{Title: "x\x00"}})
	var invalid *dashboards.InvalidSpecError
	if !errors.As(err, &invalid) || len(invalid.Issues) != 2 || invalid.Issues[0].Path != "/mapping/prom" || invalid.Issues[1].Path != "/summary/title" {
		t.Errorf("encodeColumns = %v", err)
	}
}
