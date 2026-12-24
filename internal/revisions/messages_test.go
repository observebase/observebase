package revisions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/health/repairprompt"
)

func TestAFailureMessageNamesWhatTheRunWasMissingAndWhatStillFails(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		got, want string
	}{
		{FailureMessage(FailureNoToolCall, SourceObservebase), "the model finished without saving a dashboard"},
		{FailureMessage(FailureNoToolCall, SourceSuggest), "the model finished without proposing a panel"},
		{FailureMessage(FailureNoToolCall, SourceInvestigate), "the model finished without saving an answer"},
		{FailureMessage(FailureNoFinding, SourceObservebase), "the model finished without saving an answer"},
		{FailureMessage(FailureOutputLimit, SourceSuggest), "the model finished without proposing a panel after reaching max tokens"},
		{FailureMessage(FailureValidationExhausted, SourceInvestigate), "the answer was rejected in 3 saves in a row"},
		{FailureMessage(FailureValidationExhausted, SourceSuggest), "the proposed panel still failed validation after 3 rejected saves in a row"},
		{FailureMessage(FailureRateLimited, SourceObservebase), "the model provider is rate limiting requests"},
		{FailureMessage(FailureProviderAuth, SourceObservebase), "the model provider refused the server's API key; it may have expired or been revoked"},
		{FailureMessage(FailureProviderAuth, SourceInvestigate), "the model provider refused the server's API key; it may have expired or been revoked"},
		{FailureMessage("nonsense", SourceObservebase), ""},
		{ValidationExhaustedMessage(SourcePrompt, Rejection{Panels: []string{"a", "b", "c", "d", "e", "f"}, Other: 1, Codes: []string{"grid_overlap", "odd"}}),
			"the dashboard still failed validation after 3 rejected saves in a row; still failing: a, b, c, d, e and 2 more; ask the agent to fix them one panel at a time (last issues: panels overlapped, it was refused)"},
		{ValidationExhaustedMessage(SourcePrompt, Rejection{Panels: []string{"a"}}), "the dashboard still failed validation after 3 rejected saves in a row; still failing: a"},
		{ValidationExhaustedMessage(SourcePrompt, Rejection{}), "the dashboard still failed validation after 3 rejected saves in a row"},
		{FailingPanelsSuffix(nil, 2), "; still failing: 2 more; ask the agent to fix them one panel at a time"},
		{ValidationExhaustedMessage(SourceObservebase, Rejection{Finding: true, Panels: []string{"a", "b", "c", "d", "e", "f"}, Transient: true, Codes: []string{"query_timeout"}}),
			"the answer was rejected in 3 saves in a row; its evidence that failed: a, b, c, d, e and 1 more (last issues: a query timed out); a datasource did not answer in time, so ask again when it is healthy"},
		{ValidationExhaustedMessage(SourceInvestigate, Rejection{}), "the answer was rejected in 3 saves in a row"},
		{IssuesSuffix(nil), ""},
		{IssuesSuffix([]string{"invalid_request", "odd", "query_timeout"}), " (last issues: it was refused, a query timed out)"},
	} {
		if c.got != c.want {
			t.Errorf("got  %q\nwant %q", c.got, c.want)
		}
	}
}

func TestEvidenceLinksTheFirstMatchingQueryStepOnce(t *testing.T) {
	t.Parallel()
	steps := []Step{
		{Status: "ok", Query: &StepQuery{DatasourceUID: "prom", Text: "sum(rate(x[5m]))"}},
		{Status: "error", Query: &StepQuery{DatasourceUID: "prom", Text: "sum(rate(x[5m]))"}},
		{Status: "ok", Query: &StepQuery{DatasourceUID: "ch", Text: "sum(rate(x[5m]))"}},
		{Status: "ok", Query: &StepQuery{DatasourceUID: "prom", Text: "up", EvidenceID: "kept"}},
		{Status: "ok"},
	}
	evidence := []EvidenceQuery{{PanelID: "", DatasourceUID: "prom", Text: "sum(rate(x[5m]))"}, {PanelID: "e1", DatasourceUID: "prom", Text: "  sum(rate(x[5m]))\n"}, {PanelID: "e2", DatasourceUID: "prom", Text: "up"}}
	if !LinkEvidence(steps, evidence) {
		t.Fatal("nothing linked")
	}
	var got []string
	for _, s := range steps {
		if s.Query != nil {
			got = append(got, s.Query.EvidenceID)
		}
	}
	if fmt.Sprint(got) != "[e1   kept]" {
		t.Errorf("links = %q", got)
	}
	if LinkEvidence(steps, evidence) {
		t.Errorf("a second pass changed links")
	}
	if sameQueryText("", "") {
		t.Errorf("two empty queries match")
	}
}

func (s *Service) shownAnswer(ctx context.Context, id pgtype.UUID, by auth.Principal) (RunSummary, bool, error) {
	shown, err := s.ShownAnswers(ctx, []pgtype.UUID{id}, by)
	summary, found := shown[id]
	return summary, found, err
}

func TestARunSummaryListsEachToolOnceAndHidesSourcesFromRedactedReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	id := mustUUID(t, w.ask(ada, "Why is checkout slow?"))
	held := w.claim(builtin)
	steps := NewSteps(w.d.DB, w.svc.logger)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, s := range []Step{
		{Phase: "query", Tool: "query", Source: "prom", Status: "ok", Query: &StepQuery{DatasourceUID: "prom", Text: "up", Rows: -1}},
		{Phase: "query", Tool: "query", Source: "prom", Status: "ok"},
		{Phase: "discover", Tool: "report_run", Status: "ok"},
		{Phase: "discover", Tool: "agent", Status: "ok"},
		{Phase: "discover", Tool: "list_datasources", Status: "error", Message: "x\x00y", DurationMS: -5},
		{Phase: "bogus", Tool: "dropped", Status: "ok"},
		{Phase: "query", Tool: "dropped", Status: "maybe"},
	} {
		s.At = at
		steps.RecordStep(t.Context(), held.Request, s)
	}
	steps.RecordStep(t.Context(), Request{ID: "nope", Attempt: 1}, Step{Phase: "query", Status: "ok"})
	steps.LinkEvidence(t.Context(), held.Request, []EvidenceQuery{{PanelID: "e1", DatasourceUID: "prom", Text: "up"}})
	steps.LinkEvidence(t.Context(), held.Request, nil)

	summary, found, err := w.svc.shownAnswer(t.Context(), id, ada)
	if err != nil || !found || fmt.Sprint(summary.Tools) != "[{query prom} {list_datasources }]" || summary.AssignedKind != AssignBuiltin {
		t.Errorf("summary = %+v, %v, %v", summary, found, err)
	}
	if _, found, err := w.svc.shownAnswer(t.Context(), id, grace); found || err != nil {
		t.Errorf("another user found the summary: %v", err)
	}
	if _, found, _ := w.svc.shownAnswer(t.Context(), id, root); !found {
		t.Errorf("an Admin found no summary")
	}
	view := w.get(ada, id.String())
	recorded := view["steps"].([]any)
	if len(recorded) != 5 {
		t.Fatalf("steps = %v", recorded)
	}
	first := recorded[0].(map[string]any)["query"].(map[string]any)
	if first["evidence_id"] != "e1" || first["rows"] != 0.0 {
		t.Errorf("the linked step = %v", first)
	}
	if bad := recorded[4].(map[string]any); bad["message"] != "xy" || bad["duration_ms"] != 0.0 {
		t.Errorf("a cleaned step = %v", bad)
	}
}

func TestARunSummaryKeepsFirstUseOrderAndSplitsAToolBySourceOnlyForFullReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada, vic := w.user("Ada", auth.RoleCommenter), w.user("Vic", auth.RoleViewer)
	shared := w.dashboard("Checkout", pgtype.UUID{})
	id := w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": shared.String()})["id"].(string)
	held := w.claim(builtin)
	steps := NewSteps(w.d.DB, w.svc.logger)
	for _, s := range []Step{
		{Phase: "query", Tool: "query", Source: "prom", Status: "ok"},
		{Phase: "discover", Tool: "list_datasources", Status: "ok"},
		{Phase: "discover", Tool: "agent", Status: "ok"},
		{Phase: "query", Tool: "query", Source: "ch", Status: "ok"},
		{Phase: "discover", Tool: "report_run", Status: "ok"},
		{Phase: "query", Tool: "query", Source: "prom", Status: "ok"},
	} {
		s.At = time.Now()
		steps.RecordStep(t.Context(), held.Request, s)
	}
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, mustUUID(t, id))

	for _, c := range []struct {
		reader auth.Principal
		want   string
	}{
		{ada, "[{query prom} {list_datasources } {query ch}]"},
		{vic, "[{query } {list_datasources }]"},
	} {
		summary, found, err := w.svc.shownAnswer(t.Context(), mustUUID(t, id), c.reader)
		if err != nil || !found || fmt.Sprint(summary.Tools) != c.want {
			t.Errorf("%s reads the summary as %+v, %v, %v; want %s", c.reader.Name, summary.Tools, found, err, c.want)
		}
	}
}

func TestOneReadOfManyRunsGivesEachItsOwnToolsAndSourcesOnlyWhereAllowed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada, vic := w.user("Ada", auth.RoleCommenter), w.user("Vic", auth.RoleCommenter)
	shared := w.dashboard("Checkout", pgtype.UUID{})
	ids := map[string]pgtype.UUID{}
	for name, tool := range map[string]string{"ada": "query", "vic": "list_datasources", "none": ""} {
		by := ada
		if name == "vic" {
			by = vic
		}
		ids[name] = mustUUID(t, w.start(by, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": shared.String()})["id"].(string))
		if tool != "" {
			w.d.Exec(t, `INSERT INTO run_events (workspace_id, run_id, seq, at, kind, tool, status, data) SELECT workspace_id, id, 1, now(), 'step', $2, 'ok', '{"source": "prom"}' FROM runs WHERE id = $1`, ids[name], tool)
		}
		w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, ids[name])
	}

	shown, err := w.svc.ShownAnswers(t.Context(), []pgtype.UUID{ids["none"], ids["vic"], ids["ada"]}, ada)

	if err != nil || len(shown) != 3 || shown[ids["none"]].Tools == nil {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	for name, want := range map[string]string{"ada": "[{query prom}]", "vic": "[{list_datasources }]", "none": "[]"} {
		if got := fmt.Sprint(shown[ids[name]].Tools); got != want {
			t.Errorf("the tools of the run %s = %s, want %s", name, got, want)
		}
	}
}

func TestAHealthRepairRecordsHowManyNamedPanelsItRepaired(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{}))
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	v1 := `{"title":"Checkout","panels":[{"id":"p1","type":"stat","datasource":"ch","queries":[{"query":"a"}]},{"id":"p2","type":"stat","datasource":"ch","queries":[{"query":"b"}]},{"id":"p3","type":"stat","datasource":"ch","queries":[{"query":"c"}]}]}`
	w.d.Exec(t, `UPDATE dashboard_versions SET spec = $2 WHERE dashboard_id = $1`, dash, v1)
	prompt := repairprompt.Prefix + "\n" + repairprompt.PanelLine("p1", "A", "fails") + "\n" + repairprompt.PanelLine("p2", "", "fails") + "\n" + repairprompt.PanelLine("p3", "C", "fails") + "\n" + repairprompt.PanelLine("p9", "", "fails")
	id := w.start(ada, map[string]any{"prompt": prompt, "kind": "revise", "dashboard_id": dash.String()})["id"].(string)
	held := w.claim(builtin)
	v2 := `{"title":"Checkout fixed","panels":[{"id":"p1","type":"stat","datasource":"ch","queries":[{"query":"a2"}]},{"id":"p2","type":"stat","datasource":"ch","queries":[{"query":"b2"}]},{"id":"p3","type":"stat","datasource":"ch","queries":[{"query":"c"}]}]}`
	if _, err := w.d.Queries().InsertDashboardVersion(t.Context(), dbsqlc.InsertDashboardVersionParams{
		DashboardID: dash, Version: 2, ParentVersion: pgtype.Int4{Int32: 1, Valid: true}, Spec: []byte(v2), Summary: "Repaired",
		AuthorKind: "user", AuthorID: mustUUID(t, ada.ID), AuthorName: "Ada", RunID: held.Row.ID, Unverified: []byte(`{"panels":[{"panel_id":"p2"}]}`),
	}); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `UPDATE dashboards SET latest_version = 2 WHERE id = $1`, dash)
	ended, err := w.svc.End(t.Context(), held.Row, Ending{})
	if err != nil || ended.State != "succeeded" || ended.ResultVersion.Int32 != 2 {
		t.Fatalf("ended %s v%d, %v", ended.State, ended.ResultVersion.Int32, err)
	}
	var raw []byte
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT data FROM activity WHERE run_id = $1 AND type = 'run.succeeded'`, mustUUID(t, id)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data["dashboard_title"] != "Checkout fixed" || data["panels_repaired"] != 1.0 {
		t.Errorf("activity data = %v", data)
	}
	if got := w.want(ada, http.MethodGet, "/dashboards/"+dash.String()+"/revisions/"+id, nil, http.StatusOK)["revision"].(map[string]any); got["result_version"] != 2.0 || got["state"] != "succeeded" {
		t.Errorf("revision = %v", got)
	}
}
