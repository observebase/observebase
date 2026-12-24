//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

type run struct {
	Request struct {
		ID            string
		Kind          string
		State         string
		ResultKind    string  `json:"result_kind"`
		ResultVersion *int    `json:"result_version"`
		DashboardID   *string `json:"dashboard_id"`
		ProposalID    *string `json:"proposal_id"`
		Steps         []struct{ Tool, Status string }
		Finding       struct {
			ID              string
			Title           string
			SuggestedChange string  `json:"suggested_change"`
			ObservationID   *string `json:"observation_id"`
		}
	}
}

func start(t *testing.T, by caller, ask map[string]any) string {
	t.Helper()
	return read[run](t, by.post(t, "/api/v1/runs", ask).want(t, http.StatusAccepted)).Request.ID
}

func succeeded(t *testing.T, by caller, id string) (answer, run) {
	t.Helper()
	ended := eventually(t, runLimit, "an ended run", func() (answer, bool) {
		got := by.get(t, "/api/v1/runs/"+id).want(t, http.StatusOK)
		return got, slices.Contains([]string{"succeeded", "failed", "canceled"}, read[run](t, got).Request.State)
	})
	result := read[run](t, ended)
	ended.must(t, result.Request.State == "succeeded", "a run that succeeded")
	return ended, result
}

func built(t *testing.T, by caller, name string) (answer, run, dashboard) {
	t.Helper()
	got, ended := succeeded(t, by, start(t, by, map[string]any{"prompt": prompt(t, name)}))
	got.must(t, ended.Request.ResultKind == "version" && ended.Request.ResultVersion != nil && *ended.Request.ResultVersion == 1 && ended.Request.DashboardID != nil, "version 1 of a new dashboard")
	_, board := latest(t, by, *ended.Request.DashboardID)
	return got, ended, board
}

func answered(t *testing.T, by caller, ask map[string]any) (answer, run) {
	t.Helper()
	got, ended := succeeded(t, by, start(t, by, ask))
	got.must(t, ended.Request.ResultKind == "answer" && ended.Request.Finding.ID != "" && ended.Request.Finding.ObservationID == nil, "a finding that only its requester has")
	return got, ended
}

func merged(t *testing.T, by caller, revision, board string) (answer, dashboard) {
	t.Helper()
	ended, result := succeeded(t, by, revision)
	ended.must(t, result.Request.ResultKind == "proposal" && result.Request.ResultVersion == nil && result.Request.ProposalID != nil, "a proposal")
	before, unchanged := latest(t, by, board)
	before.must(t, unchanged.Dashboard.LatestVersion == 1, "no new version before the merge")

	proposal := "/api/v1/proposals/" + *result.Request.ProposalID
	revisionNumber := read[struct{ Revision int }](t, by.get(t, proposal).want(t, http.StatusOK)).Revision
	merge := by.post(t, proposal+"/merge", map[string]any{"revision": revisionNumber}).want(t, http.StatusOK)
	merge.must(t, read[struct{ State string }](t, merge).State == "merged", "a merged proposal")
	after, changed := latest(t, by, board)
	after.must(t, changed.Dashboard.LatestVersion == 2, "version 2 after the merge")
	return after, changed
}

func applied(t *testing.T, by caller, finding, board string) (answer, dashboard) {
	t.Helper()
	return merged(t, by, start(t, by, map[string]any{"kind": "revise", "applies_finding_id": finding, "dashboard_id": board}), board)
}

func TestABuiltDashboardIsQuestionedAndChangedThroughAProposal(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	got, ended, board := built(t, key, "observebase-red-metrics")
	var saves []string
	for _, step := range ended.Request.Steps {
		if step.Tool == "create_dashboard" {
			saves = append(saves, step.Status)
		}
	}
	got.must(t, slices.Equal(saves, []string{"error", "ok"}), "a refused save before the one that passed")
	if panels := board.panels(); !slices.Equal(panels, []string{"req_rate", "req_status", "p99_latency"}) || len(board.Version.Unverified.Panels) != 0 {
		t.Fatalf("the build saved the panels %v with %v unverified, want three verified ones", panels, board.Version.Unverified.Panels)
	}
	wantData(t, key, board.data("1", "req_rate"), "a request rate above 0", frames.positive)

	id := board.Dashboard.ID
	got, asked := answered(t, key, map[string]any{"prompt": prompt(t, "observebase-red-metrics-ask"), "dashboard_id": id})
	got.must(t, asked.Request.Finding.SuggestedChange == "add a requests by service panel", "a suggested change")

	got, changed := applied(t, key, asked.Request.Finding.ID, id)
	got.must(t, slices.Contains(changed.panels(), "req_service"), "the panel req_service")

	log := key.get(t, "/api/v1/activity?limit=100&dashboard_id="+id).want(t, http.StatusOK)
	var types []string
	for _, event := range read[struct{ Activity []struct{ Type string } }](t, log).Activity {
		types = append(types, event.Type)
	}
	for _, want := range []string{"dashboard.created", "run.succeeded", "proposal.opened", "proposal.merged", "dashboard.version_created"} {
		log.must(t, slices.Contains(types, want), "the event "+want)
	}
}

func TestALogsDashboardIsBuiltPanelByPanel(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	_, _, board := built(t, key, "observebase-log-volume")
	if panels := board.panels(); !slices.Equal(panels, []string{"log_volume", "log_services"}) {
		t.Fatalf("the build saved the panels %v", panels)
	}
	for _, panel := range board.Version.Spec.Panels {
		if panel.Datasource != "ch" {
			t.Errorf("the panel %s reads %s, want ch", panel.ID, panel.Datasource)
		}
		wantData(t, key, board.data("1", panel.ID), "log rows", frames.positive)
	}
}

func TestAnInvestigationsFindingIsKeptAsAnObservation(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	board := create(t, key, draftOf(t, "dashboard-valid", unique("E2E investigated")))
	got, ended := answered(t, key, map[string]any{"kind": "investigate", "prompt": prompt(t, "ask-p99"), "dashboard_id": board.Dashboard.ID})
	got.must(t, ended.Request.Kind == "investigate" && ended.Request.Finding.Title == "No p99 latency panel yet", "the finding of an investigation")

	saved := key.post(t, "/api/v1/runs/"+ended.Request.ID+"/observation", nil).want(t, http.StatusCreated)
	observation := read[struct {
		ID string `json:"observation_id"`
	}](t, saved).ID
	saved.must(t, observation != "", "the id of the observation")
	key.get(t, "/api/v1/observations/"+observation).want(t, http.StatusOK)
}

func TestAQuestionInACommentThreadBecomesAMergedChange(t *testing.T) {
	t.Parallel()
	type thread struct {
		Thread struct {
			ID       string
			Revision struct{ ID string }
		}
		Message struct{ Run struct{ ID string } }
	}
	key := adminKey(t)
	id := create(t, key, draftOf(t, "dashboard-valid", unique("E2E discussed"))).Dashboard.ID
	opened := read[thread](t, key.post(t, "/api/v1/threads", map[string]any{
		"target": "dashboard:" + id, "version": 1, "panel_id": "rps", "body": "@observer " + prompt(t, "ask-per-route"),
	}).want(t, http.StatusCreated))
	got, ended := succeeded(t, key, opened.Message.Run.ID)
	got.must(t, ended.Request.Finding.SuggestedChange == "Show this per route", "an answer that suggests a change")

	apply := read[thread](t, key.post(t, "/api/v1/threads/"+opened.Thread.ID+"/apply", map[string]any{"finding_id": ended.Request.Finding.ID}).want(t, http.StatusCreated))
	got, changed := merged(t, key, apply.Thread.Revision.ID, id)
	got.must(t, changed.Version.Spec.Panels[0].Title == "Requests per second by route", "the panel by route")
}

func TestAnImportedPanelThatFailsIsRepairedByTheAgent(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	source := fixture[map[string]any](t, "api/grafana-unverified")
	source["uid"] = unique("e2e")
	exported, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	imported := key.post(t, "/api/v1/imports", map[string]any{"json": string(exported)}).want(t, http.StatusCreated)
	board := read[dashboard](t, imported)
	failing := board.Version.Unverified.Panels
	imported.must(t, len(failing) == 1 && failing[0].PanelID == "p2", "only the panel p2 unverified")

	id := board.Dashboard.ID
	_, asked := answered(t, key, map[string]any{"prompt": prompt(t, "repair-after-import"), "dashboard_id": id})
	got, repaired := applied(t, key, asked.Request.Finding.ID, id)
	got.must(t, len(repaired.Version.Unverified.Panels) == 0 && repaired.Version.Spec.Panels[1].Queries[0].Query == "sum(traces_span_metrics_calls_total)", "every panel verified")
}

func TestASuggestionChangesOnePanelAndSavesNothing(t *testing.T) {
	t.Parallel()
	type suggestion struct {
		Suggestion struct {
			ID, State string
			Panel     struct{ Queries []struct{ Legend string } }
		}
	}
	key := adminKey(t)
	id := create(t, key, fixture[draft](t, "api/dashboard-valid")).Dashboard.ID
	all := "/api/v1/dashboards/" + id + "/suggestions"
	asked := read[suggestion](t, key.post(t, all, map[string]any{"version": 1, "panel_id": "rps", "prompt": prompt(t, "suggest-p95")}).want(t, http.StatusAccepted))
	ended := eventually(t, runLimit, "an ended suggestion", func() (answer, bool) {
		got := key.get(t, all+"/"+asked.Suggestion.ID).want(t, http.StatusOK)
		return got, slices.Contains([]string{"succeeded", "failed", "canceled"}, read[suggestion](t, got).Suggestion.State)
	})
	result := read[suggestion](t, ended).Suggestion
	ended.must(t, result.State == "succeeded" && len(result.Panel.Queries) == 2 && result.Panel.Queries[1].Legend == "p95", "the panel with a second query p95")
	got, unchanged := latest(t, key, id)
	got.must(t, unchanged.Dashboard.LatestVersion == 1, "no new version")
}
