package tools_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
)

const (
	checkoutLogs = `{service_name="checkout"}`
	vectorQuery  = "vector(1)"
)

func logsCard(query string) map[string]any {
	return map[string]any{"signal": "logs", "datasource": "loki", "language": "logql", "query": query, "from": "now-1h", "to": "now"}
}

func metricsCard(query string) map[string]any {
	return map[string]any{"signal": "metrics", "datasource": "prom", "language": "promql", "query": query, "from": "now-1h", "to": "now"}
}

func resultWorld(t *testing.T) *world {
	t.Helper()
	return newWorld(t, []datasource.Instance{lokiSource(t)})
}

func (w *world) searchRun(t *testing.T) (string, tools.Run) {
	t.Helper()
	id := w.request(w.editor, "ask", nil)
	w.exec(`UPDATE runs SET kind = 'search' WHERE id = $1`, id)
	return id, tools.Run{Mode: tools.ModeInvestigate, Search: true, Task: route.Search, RequestID: id, BuiltIn: true, Prompt: "show me the checkout errors"}
}

func (w *world) results(id string) int {
	return w.count(`SELECT count(*) FROM run_outputs WHERE run_id = $1 AND kind = 'result'`, id)
}

func (w *world) firstLine(id string) string {
	return w.text(`SELECT body->'snapshot'->'lines'->0->>'text' FROM run_outputs WHERE run_id = $1 AND kind = 'result' ORDER BY seq LIMIT 1`, id)
}

func TestASearchRunBuildsEachCardFromTheQuery(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	id, run := w.searchRun(t)
	saved := w.okIn(w.editor, run, "save_result", logsCard(checkoutLogs))
	if saved.str("signal") != "logs" || saved.str("datasource") != "loki" || !strings.HasPrefix(saved.str("summary"), "2 lines") {
		t.Fatalf("save_result = %s", saved.raw)
	}
	if got := w.firstLine(id); !strings.Contains(got, "payment declined") {
		t.Errorf("the card's lines do not come from the query: %q", got)
	}
	if got := w.count(`SELECT jsonb_array_length(body->'snapshot'->'lines') FROM run_outputs WHERE run_id = $1 AND kind = 'result'`, id); got != 2 {
		t.Errorf("%d lines in the card, want the 2 the query matched", got)
	}
	metrics := w.okIn(w.editor, run, "save_result", metricsCard(vectorQuery))
	if !strings.HasPrefix(metrics.str("summary"), "1 series") {
		t.Errorf("metrics summary = %q", metrics.str("summary"))
	}
	if got := w.results(id); got != 2 {
		t.Errorf("%d cards saved, want 2", got)
	}
}

func TestAnEmptyResultIsARealEmptyCard(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	id, run := w.searchRun(t)
	saved := w.okIn(w.editor, run, "save_result", logsCard(`{service_name="checkout"} |= "no such text"`))
	if !strings.HasPrefix(saved.str("summary"), "0 lines") {
		t.Errorf("summary = %q", saved.str("summary"))
	}
	if got := w.count(`SELECT jsonb_array_length(body->'snapshot'->'lines') FROM run_outputs WHERE run_id = $1 AND kind = 'result'`, id); got != 0 {
		t.Errorf("%d lines in an empty card", got)
	}
}

func TestACaptionJoinsTheCountsAndASuppliedSnapshotIsRefused(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	id, run := w.searchRun(t)
	captioned := logsCard(checkoutLogs)
	captioned["caption"] = "  declined\npayments "
	saved := w.okIn(w.editor, run, "save_result", captioned)
	if got := saved.str("summary"); !strings.HasSuffix(got, " - declined payments") || !strings.HasPrefix(got, "2 lines") {
		t.Errorf("summary = %q", got)
	}
	for _, field := range []string{"snapshot", "summary"} {
		forged := logsCard(checkoutLogs)
		forged[field] = map[string]any{"lines": []any{}}
		if field == "summary" {
			forged[field] = "9000 lines"
		}
		wantCode(t, w.callIn(w.editor, run, "save_result", forged), "invalid_request")
	}
	if got := w.results(id); got != 1 {
		t.Errorf("%d cards saved, want only the captioned one", got)
	}
}

func TestASearchRunSavesOneCardForEachSource(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	id, run := w.searchRun(t)
	w.okIn(w.editor, run, "save_result", logsCard(checkoutLogs))
	wantCode(t, w.callIn(w.editor, run, "save_result", logsCard(`{service_name="cart"}`)), "invalid_request")
	if got := w.results(id); got != 1 {
		t.Errorf("%d cards saved, want 1", got)
	}
}

func TestASearchRunOffersNoAnswerToSave(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	_, run := w.searchRun(t)
	wantCode(t, w.callIn(w.editor, run, "save_answer", map[string]any{"markdown": "x"}), "unknown_tool")
}

func TestAnInvestigationKeepsAtMostEightCards(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.request(w.editor, "ask", nil)
	run := tools.Run{Mode: tools.ModeInvestigate, Investigation: true, BuiltIn: true, RequestID: id}
	for i := range 8 {
		w.okIn(w.editor, run, "save_result", metricsCard(fmt.Sprintf("vector(%d)", i)))
	}
	wantCode(t, w.callIn(w.editor, run, "save_result", metricsCard("vector(8)")), "too_many_results")
	if got := w.results(id); got != 8 {
		t.Errorf("%d cards saved, want 8", got)
	}
}

func TestARequestFromHomeKeepsCardsWithoutStartingADashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.request(w.editor, "ask", nil)
	run := tools.Run{Mode: tools.ModeCreate, Build: true, BuiltIn: true, RequestID: id}
	w.okIn(w.editor, run, "save_result", metricsCard("vector(1)"))
	w.okIn(w.editor, run, "save_result", metricsCard("vector(2)"))
	w.okIn(w.editor, run, "save_answer", map[string]any{"markdown": "Checkout requests by service."})
	if got := w.results(id); got != 2 {
		t.Errorf("%d cards saved, want 2", got)
	}
	if got := w.count(`SELECT (SELECT count(*) FROM dashboards) + (SELECT count(*) FROM run_drafts WHERE run_id = $1)`, id); got != 0 {
		t.Errorf("%d dashboards or drafts, want none", got)
	}
}

func TestACardIsRefusedWhereAPanelIsChanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.request(w.editor, "ask", nil)
	wantCode(t, w.call(w.editor, "save_result", metricsCard(vectorQuery)), "not_in_this_run")
	for name, run := range map[string]tools.Run{
		"revise":  {Mode: tools.ModeRevise, RequestID: id},
		"suggest": {Mode: tools.ModeSuggest, RequestID: id},
	} {
		wantCode(t, w.callIn(w.editor, run, "save_result", metricsCard(vectorQuery)), "not_in_this_run")
		if got := w.results(id); got != 0 {
			t.Errorf("a %s run saved %d cards", name, got)
		}
	}
}

func TestACardNeedsASourceThatHoldsItsSignalInItsLanguage(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	id, run := w.searchRun(t)
	for name, tc := range map[string]struct {
		change func(map[string]any)
		want   string
	}{
		"traces on a metrics source":   {func(c map[string]any) { c["signal"], c["language"] = "traces", "traceql" }, "holds no traces"},
		"logs on a metrics source":     {func(c map[string]any) { c["signal"], c["language"] = "logs", "logql" }, "holds no logs"},
		"sql on a prometheus source":   {func(c map[string]any) { c["language"] = "sql" }, "does not fit"},
		"a signal that is not offered": {func(c map[string]any) { c["signal"] = "events" }, "signal"},
	} {
		card := metricsCard(vectorQuery)
		tc.change(card)
		got := w.callIn(w.editor, run, "save_result", card)
		wantCode(t, got, "invalid_request")
		if !strings.Contains(got.raw, tc.want) {
			t.Errorf("%s: %s, want it to say %q", name, got.raw, tc.want)
		}
	}
	loki := logsCard(checkoutLogs)
	loki["language"] = "promql"
	wantCode(t, w.callIn(w.editor, run, "save_result", loki), "invalid_request")
	if got := w.results(id); got != 0 {
		t.Errorf("%d cards saved, want none", got)
	}
}

func TestACardOnAnUnreadableSourceIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id, run := w.searchRun(t)
	hidden := metricsCard(vectorQuery)
	hidden["datasource"] = "secret"
	wantCode(t, w.callIn(w.editor, run, "save_result", hidden), "unknown_datasource")
	if got := w.results(id); got != 0 {
		t.Errorf("%d cards saved, want none", got)
	}
}

func TestASavedCardIsRecordedAsARecentSearchWithTheMessageAsItsQuestion(t *testing.T) {
	t.Parallel()
	w := resultWorld(t)
	_, run := w.searchRun(t)
	w.okIn(w.editor, run, "save_result", metricsCard("rate(http_requests_total[5m])"))
	got := w.text(`SELECT question FROM user_recent_searches WHERE user_id = $1 AND signal = 'metrics'`, w.editor.ID)
	if got != "show me the checkout errors" {
		t.Errorf("recent search question = %q", got)
	}
	w.okIn(w.editor, run, "save_result", logsCard(checkoutLogs))
	if got := w.count(`SELECT count(*) FROM user_recent_searches WHERE user_id = $1`, w.editor.ID); got != 2 {
		t.Errorf("%d recent searches, want 2", got)
	}
}

func TestACardOverARangeThatHasNotStartedIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id, run := w.searchRun(t)
	future := metricsCard(vectorQuery)
	future["from"], future["to"] = "now+1h", "now+2h"
	got := w.callIn(w.editor, run, "save_result", future)
	wantCode(t, got, "invalid_request")
	if !strings.Contains(got.raw, "future") || w.results(id) != 0 {
		t.Errorf("save_result = %s, %d cards", got.raw, w.results(id))
	}
}

func TestParallelSavesKeepToTheLimitsOfTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	together := func(run tools.Run, inputs []map[string]any) {
		var wg sync.WaitGroup
		for _, in := range inputs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.callIn(w.editor, run, "save_result", in)
			}()
		}
		wg.Wait()
	}
	searchID, search := w.searchRun(t)
	together(search, []map[string]any{metricsCard("vector(1)"), metricsCard("vector(2)"), metricsCard("vector(3)")})
	if got := w.results(searchID); got != 1 {
		t.Errorf("a search saved %d cards for one source, want 1", got)
	}
	askID := w.request(w.editor, "ask", nil)
	ask := tools.Run{Mode: tools.ModeInvestigate, Investigation: true, BuiltIn: true, RequestID: askID}
	var cards []map[string]any
	for i := range 10 {
		cards = append(cards, metricsCard(fmt.Sprintf("vector(%d)", i)))
	}
	together(ask, cards)
	if got := w.results(askID); got != 8 {
		t.Errorf("an ask saved %d cards, want 8", got)
	}
}
