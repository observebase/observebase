package services_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/services"
)

type api struct {
	*world
	engine *gin.Engine
	users  map[string]auth.Principal
	run    string
}

func newAPI(t *testing.T, sources ...datasource.Instance) *api {
	t.Helper()
	w := &api{world: newWorld(t, sources...), engine: gin.New(), users: map[string]auth.Principal{}}
	for name, role := range map[string]auth.Role{"viewer": auth.RoleViewer, "editor": auth.RoleEditor, "admin": auth.RoleAdmin} {
		row, err := w.db.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name})
		if err != nil {
			t.Fatal(err)
		}
		w.db.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2) ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
		w.users[name] = auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Email: row.Email, Name: name, Role: role}
	}
	w.engine.Use(func(c *gin.Context) { c.Request = c.Request.WithContext(w.as(c.GetHeader("X-As"))) })
	services.NewHandler(w.directory, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(w.engine.Group("/api/v1")))
	return w
}

func (w *api) as(name string) context.Context {
	by := w.users[name]
	ctx := w.Context()
	if w.run != "" {
		ctx = actor.WithRun(ctx, w.run)
	}
	return datasource.WithAccess(auth.WithPrincipal(ctx, by), datasource.Access{By: by})
}

type object = map[string]any

func (w *api) do(as, method, path, body string, status int) object {
	w.Helper()
	req := httptest.NewRequestWithContext(w.Context(), method, "/api/v1/services"+path, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	w.engine.ServeHTTP(rec, req)
	if rec.Code != status {
		w.Fatalf("%s %s as %s = %d %s, want %d", method, path, as, rec.Code, rec.Body, status)
	}
	var out object
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			w.Fatal(err)
		}
	}
	return out
}

func names(list any) []string {
	out := []string{}
	for _, item := range list.([]any) {
		out = append(out, item.(object)["name"].(string))
	}
	return out
}

func (w *api) listed(as, query string) []string {
	w.Helper()
	return names(w.do(as, http.MethodGet, query, "", http.StatusOK)["services"])
}

func TestTheDirectoryIsReadByNameOwnerAndPage(t *testing.T) {
	t.Parallel()
	w := newAPI(t,
		source("jaeger", datasource.AudienceEveryone, &graphSource{fakeSource: fakeSource{kind: "jaeger", listed: []string{"web", "checkout", "payments"}}, edges: []datasource.ServiceDependency{edge("web", "checkout"), edge("checkout", "payments")}}),
		source("loki", datasource.AudienceEveryone, &fakeSource{kind: "loki", listed: []string{"checkout"}}),
	)
	w.discover()
	viewer := w.users["viewer"].ID
	group := w.stored(`INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', 'Payments') RETURNING id::text`)[0]
	w.db.Exec(t, `UPDATE services SET owner_user_id = $1 WHERE name = 'web'`, viewer)
	w.db.Exec(t, `UPDATE services SET owner_team_id = $1, links = '[{"title":"Runbook","url":"https://wiki.example.com"}]' WHERE name = 'checkout'`, group)

	want(t, "services", w.listed("viewer", ""), []string{"checkout", "payments", "web"})
	want(t, "search", w.listed("viewer", "?search=CHECK"), []string{"checkout"})
	want(t, "of the user", w.listed("viewer", "?owner=user:"+viewer), []string{"web"})
	want(t, "of the group", w.listed("viewer", "?owner=user_group:"+group), []string{"checkout"})
	page := w.do("viewer", http.MethodGet, "?limit=2", "", http.StatusOK)
	want(t, "total", page["total_count"], any(3))
	want(t, "next page", w.listed("viewer", "?limit=2&cursor="+page["next_cursor"].(string)), []string{"web"})

	whole := w.do("viewer", http.MethodGet, "/map", "", http.StatusOK)
	want(t, "map", []any{names(whole["services"]), len(whole["dependencies"].([]any)), whole["truncated"]}, []any{[]string{"checkout", "payments", "web"}, 2, false})

	checkout := "/" + page["services"].([]any)[0].(object)["id"].(string)
	detail := w.do("viewer", http.MethodGet, checkout, "", http.StatusOK)
	want(t, "neighbours", []any{names(detail["calls"]), names(detail["called_by"])}, []any{[]string{"payments"}, []string{"web"}})
	want(t, "owner", detail["owner"], any(object{"id": group, "kind": "user_group", "name": "Payments"}))
	want(t, "links", detail["links"], any([]any{object{"title": "Runbook", "url": "https://wiki.example.com"}}))
	if len(detail["sources"].([]any)) != 2 || detail["last_seen_at"] == nil {
		t.Errorf("checkout was seen in %v, last %v", detail["sources"], detail["last_seen_at"])
	}
	w.db.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, viewer)
	want(t, "of a user who left", w.listed("editor", "?owner=user:"+viewer), []string{})
}

func TestWhatOnlyAHiddenDatasourceShowsStaysHidden(t *testing.T) {
	t.Parallel()
	w := newAPI(t,
		source("open", datasource.AudienceEveryone, &fakeSource{kind: "jaeger", listed: []string{"web"}}),
		source("closed", datasource.AudienceAdmins, &graphSource{fakeSource: fakeSource{kind: "jaeger", listed: []string{"vault"}}, edges: []datasource.ServiceDependency{edge("web", "vault")}}),
	)
	w.discover()
	want(t, "an Admin's list", w.listed("admin", ""), []string{"vault", "web"})
	page := w.do("editor", http.MethodGet, "", "", http.StatusOK)
	want(t, "an Editor's list", []any{names(page["services"]), page["total_count"]}, []any{[]string{"web"}, 1})
	want(t, "an Editor's map", len(w.do("editor", http.MethodGet, "/map", "", http.StatusOK)["dependencies"].([]any)), 0)
	vault := "/" + w.stored(`SELECT id::text FROM services WHERE name = 'vault'`)[0]
	w.do("admin", http.MethodGet, vault, "", http.StatusOK)
	hidden := w.do("editor", http.MethodGet, vault, "", http.StatusNotFound)
	want(t, "a hidden service", hidden, w.do("editor", http.MethodGet, "/"+w.users["editor"].ID, "", http.StatusNotFound))

	w.db.Exec(t, `UPDATE services SET declared = true WHERE name = 'vault'`)
	declared := w.do("editor", http.MethodGet, vault, "", http.StatusOK)
	want(t, "a declared service", []any{declared["called_by"], declared["sources"], declared["last_seen_at"]}, []any{[]any{}, []any{}, nil})
}

func TestNoTimeTellsThatAHiddenDatasourceSawAServiceFirst(t *testing.T) {
	t.Parallel()
	calls := []datasource.ServiceDependency{edge("web", "cart")}
	w := newAPI(t,
		source("open", datasource.AudienceEveryone, &graphSource{fakeSource: fakeSource{kind: "jaeger"}, edges: calls}),
		source("closed", datasource.AudienceAdmins, &graphSource{fakeSource: fakeSource{kind: "jaeger"}, edges: calls}),
	)
	w.discover()
	w.db.Exec(t, `UPDATE services SET created_at = '2020-01-01', updated_at = '2020-01-01'`)
	w.db.Exec(t, `UPDATE service_sources SET first_seen_at = '2020-01-01' WHERE datasource_uid = 'closed'`)
	w.db.Exec(t, `UPDATE service_dependencies SET first_seen_at = '2020-01-01' WHERE datasource_uid = 'closed'`)
	web := "/" + w.stored(`SELECT id::text FROM services WHERE name = 'web'`)[0]
	for path, adminSees := range map[string]bool{"": false, "/map": true, web: true} {
		for as, sees := range map[string]bool{"editor": false, "admin": adminSees} {
			body := fmt.Sprint(w.do(as, http.MethodGet, path, "", http.StatusOK))
			want(t, as+" "+path, strings.Contains(body, "2020-01-01"), sees)
		}
	}
}

func TestARequestThatCannotBeAnsweredFails(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	w.do("viewer", http.MethodGet, "?owner=me", "", http.StatusBadRequest)
	w.do("viewer", http.MethodGet, "?limit=0", "", http.StatusBadRequest)
	w.do("viewer", http.MethodGet, "/x", "", http.StatusBadRequest)
	w.db.Exec(t, `DROP TABLE service_dependencies, service_sources, services`)
	for _, path := range []string{"", "/map", "/" + w.users["editor"].ID} {
		w.do("viewer", http.MethodGet, path, "", http.StatusInternalServerError)
	}
}
