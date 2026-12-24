package grafana

import (
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func keyList(n int) string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%d"`, i)
	}
	return "[" + strings.Join(keys, ",") + "]"
}

func TestAdhocAndGroupByVariablesKeepWhatIsValid(t *testing.T) {
	t.Parallel()
	prom := `"datasource":{"type":"prometheus","uid":"p"}`
	at := func(i int) string { return fmt.Sprintf("templating.list[0].filters[%d]", i) }
	runImports(t, []importCase{
		{name: "saved filters that cannot be kept", raw: varsWith(t, `{"name":"f","type":"adhoc",`+prom+`,"allowCustomValue":false,"filters":[
			1,{"key":"a","operator":"=","value":"1","condition":"OR","keyLabel":5,"valueLabels":[5],"values":["x"],"odd":1},
			{"key":"a","operator":">","value":"1"},{"key":"a b","operator":"=","value":"1"},{"key":"a","operator":"=","value":"\u0001"},
			{"key":"a","operator":"=~","value":"(("},{"key":"a"},{"key":"b","operator":"=~","value":"x|y","values":["x","y"],"keyLabel":"B","valueLabels":["X","Y"]}],
			"defaultKeys":[{"text":"Job","value":"job"},"job","a b",{"text":"inst"}]}`),
			notes: []string{
				"variable f: A saved filter is not an object and is not kept. [" + at(0) + "]",
				`variable f: Observebase combines saved filters with AND; "OR" is not kept. [` + at(1) + ".condition]",
				"variable f: A saved filter's key label that is not text of 1 to 200 characters is not kept. [" + at(1) + ".keyLabel]",
				"variable f: Some options of the saved filters are not supported yet. [" + at(1) + ".odd]",
				"variable f: A saved filter's value label that is not text of 1 to 500 characters is not kept. [" + at(1) + ".valueLabels]",
				"variable f: A saved filter's list of values that is not its regular expression's alternatives joined with | is not kept. [" + at(1) + ".values]",
				"variable f: Observebase supports the filter operators =, !=, =~ and !~; saved filters that use > are not kept. [" + at(2) + "]",
				"variable f: A saved filter whose key is not a label or column name of its datasource is not kept. [" + at(3) + "]",
				"variable f: A saved filter whose value is longer than 500 characters or 1024 bytes, or holds a control character, is not kept. [" + at(4) + "]",
				"variable f: A saved filter whose regular expression is not valid is not kept. [" + at(5) + "]",
				"variable f: A saved filter without a key, an operator and a value is not kept. [" + at(6) + "]",
				"variable f: Only the first value label of a saved filter is kept. [" + at(7) + ".valueLabels]",
				"variable f: A saved key that is not a label or column name of its datasource is not kept. [templating.list[0].defaultKeys[2]]",
				"variable f: Key labels are shown as the key itself. [templating.list[0].defaultKeys[0]]",
			},
			at: map[string]string{"/variables/0": `{"datasource":"prom","default":[{"key":"a","operator":"=","value":"1"},{"key":"b","keyLabel":"B","operator":"=~","value":"x|y","valueLabel":"X"}],"keys":["job","inst"],"listedValuesOnly":true,"name":"f","type":"adhoc"}`}},
		{name: "ClickHouse filters take comparisons and OR but not listed values only", raw: varsWith(t, `{"name":"f","type":"adhoc","datasource":{"type":"grafana-clickhouse-datasource","uid":"c"},"allowCustomValue":false,
			"filters":[{"key":"a","operator":"<","value":"1","condition":"or"},{"key":"a","operator":"like","value":"1"}],"defaultKeys":`+keyList(101)+`}`),
			notes: []string{
				"variable f: Observebase supports the filter operators =, !=, =~, !~, < and > on ClickHouse; saved filters that use like are not kept. [" + at(1) + "]",
				"variable f: Observebase keeps at most 100 saved keys per variable. [templating.list[0].defaultKeys]",
				"variable f: Only Prometheus ad hoc variables can limit values to the listed ones. [templating.list[0].allowCustomValue]",
			}},
		{name: "saved filters past twenty", raw: varsWith(t, `{"name":"f","type":"adhoc",`+prom+`,"filters":`+repeatJSON(`{"key":"a","operator":"=","value":"1"}`, 21)+`}`),
			notes: []string{"variable f: Observebase keeps at most 20 saved filters per variable. [" + at(20) + "]"}},
		{name: "group-by variables", raw: varsWith(t,
			`{"name":"g","type":"groupby",`+prom+`,"multi":false,"current":{"value":["job","a b"]},"defaultValue":{"value":"x"},"options":[{"text":"job","value":"job"},"1bad"]}`,
			`{"name":"h","type":"groupby","datasource":{"type":"loki","uid":"l"}}`, `{"name":"i","type":"groupby","datasource":{"type":"graphite","uid":"g"}}`,
			`{"name":"j","type":"groupby",`+prom+`,"defaultValue":{"value":`+keyList(spec.MaxGroupByKeys+1)+`}}`),
			notes: []string{
				"variable g: The saved default selection is not kept: the current selection is the default. [templating.list[0].defaultValue]",
				"variable g: A saved label is not a valid label name, so it is not kept. [templating.list[0].current]",
				"variable g: A group-by variable here always selects several labels. [templating.list[0].multi]",
				"variable g: A saved label is not a valid label name, so it is not kept. [templating.list[0].options[1]]",
				"variable h: Group-by variables on this datasource are not supported. [templating.list[1].datasource]",
				"variable i: It groups Graphite, which is not supported yet. [templating.list[2].datasource]",
				fmt.Sprintf("variable j: Observebase keeps at most %d saved labels per variable. [templating.list[3].defaultValue]", spec.MaxGroupByKeys),
			}},
	})
}
