package drafthttp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/drafthttp"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
)

type drafter struct {
	job      drafts.Job
	err      error
	got      []tools.DraftInput
	read     []string
	canceled []string
	agent    tools.AgentDraftResult
	agentGot []tools.AgentDraftInput
	edited   tools.AgentDraft
	editRuns []string
	edits    []tools.AgentDraftEdit
	starts   []string
}

func (d *drafter) StartAgentChange(_ context.Context, agentID string) (tools.AgentDraftResult, error) {
	d.starts = append(d.starts, agentID)
	return d.agent, d.err
}

func (d *drafter) EditAgentDraft(_ context.Context, runID string, edit tools.AgentDraftEdit) (tools.AgentDraft, error) {
	d.editRuns = append(d.editRuns, runID)
	d.edits = append(d.edits, edit)
	return d.edited, d.err
}

func (d *drafter) QueueAgent(_ context.Context, in tools.AgentDraftInput) (drafts.Job, error) {
	d.agentGot = append(d.agentGot, in)
	return d.job, d.err
}

func (d *drafter) QueueQuery(_ context.Context, in tools.DraftInput) (drafts.Job, error) {
	d.got = append(d.got, in)
	return d.job, d.err
}

func (d *drafter) Read(_ context.Context, id string) (drafts.Job, error) {
	d.read = append(d.read, id)
	return d.job, d.err
}

func (d *drafter) Cancel(_ context.Context, id string) error {
	d.canceled = append(d.canceled, id)
	return d.err
}

func serve(ctx context.Context, t *testing.T, d *drafter, role auth.Role, body string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	return serveAt(ctx, t, d, role, "/api/v1/datasources/prom/draft-query", body)
}

func serveAt(ctx context.Context, t *testing.T, d *drafter, role auth.Role, path, body string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	return serveMethod(ctx, t, d, role, http.MethodPost, path, body)
}

func serveMethod(ctx context.Context, t *testing.T, d *drafter, role auth.Role, method, path, body string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logs bytes.Buffer
	engine := gin.New()
	group := engine.Group("/api/v1", func(c *gin.Context) {
		if role != "" {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), auth.Principal{Kind: auth.KindUser, ID: "u1", Role: role}))
		}
	})
	drafthttp.NewHandler(d, d, slog.New(slog.NewTextHandler(&logs, nil))).Register(auth.NewRoutes(group))
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w, logs.String()
}

func TestAskingForADraftAnswersItsJobAtOnce(t *testing.T) {
	t.Parallel()
	d := &drafter{job: drafts.Job{ID: "d1", Kind: drafts.KindQuery, State: drafts.StateQueued, Request: "what is up"}}
	w, _ := serve(t.Context(), t, d, auth.RoleViewer, `{"question":"what is up","from":"now-1h","to":"now","signal":"metrics"}`)
	want := `{"id":"d1","kind":"query","state":"queued","request":"what is up","created_at":"0001-01-01T00:00:00Z","finished_at":null}`
	if w.Code != http.StatusAccepted || w.Body.String() != want {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if !reflect.DeepEqual(d.got, []tools.DraftInput{{DatasourceUID: "prom", Question: "what is up", Signal: "metrics", From: "now-1h", To: "now"}}) {
		t.Errorf("jobs got %+v", d.got)
	}
}

func TestADraftIsReadAndCanceledByItsID(t *testing.T) {
	t.Parallel()
	d := &drafter{job: drafts.Job{ID: "d1", State: drafts.StateSucceeded, Query: &tools.Draft{Query: "up"}}}
	w, _ := serveMethod(t.Context(), t, d, auth.RoleViewer, http.MethodGet, "/api/v1/drafts/d1", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"query":"up"`) || !reflect.DeepEqual(d.read, []string{"d1"}) {
		t.Errorf("read got %d %s of %v", w.Code, w.Body, d.read)
	}
	w, _ = serveMethod(t.Context(), t, d, auth.RoleViewer, http.MethodDelete, "/api/v1/drafts/d1", "")
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 || !reflect.DeepEqual(d.canceled, []string{"d1"}) {
		t.Errorf("cancel got %d %s of %v", w.Code, w.Body, d.canceled)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if w, _ := serveMethod(t.Context(), t, &drafter{err: drafts.ErrNotFound}, auth.RoleViewer, method, "/api/v1/drafts/d2", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":"not_found"`) {
			t.Errorf("%s of another person's draft got %d %s", method, w.Code, w.Body)
		}
		if w, _ := serveMethod(t.Context(), t, d, "", method, "/api/v1/drafts/d1", ""); w.Code != http.StatusForbidden {
			t.Errorf("%s without a role got %d", method, w.Code)
		}
	}
}

func TestADraftRefusesAPrincipalWithoutARoleAndABadBody(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		role   auth.Role
		body   string
		status int
	}{
		{"no principal", "", `{"question":"q"}`, http.StatusForbidden},
		{"unknown field", auth.RoleViewer, `{"question":"q","model":"x"}`, http.StatusBadRequest},
		{"too large", auth.RoleViewer, `{"question":"` + strings.Repeat("a", 16<<10) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := &drafter{}
			w, _ := serve(t.Context(), t, d, c.role, c.body)
			if w.Code != c.status || d.got != nil {
				t.Errorf("got %d %s, drafter called %d times", w.Code, w.Body, len(d.got))
			}
		})
	}
}

func TestDraftFailuresAnswerTheirCodeAndStatus(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{tools.ErrDraftInvalid, http.StatusBadRequest, "invalid_request", tools.ErrDraftInvalid.Error()},
		{tools.ErrDraftNotFound, http.StatusNotFound, "not_found", tools.ErrDraftNotFound.Error()},
		{tools.ErrDraftTooMany, http.StatusTooManyRequests, "too_many_requests", tools.ErrDraftTooMany.Error()},
		{tools.ErrDraftUnavailable, http.StatusServiceUnavailable, "agent_unavailable", "No model is connected, so Ask is off."},
		{tools.ErrDraftStopped, http.StatusServiceUnavailable, "agent_unavailable", tools.ErrDraftStopped.Error()},
		{revisions.ErrModelUnpriced, http.StatusBadRequest, "model_unpriced", revisions.ErrModelUnpriced.Error()},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			t.Parallel()
			w, logs := serve(t.Context(), t, &drafter{err: c.err}, auth.RoleViewer, `{"question":"q"}`)
			want := fmt.Sprintf(`{"code":%q,"error":%q}`, c.code, c.message)
			if w.Code != c.status || w.Body.String() != want || logs != "" {
				t.Errorf("got %d %s, logs %q", w.Code, w.Body, logs)
			}
		})
	}
}

func TestAnUnknownFailureAnswersInternalAndIsLogged(t *testing.T) {
	t.Parallel()
	w, logs := serve(t.Context(), t, &drafter{err: errors.New("pool closed")}, auth.RoleViewer, `{"question":"q"}`)
	if w.Code != http.StatusInternalServerError || w.Body.String() != `{"code":"internal","error":"internal error"}` {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs, `msg="draft failed"`) || !strings.Contains(logs, "datasource_uid=prom") {
		t.Errorf("logs = %q", logs)
	}
}

func TestAClientThatWentAwayGets499(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w, _ := serve(ctx, t, &drafter{err: context.Canceled}, auth.RoleViewer, `{"question":"q"}`)
	if w.Code != 499 || w.Body.Len() != 0 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

const draftAgentPath = "/api/v1/custom-agents/draft"

func TestAskingForAnAgentDraftAnswersItsJobAtOnce(t *testing.T) {
	t.Parallel()
	d := &drafter{job: drafts.Job{ID: "d1", Kind: drafts.KindAgent, State: drafts.StateQueued}}
	body := `{"request":"watch checkout","previous":{"number":1,"name":"Checkout"},"build_new":true}`
	w, _ := serveAt(t.Context(), t, d, auth.RoleEditor, draftAgentPath, body)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"id":"d1"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	want := []tools.AgentDraftInput{{Request: "watch checkout", Previous: &tools.AgentDraft{Number: 1, Name: "Checkout"}, BuildNew: true}}
	if !reflect.DeepEqual(d.agentGot, want) {
		t.Errorf("drafter got %+v", d.agentGot)
	}
}

func TestAnAgentDraftRefusesAViewerAndABadBody(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		role   auth.Role
		body   string
		status int
	}{
		{"viewer", auth.RoleViewer, `{"request":"r"}`, http.StatusForbidden},
		{"no principal", "", `{"request":"r"}`, http.StatusForbidden},
		{"unknown field", auth.RoleEditor, `{"request":"r","model":"x"}`, http.StatusBadRequest},
		{"too large", auth.RoleEditor, `{"request":"` + strings.Repeat("a", 200<<10) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := &drafter{}
			w, _ := serveAt(t.Context(), t, d, c.role, draftAgentPath, c.body)
			if w.Code != c.status || d.agentGot != nil {
				t.Errorf("got %d %s, drafter called %d times", w.Code, w.Body, len(d.agentGot))
			}
		})
	}
}

func TestAnAgentDraftThatBreaksACheckAnswers422WithItsCode(t *testing.T) {
	t.Parallel()
	d := &drafter{err: &studio.InvalidInputError{Code: studio.CodeScopeNotRead, Message: "the owner cannot read it"}}
	w, _ := serveAt(t.Context(), t, d, auth.RoleEditor, draftAgentPath, `{"request":"r"}`)
	want := fmt.Sprintf(`{"code":%q,"error":"the owner cannot read it"}`, studio.CodeScopeNotRead)
	if w.Code != http.StatusUnprocessableEntity || w.Body.String() != want {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

func TestAnAgentDraftFailureAnswersItsCodeAndALostClientGets499(t *testing.T) {
	t.Parallel()
	w, _ := serveAt(t.Context(), t, &drafter{err: tools.ErrDraftTooMany}, auth.RoleEditor, draftAgentPath, `{"request":"r"}`)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "too_many_requests") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w, _ = serveAt(ctx, t, &drafter{err: context.Canceled}, auth.RoleEditor, draftAgentPath, `{"request":"r"}`)
	if w.Code != 499 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

func TestAChangeDraftPassesItsAgentAndAnswersWhatTheAgentRefuses(t *testing.T) {
	t.Parallel()
	d := &drafter{}
	agentID := "00000000-0000-0000-0000-000000000001"
	w, _ := serveAt(t.Context(), t, d, auth.RoleEditor, draftAgentPath, `{"request":"spend less","agent_id":"`+agentID+`","base_version":3}`)
	version := 3
	if w.Code != http.StatusAccepted || !reflect.DeepEqual(d.agentGot, []tools.AgentDraftInput{{Request: "spend less", AgentID: agentID, BaseVersion: &version}}) {
		t.Errorf("got %d %s, drafter got %+v", w.Code, w.Body, d.agentGot)
	}
	for _, c := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"an agent it cannot see", studio.ErrNotFound, http.StatusNotFound, "not_found"},
		{"an agent it may not edit", forbidden.Need(folders.ErrForbidden, forbidden.Body{Error: "only the owner", Code: forbidden.Code}), http.StatusForbidden, forbidden.Code},
		{"a moved agent", &studio.InvalidInputError{Code: studio.CodeVersionConflict, Message: "moved"}, http.StatusConflict, studio.CodeVersionConflict},
		{"an agent whose state refuses a change", &lifecycle.Refusal{Machine: "custom agent", State: "stopped_lost_access", Action: "update", Allowed: []string{"delete"}}, http.StatusConflict, lifecycle.CodeInvalidTransition},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, _ := serveAt(t.Context(), t, &drafter{err: c.err}, auth.RoleEditor, draftAgentPath, `{"request":"r","agent_id":"`+agentID+`"}`)
			if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
				t.Errorf("got %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestADraftPassesTheBacktestWindow(t *testing.T) {
	t.Parallel()
	d := &drafter{}
	w, _ := serveAt(t.Context(), t, d, auth.RoleEditor, draftAgentPath, `{"request":"watch checkout","window_seconds":86400}`)
	seconds := int64(86400)
	if w.Code != http.StatusAccepted || !reflect.DeepEqual(d.agentGot, []tools.AgentDraftInput{{Request: "watch checkout", WindowSeconds: &seconds}}) {
		t.Errorf("got %d %s, jobs got %+v", w.Code, w.Body, d.agentGot)
	}
	if w, _ := serveAt(t.Context(), t, d, auth.RoleEditor, draftAgentPath, `{"request":"watch checkout","window_seconds":"a week"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a window that is not a number answered %d %s", w.Code, w.Body)
	}
}

const editDraftPath = "/api/v1/custom-agents/drafts/00000000-0000-0000-0000-0000000000d1"

func TestEditingADraftPassesTheFieldsAndAnswersTheDraft(t *testing.T) {
	t.Parallel()
	d := &drafter{edited: tools.AgentDraft{RunID: "r1", Number: 2, Name: "Checkout", TellUserIDs: []string{"u2"}}}
	w, _ := serveMethod(t.Context(), t, d, auth.RoleEditor, http.MethodPatch, editDraftPath, `{"instructions":"Watch the cart.","tell_user_ids":["u2"],"model":"","cost_cap_usd":0.3}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"run_id":"r1"`) || !strings.Contains(w.Body.String(), `"number":2`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	instructions, tell, model, cost := "Watch the cart.", []string{"u2"}, "", 0.3
	want := []tools.AgentDraftEdit{{Instructions: &instructions, TellUserIDs: &tell, Model: &model, CostCapUSD: studio.LimitOf(&cost)}}
	if !reflect.DeepEqual(d.editRuns, []string{"00000000-0000-0000-0000-0000000000d1"}) || !reflect.DeepEqual(d.edits, want) {
		t.Errorf("drafter got %v %+v", d.editRuns, d.edits)
	}
}

func TestEditingADraftRefusesAViewerAndABadBody(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		role auth.Role
		body string
		code int
	}{
		{"no role", "", `{"name":"x"}`, http.StatusForbidden},
		{"a viewer", auth.RoleViewer, `{"name":"x"}`, http.StatusForbidden},
		{"not json", auth.RoleEditor, `{`, http.StatusBadRequest},
		{"an unknown field", auth.RoleEditor, `{"number":9}`, http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := &drafter{}
			w, _ := serveMethod(t.Context(), t, d, c.role, http.MethodPatch, editDraftPath, c.body)
			if w.Code != c.code || len(d.edits) != 0 {
				t.Errorf("got %d %s, drafter called %d times", w.Code, w.Body, len(d.edits))
			}
		})
	}
}

func TestEditingADraftAnswersWhatTheDraftRefuses(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"a draft that is not theirs", studio.ErrDraftNotFound, http.StatusNotFound, "not_found"},
		{"an agent it cannot see", studio.ErrNotFound, http.StatusNotFound, "not_found"},
		{"an agent that moved on", &studio.InvalidInputError{Code: studio.CodeVersionConflict, Message: "moved"}, http.StatusConflict, studio.CodeVersionConflict},
		{"a draft edited meanwhile", &studio.InvalidInputError{Code: studio.CodeDraftChanged, Message: "edited"}, http.StatusConflict, studio.CodeDraftChanged},
		{"a field that fails a check", &studio.InvalidInputError{Code: "model_not_allowed", Message: "no"}, http.StatusUnprocessableEntity, "model_not_allowed"},
		{"an edit that changes nothing", &tools.CannotDraft{Reason: "This request changes nothing on Checkout."}, http.StatusUnprocessableEntity, tools.CodeCannotDraft},
		{"an agent whose state refuses a change", &lifecycle.Refusal{Machine: "custom agent", State: "stopped_lost_access", Action: "update", Allowed: []string{"delete"}}, http.StatusConflict, lifecycle.CodeInvalidTransition},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, _ := serveMethod(t.Context(), t, &drafter{err: c.err}, auth.RoleEditor, http.MethodPatch, editDraftPath, `{"name":"x"}`)
			if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
				t.Errorf("got %d %s", w.Code, w.Body)
			}
		})
	}
}

const startChangePath = "/api/v1/custom-agents/00000000-0000-0000-0000-0000000000a1/draft-change"

func TestStartingAChangePassesTheAgentAndAnswersTheDraft(t *testing.T) {
	t.Parallel()
	d := &drafter{agent: tools.AgentDraftResult{Draft: &tools.AgentDraft{RunID: "r1", Number: 1}}}
	w, _ := serveMethod(t.Context(), t, d, auth.RoleEditor, http.MethodPost, startChangePath, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"run_id":"r1"`) || !reflect.DeepEqual(d.starts, []string{"00000000-0000-0000-0000-0000000000a1"}) {
		t.Errorf("got %d %s, drafter started %v", w.Code, w.Body, d.starts)
	}
}

func TestStartingAChangeRefusesAViewerAndAnswersWhatTheAgentRefuses(t *testing.T) {
	t.Parallel()
	for _, role := range []auth.Role{"", auth.RoleViewer} {
		d := &drafter{}
		if w, _ := serveMethod(t.Context(), t, d, role, http.MethodPost, startChangePath, ""); w.Code != http.StatusForbidden || len(d.starts) != 0 {
			t.Errorf("role %q got %d %s", role, w.Code, w.Body)
		}
	}
	for name, err := range map[string]error{"not_found": studio.ErrNotFound} {
		if w, _ := serveMethod(t.Context(), t, &drafter{err: err}, auth.RoleEditor, http.MethodPost, startChangePath, ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"`+name+`"`) {
			t.Errorf("%s: got %d %s", name, w.Code, w.Body)
		}
	}
	invalid := &studio.InvalidInputError{Code: studio.CodeInvalid, Message: "an A2A agent is changed field by field"}
	if w, _ := serveMethod(t.Context(), t, &drafter{err: invalid}, auth.RoleEditor, http.MethodPost, startChangePath, ""); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("an A2A agent: got %d %s", w.Code, w.Body)
	}
}
