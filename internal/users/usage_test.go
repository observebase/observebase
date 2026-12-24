package users

import (
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestUsageCountsEveryPersonOnceAndNobodyElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("ada", auth.RoleAdmin)
	both := e.user("bo", auth.RoleViewer)
	gone := e.user("cy", auth.RoleEditor)
	other := dbtest.AddWorkspace(t, e.d, "payments")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, other, both.ID)
	e.d.Exec(t, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', 'dee', 'dee@example.com', 'Dee')`)
	e.d.Exec(t, `INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'admin', '00000000-0000-0000-0000-000000000001')`)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, gone.ID)

	got, err := NewUsage(e.d.DB).ActiveAccounts(t.Context())
	if err != nil || got != 3 {
		t.Errorf("active accounts = %d, %v, want 3: two members and one user with no workspace", got, err)
	}
}
