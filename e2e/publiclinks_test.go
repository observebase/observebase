//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

type publicLink struct {
	Token, URL string
	Link       struct{ ID string }
}

func share(t *testing.T, by caller, board dashboard) publicLink {
	t.Helper()
	made := by.post(t, "/api/v1/dashboards/"+board.Dashboard.ID+"/public-links", map[string]any{"variables": "frozen", "label": "e2e"}).want(t, http.StatusCreated)
	link := read[publicLink](t, made)
	made.must(t, link.Token != "" && link.URL == baseURL+"/p/"+link.Token, "a token and its address under /p/")
	return link
}

func TestAPublicLinkShowsTheDashboardSignedOutWithoutItsQueries(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	board := create(t, key, draftOf(t, "dashboard-valid", unique("E2E public")))
	page := "/api/v1/public/" + share(t, key, board).Token

	got := nobody.get(t, page).want(t, http.StatusOK)
	view := read[struct {
		DashboardID string `json:"dashboard_id"`
		Spec        struct {
			Tags   []string
			Panels []struct{ ID string }
		}
	}](t, got)
	got.must(t, view.DashboardID == board.Dashboard.ID && len(view.Spec.Panels) == 2 && len(view.Spec.Tags) == 0, "both panels of the dashboard and no tags")
	for _, hidden := range []string{"traces_span_metrics", "otel_logs", "Create the e2e dashboard"} {
		got.must(t, !strings.Contains(string(got.body), hidden), "no query text and no summary")
	}
	if cached := got.header.Get("Cache-Control"); cached != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cached)
	}

	wantData(t, nobody, page+"/panels/rps/data", "a request rate above 0", frames.positive)
	nobody.get(t, page+"/panels/rps/data?query=up").refused(t, http.StatusForbidden, "query_not_in_spec")
}

func TestARevokedPublicLinkIsGoneWhileAnotherStaysOpen(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	board := create(t, key, draftOf(t, "dashboard-valid", unique("E2E revoked")))
	revoked, kept := share(t, key, board), share(t, key, board)
	gone := "/api/v1/public/" + revoked.Token
	nobody.get(t, gone).want(t, http.StatusOK)
	nobody.get(t, gone+"/panels/rps/data").want(t, http.StatusOK)

	key.send(t, http.MethodDelete, "/api/v1/dashboards/"+board.Dashboard.ID+"/public-links/"+revoked.Link.ID, nil).want(t, http.StatusNoContent)

	nobody.get(t, gone).refused(t, http.StatusNotFound, "not_found")
	nobody.get(t, gone+"/panels/rps/data").refused(t, http.StatusNotFound, "not_found")
	nobody.get(t, "/api/v1/public/"+kept.Token).want(t, http.StatusOK)
}
