package notifications

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func (e *env) user(name string) string {
	e.t.Helper()
	id := uuid.NewString()
	e.d.Exec(e.t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'https://idp', $2, $2 || '@example.com', $2)`, id, name)
	e.d.Exec(e.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'viewer')`, workspace.DefaultID, id)
	return id
}

func (e *env) group(members ...string) string {
	e.t.Helper()
	id := uuid.NewString()
	e.d.Exec(e.t, `INSERT INTO teams (id, workspace_id, name) VALUES ($1, $2, 'On call')`, id, workspace.DefaultID)
	for _, member := range members {
		e.d.Exec(e.t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1, $2, $3)`, workspace.DefaultID, id, member)
	}
	return id
}

func (e *env) notifications() []map[string]any {
	e.t.Helper()
	out := []map[string]any{}
	for _, n := range e.want(http.MethodGet, "/notifications", "", http.StatusOK, "")["notifications"].([]any) {
		out = append(out, n.(map[string]any))
	}
	return out
}

func TestATestIsQueuedForEveryActiveMemberOfAUserGroup(t *testing.T) {
	e := newEnv(t, testKey)
	grace, linus, gone, off := e.user("grace"), e.user("linus"), e.user("gone"), e.user("off")
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, gone)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, off)
	group := e.group(grace, linus, gone, off)
	to := `{"team_id":"` + group + `"}`
	e.want(http.MethodPost, "/notifications/test", to, http.StatusNotFound, "mail_server_missing")
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	for _, body := range []string{`{}`, `{"user_id":"x"}`, `{"user_id":"` + grace + `","team_id":"` + group + `"}`} {
		e.want(http.MethodPost, "/notifications/test", body, http.StatusBadRequest, "invalid_request")
	}
	for _, body := range []string{`{"user_id":"` + gone + `"}`, `{"user_id":"` + uuid.NewString() + `"}`, `{"team_id":"` + uuid.NewString() + `"}`} {
		e.want(http.MethodPost, "/notifications/test", body, http.StatusUnprocessableEntity, "nobody_to_notify")
	}
	if got := e.want(http.MethodPost, "/notifications/test", to, http.StatusAccepted, ""); got["count"] != 2.0 {
		t.Errorf("queued = %v", got)
	}
	recipients := map[any]bool{}
	for _, n := range e.notifications() {
		recipients[n["user"].(map[string]any)["email"]] = true
		if n["state"] != StateWaiting || n["attempts"] != 0.0 || n["next_attempt_at"] == nil || n["finished_at"] != nil || n["error_code"] != nil {
			t.Errorf("notification = %v", n)
		}
	}
	if len(recipients) != 2 || !recipients["grace@example.com"] || !recipients["linus@example.com"] {
		t.Errorf("recipients = %v", recipients)
	}
}
