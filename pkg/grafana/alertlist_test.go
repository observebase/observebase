package grafana

import (
	"fmt"
	"strings"
	"testing"
)

func alertList(t *testing.T, options string) []byte {
	t.Helper()
	return dashboardWith(t, `{"panels":[{"id":1,"type":"alertlist","title":"A","gridPos":{"x":0,"y":0,"w":6,"h":4},"options":`+options+`}]}`)
}

func TestAlertListsBecomeQueriesOfFiringAlerts(t *testing.T) {
	t.Parallel()
	legacy := make([]string, 7)
	for i := range legacy {
		title := "T"
		if i == 0 {
			title = " "
		}
		legacy[i] = fmt.Sprintf(`{"id":%d,"type":"alertlist","title":%q,"gridPos":{"x":0,"y":%d,"w":6,"h":1},"options":{"show":"current"}}`, i+1, title, i)
	}
	rules := "alert rules: Alert rules, contact points and silences are not imported, so the Grafana alerts behind %s are lost. Keep alerting on Prometheus rules and Alertmanager. []"
	runImports(t, []importCase{
		{name: "an alert list on Loki", raw: alertList(t, `{"datasource":{"type":"loki","uid":"loki"}}`),
			lines: []string{"panels[0] placeholder placeholder: An alert list needs a Prometheus datasource."}},
		{name: "an alert list on Grafana's own alerts", raw: alertList(t, `{"datasource":"-- Grafana --"}`),
			notes: []string{fmt.Sprintf(rules, `"A"`)},
			lines: []string{"panels[0] placeholder placeholder: Alert rules are not part of Observebase."}},
		{name: "an alert list on a mixed datasource", raw: alertList(t, `{"datasource":"-- Mixed --"}`),
			lines: []string{"panels[0] placeholder placeholder: This datasource is not supported yet."}},
		{name: "filters, limits and colors that cannot be kept", raw: alertList(t, `{"datasource":"prom","stateFilter":{"firing":false,"pending":false,"noData":true},"alertInstanceLabelFilter":"{severity=\"critical\"}","maxItems":0,"sortOrder":9,"statThresholds":{"mode":"percentage"}}`),
			lines: []string{"panels[0] alertlist partial: Only firing and pending alerts are listed. | Only 1 to 100 alerts can be listed. | This sort order is not supported. | The colors of the stat view are not supported yet. [options.stateFilter.noData options.stateFilter options.maxItems options.sortOrder options.statThresholds]"},
			at:    map[string]string{"/panels/0/queries": `[{"query":"ALERTS{alertstate=~\"firing|pending\",severity=\"critical\"}"}]`, "/panels/0/display": "<missing>"}},
		{name: "a label filter that is not a list of matchers", raw: alertList(t, `{"datasource":"prom","alertInstanceLabelFilter":"bad","maxItems":5,"sortOrder":3,"viewMode":"stat"}`),
			lines: []string{"panels[0] alertlist partial: Only a list of label matchers such as severity=\"critical\" is supported. [options.alertInstanceLabelFilter]"},
			at:    map[string]string{"/panels/0/queries": `[{"query":"ALERTS{alertstate=~\"firing|pending\"}"}]`, "/panels/0/display": `{"limit":5,"sort":"importance","viewMode":"stat"}`}},
		{name: "the note on lost alert rules names five panels", raw: dashboardWith(t, `{"panels":[`+strings.Join(legacy, ",")+`]}`),
			notes: []string{fmt.Sprintf(rules, `an untitled panel, "T", "T", "T", "T", 2 more`)}},
	})
}
