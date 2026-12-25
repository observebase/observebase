package edition

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/extension"
)

func TestAUserGroupOpensARestrictedDatasourceToItsMembers(t *testing.T) {
	s := runLicensed(t)
	admin, kim := s.SignIn(t, "pat", true), s.SignIn(t, "kim", false)
	const base = "/w/default/api/v1"
	id := func(method, path, body string, want int) string {
		t.Helper()
		answer := s.Send(t, admin, method, base+path, body)
		var made struct{ ID string }
		if err := json.Unmarshal(answer.Body, &made); err != nil || answer.Status != want {
			t.Fatalf("%s %s = %d %s", method, path, answer.Status, answer.Body)
		}
		return made.ID
	}
	var me struct{ ID string }
	if err := json.Unmarshal(s.Send(t, kim, http.MethodGet, base+"/me", "").Body, &me); err != nil {
		t.Fatal(err)
	}
	s.DB.Exec(t, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1`, me.ID)
	id(http.MethodPost, "/datasources", `{"uid":"orders","type":"prometheus","name":"Orders","address":"http://127.0.0.1:1","audience":"admins"}`, http.StatusCreated)
	group := id(http.MethodPost, "/teams", `{"name":"payments"}`, http.StatusCreated)
	s.DB.Exec(t, `INSERT INTO team_members (workspace_id, team_id, user_id) SELECT workspace_id, id, $1 FROM teams WHERE id = $2`, me.ID, group)

	const groups = base + "/datasources/orders/user-groups"
	sees := func() bool {
		return strings.Contains(string(s.Send(t, kim, http.MethodGet, base+"/datasources", "").Body), `"uid":"orders"`)
	}
	if sees() {
		t.Error("a user sees the datasource before the group is chosen")
	}
	chosen := `{"user_group_ids":["` + group + `"]}`
	if got := s.SendFromCLI(t, s.SignInFromCLI(t, "pat", extension.Write), http.MethodPut, groups, chosen); got.Status != http.StatusForbidden {
		t.Errorf("a CLI sign-in chooses the groups = %d", got.Status)
	}
	if got := s.Send(t, admin, http.MethodPut, groups, chosen); got.Status != http.StatusOK {
		t.Fatalf("choose the group = %d %s", got.Status, got.Body)
	}
	if !sees() {
		t.Error("a member of the group does not see the datasource")
	}
	if got := s.Send(t, kim, http.MethodGet, groups, "").Status; got != http.StatusForbidden {
		t.Errorf("a Viewer reads the groups = %d", got)
	}
	if got := s.Send(t, admin, http.MethodPut, groups, `{"user_group_ids":[]}`); got.Status != http.StatusOK || sees() {
		t.Errorf("take the group off = %d, still seen %v", got.Status, sees())
	}
}
