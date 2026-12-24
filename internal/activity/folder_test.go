package activity

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
)

func (e *env) sees(t *testing.T, who auth.Principal, f Filter) []string {
	t.Helper()
	audience, err := e.store.Audience(t.Context(), who)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := e.store.List(t.Context(), audience, f, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := make([]string, len(events))
	for i, event := range events {
		var data struct{ Title string }
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatal(err)
		}
		seen[i] = event.Type + " " + data.Title
	}
	return seen
}

func TestOnlyPeopleWhoCanViewAFolderSeeItsChanges(t *testing.T) {
	e := newEnv(t)
	ada, ed, vic := e.user(t, "Ada", auth.RoleAdmin), e.user(t, "Ed", auth.RoleEditor), e.user(t, "Vic", auth.RoleViewer)
	access := folders.NewAccess(e.d.DB)
	access.RecordChanges(FolderChanges{})
	made, _, err := access.CreateFolder(t.Context(), ed, "Payments")
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Billing", "Billing"} {
		if _, _, err := access.RenameFolder(t.Context(), ed, made.ID, title); err != nil {
			t.Fatal(err)
		}
	}
	hidden, err := access.CreateAdminsOnlyFolder(t.Context(), ada, "Board")
	if err != nil {
		t.Fatal(err)
	}

	open := []string{"folder.renamed Billing", "folder.created Payments"}
	want := func(when string, who auth.Principal, f Filter, want ...string) {
		t.Helper()
		if got := e.sees(t, who, f); !slices.Equal(got, want) {
			t.Errorf("%s: %s sees %q, want %q", when, who.Name, got, want)
		}
	}
	want("while the folder is open", vic, Filter{}, open...)
	want("while the folder is open", ed, Filter{}, open...)
	want("while the folder is open", ada, Filter{}, append([]string{"folder.created Board"}, open...)...)
	want("in the folder", vic, Filter{FolderID: made.ID}, open...)
	want("in the hidden folder", vic, Filter{FolderID: hidden})

	e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, group_name, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'finance', 'view')`, made.ID)
	want("once the folder is restricted", vic, Filter{})
	want("once the folder is restricted", ed, Filter{}, open...)

	created, renamed := e.d.AuditEvents(t, "folder.create"), e.d.AuditEvents(t, "folder.rename")
	if len(created) != 2 || created[0].TargetID != made.ID.String() || created[0].TargetKind != "folder" || created[0].Data["title"] != "Payments" {
		t.Errorf("folder.create events %+v, want one for each folder", created)
	}
	if len(renamed) != 2 || renamed[0].Reason != "" || renamed[1].Reason != "no_change" || renamed[0].Data["from_title"] != "Payments" {
		t.Errorf("folder.rename events %+v, want the rename and the one that changed nothing", renamed)
	}
	if on := scalar[pgtype.UUID](t, e.d, `SELECT folder_id FROM audit_events WHERE action = 'folder.create' ORDER BY seq LIMIT 1`); on != made.ID {
		t.Errorf("the audit event is in folder %v, want %v", on, made.ID)
	}
}
