package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestFolderAccessByUserGroupNameIsMovedToTheUserGroup(t *testing.T) {
	d := dbtest.New(t)
	body, err := os.ReadFile("migrations/00018_folder_access_by_user_group.sql")
	if err != nil {
		t.Fatal(err)
	}
	from := strings.Index(string(body), "INSERT INTO folder_permissions")
	if from < 0 {
		t.Fatal("the migration no longer moves folder access")
	}
	d.Exec(t, `INSERT INTO teams (workspace_id, name) VALUES ($1, 'On call'), ($1, 'Both')`, workspace.DefaultID)
	d.Exec(t, `INSERT INTO users (oidc_issuer, oidc_subject, email, groups) VALUES ('https://idp', 'ada', 'ada@example.com', ARRAY['Both'])`)
	d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, 'Payments')`, workspace.DefaultID)
	d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, group_name, level) SELECT $1, f.id, g, 'edit' FROM folders f, unnest(ARRAY['On call', 'Both', 'idp-only']) g WHERE f.title = 'Payments'`, workspace.DefaultID)
	for _, statement := range strings.Split(string(body[from:]), ";") {
		if strings.TrimSpace(statement) != "" {
			d.Exec(t, statement)
		}
	}
	var got string
	err = d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(coalesce('group ' || p.group_name, 'team ' || t.name) || ' ' || p.level, ', ' ORDER BY p.group_name NULLS LAST, t.name)
		FROM folder_permissions p JOIN folders f ON f.id = p.folder_id LEFT JOIN teams t ON t.id = p.team_id WHERE f.title = 'Payments'`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "group Both edit, group idp-only edit, team Both edit, team On call edit"; got != want {
		t.Errorf("access = %s, want %s", got, want)
	}
}
