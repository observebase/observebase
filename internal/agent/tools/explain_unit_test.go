package tools

import (
	"fmt"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func TestAnEmptySelectorIsDiagnosedFromWhatTheDatasourceHolds(t *testing.T) {
	t.Parallel()
	done := func(names ...string) nameRead { return nameRead{done: true, names: names} }
	failed := nameRead{done: true, failed: true}
	keys := done("job", "env")
	apiValues := map[string]nameRead{"job": done("apu", "web")}
	for _, tc := range []struct {
		name  string
		store spec.DatasourceType
		query string
		facts emptyFacts
		want  string
	}{
		{"the keys are read first", spec.Prometheus, `up{job="api"}`, emptyFacts{}, "need 1 "},
		{"a failed key read says nothing", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: failed}, ""},
		{"no keys at all needs the wider window", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: done()}, "need 2 "},
		{"a failed wider read says nothing", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: done(), keysEver: failed}, ""},
		{"a metric with older series", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: done(), keysEver: done("job")},
			"Metric up has series in this datasource, but none with samples in this window: widen or move the window"},
		{"a datasource with older data", spec.Loki, `{job="api"}`, emptyFacts{keys: done(), keysEver: done("job")},
			"This datasource has data in the 7 days around this window, but none in it: widen or move the window"},
		{"an empty datasource", spec.Loki, `{job="api"}`, emptyFacts{keys: done(), keysEver: done()},
			"This datasource holds no data in this window or the 7 days around it"},
		{"a missing metric needs the metric names", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: done(), keysEver: done()}, "need 3 "},
		{"a missing metric names the closest", spec.Prometheus, `upp{job="api"}`, emptyFacts{keys: done(), keysEver: done(), metrics: done("up", "zzz")},
			`No metric named upp exists in this datasource; the closest names are "up"`},
		{"a missing metric with nothing close", spec.Prometheus, `upp{job="api"}`, emptyFacts{keys: done(), keysEver: done(), metrics: done("zzz")},
			"No metric named upp exists in this datasource; list_metrics shows the names it has"},
		{"a missing metric when the names failed", spec.Prometheus, `upp{job="api"}`, emptyFacts{keys: done(), keysEver: done(), metrics: failed},
			"No metric named upp exists in this datasource"},
		{"a missing key needs the wider keys", spec.Prometheus, `up{team="a"}`, emptyFacts{keys: keys}, "need 2 "},
		{"a key seen only earlier", spec.Prometheus, `up{team="a"}`, emptyFacts{keys: keys, keysEver: done("team")},
			"Label team is on series of metric up in the 7 days around this window, but on none with samples in it: widen or move the window"},
		{"a missing key names the closest key", spec.Prometheus, `{jobs="a"}`, emptyFacts{keys: keys, keysEver: done()},
			`Label key jobs does not exist on any series in this window; the closest keys it has are "job"`},
		{"a missing stream key lists the keys and the pipe rule", spec.Loki, `{level="error"}`, emptyFacts{keys: keys, keysEver: done()},
			`Label key level does not exist on any stream in this window; its keys are "job", "env"; a stream selector takes stream labels only, and a field such as level is filtered after a pipe, as | level="error"`},
		{"the values of a key are read next", spec.Prometheus, `up{env!="dev",job="api"}`, emptyFacts{keys: keys}, "need 4 job"},
		{"a failed value read says nothing", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: keys, values: map[string]nameRead{"job": failed}}, ""},
		{"a truncated value list says nothing", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: keys, values: map[string]nameRead{"job": {done: true, truncated: true, names: []string{"web"}}}}, ""},
		{"a missing value needs the wider values", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: keys, values: apiValues}, "need 5 job"},
		{"a value seen only earlier", spec.Prometheus, `up{job="api"}`, emptyFacts{keys: keys, values: apiValues, ever: map[string]nameRead{"job": done("api")}},
			`job="api" matches series of metric up in the 7 days around this window, but none with samples in it: widen or move the window`},
		{"a missing value names the closest", spec.Prometheus, `{job="api"}`, emptyFacts{keys: keys, values: apiValues, ever: map[string]nameRead{"job": done()}},
			`job="api" matches no series in this window; the closest values of job are "apu"`},
		{"a missing regex value lists the values", spec.Loki, `{job=~"zz.+"}`, emptyFacts{keys: keys, values: apiValues, ever: map[string]nameRead{"job": done()}},
			`job=~"zz.+" matches no streams in this window; job has 2 values such as "apu", "web"`},
		{"every value of a metric exists", spec.Prometheus, `up{job="web"}`, emptyFacts{keys: keys, values: apiValues}, "all exist"},
		{"a stream with every value needs a line count", spec.Loki, `{job="web"}`, emptyFacts{keys: keys, values: apiValues}, "need 6 "},
		{"a failed line count says nothing", spec.Loki, `{job="web"}`, emptyFacts{keys: keys, values: apiValues, matches: failed}, ""},
		{"lines dropped by the pipeline", spec.Loki, `{job="web"}`, emptyFacts{keys: keys, values: apiValues, matches: done("12")},
			`12 lines of stream selector {job="web"} fall in this window, so the line filters, parsers or label filters after it dropped every one: check them against sample_rows`},
		{"no line for values that exist apart", spec.Loki, `{job="web"}`, emptyFacts{keys: keys, values: apiValues, matches: done()},
			`Stream selector {job="web"} matches no line in this window, though each of its label values is in the datasource: widen or move the window, or read list_label_values with the selector in metric to see which values occur together`},
	} {
		sels := emptySelectors(tc.store, tc.query)
		if len(sels) != 1 {
			t.Fatalf("%s: selectors %+v", tc.name, sels)
		}
		d := diagnoseSelector(tc.store, sels[0], tc.facts)
		got := d.note
		switch {
		case d.need.kind != factNone:
			got = fmt.Sprintf("need %d %s", d.need.kind, d.need.key)
		case d.allExists:
			got = "all exist"
		}
		if got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	one := emptySelectors(spec.Prometheus, `up{job="a"}`)
	if allExistNote(one) != "Each label value of the selector exists on metric up in this window, so either no series has them all together or the query's functions or label matching removed every series" ||
		allExistNote(append(one, one...)) != "Every selector's metric and label values exist in this window, so either no series has a selector's values all together or the query's functions or label matching removed every series" {
		t.Error("allExistNote")
	}
	if got := emptySelectors(spec.Loki, `{a="1"} {b="2"} {c=} {d="4"} {e="5"} {f="a\"}"}`); len(got) != maxDiagnosedSelectors || got[2].text != `{d="4"}` {
		t.Errorf("streamSelectors = %+v", got)
	}
	if got := braceGroups(`{a="x\"}"} {b="2"`); fmt.Sprint(got) != `[{a="x\"}"}]` {
		t.Errorf("braceGroups = %q", got)
	}
	if draftWarnings(spec.Loki, `{app=~".*", x="a\"b"}`) != nil {
		t.Error("an escaped quote stays inside its matcher")
	}
}
