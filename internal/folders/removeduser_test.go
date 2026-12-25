package folders

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestRemovingAMemberClosesOnlyTheFoldersThatListedNobodyElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	pat, sam := e.user("Pat", auth.RoleEditor), e.user("Sam", auth.RoleEditor)
	alone, shared := foldertest.Open(t, e.d, "Only Pat"), foldertest.Open(t, e.d, "Pat and Sam")
	e.grant(alone, "user_id", pat.ID, "edit")
	e.grant(shared, "user_id", pat.ID, "edit")
	e.grant(shared, "user_id", sam.ID, "edit")

	var grants int64
	ctx := workspace.With(t.Context(), workspace.Default())
	if err := e.d.InTx(ctx, func(q *dbsqlc.Queries) (err error) {
		grants, err = RemoveMember(ctx, q, uuidOf(t, pat.ID))
		return err
	}); err != nil || grants != 2 {
		t.Fatalf("removed %d grants, %v, want 2", grants, err)
	}

	sharing := func(folder string) folderPermissionsJSON {
		return decode[folderPermissionsJSON](t, e.do("Ada", http.MethodGet, "/api/v1/folders/"+folder+"/permissions", nil))
	}
	if got := sharing(alone.String()); !got.AdminsOnly || len(got.Entries) != 0 {
		t.Errorf("the folder that listed only Pat = %+v, want Admins only", got)
	}
	if got := sharing(shared.String()); got.AdminsOnly || len(got.Entries) != 1 || got.Entries[0].User.Name != "Sam" {
		t.Errorf("the folder that also lists Sam = %+v", got)
	}
	events := e.d.AuditEvents(t, "folder.permissions_change")
	if len(events) != 1 || events[0].Data["admins_only"] != true || events[0].Data["admins_only_before"] != false {
		t.Errorf("recorded changes = %+v, want the closed folder only", events)
	}
}

func TestDeletingAUserGroupClosesOnlyTheFoldersThatListedNobodyElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	sam := e.user("Sam", auth.RoleEditor)
	payments := e.team("Payments")
	alone, shared := foldertest.Open(t, e.d, "Only Payments"), foldertest.Open(t, e.d, "Payments and Sam")
	e.grant(alone, "team_id", payments, "edit")
	e.grant(shared, "team_id", payments, "edit")
	e.grant(shared, "user_id", sam.ID, "edit")

	ctx := workspace.With(t.Context(), workspace.Default())
	if err := e.d.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := CloseListingOnlyTeam(ctx, q, uuidOf(t, payments)); err != nil {
			return err
		}
		_, err := q.DeleteTeam(ctx, uuidOf(t, payments))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for folder, want := range map[string]bool{alone.String(): true, shared.String(): false} {
		got := decode[folderPermissionsJSON](t, e.do("Ada", http.MethodGet, "/api/v1/folders/"+folder+"/permissions", nil))
		if got.AdminsOnly != want || got.Restricted != true {
			t.Errorf("folder %s = %+v, want admins_only %v", folder, got, want)
		}
	}
	events := e.d.AuditEvents(t, "folder.permissions_change")
	if len(events) != 1 || events[0].Data["admins_only"] != true {
		t.Errorf("recorded changes = %+v, want the closed folder only", events)
	}
}
