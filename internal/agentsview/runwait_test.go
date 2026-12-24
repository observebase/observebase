package agentsview

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

func setRunWait(t *testing.T, h http.Handler, id, body string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/v1/agents/"+id, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestWhoeverManagesAnOutsideAgentSetsHowLongItsRunsWait(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada, bo := f.user("ada", auth.RoleAdmin), f.user("bo", auth.RoleEditor)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: f.serviceAccount("key", false), Name: "key", Role: auth.RoleAdmin}
	bosGrant := f.grantAgent("Claude", f.grant(bo, "Claude Code", true))
	account := f.accountAgent("ci", f.serviceAccount("ci", true))
	remote := f.a2aAgent(ada, "Remote")
	custom := f.customAgent(ada, "Nightly")

	const twoDays = `{"run_wait_hours": 48}`
	for _, tc := range []struct {
		name string
		as   auth.Principal
		id   string
		body string
		want int
	}{
		{"the user who connected it", bo, bosGrant, twoDays, http.StatusNoContent},
		{"an Admin on another user's connection", ada, bosGrant, twoDays, http.StatusNotFound},
		{"an Admin on a service account", ada, account, twoDays, http.StatusNoContent},
		{"an Editor on a service account", bo, account, twoDays, http.StatusNotFound},
		{"an Admin on an A2A agent", ada, remote, twoDays, http.StatusNoContent},
		{"a custom agent", ada, custom, twoDays, http.StatusNotFound},
		{"a service account key", key, account, twoDays, http.StatusForbidden},
		{"no wait", ada, account, `{"run_wait_hours": 0}`, http.StatusBadRequest},
		{"over a week", ada, account, `{"run_wait_hours": 169}`, http.StatusBadRequest},
		{"no hours", ada, account, `{}`, http.StatusBadRequest},
	} {
		if got := setRunWait(t, router(f.d, tc.as, Observebase{}), tc.id, tc.body); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name string
		as   auth.Principal
		id   string
		want error
	}{
		{"an Admin on an A2A agent", ada, remote, ErrAgentNotChangeable},
		{"an Admin on a service account", ada, account, nil},
		{"the user who connected it", bo, bosGrant, nil},
	} {
		id, err := db.ParseUUID(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if err := newHandler(f.d, Observebase{}).SetRunWait(t.Context(), tc.as, RunWait{AgentID: id, Hours: 48, OverMCP: true}); !errors.Is(err, tc.want) {
			t.Errorf("over MCP, %s = %v, want %v", tc.name, err, tc.want)
		}
	}

	if err := newHandler(f.d, Observebase{}).SetRunWait(t.Context(), auth.Principal{Kind: auth.KindUser, Role: auth.RoleAdmin}, RunWait{Hours: 48}); err == nil {
		t.Error("a caller with no id set a wait")
	}

	var recorded int
	if err := f.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'agent.update' AND target_kind = 'agent'`).Scan(&recorded); err != nil || recorded != 5 {
		t.Errorf("%d changes are in the audit trail (%v), want the 5 that were made and none of the refused", recorded, err)
	}

	list := byName(agentList(t, router(f.d, bo, Observebase{}), ""))
	if got := list["Claude"].RunWaitHours; got == nil || *got != 48 {
		t.Errorf("the connected agent waits %v hours, want 48", got)
	}
	if got := list["Observer"].RunWaitHours; got != nil {
		t.Errorf("Observer shows a wait of %d hours", *got)
	}
}
