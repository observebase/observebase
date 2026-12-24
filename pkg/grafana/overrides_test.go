package grafana

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func TestOverrideMatchersBecomeSpecMatches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		matcher string
		want    string
	}{
		{`{"id":"numeric"}`, `[{"fieldType":"number"}]`},
		{`{"id":"firstTimeField"}`, `[{"fields":"firstTime"}]`},
		{`{"id":"byTypes","options":["number","time","number"]}`, `[{"fieldType":"number"},{"fieldType":"time"}]`},
		{`{"id":"byTypes","options":["frame"]}`, ""},
		{`{"id":"byTypes","options":[]}`, ""},
		{`{"id":"byRegexpOrNames","options":{"pattern":"a.*","names":["b"]}}`, `[{"seriesRegex":"(?:a.*)|^(?:b)$"}]`},
		{`{"id":"byRegexpOrNames","options":{"pattern":"/a.*/i","names":["b"]}}`, `[{"seriesRegex":"/(?:a.*)|^(?:b)$/i"}]`},
		{`{"id":"byRegexpOrNames","options":{"pattern":"/a","names":["b"]}}`, ""},
		{`{"id":"byRegexpOrNames","options":{"names":["a.b","t\tn\r\n"]}}`, `[{"seriesRegex":"^(?:a\\.b|t\\tn\\r\\n)$"}]`},
		{`{"id":"byRegexpOrNames","options":{"pattern":"p"}}`, `[{"seriesRegex":"p"}]`},
		{`{"id":"byRegexpOrNames","options":{}}`, ""},
		{`{"id":"byRegexpOrNames","options":{"pattern":1}}`, ""},
		{`{"id":"byRegexpOrNames","options":{"names":"a"}}`, ""},
		{`{"id":"byRegexpOrNames","options":{"names":[1]}}`, ""},
		{`{"id":"byRegexpOrNames","options":"x"}`, ""},
		{`{"id":"byNames","options":{"names":["a"],"mode":"exclude"}}`, `[{"seriesRegex":"/^(?!(?:a)$).*$/"}]`},
		{`{"id":"byNames","options":{"names":["a"],"mode":"other"}}`, ""},
		{`{"id":"byNames","options":{"names":[]}}`, ""},
		{`{"id":"byNames","options":"a"}`, ""},
		{`{"id":"byValue","options":{"reducer":"allIsZero","op":"gte","value":"1"}}`, `[{"value":{"reducer":"allIsZero","op":"gte","value":1}}]`},
		{`{"id":"byValue","options":{"reducer":"mean","op":"between","value":1}}`, ""},
		{`{"id":"byValue","options":"x"}`, ""},
		{`{"id":"byFrameRefID","options":"A"}`, `[{"query":"q"}]`},
		{`{"id":"byFrameRefID","options":"Z"}`, ""},
		{`{"id":"byName","options":"` + strings.Repeat("n", 201) + `"}`, ""},
		{`{"id":"byField"}`, ""},
	}
	for _, c := range cases {
		t.Run(c.matcher, func(t *testing.T) {
			t.Parallel()
			var matcher map[string]any
			if err := json.Unmarshal([]byte(c.matcher), &matcher); err != nil {
				t.Fatal(err)
			}
			b := &panelBuild{typ: spec.Timeseries, refs: map[string]string{"A": "q"}}
			matches, ok := b.matchesFor(matcher)
			got := ""
			if ok {
				raw, err := json.Marshal(matches)
				if err != nil {
					t.Fatal(err)
				}
				got = string(raw)
			}
			if got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestOverridesAreAddedOrReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "a hidden time axis, unmatched and never-matching overrides", raw: fieldPanel(t, "timeseries", "{}", `[
			{"matcher":{"id":"byType","options":"time"},"properties":[{"id":"custom.axisPlacement","value":"hidden"}]},
			{"matcher":{"id":"byField"},"properties":[{"id":"unit","value":"ms"}]},
			{"matcher":{"id":"neverMatch"},"properties":[{"id":"unit","value":"ms"}]},
			{"matcher":{"id":"byName","options":"a"},"properties":[{"id":"unit"}]},
			5]`),
			lines: []string{"panels[0] timeseries partial: Some overrides use matchers or properties that are not supported yet. [fieldConfig.overrides[1] fieldConfig.overrides[4]]"},
			at:    map[string]string{"/panels/0/display/xAxis": `"hidden"`, "/panels/0/overrides": "<missing>"}},
		{name: "past fifty overrides", raw: fieldPanel(t, "timeseries", "{}", repeatJSON(`{"matcher":{"id":"byName","options":"a"},"properties":[{"id":"unit","value":"ms"}]}`, 51)),
			lines: []string{"panels[0] timeseries partial: A panel holds at most 50 overrides. [fieldConfig.overrides[50]]"}},
	})
}
