//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

type dashboard struct {
	Dashboard struct {
		ID            string
		Title         string
		LatestVersion int `json:"latest_version"`
		Folder        struct{ General bool }
	}
	Version struct {
		Version    int
		Unverified struct {
			Panels []struct {
				PanelID string `json:"panel_id"`
			}
		}
		Spec struct {
			Panels []struct {
				ID, Title, Datasource string
				Queries               []struct{ Query string }
			}
		}
	}
}

func (d dashboard) panels() []string {
	var ids []string
	for _, panel := range d.Version.Spec.Panels {
		ids = append(ids, panel.ID)
	}
	return ids
}

func (d dashboard) data(version, panel string) string {
	return "/api/v1/dashboards/" + d.Dashboard.ID + "/versions/" + version + "/panels/" + panel + "/data"
}

type draft struct {
	Summary string         `json:"summary"`
	Spec    map[string]any `json:"spec"`
}

func draftOf(t *testing.T, name, title string) draft {
	t.Helper()
	made := fixture[draft](t, "api/"+name)
	made.Spec["title"] = title
	return made
}

func create(t *testing.T, by caller, made draft) dashboard {
	t.Helper()
	return read[dashboard](t, by.post(t, "/api/v1/dashboards", made).want(t, http.StatusCreated))
}

func latest(t *testing.T, by caller, id string) (answer, dashboard) {
	t.Helper()
	got := by.get(t, "/api/v1/dashboards/"+id).want(t, http.StatusOK)
	return got, read[dashboard](t, got)
}

func wantData(t *testing.T, by caller, path, want string, holds func(frames) bool) {
	t.Helper()
	got := by.get(t, path).want(t, http.StatusOK)
	got.must(t, holds(read[frames](t, got)), want)
}

func TestADashboardIsSavedAndDrawnFromRealData(t *testing.T) {
	t.Parallel()
	key, title := adminKey(t), unique("E2E saved")
	made := draftOf(t, "dashboard-valid", title)
	saved := key.post(t, "/api/v1/dashboards", made).want(t, http.StatusCreated)
	board := read[dashboard](t, saved)
	saved.must(t, board.Version.Version == 1 && board.Dashboard.Folder.General && len(board.Version.Unverified.Panels) == 0, "a verified version 1 in General")
	if location := saved.header.Get("Location"); location != "/api/v1/dashboards/"+board.Dashboard.ID {
		t.Errorf("Location = %q, want the new dashboard", location)
	}
	wantData(t, key, board.data("1", "rps"), "a request rate above 0", frames.positive)
	wantData(t, key, board.data("1", "log_services"), "log rows of the frontend", func(f frames) bool {
		return slices.Contains(f.column("service"), any("frontend"))
	})

	made.Spec["title"] = title + " renamed"
	key.post(t, "/api/v1/dashboards/"+board.Dashboard.ID+"/versions", map[string]any{"spec": made.Spec, "summary": "Rename", "parent_version": 1}).want(t, http.StatusCreated)
	got, renamed := latest(t, key, board.Dashboard.ID)
	got.must(t, renamed.Dashboard.LatestVersion == 2 && renamed.Dashboard.Title == title+" renamed", "version 2 with the new title")
}

func TestADashboardWithARefusedQueryIsNotSaved(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	for name, code := range map[string]string{
		"dashboard-failing-query": "query_invalid",
		"dashboard-ch-insert":     "query_forbidden",
		"dashboard-ch-multi":      "query_forbidden",
		"dashboard-nul":           "schema",
	} {
		got := key.post(t, "/api/v1/dashboards", fixture[json.RawMessage](t, "api/"+name))
		got.refused(t, http.StatusUnprocessableEntity, "invalid_spec")
		issues := read[struct{ Issues []struct{ Code string } }](t, got).Issues
		got.must(t, slices.Contains(issues, struct{ Code string }{code}), "an issue "+code+" for "+name)
	}
}

func TestVariablesReachTheRealStores(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	board := create(t, key, draftOf(t, "dashboard-variables", unique("E2E variables")))
	values := key.get(t, "/api/v1/dashboards/"+board.Dashboard.ID+"/versions/1/variables/job/values").want(t, http.StatusOK)
	values.must(t, slices.Contains(read[struct{ Values []string }](t, values).Values, "opentelemetry-demo/checkout"), "the job of checkout")

	wantData(t, key, board.data("1", "calls")+"?var-job=$__all", "calls of several jobs", func(f frames) bool { return len(f.Frames) > 1 })
	wantData(t, key, board.data("1", "logs")+"?var-services=$__all", "log rows of the frontend", func(f frames) bool {
		return slices.Contains(f.column("service"), any("frontend"))
	})
	wantData(t, key, board.data("1", "calls")+"?var-job=$__all&var-filter=job%7C%3D%7Cfrontend-web", "only the filtered job", func(f frames) bool {
		for _, frame := range f.Frames {
			if frame.Labels["job"] != "frontend-web" {
				return false
			}
		}
		return len(f.Frames) > 0
	})
}

func TestPanelDataRunsOnlyWhatTheDashboardHolds(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	board := create(t, key, draftOf(t, "dashboard-valid", unique("E2E bounded")))
	key.get(t, board.data("1", "rps")+"?query=up").refused(t, http.StatusForbidden, "query_not_in_spec")
	key.get(t, board.data("1", "rps")+"?var-nope=1").refused(t, http.StatusBadRequest, "invalid_request")
}
