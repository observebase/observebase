package studio

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func (e *env) engine() *gin.Engine {
	engine := gin.New()
	group := engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.users[c.GetHeader("X-As")]))
	})
	NewHandler(e.service, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(group))
	return engine
}

func (e *env) do(as, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+target, strings.NewReader(body))
	req.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine().ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	var out map[string]any
	if rec.Code != status {
		t.Fatalf("status %d %s, want %d", rec.Code, rec.Body, status)
	}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("body %s: %v", rec.Body, err)
		}
	}
	return out
}

func TestTheAPISavesReadsChangesAndDeletesAnAgent(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"Watch it","datasource_uids":["loki"],"tools":["query_range"],"cost_cap_usd":2}`), http.StatusCreated)
	id := created["id"].(string)
	if created["state"] != "active" || created["activation"] != "manual" || created["cost_cap_usd"] != 2.0 || created["observation_id"] == nil {
		t.Errorf("created %v", created)
	}
	got := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id, ""), http.StatusOK)
	if runs, ok := got["runs"].([]any); !ok || len(runs) != 0 {
		t.Errorf("an owner's read shows runs %v", got["runs"])
	}
	if list := decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agents?state=active", ""), http.StatusOK)["custom_agents"].([]any); len(list) != 1 {
		t.Errorf("admin list %v", list)
	}
	if page := decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agents?state=active&limit=1&offset=0", ""), http.StatusOK); page["total_count"] != 1.0 || page["next_cursor"] != nil {
		t.Errorf("an offset page %v", page)
	}
	if page := decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agents?state=paused", ""), http.StatusOK); page["total_count"] != 0.0 || len(page["custom_agents"].([]any)) != 0 {
		t.Errorf("the count follows the state filter: %v", page)
	}
	patched := decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"name":"Checkout v2","model":""}`), http.StatusOK)
	if patched["name"] != "Checkout v2" {
		t.Errorf("patched %v", patched)
	}
	decodeBody(t, e.do("Ed", http.MethodDelete, "/custom-agents/"+id, ""), http.StatusNoContent)
	if kept := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id, ""), http.StatusOK); kept["deleted_at"] == nil || len(kept["allowed_actions"].([]any)) != 0 || kept["may_ask"] != false {
		t.Errorf("the deleted agent reads as %v, want it deleted, offering nothing", kept)
	}
	decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"name":"Checkout v3"}`), http.StatusNotFound)
	decodeBody(t, e.do("Ed", http.MethodDelete, "/custom-agents/"+id, ""), http.StatusNotFound)
}

func TestTheAPIRefusesWithTheRightStatus(t *testing.T) {
	e := newEnv(t)
	body := `{"name":"Checkout","instructions":"x"}`
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", body), http.StatusCreated)
	id := created["id"].(string)

	for name, c := range map[string]struct {
		as, method, target, body string
		status                   int
		code                     string
	}{
		"a viewer saving":        {"Vic", http.MethodPost, "/custom-agents", body, http.StatusForbidden, "forbidden_role"},
		"a taken name":           {"Eve", http.MethodPost, "/custom-agents", body, http.StatusUnprocessableEntity, CodeNameTaken},
		"a bad folder id":        {"Ed", http.MethodPost, "/custom-agents", `{"name":"a","instructions":"x","folder_ids":["no"]}`, http.StatusBadRequest, "invalid_request"},
		"a bad tell id":          {"Ed", http.MethodPost, "/custom-agents", `{"name":"a","instructions":"x","tell_user_ids":["no"]}`, http.StatusBadRequest, "invalid_request"},
		"an empty patch":         {"Ed", http.MethodPatch, "/custom-agents/" + id, `{}`, http.StatusBadRequest, "invalid_request"},
		"someone else's change":  {"Eve", http.MethodPatch, "/custom-agents/" + id, `{"name":"mine"}`, http.StatusNotFound, "not_found"},
		"an unknown state":       {"Ed", http.MethodGet, "/custom-agents?state=x", "", http.StatusBadRequest, "invalid_request"},
		"a cursor and an offset": {"Ed", http.MethodGet, "/custom-agents?offset=1&cursor=abc", "", http.StatusBadRequest, "invalid_request"},
		"a limit past 250":       {"Ed", http.MethodGet, "/custom-agents?limit=251", "", http.StatusBadRequest, "invalid_request"},
		"a bad id":               {"Ed", http.MethodGet, "/custom-agents/x", "", http.StatusBadRequest, "invalid_request"},
		"resuming an active one": {"Ed", http.MethodPost, "/custom-agents/" + id + "/resume", "", http.StatusConflict, "invalid_transition"},
	} {
		got := decodeBody(t, e.do(c.as, c.method, c.target, c.body), c.status)
		if got["code"] != c.code {
			t.Errorf("%s: code %v, want %s", name, got["code"], c.code)
		}
	}
}

func TestTheAPIPausesResumesAndRuns(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"x","datasource_uids":["loki"]}`), http.StatusCreated)
	id := created["id"].(string)

	if paused := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/pause", ""), http.StatusOK); paused["state"] != "paused" {
		t.Errorf("paused %v", paused)
	}
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/run", ""), http.StatusConflict)
	if resumed := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/"+id+"/resume", ""), http.StatusOK); resumed["state"] != "active" {
		t.Errorf("resumed %v", resumed)
	}
	started := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/"+id+"/run", ""), http.StatusAccepted)
	if started["run_id"] == "" || started["state"] != "queued" {
		t.Errorf("started %v", started)
	}

	e.hidden["loki"] = true
	if stopped := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/run", ""), http.StatusConflict); stopped["code"] != CodeStopped {
		t.Errorf("stopped %v", stopped)
	}
}

func TestTheAPIListsTheToolsAnOwnerMayAllow(t *testing.T) {
	e := newEnv(t)
	got := decodeBody(t, e.do("Vic", http.MethodGet, "/custom-agent-tools", ""), http.StatusOK)
	tools := got["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "query_range" {
		t.Errorf("tools %v", got)
	}
}

func TestTheToolListOfAnAgentIsTheOwnersNotTheEditingAdmins(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"Watch checkout."}`), http.StatusCreated)
	id := created["id"].(string)
	names := func(body map[string]any) []string {
		var out []string
		for _, tool := range body["tools"].([]any) {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return out
	}

	if got := names(decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agent-tools", ""), http.StatusOK)); len(got) != 1 {
		t.Errorf("the admin's own tools %v", got)
	}
	if got := names(decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agent-tools?agent_id="+id, ""), http.StatusOK)); len(got) != 2 || got[1] != "only_for_ed" {
		t.Errorf("tools for Ed's agent %v, want Ed's list", got)
	}
	decodeBody(t, e.do("Eve", http.MethodGet, "/custom-agent-tools?agent_id="+id, ""), http.StatusNotFound)
	decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agent-tools?agent_id=nope", ""), http.StatusBadRequest)
	decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agent-tools?agent_id=0190a5c0-0000-7000-8000-0000000000ff", ""), http.StatusNotFound)
}

func TestTheAPIShowsAndChangesTheMonthlyBudget(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"x","monthly_cap_usd":40}`), http.StatusCreated)
	id := created["id"].(string)
	if created["monthly_cap_usd"] != 40.0 || created["spent_this_month_usd"] != 0.0 || created["state_changed_at"] == "" {
		t.Errorf("created %v", created)
	}
	patched := decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"monthly_cap_usd":60}`), http.StatusOK)
	if patched["monthly_cap_usd"] != 60.0 {
		t.Errorf("patched %v", patched)
	}
	got := decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"cost_cap_usd":61}`), http.StatusUnprocessableEntity)
	if got["code"] != CodeInvalid {
		t.Errorf("a run cap above the month's: %v", got)
	}
}

func TestTheAPIPausesAndResumesEveryAgentForAdminsOnly(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"x"}`), http.StatusCreated)
	id := created["id"].(string)

	for _, path := range []string{"/custom-agents/pause-all", "/custom-agents/resume-all"} {
		decodeBody(t, e.do("Ed", http.MethodPost, path, ""), http.StatusForbidden)
	}
	if got := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/pause-all", ""), http.StatusOK); got["changed"] != 1.0 {
		t.Errorf("pause all %v", got)
	}
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/run", ""), http.StatusAccepted)
	if got := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/resume-all", ""), http.StatusOK); got["changed"] != 1.0 {
		t.Errorf("resume all %v", got)
	}
	if got := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/resume-all", ""), http.StatusOK); got["changed"] != 0.0 {
		t.Errorf("a second resume all %v", got)
	}
}

func TestTheAPICreatesAnAgentFromItsStoredDraftForItsDrafterOnly(t *testing.T) {
	e := newEnv(t)
	body := `{"agent":{"number":1,"name":"From a draft","instructions":"Watch it","datasource_uids":["loki"],"folder_ids":[],"tools":["query_range"],"tell_user_ids":[],"tell_team_ids":[],"model":null,"effort":null,"triggers":[],"cost_cap_usd":2,"monthly_cap_usd":30,"build_new":true,"changed":[],"left_out":[]}}`
	runID := e.record("Ed", nil, body)

	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"draft_run_id":"`+runID+`"}`), http.StatusCreated)
	if created["name"] != "From a draft" || created["cost_cap_usd"] != 2.0 || created["monthly_cap_usd"] != 30.0 || created["state"] != "active" {
		t.Errorf("created %v", created)
	}
	if got := e.scalar(`SELECT count(*)::text FROM audit_events WHERE action = 'custom_agent.create' AND data ->> 'build_new' = 'true'`); got != "1" {
		t.Errorf("%s create events carry build_new, want 1", got)
	}

	decodeBody(t, e.do("Eve", http.MethodPost, "/custom-agents", `{"draft_run_id":"`+runID+`"}`), http.StatusNotFound)
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"draft_run_id":"`+runID+`"}`), http.StatusUnprocessableEntity)
}

func TestTheAPICreatesAnAgentFromADraftWithTheChosenObservationFolder(t *testing.T) {
	e := newEnv(t)
	shared := foldertest.Open(t, e.d, "Payments").String()
	runID := e.record("Ed", nil, `{"agent":{"number":1,"name":"From a draft","instructions":"Watch it","cost_cap_usd":2,"monthly_cap_usd":30}}`)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"draft_run_id":"`+runID+`","observation_folder_id":"`+shared+`"}`), http.StatusCreated)
	if got := e.folderOf(created["observation_id"].(string)); got != shared {
		t.Errorf("the observation is in %s, want %s", got, shared)
	}
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"a","instructions":"x","observation_folder_id":"nope"}`), http.StatusBadRequest)
}

func TestTheAPIRefusesADraftRunItCannotCreateAnAgentFrom(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	change := e.record("Ed", &agent, `{"agent":{"number":1,"name":"Checkout"}}`)
	broken := e.record("Ed", nil, `{"agent":{"number":1,"name":"","instructions":"Watch it","datasource_uids":["nowhere"],"folder_ids":[],"tools":[],"triggers":[],"cost_cap_usd":1,"monthly_cap_usd":30}}`)
	for name, c := range map[string]struct {
		body   string
		status int
	}{
		"a draft of a change":           {`{"draft_run_id":"` + change + `"}`, http.StatusBadRequest},
		"a field sent with it":          {`{"draft_run_id":"` + broken + `","name":"x"}`, http.StatusBadRequest},
		"a run id that is no UUID":      {`{"draft_run_id":"nope"}`, http.StatusBadRequest},
		"a draft that is unknown":       {`{"draft_run_id":"00000000-0000-0000-0000-0000000000d1"}`, http.StatusNotFound},
		"a draft that fails the checks": {`{"draft_run_id":"` + broken + `"}`, http.StatusUnprocessableEntity},
	} {
		if rec := e.do("Ed", http.MethodPost, "/custom-agents", c.body); rec.Code != c.status {
			t.Errorf("%s: status %d %s, want %d", name, rec.Code, rec.Body, c.status)
		}
	}
	if got := e.scalar(`SELECT count(*)::text FROM agents WHERE owner_id IS NOT NULL`); got != "1" {
		t.Errorf("%s custom agents after the refusals, want only the first", got)
	}
}

func TestTheCardRouteAnswersTheCardAndRefusesWhatConnectingRefuses(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{Binding: a2a.BindingHTTPJSON})
	const target = "/custom-agents/a2a-card"
	body := func(allowPrivate string) string {
		return `{"card_url":` + strconv.Quote(fake.CardURL()) + `,"allow_private":` + allowPrivate + `}`
	}

	got := decodeBody(t, e.do("Ada", http.MethodPost, target, body("true")), http.StatusOK)
	skills, _ := got["skills"].([]any)
	if got["name"] != "Fake agent" || got["binding"] != string(a2a.BindingHTTPJSON) || len(skills) != 1 {
		t.Errorf("card %v", got)
	}
	if refused := decodeBody(t, e.do("Ada", http.MethodPost, target, body("false")), http.StatusUnprocessableEntity); refused["code"] != CodeA2ACardRefused {
		t.Errorf("a private address without allow_private: %v", refused)
	}
	decodeBody(t, e.do("Ada", http.MethodPost, target, `{}`), http.StatusBadRequest)
	decodeBody(t, e.do("Ada", http.MethodPost, target, `{"card_url":"x","allow_private":"maybe"}`), http.StatusBadRequest)
	decodeBody(t, e.do("Ed", http.MethodPost, target, body("true")), http.StatusForbidden)
	decodeBody(t, e.do("Vic", http.MethodPost, target, body("true")), http.StatusForbidden)
}
