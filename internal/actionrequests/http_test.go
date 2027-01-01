package actionrequests

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/logtest"
)

type api struct {
	*env
	engine *gin.Engine
	logs   *logtest.Capture
}

func newAPI(t *testing.T) *api {
	t.Helper()
	logger, logs := logtest.New()
	a := &api{env: newEnv(t), engine: gin.New(), logs: logs}
	NewHandler(a.svc, logger).Register(auth.NewRoutes(a.engine.Group("/api/v1")))
	return a
}

func (a *api) do(name, method, path, body string) *httptest.ResponseRecorder {
	a.t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(a.as(name), method, "/api/v1/action-requests"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	a.engine.ServeHTTP(rec, r)
	return rec
}

func (a *api) want(rec *httptest.ResponseRecorder, status int, code string) {
	a.t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
		a.t.Errorf("answer = %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
}

func read[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func (a *api) listed(name, query string) (string, *string) {
	a.t.Helper()
	list := read[listJSON](a.t, a.do(name, http.MethodGet, query, ""))
	var ids []string
	for _, r := range list.ActionRequests {
		ids = append(ids, strings.TrimSpace(strings.Trim(r.Arguments, "{}\n")))
	}
	return strings.Join(ids, " "), list.NextCursor
}

func TestAnEditorReadsAndApprovesAnActionOverTheAPI(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	r := a.propose("Vic", `{"n":1}`)
	path, body := "/"+r.ID.String(), `{"digest":"`+r.Digest+`"}`
	got := read[requestJSON](t, a.do("Eve", http.MethodGet, path, ""))
	if got.State != StateWaiting || got.Source != (sourceJSON{UID: "ops", Name: "Ops", Host: "ops.example"}) || got.Tool != "restart" || got.Arguments != "{\n  \"n\": 1\n}" || got.Digest != r.Digest || got.Reason != "It leaks memory." || got.RequestedBy.Name != "Vic" || got.DecidedBy != nil || len(got.AllowedActions) != 2 {
		t.Errorf("request = %+v", got)
	}
	if mine := read[requestJSON](t, a.do("Vic", http.MethodGet, path, "")); len(mine.AllowedActions) != 1 || mine.AllowedActions[0] != MoveReject {
		t.Errorf("a Viewer may %v on their own request", mine.AllowedActions)
	}
	a.want(a.do("Vic", http.MethodPost, path+"/approve", body), http.StatusForbidden, "forbidden_role")
	a.want(a.do("Bot", http.MethodPost, path+"/approve", body), http.StatusForbidden, "forbidden")
	a.want(a.do("Val", http.MethodPost, path+"/reject", body), http.StatusNotFound, "not_found")
	a.want(a.do("Eve", http.MethodPost, path+"/approve", `{"digest":"other"}`), http.StatusConflict, "action_changed")
	a.want(a.do("Eve", http.MethodPost, path+"/approve", ``), http.StatusBadRequest, "invalid_request")
	a.want(a.do("Eve", http.MethodPost, "/nope/approve", body), http.StatusBadRequest, "invalid_request")
	done := read[requestJSON](t, a.do("Eve", http.MethodPost, path+"/approve", body))
	if done.State != StateSucceeded || *done.Result != "restarted" || done.DecidedBy.Name != "Eve" || done.FinishedAt == nil || len(done.AllowedActions) != 0 {
		t.Errorf("approved = %+v", done)
	}
	a.want(a.do("Eve", http.MethodPost, path+"/reject", body), http.StatusConflict, "invalid_transition")

	stale := a.propose("Vic", `{"n":2}`)
	if _, err := a.sources.Revoke(a.as("Ada"), a.users["Ada"], "ops", "restart"); err != nil {
		t.Fatal(err)
	}
	body = `{"digest":"` + stale.Digest + `"}`
	a.want(a.do("Eve", http.MethodPost, "/"+stale.ID.String()+"/approve", body), http.StatusConflict, "action_stale")
	if rejected := read[requestJSON](t, a.do("Vic", http.MethodPost, "/"+stale.ID.String()+"/reject", body)); rejected.State != StateRejected {
		t.Errorf("rejected = %+v", rejected)
	}
}

func TestTheListHoldsOnlyWhatTheCallerMaySee(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	first, second, hidden := a.propose("Vic", `{"n":1}`), a.propose("Val", `{"n":2}`), a.propose("Vic", `{"n":3}`)
	a.exec(`UPDATE action_requests SET run_id = $2::uuid WHERE id = $1::uuid`, second.ID.String(), sharedRun)
	a.exec(`UPDATE action_requests SET run_id = $2::uuid WHERE id = $1::uuid`, hidden.ID.String(), hiddenRun)
	a.propose("Vic", `{"n":4}`)
	if _, err := a.approve("Eve", first); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, query, want string }{
		{"Ada", "", `"n": 4 "n": 3 "n": 2 "n": 1`},
		{"Eve", "", `"n": 4 "n": 2 "n": 1`},
		{"Vic", "", `"n": 4 "n": 3 "n": 1`},
		{"Val", "", `"n": 2`},
		{"Eve", "?state=waiting", `"n": 4 "n": 2`},
		{"Eve", "?run_id=" + sharedRun, `"n": 2`},
		{"Eve", "?run_id=" + hiddenRun, ``},
	} {
		if got, next := a.listed(tc.name, tc.query); got != tc.want || next != nil {
			t.Errorf("%s lists %q as %s (%v), want %s", tc.name, tc.query, got, next, tc.want)
		}
	}
	page, next := a.listed("Eve", "?limit=2")
	if page != `"n": 4 "n": 2` || next == nil {
		t.Fatalf("first page = %s, %v", page, next)
	}
	if page, next = a.listed("Eve", "?limit=2&cursor="+*next); page != `"n": 1` || next != nil {
		t.Errorf("second page = %s, %v", page, next)
	}
	for query, want := range map[string]struct {
		rows  int
		total int
	}{"?limit=2&offset=1": {2, 3}, "?limit=2&offset=2": {1, 3}, "?offset=3": {0, 3}, "?state=waiting&limit=1": {1, 2}} {
		list := read[listJSON](t, a.do("Eve", http.MethodGet, query, ""))
		if len(list.ActionRequests) != want.rows || list.TotalCount != want.total {
			t.Errorf("%s = %d rows of %d, want %+v", query, len(list.ActionRequests), list.TotalCount, want)
		}
	}
	for _, query := range []string{"?offset=-1", "?state=running", "?run_id=x", "?cursor=x", "?limit=0"} {
		a.want(a.do("Eve", http.MethodGet, query, ""), http.StatusBadRequest, "invalid_request")
	}
}

func TestTheListReadsOnPastRequestsThatTheCallerMayNotSee(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	r := a.propose("Vic", `{"n":1}`)
	a.exec(`INSERT INTO action_requests (workspace_id, source_id, source_uid, source_name, source_url, source_audience, tool, tool_hash, arguments, digest, reason, requested_by_kind, requested_by_id, requested_by_name, run_id, expires_at)
		SELECT workspace_id, source_id, source_uid, source_name, source_url, source_audience, tool, tool_hash, arguments, digest, reason, requested_by_kind, requested_by_id, requested_by_name, $2::uuid, expires_at
		FROM action_requests, generate_series(1, 150) WHERE id = $1::uuid`, r.ID.String(), hiddenRun)
	if got, next := a.listed("Eve", ""); got != `"n": 1` || next != nil {
		t.Errorf("listed = %s, %v", got, next)
	}
}

func TestAFailedReadIsLoggedWithoutTheAction(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	r := a.propose("Vic", `{"service":"billing"}`)
	a.exec(`DROP TABLE action_requests CASCADE`)
	a.want(a.do("Eve", http.MethodGet, "", ""), http.StatusInternalServerError, "internal")
	a.want(a.do("Eve", http.MethodPost, "/"+r.ID.String()+"/approve", `{"digest":"`+r.Digest+`"}`), http.StatusInternalServerError, "internal")
	if logs := a.logs.String(); !strings.Contains(logs, "approve an action") || strings.Contains(logs, "billing") {
		t.Errorf("logs = %s", logs)
	}
}
