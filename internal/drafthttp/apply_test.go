package drafthttp_test

import (
	"bytes"
	"context"
	"errors"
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
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/studio"
)

type applier struct {
	agent studio.Agent
	err   error
	ids   []string
	got   []tools.AgentDraft
	runs  []applyRun
}

type applyRun struct {
	agentID, runID string
	baseVersion    *int
}

func (a *applier) ApplyAgentDraftRun(_ context.Context, agentID, runID string, baseVersion *int) (studio.Agent, error) {
	a.runs = append(a.runs, applyRun{agentID, runID, baseVersion})
	return a.agent, a.err
}

func (a *applier) ApplyAgentDraft(_ context.Context, agentID string, draft tools.AgentDraft) (studio.Agent, error) {
	a.ids = append(a.ids, agentID)
	a.got = append(a.got, draft)
	return a.agent, a.err
}

const applyPath = "/api/v1/custom-agents/a1/apply-draft"

func serveApply(ctx context.Context, t *testing.T, a *applier, role auth.Role, body string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logs bytes.Buffer
	engine := gin.New()
	group := engine.Group("/api/v1", func(c *gin.Context) {
		if role != "" {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), auth.Principal{Kind: auth.KindUser, ID: "u1", Role: role}))
		}
	})
	drafthttp.NewApplyHandler(a, slog.New(slog.NewTextHandler(&logs, nil))).Register(auth.NewRoutes(group))
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, applyPath, strings.NewReader(body))
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w, logs.String()
}

func TestApplyingADraftPassesItAndAnswersTheAgent(t *testing.T) {
	t.Parallel()
	a := &applier{agent: studio.Agent{Name: "Checkout", Version: 4}}
	w, _ := serveApply(t.Context(), t, a, auth.RoleViewer, `{"draft":{"number":2,"name":"Checkout","change":{"agent_id":"a1","base_version":3}}}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"version":4`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	want := tools.AgentDraft{Number: 2, Name: "Checkout", Change: &tools.AgentChange{AgentID: "a1", BaseVersion: 3}}
	if !reflect.DeepEqual(a.ids, []string{"a1"}) || len(a.got) != 1 || !reflect.DeepEqual(a.got[0], want) {
		t.Errorf("applier got %v %+v", a.ids, a.got)
	}
}

func TestApplyingADraftByItsRunPassesTheRunAndTheVersion(t *testing.T) {
	t.Parallel()
	a := &applier{agent: studio.Agent{Name: "Checkout", Version: 4}}
	w, _ := serveApply(t.Context(), t, a, auth.RoleViewer, `{"run_id":"r1","base_version":3}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"version":4`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	version := 3
	if want := []applyRun{{"a1", "r1", &version}}; !reflect.DeepEqual(a.runs, want) || len(a.got) != 0 {
		t.Errorf("applier got runs %+v and drafts %+v, want %+v and none", a.runs, a.got, want)
	}
	if w, _ := serveApply(t.Context(), t, a, auth.RoleEditor, `{"run_id":"r2"}`); w.Code != http.StatusOK || a.runs[1].baseVersion != nil {
		t.Errorf("a run without a version: %d %s %+v", w.Code, w.Body, a.runs)
	}
}

func TestApplyingADraftRefusesBothOrNeitherOfDraftAndRun(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"draft":{"number":1},"run_id":"r1"}`, `{"draft":{"number":1},"base_version":3}`, `{"base_version":3}`} {
		a := &applier{}
		if w, _ := serveApply(t.Context(), t, a, auth.RoleEditor, body); w.Code != http.StatusBadRequest || len(a.got)+len(a.runs) != 0 {
			t.Errorf("%s: got %d %s, applier called %d times", body, w.Code, w.Body, len(a.got)+len(a.runs))
		}
	}
}

func TestApplyingADraftByAnUnknownRunAnswers404(t *testing.T) {
	t.Parallel()
	w, _ := serveApply(t.Context(), t, &applier{err: studio.ErrDraftNotFound}, auth.RoleEditor, `{"run_id":"r1"}`)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"not_found"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}

func TestApplyingADraftRefusesNoRoleAndABadBody(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		role auth.Role
		body string
		code int
	}{
		{"no role", "", `{"draft":{}}`, http.StatusForbidden},
		{"no draft", auth.RoleEditor, `{}`, http.StatusBadRequest},
		{"not json", auth.RoleEditor, `{`, http.StatusBadRequest},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := &applier{}
			w, _ := serveApply(t.Context(), t, a, c.role, c.body)
			if w.Code != c.code || len(a.got) != 0 {
				t.Errorf("got %d %s, applier called %d times", w.Code, w.Body, len(a.got))
			}
		})
	}
}

func TestApplyingADraftAnswersWhatTheAgentRefuses(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"an agent it cannot see", studio.ErrNotFound, http.StatusNotFound, "not_found"},
		{"a trigger that is gone", studio.ErrTriggerNotFound, http.StatusConflict, studio.CodeVersionConflict},
		{"a draft that is no change", tools.ErrNotAChange, http.StatusBadRequest, "invalid_request"},
		{"a draft that is not whole", &tools.BadDraftError{Message: "send the whole draft"}, http.StatusBadRequest, "invalid_request"},
		{"a draft that changes nothing", studio.ErrNothingChanged, http.StatusBadRequest, "invalid_request"},
		{"an agent whose state refuses a change", &lifecycle.Refusal{Machine: "custom agent", State: "stopped_lost_access", Action: "update", Allowed: []string{"delete"}}, http.StatusConflict, lifecycle.CodeInvalidTransition},
		{"an agent it may not edit", forbidden.Need(folders.ErrForbidden, forbidden.Body{Error: "only the owner", Code: forbidden.Code}), http.StatusForbidden, forbidden.Code},
		{"a moved agent", &studio.InvalidInputError{Code: studio.CodeVersionConflict, Message: "moved"}, http.StatusConflict, studio.CodeVersionConflict},
		{"a spent budget", &studio.InvalidInputError{Code: studio.CodeBudgetSpent, Message: "spent"}, http.StatusConflict, studio.CodeBudgetSpent},
		{"a bad field", &studio.InvalidInputError{Code: "name_taken", Message: "taken"}, http.StatusUnprocessableEntity, "name_taken"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w, _ := serveApply(t.Context(), t, &applier{err: c.err}, auth.RoleEditor, `{"draft":{"number":1}}`)
			if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
				t.Errorf("got %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestApplyingADraftLogsAnUnknownFailureAndGives499ToALostClient(t *testing.T) {
	t.Parallel()
	w, logs := serveApply(t.Context(), t, &applier{err: errors.New("pool closed")}, auth.RoleEditor, `{"draft":{"number":1}}`)
	if w.Code != http.StatusInternalServerError || !strings.Contains(logs, `msg="apply agent draft failed"`) || !strings.Contains(logs, "custom_agent_id=a1") {
		t.Errorf("got %d %s, logs %q", w.Code, w.Body, logs)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if w, _ := serveApply(ctx, t, &applier{err: context.Canceled}, auth.RoleEditor, `{"draft":{"number":1}}`); w.Code != 499 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
