package workspaces

import (
	"net/http"
	"strconv"
	"testing"
)

func workspaceSlugs(list map[string]any) []string {
	var slugs []string
	for _, w := range list["workspaces"].([]any) {
		slugs = append(slugs, w.(map[string]any)["slug"].(string))
	}
	return slugs
}

func TestWorkspacesPageByOffsetAndByCursorWithTheTotalOfAllWorkspaces(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	for i := 1; i <= 4; i++ {
		n := strconv.Itoa(i)
		a.expect(http.MethodPost, "/workspaces", `{"slug":"team-`+n+`","name":"Team `+n+`"}`, http.StatusCreated, "")
	}

	code, first := a.do(http.MethodGet, "/workspaces?limit=2", "")
	got := workspaceSlugs(first)
	if code != http.StatusOK || len(got) != 2 || got[1] != "team-1" || first["total_count"] != 5.0 || first["next_cursor"] == nil {
		t.Fatalf("first page = %d %v", code, first)
	}
	_, followed := a.do(http.MethodGet, "/workspaces?limit=2&cursor="+first["next_cursor"].(string), "")
	_, jumped := a.do(http.MethodGet, "/workspaces?limit=2&offset=2", "")
	if got := workspaceSlugs(followed); len(got) != 2 || got[0] != "team-2" || workspaceSlugs(jumped)[0] != "team-2" || followed["next_cursor"] == nil {
		t.Errorf("followed %v, jumped %v", followed, jumped)
	}
	_, last := a.do(http.MethodGet, "/workspaces?limit=2&offset=4", "")
	if got := workspaceSlugs(last); len(got) != 1 || got[0] != "team-4" || last["next_cursor"] != nil || last["total_count"] != 5.0 {
		t.Errorf("last = %v", last)
	}
	_, past := a.do(http.MethodGet, "/workspaces?limit=2&offset=50", "")
	if len(workspaceSlugs(past)) != 0 || past["total_count"] != 5.0 {
		t.Errorf("past the end = %v", past)
	}
	for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=x"} {
		a.expect(http.MethodGet, "/workspaces?"+query, "", http.StatusBadRequest, "invalid_request")
	}
}
