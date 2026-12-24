package workspaces

import (
	"context"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestARemovalTheRoleGuardRefusesAnswersTheRoleItNeeds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pay := dbtest.AddWorkspace(t, e.d, "payments")
	pat, sam := e.user("pat"), e.user("sam")
	e.member(pay, pat, auth.RoleAdmin)
	e.member(pay, sam, auth.RoleViewer)
	e.svc.auth.GuardRolesWith(func(context.Context, auth.RoleGrant) error {
		return &auth.RoleRefusedError{NeededRole: auth.RoleSuperuser}
	})
	e.as(user("pat", pat, auth.RoleAdmin), pay).expect(http.MethodDelete, "/users/"+sam.String()+"/membership", http.StatusForbidden, "forbidden_role")
	if got := e.one(`SELECT count(*)::text FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, pay, sam); got != "1" {
		t.Error("the refused removal was kept")
	}
}
