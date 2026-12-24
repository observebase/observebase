package users

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func teamNames(list map[string]any) []string {
	var names []string
	for _, team := range list["teams"].([]any) {
		names = append(names, team.(map[string]any)["name"].(string))
	}
	return names
}

func TestTeamsPageByOffsetAndByCursorWithTheTotalOfAllTeams(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	e.d.Exec(t, `INSERT INTO teams (name, workspace_id) SELECT 'team-' || n, '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 5) n`)

	code, first := e.do(root, http.MethodGet, "/api/v1/teams?limit=2", "")
	if got := teamNames(first); code != http.StatusOK || len(got) != 2 || got[0] != "team-1" || got[1] != "team-2" || first["total_count"] != 5.0 || first["next_cursor"] == nil {
		t.Fatalf("first page = %d %v", code, first)
	}
	_, followed := e.do(root, http.MethodGet, "/api/v1/teams?limit=2&cursor="+first["next_cursor"].(string), "")
	_, jumped := e.do(root, http.MethodGet, "/api/v1/teams?limit=2&offset=2", "")
	if got := teamNames(followed); len(got) != 2 || got[0] != "team-3" || got[1] != "team-4" || followed["next_cursor"] == nil {
		t.Errorf("followed = %v", followed)
	}
	if got := teamNames(jumped); len(got) != 2 || got[0] != "team-3" || jumped["total_count"] != 5.0 {
		t.Errorf("jumped = %v", jumped)
	}
	_, last := e.do(root, http.MethodGet, "/api/v1/teams?limit=2&offset=4", "")
	if got := teamNames(last); len(got) != 1 || got[0] != "team-5" || last["next_cursor"] != nil {
		t.Errorf("last = %v", last)
	}
	_, past := e.do(root, http.MethodGet, "/api/v1/teams?limit=2&offset=50", "")
	if len(teamNames(past)) != 0 || past["total_count"] != 5.0 {
		t.Errorf("past the end = %v", past)
	}
	for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=x"} {
		if code, body := e.do(root, http.MethodGet, "/api/v1/teams?"+query, ""); code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Errorf("%s = %d %v", query, code, body)
		}
	}
}
