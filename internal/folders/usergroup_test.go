package folders

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func TestAUserGroupKeepsItsFolderAfterARename(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	pat := e.user("Pat", auth.RoleViewer)
	e.user("Lou", auth.RoleViewer, "Billing")
	payments := e.team("Payments")
	e.join(payments, pat)
	folder := "/api/v1/folders/" + foldertest.Open(t, e.d, "Ledger").String()

	put := func(entry map[string]any) folderPermissionsJSON {
		return decode[folderPermissionsJSON](t, e.do("Ada", http.MethodPut, folder+"/permissions", map[string]any{"entries": []map[string]any{entry}}))
	}
	for _, entry := range []map[string]any{{"team_id": payments, "level": "edit"}, {"group": "Payments", "level": "edit"}} {
		got := put(entry).Entries
		if len(got) != 1 || got[0].TeamID == nil || *got[0].TeamID != payments || *got[0].Group != "Payments" || *got[0].MemberCount != 1 {
			t.Fatalf("entries after %v = %+v", entry, got)
		}
	}

	e.d.Exec(t, `UPDATE teams SET name = 'Billing' WHERE id = $1`, payments)
	if rec := e.do("Pat", http.MethodGet, folder, nil); rec.Code != http.StatusOK {
		t.Errorf("a member after the rename = %d, want 200", rec.Code)
	}
	if rec := e.do("Lou", http.MethodGet, folder, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a provider group with the new name = %d, want 404", rec.Code)
	}
	if got := put(map[string]any{"group": "Billing", "level": "view"}).Entries; got[0].TeamID != nil {
		t.Errorf("a name that a user has from the provider = %+v, want the provider's group", got[0])
	}
}

func TestSharingWithAnUnknownOrRepeatedUserGroupIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ada", auth.RoleAdmin)
	payments := e.team("Payments")
	path := "/api/v1/folders/" + foldertest.Open(t, e.d, "Ledger").String() + "/permissions"
	for _, c := range []struct {
		entries []map[string]any
		status  int
	}{
		{[]map[string]any{{"team_id": "00000000-0000-0000-0000-00000000beef", "level": "view"}}, http.StatusUnprocessableEntity},
		{[]map[string]any{{"team_id": "payments", "level": "view"}}, http.StatusBadRequest},
		{[]map[string]any{{"team_id": payments, "level": "view"}, {"team_id": payments, "level": "edit"}}, http.StatusBadRequest},
		{[]map[string]any{{"team_id": payments, "level": "view"}, {"group": "Payments", "level": "edit"}}, http.StatusBadRequest},
	} {
		if rec := e.do("Ada", http.MethodPut, path, map[string]any{"entries": c.entries}); rec.Code != c.status {
			t.Errorf("%v = %d %s, want %d", c.entries, rec.Code, rec.Body, c.status)
		}
	}
}
