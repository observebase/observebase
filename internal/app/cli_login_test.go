package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

func TestACLISignInReadsWritesAndIsKeptFromTheBrowsersActions(t *testing.T) {
	p := runPathServer(t, extension.Set{}, func(*dbtest.Database) {})
	p.user("ada@example.com", workspace.Default())
	p.d.Exec(t, `UPDATE workspace_members SET role = 'admin'`)
	readOnly, writing := p.cliLogin("ada@example.com", auth.Read), p.cliLogin("ada@example.com", auth.Write)

	for _, path := range []string{"/dashboards", "/inbox", "/stars", "/me/home-dashboard", "/service-accounts", "/audit/events"} {
		for name, token := range map[string]string{"a read-only sign-in": readOnly, "a sign-in with writes": writing} {
			if status, got, _ := p.send(sent{path: "/api/v1" + path, bearer: token}); status != http.StatusOK {
				t.Errorf("%s reading %s = %d %s", name, path, status, got)
			}
		}
	}
	folder := sent{method: http.MethodPost, path: "/api/v1/folders", body: `{"title":"Checkout"}`}
	folder.bearer = readOnly
	if status, got, _ := p.send(folder); status != http.StatusForbidden || !strings.Contains(got, `"needed_sign_in":"write"`) {
		t.Errorf("a folder from a read-only sign-in = %d %s", status, got)
	}
	folder.bearer = writing
	if status, got, _ := p.send(folder); status != http.StatusCreated {
		t.Errorf("a folder from a sign-in with writes = %d %s", status, got)
	}
	account := sent{method: http.MethodPost, path: "/api/v1/service-accounts", body: `{"name":"bot","role":"admin"}`, bearer: writing}
	if status, got, _ := p.send(account); status != http.StatusForbidden || !strings.Contains(got, `"needed_sign_in":"browser"`) {
		t.Errorf("a service account from a sign-in with writes = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{path: "/api/v1/dashboards", cookie: writing}); status != http.StatusUnauthorized {
		t.Errorf("the token as a cookie = %d %s", status, got)
	}

	eventually(t, "the change in the audit trail", nil, func() bool {
		var recorded bool
		err := p.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT EXISTS (SELECT 1 FROM audit_events WHERE action = 'folder.create' AND outcome = 'success' AND actor_kind = 'user'
			AND actor_id = (SELECT id FROM users WHERE email = 'ada@example.com') AND origin = 'cli' AND auth_method = 'cli_session')`).Scan(&recorded)
		return err == nil && recorded
	})
}

func TestAnOpenStreamEndsWhenItsCLISignInLosesAccess(t *testing.T) {
	p := runPathServer(t, extension.Set{}, func(*dbtest.Database) {})
	ends := map[string]string{
		"a lowered role":       `UPDATE workspace_members SET role = 'viewer' WHERE user_id = (SELECT id FROM users WHERE email = $1)`,
		"a deactivated user":   `UPDATE users SET deactivated_at = now() WHERE email = $1`,
		"a sign-in that ended": `DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE email = $1) AND kind = 'cli'`,
	}
	for name, change := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			email := strings.ReplaceAll(name, " ", "-") + "@example.com"
			p.user(email, workspace.Default())
			p.d.Exec(t, `UPDATE workspace_members SET role = 'admin' WHERE user_id = (SELECT id FROM users WHERE email = $1)`, email)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/api/v1/audit/stream", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+p.cliLogin(email, auth.Read))
			req.Header.Set("Accept", "text/event-stream")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("the audit stream = %d", resp.StatusCode)
			}
			p.d.Exec(t, change, email)
			if _, err := io.Copy(io.Discard, resp.Body); err != nil {
				t.Errorf("the stream stayed open: %v", err)
			}
		})
	}
}
