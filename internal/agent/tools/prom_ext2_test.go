package tools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
)

func closedLoki(t *testing.T) datasource.Instance {
	t.Helper()
	d, err := loki.New(loki.Options{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	return datasource.Instance{UID: "gone", Name: "Gone logs", Datasource: d}
}

func TestMeasureWindowComputesOneFigureOverTheWholeWindow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, []datasource.Instance{closedLoki(t)})
	eventually(t, "a scraped up series", func() bool {
		o := w.call(w.viewer, "query_instant", map[string]any{"datasource": "prom", "query": `up{job="prometheus"}`})
		return !o.IsError && o.body["empty"] == false
	})
	measure := func(in map[string]any) out {
		in["datasource"] = "prom"
		if in["from"] == nil {
			in["from"] = "now-5m"
		}
		return w.call(w.viewer, "measure_window", in)
	}

	peak := measure(map[string]any{"query": `up{job="prometheus"}`, "stat": "max"})
	if peak.IsError || !strings.HasPrefix(peak.Step, "Measured max on prom: 1") {
		t.Fatalf("max = %s %s", peak.Step, peak.raw)
	}
	wantIn(t, peak, `"sampled":"every sample","query":"max_over_time(up{job=\"prometheus\"}[300s])"`, `"labels":{"instance":"localhost:9090","job":"prometheus"},"value":1`)
	wantIn(t, measure(map[string]any{"query": "vector(1)", "stat": "max"}), `"sampled":"every 60s"`, `"value":1,"at":"`, `"seconds_after_from":`)
	wantIn(t, measure(map[string]any{"query": "vector(1)", "stat": "avg", "step": "30s"}), `"sampled":"every 30s","query":"avg_over_time((vector(1))[300s:30s])"`, `"value":1`)
	wantIn(t, measure(map[string]any{"query": "vector(1)", "stat": "first_time", "where": "== 1"}), `"sampled":"every 15s"`, `min_over_time((timestamp(vector(1)) and ((vector(1)) == 1))[300s:15s])`, `"seconds_after_from":`)
	never := measure(map[string]any{"query": "vector(1)", "stat": "last_time", "where": "> 5"})
	wantIn(t, never, `"empty":true`, "The condition never held at a step of this window.")
	if never.Step != "Measured last_time on prom: no value" {
		t.Errorf("never step = %q", never.Step)
	}
	wantIn(t, measure(map[string]any{"query": "no_such_metric_anywhere", "stat": "last"}), `"empty":true`, "No series matched in this window")
	wantIn(t, measure(map[string]any{"query": `vector(1) or label_replace(vector(2), "k", "v", "", "")`, "stat": "min"}), `"labels":{"k":"v"},"value":2`)
	infinite := measure(map[string]any{"query": "vector(1) / 0", "stat": "max"})
	wantIn(t, infinite, `"non_finite":"+Inf"`)
	if infinite.Step != "Measured max on prom: +Inf" {
		t.Errorf("infinite step = %q", infinite.Step)
	}

	for _, tc := range []struct {
		name  string
		input map[string]any
		text  string
	}{
		{"a store that is not Prometheus", map[string]any{"datasource": "gone", "query": "x", "stat": "max"}, "measure_window reads Prometheus datasources only; on loki use query_instant"},
		{"no query", map[string]any{"query": "", "stat": "max"}, "query is required"},
		{"an unknown stat", map[string]any{"query": "up", "stat": "median"}, "stat must be one of max, min, avg, last, first_time, last_time"},
		{"a time without a condition", map[string]any{"query": "up", "stat": "first_time"}, "first_time and last_time need where"},
		{"a condition on a value", map[string]any{"query": "up", "stat": "max", "where": "== 0"}, "where goes only with first_time and last_time"},
		{"an unparsed step", map[string]any{"query": "up", "stat": "max", "step": "0s"}, "step must be a number and a unit"},
		{"too many steps", map[string]any{"query": "up", "stat": "max", "step": "1s", "from": "now-7d"}, "the window holds more than 11000 steps of 1s"},
		{"a condition that is not a comparison", map[string]any{"query": "up", "stat": "last_time", "where": "is high"}, "where must be a comparison with a number"},
		{"a bad range", map[string]any{"query": "up", "stat": "max", "from": "dawn"}, "from"},
		{"a query that fails", map[string]any{"query": "sum(", "stat": "max"}, "query_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.input["datasource"] == nil {
				tc.input["datasource"] = "prom"
			}
			if tc.input["from"] == nil {
				tc.input["from"] = "now-5m"
			}
			o := w.call(w.viewer, "measure_window", tc.input)
			if !o.IsError {
				t.Fatalf("measure_window = %s", o.raw)
			}
			wantIn(t, o, tc.text)
		})
	}
}

func TestShowPanelSendsAnAppsHostTheChartAndRefusesWhatItCannotDraw(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.ok(w.editor, "create_dashboard", map[string]any{"spec": rawJSON(promSpec("Shop")), "folder_id": w.general.String()}).str("dashboard_id")
	hidden := w.dashboard(w.editor, w.privateFolder(w.editor), "Mine")
	apps := tools.WithAppsHost(as(t.Context(), w.viewer))

	saved := w.callCtx(apps, "show_panel", map[string]any{"dashboard_id": id, "panel": "up", "from": "now-15m", "max_data_points": 50})
	if saved.IsError || len(saved.App) == 0 {
		t.Fatalf("show_panel in an apps host = %s", saved.raw)
	}
	var app struct {
		Title       string            `json:"title"`
		Datasources []json.RawMessage `json:"datasources"`
		OpenURL     string            `json:"open_url"`
	}
	if err := json.Unmarshal(saved.App, &app); err != nil {
		t.Fatal(err)
	}
	if app.Title != "Up" || len(app.Datasources) != 1 || string(app.Datasources[0]) != `{"uid":"prom","type":"prometheus"}` || !strings.HasSuffix(app.OpenURL, "?from=now-15m&viewPanel=up") {
		t.Errorf("app = %s", saved.App)
	}
	adhoc := w.callCtx(apps, "show_panel", map[string]any{"datasource": "prom", "query": `vector(1) * count(up{job=~"$job"})`, "variables": map[string]any{"job": []string{"prometheus"}}, "type": "stat"})
	if adhoc.IsError || !strings.Contains(adhoc.str("open_url"), "prometheus") || !strings.Contains(string(adhoc.App), `"variables":{"job":["prometheus"]}`) {
		t.Errorf("adhoc in an apps host = %s app %s", adhoc.raw, adhoc.App)
	}
	if plain := w.ok(w.viewer, "show_panel", map[string]any{"datasource": "prom", "query": "vector(1)"}); len(plain.App) != 0 || !strings.HasPrefix(plain.Step, "Showed a panel: vector(1)") {
		t.Errorf("a host without apps got %q %s", plain.Step, plain.App)
	}

	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
		text  string
	}{
		{"a panel without a dashboard", map[string]any{"panel": "up"}, "invalid_request", "panel needs dashboard_id"},
		{"a dashboard without a panel", map[string]any{"dashboard_id": id}, "invalid_request", "panel is required with dashboard_id"},
		{"variables on a saved panel", map[string]any{"dashboard_id": id, "panel": "up", "variables": map[string]any{"job": []string{"x"}}}, "invalid_request", "a saved panel uses the variables of its dashboard"},
		{"a malformed dashboard id", map[string]any{"dashboard_id": "nope", "panel": "up"}, "invalid_request", "dashboard_id"},
		{"a dashboard the caller cannot see", map[string]any{"dashboard_id": hidden, "panel": "note"}, "not_found", "dashboard not found"},
		{"a long time", map[string]any{"dashboard_id": id, "panel": "up", "from": strings.Repeat("1", 200)}, "invalid_request", "from must be at most"},
		{"an unusable time", map[string]any{"dashboard_id": id, "panel": "up", "from": "noon"}, "invalid_request", ""},
		{"a type it cannot draw", map[string]any{"datasource": "prom", "query": "up", "type": "text"}, "invalid_request", "type must be one of"},
		{"a long title", map[string]any{"datasource": "prom", "query": "up", "title": strings.Repeat("t", 201)}, "invalid_request", "title must be at most 200 characters"},
		{"an unknown datasource", map[string]any{"datasource": "nope", "query": "up"}, "unknown_datasource", ""},
		{"no query", map[string]any{"datasource": "prom"}, "invalid_request", "query is required"},
		{"a bad range", map[string]any{"datasource": "prom", "query": "up", "to": "never"}, "invalid_request", "to"},
		{"too few points", map[string]any{"datasource": "prom", "query": "up", "max_data_points": 5}, "invalid_request", "max_data_points must be between 10 and 1000"},
		{"a query that fails", map[string]any{"datasource": "prom", "query": "sum("}, "query_invalid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.call(w.viewer, "show_panel", tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
}
