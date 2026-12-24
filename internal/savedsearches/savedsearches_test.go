package savedsearches

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/links"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type fakeDS struct{ typ string }

func (f fakeDS) Type() string                      { return f.typ }
func (f fakeDS) CheckHealth(context.Context) error { return nil }
func (f fakeDS) Close() error                      { return nil }
func (f fakeDS) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return nil, nil
}
func (f fakeDS) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (f fakeDS) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return nil, nil
}
func (f fakeDS) QueryRange(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return nil, nil
}
func (f fakeDS) QueryInstant(context.Context, datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return nil, nil
}

func registry(t *testing.T) *datasource.Registry {
	reg, err := datasource.NewRegistry(slog.Default(),
		datasource.Instance{UID: "loki", Datasource: fakeDS{"loki"}},
		datasource.Instance{UID: "prom", Datasource: fakeDS{"prometheus"}},
		datasource.Instance{UID: "tempo", Datasource: fakeDS{"tempo"}},
		datasource.Instance{UID: "audit", Datasource: fakeDS{"loki"}, Audience: datasource.AudienceAdmins},
	)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

type replayGuard struct {
	existing *SavedSearch
	err      error
}

func (g replayGuard) GuardSavedSearch(context.Context, auth.Principal, CreateInput) (*SavedSearch, error) {
	return g.existing, g.err
}

type env struct {
	t       *testing.T
	d       *dbtest.Database
	service *Service
	engine  *gin.Engine
	users   map[string]auth.Principal
}

func newEnv(t *testing.T, options ...HandlerOption) *env {
	d := dbtest.New(t)
	e := &env{t: t, d: d, engine: gin.New(), users: map[string]auth.Principal{}}
	e.service = New(d.DB, folders.NewAccess(d.DB), registry(t), links.Base{}, slog.Default())
	group := e.engine.Group("/api/v1", func(c *gin.Context) {
		p := e.users[c.GetHeader("X-As")]
		ctx := datasource.WithAccess(auth.WithPrincipal(c.Request.Context(), p), datasource.Access{By: p})
		c.Request = c.Request.WithContext(ctx)
	})
	NewHandler(e.service, slog.Default(), options...).Register(auth.NewRoutes(group))
	for _, p := range []struct {
		name string
		role auth.Role
	}{{"Ada", auth.RoleAdmin}, {"Ed", auth.RoleEditor}, {"Vic", auth.RoleViewer}} {
		id := e.scalar(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, p.name, string(p.role))
		e.users[p.name] = auth.Principal{Kind: auth.KindUser, ID: id, Name: p.name, Role: p.role}
	}
	return e
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	conn, err := pgx.Connect(e.t.Context(), e.d.URL())
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var v string
	if err := conn.QueryRow(e.t.Context(), query, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) do(as, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/saved-searches"+target, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *env) saved(as, body string) SavedSearchJSON {
	e.t.Helper()
	rec := e.do(as, http.MethodPost, "", body)
	var out SavedSearchJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusCreated {
		e.t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	return out
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d", rec.Code, rec.Body, status)
	}
	_ = json.Unmarshal([]byte(body), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant %s", rec.Body, body)
	}
}

func text(s string) *string { return &s }

func TestValidateNamesTheFirstProblem(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	logs := CreateInput{Kind: KindLogs, Title: "Errors", DatasourceUID: "loki", Query: text("{app=\"x\"}")}
	with := func(change func(*CreateInput)) CreateInput {
		in := logs
		change(&in)
		return in
	}
	cases := []struct {
		in   CreateInput
		want string
	}{
		{with(func(in *CreateInput) { in.Kind = "events" }), "kind must be logs, traces or metrics"},
		{with(func(in *CreateInput) { in.Title = " " }), "title must not be empty"},
		{with(func(in *CreateInput) { in.DatasourceUID = "-x" }), "datasource_uid is not a datasource uid"},
		{with(func(in *CreateInput) { in.Query = nil }), "query is required for a logs search"},
		{with(func(in *CreateInput) { in.Query = text(" ") }), "query must not be blank"},
		{with(func(in *CreateInput) { in.Query = text(strings.Repeat("q", 8001)) }), "query must be at most 8000 characters"},
		{with(func(in *CreateInput) { in.Query = text("a\x00") }), "query must be valid text without the NUL character"},
		{with(func(in *CreateInput) { in.Filters = []byte(`[1]`) }), "filters must be an object with only the keys of a logs search"},
		{with(func(in *CreateInput) { in.Filters = []byte(`{"x":1}`) }), "filters must be an object with only the keys of a logs search"},
		{with(func(in *CreateInput) { in.Filters = []byte(`{"service":"a"}`) }), "a logs search takes only the filter key columns"},
		{with(func(in *CreateInput) { in.Filters = []byte(`{"columns":[` + strings.Repeat(`"c",`, 20) + `"c"]}`) }), "columns takes at most 20 names"},
		{with(func(in *CreateInput) { in.Filters = []byte(`{"columns":["a,b"]}`) }), "a column name is 1 to 256 characters without a comma or control characters"},
		{CreateInput{Kind: KindMetrics, Title: "M", DatasourceUID: "prom", Query: text("up"), Filters: []byte(`{"columns":["a"]}`)}, "a metrics search takes only the filter key mode"},
		{CreateInput{Kind: KindMetrics, Title: "M", DatasourceUID: "prom", Query: text("up"), Filters: []byte(`{"mode":"pie"}`)}, "mode must be graph or table"},
		{CreateInput{Kind: KindTraces, Title: "T", DatasourceUID: "tempo", Filters: []byte(`{"mode":"table"}`)}, "a traces search takes only the filter keys service, span, min, max and errors"},
		{CreateInput{Kind: KindTraces, Title: "T", DatasourceUID: "tempo", Filters: []byte(`{"span":"` + strings.Repeat("s", 201) + `"}`)}, "span must be at most 200 characters without control characters"},
		{CreateInput{Kind: KindTraces, Title: "T", DatasourceUID: "tempo", Filters: []byte(`{"min":"fast"}`)}, "min must be a duration such as 250ms or 2s"},
		{CreateInput{Kind: KindTraces, Title: "T", DatasourceUID: "tempo", Filters: []byte(`{"min":"2s","max":"1500ms"}`)}, "min must not be greater than max"},
		{with(func(in *CreateInput) { in.From = strings.Repeat("1", 65) }), "from must be at most 64 characters"},
		{with(func(in *CreateInput) { in.From = "yesterday" }), "from: "},
		{with(func(in *CreateInput) { in.To = "later" }), "to: "},
	}
	for _, c := range cases {
		_, err := validate(c.in, now)
		var invalid *InvalidInputError
		if !errors.As(err, &invalid) || invalid.Code != CodeInvalid || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.in, err, c.want)
		}
	}
	got, err := validate(CreateInput{Kind: KindTraces, Title: " Slow ", DatasourceUID: "tempo", Filters: []byte(" null "), From: "now-6h"}, now)
	if err != nil || got.Title != "Slow" || got.From != "now-6h" || got.To != "now" || !reflect.DeepEqual(got.filters, Filters{}) {
		t.Errorf("a traces search = %+v, %v", got, err)
	}
	if f, t2 := RangeOrDefault("", ""); f != "now-1h" || t2 != "now" {
		t.Errorf("default range = %s %s", f, t2)
	}
	var unsupported *InvalidInputError
	if err := fitDatasource(KindLogs, "prometheus"); !errors.As(err, &unsupported) || unsupported.Code != CodeUnsupportedDatasource || err.Error() != "a prometheus datasource cannot hold a logs search" {
		t.Errorf("fitDatasource = %v", err)
	}
}

func TestTheURLOpensTheSearchItSaved(t *testing.T) {
	t.Parallel()
	base, _ := url.Parse("https://observebase.example")
	cases := []struct {
		saved SavedSearch
		want  string
	}{
		{SavedSearch{Kind: KindLogs, DatasourceUID: "loki", Query: text("x"), From: "now-1h", To: "now", Filters: Filters{Columns: []string{"a", "b"}}}, "https://observebase.example/logs/loki?cols=a%2Cb&from=now-1h&q=x&to=now"},
		{SavedSearch{Kind: KindMetrics, DatasourceUID: "prom", Query: text("up"), From: "a", To: "b", Filters: Filters{Mode: ModeTable}}, "https://observebase.example/explore/metrics/prom?from=a&mode=table&q=up&to=b"},
		{SavedSearch{Kind: KindMetrics, DatasourceUID: "prom", Query: text("up"), From: "a", To: "b", Filters: Filters{Mode: "graph"}}, "https://observebase.example/explore/metrics/prom?from=a&q=up&to=b"},
		{SavedSearch{Kind: KindTraces, DatasourceUID: "tempo", From: "a", To: "b", Filters: Filters{Service: "api", Span: "GET", Min: "1s", Max: "2s", Errors: true}}, "https://observebase.example/traces/tempo?errors=1&from=a&max=2s&min=1s&service=api&span=GET&to=b"},
	}
	for _, c := range cases {
		if got := URL(base, c.saved); got != c.want {
			t.Errorf("URL = %s, want %s", got, c.want)
		}
	}
}

func TestASavedSearchKeepsEveryChangeInItsActivity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.users["Ed"]
	created := e.saved("Ed", `{"kind":"logs","title":" Errors ","datasource_uid":"loki","query":"{app=\"api\"}","filters":{"columns":["msg"]}}`)
	if created.Title != "Errors" || created.Folder.Title != "My Dashboards" || !created.Folder.Personal || created.From != "now-1h" || created.To != "now" ||
		created.URL != "/logs/loki?cols=msg&from=now-1h&q=%7Bapp%3D%22api%22%7D&to=now" || created.Actor.ID != ed.ID || created.Actor.Kind != "user" ||
		created.Permissions != (folders.Permissions{Comment: true, Edit: true, Create: true}) {
		t.Errorf("created = %+v", created)
	}
	path := "/" + created.ID
	patch := func(body string) SavedSearchJSON {
		rec := e.do("Ed", http.MethodPatch, path, body)
		var out SavedSearchJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("patch %s: %d %s", body, rec.Code, rec.Body)
		}
		return out
	}
	if got := patch(`{"title":"API errors","query":"{app=\"web\"}","from":"now-6h"}`); got.Title != "API errors" || *got.Query != `{app="web"}` || got.From != "now-6h" {
		t.Errorf("patched = %+v", got)
	}
	patch(`{"title":"API errors","filters":{"columns":["msg"]},"to":"now"}`)
	patch(`{"filters":{"columns":["level"]}}`)
	open := foldertest.Open(t, e.d, "Shared")
	if got := patch(`{"folder_id":"` + open.String() + `"}`); got.Folder.Title != "Shared" || got.Folder.ID != open.String() {
		t.Errorf("moved = %+v", got.Folder)
	}
	if rec := e.do("Ed", http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	wantBody(t, e.do("Ed", http.MethodDelete, path, ""), 404, `{"error":"saved search not found","code":"not_found"}`)

	conn, err := pgx.Connect(t.Context(), e.d.URL())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	rows, err := conn.Query(t.Context(), `SELECT type, data::text, folder_id = $2 FROM activity WHERE saved_search_id = $1 ORDER BY seq`, created.ID, open)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var typ, data string
		var inShared bool
		if err := rows.Scan(&typ, &data, &inShared); err != nil {
			t.Fatal(err)
		}
		if !inShared {
			t.Errorf("%s stayed in the old folder", typ)
		}
		got = append(got, typ+" "+data)
	}
	want := []string{
		`saved_search.created {"kind": "logs", "title": "Errors"}`,
		`saved_search.updated {"kind": "logs", "title": "API errors", "changed": ["title", "query", "range"]}`,
		`saved_search.updated {"kind": "logs", "title": "API errors", "changed": ["filters"]}`,
		`saved_search.moved {"kind": "logs", "title": "API errors", "to_folder_id": "` + open.String() + `", "from_folder_id": "` + created.Folder.ID + `"}`,
		`saved_search.deleted {"kind": "logs", "title": "API errors"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("activity =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestOnlyAnEditorOfTheFolderChangesASavedSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	shared := e.saved("Ed", `{"kind":"traces","title":"Slow","datasource_uid":"tempo","folder_id":"`+general+`"}`)
	hidden := foldertest.Restricted(t, e.d, "Hidden", "nobody")
	secret := e.saved("Ada", `{"kind":"metrics","title":"Up","datasource_uid":"prom","query":"up","folder_id":"`+hidden.String()+`"}`)
	notFound := `{"error":"saved search not found","code":"not_found"}`
	folderNotFound := `{"error":"folder not found","code":"not_found"}`
	cases := []struct {
		as, method, target, body string
		status                   int
		want                     string
	}{
		{"Vic", http.MethodPatch, "/" + shared.ID, `{"title":"x"}`, 403, `{"error":"your role does not allow this","code":"forbidden_role"}`},
		{"Vic", http.MethodDelete, "/" + shared.ID, "", 403, `{"error":"your role does not allow this","code":"forbidden_role"}`},
		{"Ed", http.MethodPatch, "/" + secret.ID, `{"title":"x"}`, 404, notFound},
		{"Ed", http.MethodDelete, "/" + secret.ID, "", 404, notFound},
		{"Ed", http.MethodPatch, "/0190a000-0000-7000-8000-00000000abcd", `{"title":"x"}`, 404, notFound},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{}`, 400, `{"error":"give a title, folder_id, query, filters, from or to to change","code":"invalid_request"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"title":""}`, 422, `{"error":"title must not be empty; enter 1 to 120 characters","code":"invalid_saved_search","reason":"text_empty"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"from":""}`, 422, `{"error":"from must not be empty","code":"invalid_saved_search"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"to":""}`, 422, `{"error":"to must not be empty","code":"invalid_saved_search"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"filters":{"columns":["a"]}}`, 422, `{"error":"a traces search takes only the filter keys service, span, min, max and errors","code":"invalid_saved_search"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"folder_id":"` + hidden.String() + `"}`, 404, folderNotFound},
		{"Vic", http.MethodPatch, "/" + shared.ID, `{"folder_id":"` + general + `"}`, 403, `{"error":"your role does not allow this","code":"forbidden_role"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"folder_id":"` + e.scalar(`SELECT id::text FROM folders WHERE owner_id = $1`, e.users["Ed"].ID) + `"}`, 409,
			`{"error":"a saved search cannot move into My Dashboards; save it there instead","code":"personal_folder","allowed_actions":["create_in"]}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{"folder_id":"x"}`, 400, `{"error":"folder_id must be a UUID","code":"invalid_request"}`},
		{"Ed", http.MethodPatch, "/x", `{}`, 400, `{"error":"id must be a UUID","code":"invalid_request"}`},
		{"Ed", http.MethodDelete, "/x", "", 400, `{"error":"id must be a UUID","code":"invalid_request"}`},
		{"Ed", http.MethodPatch, "/" + shared.ID, `{`, 400, `{"error":"request body is not valid JSON; send one JSON object","code":"invalid_request"}`},
		{"Ed", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"loki","query":"q","folder_id":"` + hidden.String() + `"}`, 404, folderNotFound},
		{"Ed", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"loki","query":"q","folder_id":"x"}`, 400, `{"error":"folder_id must be a UUID","code":"invalid_request"}`},
		{"Ed", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"nope","query":"q"}`, 422, `{"error":"datasource nope does not exist","code":"unknown_datasource"}`},
		{"Ed", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"audit","query":"q"}`, 422, `{"error":"datasource audit does not exist","code":"unknown_datasource"}`},
		{"Ed", http.MethodPost, "", `{"kind":"metrics","title":"x","datasource_uid":"loki","query":"q"}`, 422, `{"error":"a loki datasource cannot hold a metrics search","code":"unsupported_datasource"}`},
		{"Vic", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"loki","query":"q","folder_id":"` + general + `"}`, 403, `{"error":"your role does not allow this","code":"forbidden_role"}`},
		{"Ed", http.MethodPost, "", `{`, 400, `{"error":"request body is not valid JSON; send one JSON object","code":"invalid_request"}`},
		{"Ed", http.MethodGet, "?folder_id=" + hidden.String(), "", 404, folderNotFound},
		{"Ed", http.MethodGet, "?folder_id=x", "", 400, `{"error":"folder_id must be a UUID","code":"invalid_request"}`},
		{"Ed", http.MethodGet, "?kind=events", "", 400, `{"error":"kind must be logs, traces or metrics","code":"invalid_request"}`},
		{"Ed", http.MethodGet, "?limit=251", "", 400, `{"error":"limit must be an integer from 1 to 250","code":"invalid_request"}`},
		{"Ed", http.MethodGet, "?offset=1&cursor=zz", "", 400, `{"error":"use cursor or offset, not both","code":"invalid_request"}`},
		{"Ed", http.MethodGet, "?cursor=zz", "", 400, `{"error":"cursor is not valid","code":"invalid_request"}`},
	}
	for _, c := range cases {
		wantBody(t, e.do(c.as, c.method, c.target, c.body), c.status, c.want)
	}
	if rec := e.do("Ed", http.MethodPatch, "/"+shared.ID, `{"title":"Slow"}`); rec.Code != http.StatusOK {
		t.Errorf("an unchanged title: %d", rec.Code)
	}
	if n := e.scalar(`SELECT count(*)::text FROM activity WHERE saved_search_id = $1`, shared.ID); n != "1" {
		t.Errorf("refused and unchanged writes left %s activity rows", n)
	}
}

func TestTheListShowsOnlyVisibleFoldersAPageAtATime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	for _, body := range []string{
		`{"kind":"traces","title":"One","datasource_uid":"tempo","folder_id":"` + general + `"}`,
		`{"kind":"logs","title":"Two","datasource_uid":"loki","query":"q","folder_id":"` + general + `"}`,
		`{"kind":"logs","title":"Three","datasource_uid":"loki","query":"q","folder_id":"` + general + `"}`,
	} {
		e.saved("Ed", body)
	}
	e.saved("Ed", `{"kind":"logs","title":"Mine","datasource_uid":"loki","query":"q"}`)
	var titles []string
	query := "?limit=2&kind=logs"
	for {
		rec := e.do("Vic", http.MethodGet, query, "")
		var page listJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		for _, s := range page.SavedSearches {
			titles = append(titles, s.Title)
		}
		if page.NextCursor == nil {
			break
		}
		query = "?limit=2&kind=logs&cursor=" + *page.NextCursor
	}
	if !reflect.DeepEqual(titles, []string{"Three", "Two"}) {
		t.Errorf("Vic lists %v", titles)
	}
	var byOffset listJSON
	if rec := e.do("Vic", http.MethodGet, "?limit=1&offset=1&kind=logs", ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &byOffset) != nil ||
		len(byOffset.SavedSearches) != 1 || byOffset.SavedSearches[0].Title != "Two" || byOffset.NextCursor != nil || byOffset.TotalCount != 2 {
		t.Errorf("an offset page: %d %s", rec.Code, rec.Body)
	}
	var narrowed listJSON
	if rec := e.do("Vic", http.MethodGet, "?kind=traces", ""); json.Unmarshal(rec.Body.Bytes(), &narrowed) != nil || narrowed.TotalCount != 1 {
		t.Errorf("the count follows the kind: %s", rec.Body)
	}
	rec := e.do("Ed", http.MethodGet, "?folder_id="+general, "")
	if !strings.Contains(rec.Body.String(), `"title":"One"`) || strings.Contains(rec.Body.String(), "Mine") {
		t.Errorf("Ed lists General as %s", rec.Body)
	}
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "x", Role: auth.RoleViewer}
	wantBody(t, e.do("key", http.MethodGet, "", ""), 200, `{"saved_searches":[],"next_cursor":null,"total_count":0}`)
	e.d.Exec(t, `UPDATE saved_searches SET filters = '{"columns":"x"}'`)
	wantBody(t, e.do("Ed", http.MethodGet, "", ""), 500, `{"error":"internal error","code":"internal"}`)
	e.d.Exec(t, `ALTER TABLE saved_searches RENAME TO gone`)
	wantBody(t, e.do("Ed", http.MethodGet, "", ""), 500, `{"error":"internal error","code":"internal"}`)
	wantBody(t, e.do("Ed", http.MethodPatch, "/0190a000-0000-7000-8000-00000000abcd", `{"title":"x"}`), 500, `{"error":"internal error","code":"internal"}`)
	wantBody(t, e.do("Ed", http.MethodDelete, "/0190a000-0000-7000-8000-00000000abcd", ""), 500, `{"error":"internal error","code":"internal"}`)
	wantBody(t, e.do("Ed", http.MethodPost, "", `{"kind":"logs","title":"x","datasource_uid":"loki","query":"q"}`), 500, `{"error":"internal error","code":"internal"}`)
	e.d.Exec(t, `ALTER TABLE folders RENAME TO gone_folders`)
	wantBody(t, e.do("Ed", http.MethodGet, "", ""), 500, `{"error":"internal error","code":"internal"}`)
}

func TestASearchOfAnAdminsOnlyDatasourceStaysInAnAdminsOnlyFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	vault := foldertest.AdminsOnly(t, e.d, "Vault")
	wantBody(t, e.do("Ada", http.MethodPost, "", `{"kind":"logs","title":"Audit","datasource_uid":"audit","query":"q","folder_id":"`+general+`"}`), 409,
		`{"error":"this saved search reads the datasource \"audit\", which only Admins can query; save it in a folder only Admins can read","code":"restricted_content","datasource":"audit"}`)
	kept := e.saved("Ada", `{"kind":"logs","title":"Audit","datasource_uid":"audit","query":"q","folder_id":"`+vault.String()+`"}`)
	wantBody(t, e.do("Ada", http.MethodPatch, "/"+kept.ID, `{"folder_id":"`+general+`"}`), 409,
		`{"error":"this saved search reads the datasource \"audit\", which only Admins can query, so it can only move to another folder only Admins can read","code":"restricted_content","datasource":"audit"}`)
	if rec := e.do("Ada", http.MethodPatch, "/"+kept.ID, `{"query":"other"}`); rec.Code != http.StatusOK {
		t.Errorf("an edit in place: %d %s", rec.Code, rec.Body)
	}
	if folder := e.scalar(`SELECT folder_id::text FROM saved_searches WHERE id = $1`, kept.ID); folder != vault.String() {
		t.Errorf("the refused move left it in %s", folder)
	}
	id := pgtypeUUID(t, kept.ID)
	if _, err := e.service.store.update(t.Context(), actor.Actor{Kind: auth.KindUser, ID: e.users["Ada"].ID, Name: "Ada"}, id, pgtypeUUID(t, general), change{}); !errors.Is(err, errFolderMoved) {
		t.Errorf("an update after a concurrent move: %v", err)
	}
}

func TestAKeyRetryingACreateGetsTheSavedSearchBack(t *testing.T) {
	t.Parallel()
	existing := &SavedSearch{ID: "s1", Kind: KindLogs, Title: "Errors", Actor: actor.Actor{Kind: auth.KindServiceAccount, Name: "ci"}}
	e := newEnv(t, WithSaveGuard(replayGuard{existing: existing}))
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "0190a000-0000-7000-8000-000000000001", Role: auth.RoleEditor}
	rec := e.do("key", http.MethodPost, "", `{"kind":"logs","title":"Errors","datasource_uid":"loki","query":"q"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"replayed":true`) || !strings.Contains(rec.Body.String(), `"id":"s1"`) {
		t.Errorf("replay: %d %s", rec.Code, rec.Body)
	}
	failing := newEnv(t, WithSaveGuard(replayGuard{err: errors.New("boom")}))
	failing.users["key"] = e.users["key"]
	wantBody(t, failing.do("key", http.MethodPost, "", `{"kind":"logs","title":"Errors","datasource_uid":"loki","query":"q"}`), 500, `{"error":"internal error","code":"internal"}`)
}

func pgtypeUUID(t *testing.T, s string) pgtype.UUID {
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatal(err)
	}
	return id
}
