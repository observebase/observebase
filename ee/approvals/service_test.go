package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	enterprise "github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type env struct {
	t       *testing.T
	d       *extensiontest.Database
	service *Service
	api     http.Handler
	refusal error
	group   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := extensiontest.NewDatabaseWith(t, Migrations())
	e := &env{t: t, d: d}
	e.service = New(d.DB, func(context.Context) error { return e.refusal })
	admin := extension.Principal{Kind: "user", ID: uuid.NewString(), Name: "Ada", Role: extension.RoleAdmin}
	e.api = extensiontest.Serve(admin, NewHandler(e.service, extensiontest.Workspaces(t, d, slog.New(slog.DiscardHandler))))
	e.group = uuid.NewString()
	d.Exec(t, `INSERT INTO teams (id, name, workspace_id) VALUES ('`+e.group+`', 'SRE', '`+workspaces.First.String()+`')`)
	return e
}

func (e *env) send(method, body string) (int, string) {
	e.t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(workspaces.In(e.t.Context(), workspaces.First), method, "/api/v1/action-approval-rules", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	e.api.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (e *env) rulesOf(call extension.ActionCall) []extension.ActionRule {
	e.t.Helper()
	of, err := e.service.Policy(workspaces.In(e.t.Context(), workspaces.First))
	if err != nil {
		e.t.Fatal(err)
	}
	return of(call)
}

func TestRulesCoverTheirSourceAndStayInForceWithoutALicense(t *testing.T) {
	e := newEnv(t)
	if got := e.rulesOf(extension.ActionCall{Source: "ops"}); len(got) != 0 {
		t.Errorf("rules before any was made = %+v", got)
	}
	if status, body := e.send(http.MethodGet, ""); status != http.StatusOK || body != `{"revision":0,"rules":[],"updated_by":null,"updated_at":null}` {
		t.Errorf("GET before any rule = %d %s", status, body)
	}
	status, body := e.send(http.MethodPut, `{"revision":0,"rules":[
		{"source":null,"only_destructive":true,"approvers":2,"user_group_ids":[],"not_requester":true},
		{"source":null,"only_destructive":false,"approvers":1,"user_group_ids":["`+e.group+`"],"not_requester":false}]}`)
	var saved rulesJSON
	if err := json.Unmarshal([]byte(body), &saved); err != nil || status != http.StatusOK || saved.Revision != 1 || *saved.UpdatedBy != "Ada" {
		t.Fatalf("PUT = %d %s", status, body)
	}

	e.refusal = &enterprise.NotAdmittedError{Code: "license_read_only", Message: "The license ended."}
	mild, destructive := e.rulesOf(extension.ActionCall{Source: "ops"}), e.rulesOf(extension.ActionCall{Source: "ops", Destructive: true})
	if len(mild) != 1 || mild[0].Approvers != 1 || mild[0].UserGroups[0].String() != e.group || len(destructive) != 2 || destructive[0].Approvers != 2 || !destructive[0].NotRequester {
		t.Errorf("rules of a mild call %+v, of a destructive one %+v", mild, destructive)
	}
	if status, body := e.send(http.MethodPut, `{"revision":1,"rules":[]}`); status != http.StatusConflict || !strings.Contains(body, "license_read_only") {
		t.Errorf("PUT once the license ended = %d %s", status, body)
	}
	if len(e.rulesOf(extension.ActionCall{Destructive: true})) != 2 {
		t.Error("a refused change removed the rules")
	}
	if changes := e.d.AuditEvents(t, "action_approval_rules.update"); len(changes) != 1 {
		t.Errorf("audit events = %+v, want one for the change that was made", changes)
	} else if got := fmt.Sprint(changes[0].Data["user_groups"]); got != "[map[id:"+e.group+" name:SRE]]" {
		t.Errorf("recorded user groups = %s, want the id and the name", got)
	}

	other := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ('`+other.String()+`', 'other', 'Other')`)
	of, err := e.service.Policy(workspaces.In(t.Context(), other))
	if err != nil || len(of(extension.ActionCall{Destructive: true})) != 0 {
		t.Errorf("another workspace follows these rules: %v", err)
	}
}

func TestARuleForOneSourceLeavesTheOthersAlone(t *testing.T) {
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO datasources (uid, kind, type, name, audience, config, workspace_id) VALUES ('ops', 'tools', 'mcp', 'Ops', 'everyone', '{"url":"https://ops.example/mcp"}', '`+workspaces.First.String()+`')`)
	if status, body := e.send(http.MethodPut, `{"revision":0,"rules":[{"source":"ops","only_destructive":false,"approvers":3,"user_group_ids":[],"not_requester":false}]}`); status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, body)
	}
	if got := e.rulesOf(extension.ActionCall{Source: "ops"}); len(got) != 1 || got[0].Approvers != 3 {
		t.Errorf("rules of ops = %+v", got)
	}
	if got := e.rulesOf(extension.ActionCall{Source: "docs"}); len(got) != 0 {
		t.Errorf("rules of docs = %+v", got)
	}
}

func TestAKeyReadsTheRulesAndNeverChangesThem(t *testing.T) {
	e := newEnv(t)
	key := extension.Principal{Kind: "service_account", ID: uuid.NewString(), Name: "ci", Role: extension.RoleAdmin}
	e.api = extensiontest.Serve(key, NewHandler(e.service, extensiontest.Workspaces(t, e.d, slog.New(slog.DiscardHandler))))
	if status, body := e.send(http.MethodGet, ""); status != http.StatusOK {
		t.Errorf("GET = %d %s", status, body)
	}
	if status, body := e.send(http.MethodPut, `{"revision":0,"rules":[]}`); status != http.StatusForbidden || !strings.Contains(body, "service accounts cannot") {
		t.Errorf("PUT = %d %s", status, body)
	}
}

func TestAChangeThatCannotBeFollowedIsRefused(t *testing.T) {
	e := newEnv(t)
	rule := func(fields string) string {
		return `{"revision":0,"rules":[{"source":null,"only_destructive":false,"approvers":1,"user_group_ids":[],"not_requester":false` + fields + `}]}`
	}
	for _, tc := range []struct {
		name, body, want string
		status           int
	}{
		{"no rules", `{"revision":0}`, "rules is required", http.StatusBadRequest},
		{"no approver", rule(`,"approvers":0`), "approvers must be from 1 to 10", http.StatusBadRequest},
		{"too many approvers", rule(`,"approvers":11`), "approvers must be from 1 to 10", http.StatusBadRequest},
		{"no list of user groups", rule(`,"user_group_ids":null`), "user_group_ids is required", http.StatusBadRequest},
		{"an empty source", rule(`,"source":""`), "source must be the uid", http.StatusBadRequest},
		{"an unknown source", rule(`,"source":"gone"`), `no MCP source has the uid \"gone\"`, http.StatusBadRequest},
		{"an unknown user group", rule(`,"user_group_ids":["` + uuid.NewString() + `"]`), "no user group has the id", http.StatusBadRequest},
		{"an old revision", `{"revision":7,"rules":[]}`, "rules_changed", http.StatusConflict},
	} {
		if status, body := e.send(http.MethodPut, tc.body); status != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s = %d %s", tc.name, status, body)
		}
	}
	if err := check(make([]Rule, MaxRules+1)); err == nil {
		t.Error("more rules than fit were accepted")
	}
	if err := check([]Rule{{Approvers: 1, UserGroupIDs: make([]uuid.UUID, maxUserGroups+1)}}); err == nil {
		t.Error("more user groups than fit were accepted")
	}
	if _, err := e.service.Replace(t.Context(), extension.Principal{}, 0, nil); !errors.Is(err, ErrNoWorkspace) {
		t.Errorf("a change outside a workspace = %v", err)
	}
}

func TestARuleKeepsAUserGroupThatWasDeleted(t *testing.T) {
	e := newEnv(t)
	body := `"rules":[{"source":null,"only_destructive":false,"approvers":1,"user_group_ids":["` + e.group + `"],"not_requester":false}]}`
	if status, got := e.send(http.MethodPut, `{"revision":0,`+body); status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, got)
	}
	e.d.Exec(t, `DELETE FROM teams WHERE id = '`+e.group+`'`)
	if got := e.rulesOf(extension.ActionCall{}); len(got) != 1 || len(got[0].UserGroups) != 1 {
		t.Errorf("rules after their user group was deleted = %+v", got)
	}
	if status, got := e.send(http.MethodPut, `{"revision":1,`+body); status != http.StatusOK {
		t.Errorf("saving a rule that names a deleted user group = %d %s", status, got)
	}
}
