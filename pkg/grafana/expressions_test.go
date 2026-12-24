package grafana

import (
	"strings"
	"testing"
)

func exprPanel(t *testing.T, exprs ...string) []byte {
	t.Helper()
	targets := []string{`{"refId":"A","datasource":{"type":"prometheus","uid":"p"},"expr":"up"}`}
	for _, e := range exprs {
		targets = append(targets, `{"datasource":{"type":"__expr__","uid":"__expr__"},`+strings.TrimPrefix(e, "{"))
	}
	return panelWith(t, `{"type":"timeseries","datasource":{"type":"datasource","uid":"-- Mixed --"},"targets":[`+strings.Join(targets, ",")+`]}`)
}

func TestServerSideExpressionsAreConvertedOrDropped(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "expressions that convert", raw: exprPanel(t,
			`{"refId":"B","type":"math","expression":"abs($A) * 1e+3"}`,
			`{"refId":"C","type":"reduce","expression":"$A","reducer":"mean","settings":{"mode":"replaceNN","replaceWithValue":0}}`,
			`{"refId":"D","type":"reduce","expression":"${A}","reducer":"max","settings":{"mode":"dropNN"}}`,
			`{"refId":"E","type":"resample","expression":"A","window":"1m","downsampler":"mean","upsampler":"fillna"}`,
			`{"refId":"F","type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"within_range","params":[1,2]}}]}`,
			`{"refId":"G","type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"gt","params":[3]}}]}`),
			queries: []string{"A", "B", "C", "D", "E", "F", "G"},
			at:      map[string]string{"/panels/0/queries/1": `{"expression":{"math":"abs($A) * 1e+3","type":"math"},"ref":"B"}`}},
		{name: "expressions that cannot be kept", raw: exprPanel(t,
			`{"refId":"B","type":"math","expression":" "}`,
			`{"refId":"C","type":"math","expression":"nope($A)"}`,
			`{"refId":"D","type":"reduce","expression":"$A","reducer":"nope"}`,
			`{"refId":"E","type":"reduce","expression":"$A","reducer":"mean","settings":{"mode":"replaceNN"}}`,
			`{"refId":"F","type":"reduce","expression":"$A","reducer":"mean","settings":{"mode":"odd"}}`,
			`{"refId":"G","type":"resample","expression":"A","window":"often"}`,
			`{"refId":"H","type":"resample","expression":"A","window":"1m","downsampler":"odd"}`,
			`{"refId":"I","type":"resample","expression":"A","window":"1m","downsampler":"mean","upsampler":"odd"}`,
			`{"refId":"J","type":"threshold","expression":"A"}`,
			`{"refId":"K","type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"gt","params":["x"]}}]}`,
			`{"refId":"L","type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"odd","params":[1]}}]}`,
			`{"refId":"M","type":"threshold","expression":"A","conditions":[{"evaluator":{"type":"within_range","params":[1]}}]}`,
			`{"refId":"N","type":"reduce","reducer":"mean"}`,
			`{"refId":"O","type":"threshold","conditions":[{"evaluator":{"type":"gt","params":[1]}}]}`,
			`{"refId":"P","type":"classic_conditions"}`,
			`{"refId":"Q","type":"odd"}`,
			`{"refId":"R","type":"math","expression":"$Z + 1"}`,
			`{"refId":"S","type":"math","expression":"$S + 1"}`,
			`{"refId":"T","type":"math","expression":"${__interval} + $A"}`),
			notes: []string{`alert rules: Alert rules, contact points and silences are not imported, so the Grafana alerts behind "P" are lost. Keep alerting on Prometheus rules and Alertmanager. []`},
			queries: []string{"A",
				"B dropped: The math expression is empty.",
				"C dropped: The function nope is not supported yet.",
				"D dropped: The reducer nope is not supported yet.",
				"E dropped: The reduce mode replaceNN has no value to replace with.",
				"F dropped: The reduce mode odd is not supported yet.",
				"G dropped: The resample window often is not supported yet.",
				"H dropped: The downsampler odd is not supported yet.",
				"I dropped: The upsampler odd is not supported yet.",
				"J dropped: The expression has no threshold evaluator.",
				"K dropped: The threshold values must be numbers.",
				"L dropped: The threshold evaluator odd is not supported yet.",
				"M dropped: The threshold evaluator within_range needs 2 number(s).",
				"N dropped: The expression has no input query.",
				"O dropped: The expression has no input query.",
				"P dropped: Alert rules are not part of Observebase.",
				"Q dropped: The expression type odd is not supported yet.",
				"R dropped: This expression uses query Z, which could not be imported.",
				"S dropped: This expression depends on itself through its inputs.",
				"T dropped: This expression uses the variable __interval, which expressions cannot read.",
			}},
		{name: "expressions without a data query are dropped", raw: panelWith(t, `{"type":"timeseries","datasource":{"type":"datasource","uid":"-- Mixed --"},"targets":[
			{"refId":"A","datasource":{"type":"prometheus","uid":"p"},"expr":""},{"refId":"B","datasource":{"type":"__expr__","uid":"__expr__"},"type":"math","expression":"1 + 1"}]}`),
			queries: []string{"A dropped: The query is empty.", "B dropped: This expression uses no query."}},
	})
}

func TestMathExpressionsWithUnreadableReferencesOrCyclesAreDropped(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "a comparison without input, bare and unclosed references, a dangling exponent and a cycle", raw: exprPanel(t,
		`{"refId":"B","type":"threshold","conditions":[{"evaluator":{"type":"gte","params":[1]}}]}`,
		`{"refId":"C","type":"math","expression":"$ + 1"}`,
		`{"refId":"D","type":"math","expression":"${A + 1"}`,
		`{"refId":"E","type":"math","expression":"$A * 2e"}`,
		`{"refId":"F","type":"math","expression":"$G + 1"}`,
		`{"refId":"G","type":"math","expression":"$F + 1"}`),
		queries: []string{"A",
			"B dropped: The expression has no input query.",
			"C dropped: The math expression holds a reference Observebase cannot read.",
			"D dropped: The math expression holds a reference Observebase cannot read.",
			"E dropped: The function e is not supported yet.",
			"F dropped: This expression depends on itself through its inputs.",
			"G dropped: This expression uses query F, which could not be imported.",
		}}})
}
