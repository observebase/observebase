package loki_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
)

const (
	volumePath   = "/loki/api/v1/index/volume"
	detectedPath = "/loki/api/v1/detected_fields"
	patternsPath = "/loki/api/v1/patterns"
)

func vector(label string, counts ...string) string {
	items := make([]string, 0, len(counts)/2)
	for i := 0; i+1 < len(counts); i += 2 {
		items = append(items, `{"metric":{"`+label+`":"`+counts[i]+`"},"value":[1793962800,"`+counts[i+1]+`"]}`)
	}
	return ok(`{"resultType":"vector","result":[` + strings.Join(items, ",") + `]}`)
}

func byTarget(answers map[string]string) route {
	return func(params url.Values) reply {
		if body, found := answers[params.Get("targetLabels")]; found {
			return reply{200, body}
		}
		return reply{200, ok(`{"resultType":"vector","result":[]}`)}
	}
}

func blocking(t *testing.T) route {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	return func(url.Values) reply {
		<-release
		return reply{503, `late`}
	}
}

func sampledLines() string {
	return streams(
		streamJSON(`{"app":"shop","level":"error","pod":"p1"}`, entry{t0.Add(59 * time.Minute), "a"}, entry{t0.Add(58 * time.Minute), "b"}),
		streamJSON(`{"app":"cart","level":"info","pod":"p2","trace_id":"t1","__stream_shard__":"0"}`, entry{t0.Add(57 * time.Minute), "c"}),
	)
}

func TestLogFacetsCountIndexedLabelsAndSampleTheNewestLines(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("__stream_shard__", "level", "app"))
	f.on(volumePath, byTarget(map[string]string{
		"app":   vector("app", "cart", "40", "shop", "120"),
		"level": ok(`{"resultType":"vector","result":[{"metric":{"level":"error"},"value":[1793962800,"10"]},{"metric":{"other":"x"},"value":[1793962800,"5"]},{"metric":{"level":"info"}}]}`),
	}))
	f.answer(rangePath, 200, sampledLines())
	f.answer(detectedPath, 200, `{"fields":[{"label":"pod","cardinality":7},{"label":"duration","cardinality":3,"parsers":["logfmt"]},{"label":"app","cardinality":2},{"label":"__shard","cardinality":1}]}`)
	d := open(t, f)
	text := `{app=~".+"} |= "|" | logfmt`
	got, err := d.LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: text}, Range: r1, Limit: 1, Sample: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := datasource.Facets{Sampled: true, LinesSampled: 3, Fields: []datasource.FacetField{
		{Name: "app", Kind: datasource.FacetKindLabel, Exact: true, Unit: "bytes", Cardinality: 2, Values: []datasource.FacetValue{{Value: "shop", Count: 120}}, Truncated: true},
		{Name: "level", Kind: datasource.FacetKindLabel, Exact: true, Unit: "bytes", Cardinality: 1, Values: []datasource.FacetValue{{Value: "error", Count: 10}}},
		{Name: "pod", Kind: datasource.FacetKindMetadata, Cardinality: 7, Values: []datasource.FacetValue{{Value: "p1", Count: 2}}, Truncated: true},
		{Name: "duration", Kind: datasource.FacetKindField, Cardinality: 3, Values: []datasource.FacetValue{}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("facets = %+v\nwant %+v", got, want)
	}
	if params := f.last(t, labelsPath).Params; params.Get("query") != `{app=~".+"}` || params.Get("start") != "2026-11-06T11:00:00Z" || params.Get("end") != "2026-11-06T12:00:00Z" {
		t.Errorf("labels params = %v", params)
	}
	for _, c := range f.all(volumePath) {
		if c.Params.Get("query") != `{app=~".+"}` || c.Params.Get("limit") != "2" {
			t.Errorf("volume params = %v", c.Params)
		}
	}
	if params := f.last(t, rangePath).Params; params.Get("query") != text || params.Get("limit") != "3" || params.Get("direction") != "backward" || params.Get("start") != "2026-11-06T11:55:00Z" {
		t.Errorf("sample params = %v", params)
	}
	if params := f.last(t, detectedPath).Params; params.Get("query") != text || params.Get("limit") != "50" || params.Get("start") != "2026-11-06T11:55:00Z" || params.Get("end") != "2026-11-06T12:00:00Z" {
		t.Errorf("detected params = %v", params)
	}
}

func TestLogFacetsSampleWiderWindowsUntilEnoughLines(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("app"))
	f.on(volumePath, byTarget(nil))
	f.answer(rangePath, 200, streams(streamJSON(`{"app":"shop","pod":"p1"}`, entry{t0.Add(59 * time.Minute), "a"})))
	f.answer(detectedPath, 404, `not found`)
	got, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 5, Sample: 3})
	if err != nil {
		t.Fatal(err)
	}
	var starts []string
	for _, c := range f.all(rangePath) {
		starts = append(starts, c.Params.Get("start")+" "+c.Params.Get("limit"))
	}
	if !reflect.DeepEqual(starts, []string{"2026-11-06T11:55:00Z 3", "2026-11-06T11:45:00Z 2", "2026-11-06T11:25:00Z 1"}) {
		t.Errorf("windows = %v", starts)
	}
	if params := f.last(t, detectedPath).Params; params.Get("start") != "2026-11-06T11:25:00Z" {
		t.Errorf("detected params = %v", params)
	}
	if got.LinesSampled != 3 || len(got.Fields) != 2 || got.Fields[1].Name != "pod" || got.Fields[1].Kind != datasource.FacetKindField || !reflect.DeepEqual(got.Fields[1].Values, []datasource.FacetValue{{Value: "p1", Count: 3}}) {
		t.Errorf("facets = %+v", got)
	}
}

func TestLogFacetsSplitRequestedFieldsIntoLabelsAndSampledFields(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("app", "level"))
	f.on(volumePath, byTarget(map[string]string{"level": vector("level", "error", "10")}))
	f.answer(rangePath, 200, sampledLines())
	f.answer(detectedPath, 404, `not found`)
	got, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Fields: []string{"trace_id", "level", "trace_id"}, Limit: 5, Sample: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := datasource.Facets{Sampled: true, LinesSampled: 3, Fields: []datasource.FacetField{
		{Name: "level", Kind: datasource.FacetKindLabel, Exact: true, Unit: "bytes", Cardinality: 1, Values: []datasource.FacetValue{{Value: "error", Count: 10}}},
		{Name: "trace_id", Kind: datasource.FacetKindField, Cardinality: 1, Values: []datasource.FacetValue{{Value: "t1", Count: 1}}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("facets = %+v\nwant %+v", got, want)
	}
	if n := len(f.all(volumePath)); n != 1 {
		t.Errorf("volume calls = %d", n)
	}

	g := newFake(t)
	g.answer(labelsPath, 200, strs("app"))
	g.on(volumePath, byTarget(map[string]string{"app": vector("app", "shop", "9")}))
	got, err = open(t, g).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Fields: []string{"app"}, Limit: 5})
	if err != nil || got.Sampled || len(got.Fields) != 1 || len(g.all(rangePath)) != 0 {
		t.Errorf("labels only = %+v, %v", got, err)
	}
}

func TestLogFacetsWithoutDetectedFieldsUseTheSampledStreamLabels(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("app", "level"))
	f.on(volumePath, byTarget(nil))
	f.answer(rangePath, 200, sampledLines())
	f.answer(detectedPath, 404, `not found`)
	got, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 5, Sample: 3})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, field := range got.Fields {
		names = append(names, field.Name+":"+field.Kind)
	}
	if !reflect.DeepEqual(names, []string{"app:label", "level:label", "pod:field", "trace_id:field"}) {
		t.Errorf("fields = %v", names)
	}
}

func TestLogFacetsAreTruncatedPastTheLabelAndDetectedFieldCaps(t *testing.T) {
	t.Parallel()
	labels := make([]string, 21)
	detected := make([]string, 50)
	for i := range labels {
		labels[i] = "l" + strconv.Itoa(100+i)
	}
	for i := range detected {
		detected[i] = `{"label":"f` + strconv.Itoa(100+i) + `","cardinality":1,"parsers":["json"]}`
	}
	f := newFake(t)
	f.answer(labelsPath, 200, strs(labels...))
	f.on(volumePath, byTarget(nil))
	f.answer(rangePath, 200, streams())
	f.answer(detectedPath, 200, `{"fields":[`+strings.Join(detected, ",")+`]}`)
	got, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 5, Sample: 1})
	if err != nil || !got.Truncated || len(got.Fields) != 70 || len(f.all(volumePath)) != 20 {
		t.Errorf("facets = %d fields, truncated %v, %v", len(got.Fields), got.Truncated, err)
	}
}

func TestLogFacetsRefuseAQueryThatIsNotALogQuery(t *testing.T) {
	t.Parallel()
	d := open(t, newFake(t))
	for name, tc := range map[string]struct {
		req  datasource.FacetRequest
		want string
	}{
		"metric": {datasource.FacetRequest{Query: datasource.Query{Text: `sum(count_over_time({a="b"}[5m]))`}, Range: r1}, "invalid query: facets need a log query that starts with a stream selector"},
		"range":  {datasource.FacetRequest{Query: datasource.Query{Text: `{a="b"}`}}, "invalid query: "},
		"macro":  {datasource.FacetRequest{Query: datasource.Query{Text: `{a="${"}`}, Range: r1}, "invalid query: "},
	} {
		if _, err := d.LogFacets(t.Context(), tc.req); !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestLogFacetsReportUpstreamFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		labels, volume, lines, detected reply
		kind                            error
	}{
		"labels":          {reply{503, `down`}, reply{200, vector("app")}, reply{200, streams()}, reply{404, ``}, datasource.ErrUnavailable},
		"volume":          {reply{200, strs("app")}, reply{503, `down`}, reply{200, streams()}, reply{404, ``}, datasource.ErrUnavailable},
		"volume shape":    {reply{200, strs("app")}, reply{200, ok(`[]`)}, reply{200, streams()}, reply{404, ``}, errUnreadable},
		"volume value":    {reply{200, strs("app")}, reply{200, vector("app", "shop", "many")}, reply{200, streams()}, reply{404, ``}, errUnreadable},
		"volume result":   {reply{200, strs("app")}, reply{200, ok(`{"resultType":"vector","result":{}}`)}, reply{200, streams()}, reply{404, ``}, errUnreadable},
		"lines":           {reply{200, strs("app")}, reply{200, vector("app")}, reply{503, `down`}, reply{404, ``}, datasource.ErrUnavailable},
		"detected":        {reply{200, strs("app")}, reply{200, vector("app")}, reply{200, sampledLines()}, reply{500, `boom`}, datasource.ErrUnavailable},
		"detected shape":  {reply{200, strs("app")}, reply{200, vector("app")}, reply{200, sampledLines()}, reply{200, `[]`}, errUnreadable},
		"detected refuse": {reply{200, strs("app")}, reply{200, vector("app")}, reply{200, sampledLines()}, reply{400, `bad`}, datasource.ErrInvalidQuery},
	} {
		f := newFake(t)
		f.answer(labelsPath, tc.labels.status, tc.labels.body)
		f.answer(volumePath, tc.volume.status, tc.volume.body)
		f.answer(rangePath, tc.lines.status, tc.lines.body)
		f.answer(detectedPath, tc.detected.status, tc.detected.body)
		_, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1, Limit: 5, Sample: 3})
		if !isKind(err, tc.kind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestLogFacetsSkipReadsTheDeadlineLeavesNoTimeFor(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	got, err := open(t, f).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`, Limits: datasource.Limits{Timeout: 500 * time.Millisecond}}, Range: r1, Limit: 5, Sample: 3})
	if err != nil || !reflect.DeepEqual(got, datasource.Facets{Sampled: true, Fields: []datasource.FacetField{}}) || len(f.recorded()) != 0 {
		t.Errorf("facets = %+v, %v, calls %d", got, err, len(f.recorded()))
	}

	g := newFake(t)
	g.on(labelsPath, blocking(t))
	g.on(rangePath, blocking(t))
	got, err = open(t, g).LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: `{app="shop"}`, Limits: datasource.Limits{Timeout: 1200 * time.Millisecond}}, Range: r1, Limit: 5, Sample: 3})
	if err != nil || !reflect.DeepEqual(got, datasource.Facets{Sampled: true, Fields: []datasource.FacetField{}}) {
		t.Errorf("ran out = %+v, %v", got, err)
	}
}

func TestLogPatternsReadTheNativePatternAPI(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(patternsPath, 200, ok(`[{"pattern":"GET <_> took <_>","samples":[[1793962800,3],[1793962810.6,"2.4"]]},{"pattern":"ok","samples":[]}]`))
	d := open(t, f)
	got, err := d.LogPatterns(t.Context(), datasource.PatternRequest{Query: datasource.Query{Text: ` {app="$app"} `, Variables: []datasource.Variable{{Name: "app", Values: []string{"shop"}}}}, Range: r1, Step: 2 * time.Minute})
	want := []datasource.NativePattern{
		{Pattern: "GET <*> took <*>", Samples: []datasource.PatternSample{{At: t0, Count: 3}, {At: t0.Add(11 * time.Second), Count: 2}}},
		{Pattern: "ok", Samples: []datasource.PatternSample{}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("patterns = %+v, %v", got, err)
	}
	params := f.last(t, patternsPath).Params
	if params.Get("query") != `{app="shop"}` || params.Get("start") != "1793962800000000000" || params.Get("end") != "1793966400000000000" || params.Get("step") != "120s" {
		t.Errorf("params = %v", params)
	}
	if _, err := d.LogPatterns(t.Context(), datasource.PatternRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r1}); err != nil || f.last(t, patternsPath).Params.Get("step") != "1s" {
		t.Errorf("default step = %v", err)
	}
}

func TestLogPatternsReportWhatTheAPICannotAnswer(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text  string
		r     datasource.TimeRange
		reply reply
		kind  error
		want  string
	}{
		"metric":      {`count_over_time({a="b"}[1m])`, r1, reply{}, datasource.ErrInvalidQuery, "invalid query: patterns need a log query that starts with a stream selector"},
		"pipeline":    {`{a="b"} |= "x"`, r1, reply{}, datasource.ErrNotFound, "not found: the pattern API answers only a stream selector"},
		"range":       {`{a="b"}`, datasource.TimeRange{}, reply{}, datasource.ErrInvalidQuery, ""},
		"macro":       {`{a="${"}`, r1, reply{}, datasource.ErrInvalidQuery, ""},
		"disabled":    {`{a="b"}`, r1, reply{404, `404 page not found`}, datasource.ErrNotFound, "not found: the pattern API is not enabled"},
		"no data":     {`{a="b"}`, r1, reply{200, `{"status":"success"}`}, datasource.ErrNotFound, "not found: the pattern API answered without data"},
		"down":        {`{a="b"}`, r1, reply{503, `down`}, datasource.ErrUnavailable, ""},
		"not success": {`{a="b"}`, r1, reply{200, `{"status":"error","data":[]}`}, errUnreadable, ""},
		"not json":    {`{a="b"}`, r1, reply{200, `[`}, errUnreadable, ""},
		"data shape":  {`{a="b"}`, r1, reply{200, ok(`{}`)}, errUnreadable, ""},
		"bad time":    {`{a="b"}`, r1, reply{200, ok(`[{"pattern":"x","samples":[["t",1]]}]`)}, errUnreadable, ""},
		"bad count":   {`{a="b"}`, r1, reply{200, ok(`[{"pattern":"x","samples":[[1,"n"]]}]`)}, errUnreadable, ""},
		"bad pair":    {`{a="b"}`, r1, reply{200, ok(`[{"pattern":"x","samples":[{}]}]`)}, errUnreadable, ""},
	} {
		f := newFake(t)
		if tc.reply.status != 0 {
			f.answer(patternsPath, tc.reply.status, tc.reply.body)
		}
		_, err := open(t, f).LogPatterns(t.Context(), datasource.PatternRequest{Query: datasource.Query{Text: tc.text}, Range: tc.r})
		if !isKind(err, tc.kind) || (tc.want != "" && err.Error() != tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestVolumeQueryCountsLinesByLevel(t *testing.T) {
	t.Parallel()
	got, err := loki.VolumeQuery(`{app="shop"} |= "x"`, 90*time.Second)
	if err != nil || got != "sum by (level, lvl, severity_text, severity, detected_level) (count_over_time(\n{app=\"shop\"} |= \"x\"\n[90000ms]))" {
		t.Errorf("query = %q, %v", got, err)
	}
	if _, err := loki.VolumeQuery(`rate({app="shop"}[1m])`, time.Minute); !hasPrefix(err, "invalid query: the volume needs a log query") {
		t.Errorf("metric = %v", err)
	}
	for labels, want := range map[string]string{
		"":                              "",
		"severity=WARN":                 "WARN",
		"lvl=info,detected_level=error": "info",
		"detected_level=debug":          "debug",
	} {
		m := map[string]string{}
		for pair := range strings.SplitSeq(labels, ",") {
			if k, v, found := strings.Cut(pair, "="); found {
				m[k] = v
			}
		}
		if got := loki.VolumeLevel(m); got != want {
			t.Errorf("%q: level = %q, want %q", labels, got, want)
		}
	}
}

func TestLogVolumeFoldsCountsIntoBucketsByLevel(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 200, matrix(
		`{"metric":{"level":"error"},"values":[[1793962860,"3"],[1793962920,"1"]]}`,
		`{"metric":{"severity":"warn"},"values":[[1793962860,"2"]]}`,
		`{"metric":{},"values":[[1793962980,"4"],[1793963040,"NaN"],[1793966460,"9"]]}`,
	))
	var expanded string
	d := open(t, f)
	hist, err := d.LogVolume(t.Context(), datasource.VolumeRequest{
		Query: datasource.Query{Text: `{app="shop"} |= "$__interval"`, OnExpanded: func(text string) { expanded = text }},
		Range: datasource.TimeRange{From: t0, To: t0.Add(5 * time.Minute)},
		Step:  time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	v := hist.Volume()
	if v.Total != 10 || v.StepMS != 60000 || v.Partial() || len(v.Buckets) != 5 {
		t.Fatalf("volume = %+v", v)
	}
	if b := v.Buckets[0]; b.Error != 3 || b.Warning != 2 || b.Start != t0 {
		t.Errorf("first bucket = %+v", b)
	}
	if b := v.Buckets[1]; b.Error != 1 {
		t.Errorf("second bucket = %+v", b)
	}
	if b := v.Buckets[2]; b.Other != 4 {
		t.Errorf("third bucket = %+v", b)
	}
	if expanded != `{app="shop"} |= "60s"` {
		t.Errorf("expanded = %q", expanded)
	}
	params := f.last(t, rangePath).Params
	if !strings.HasSuffix(params.Get("query"), "\n[60000ms]))") || params.Get("step") != "60" || params.Get("start") != "2026-11-06T11:00:00Z" || params.Get("end") != "2026-11-06T11:05:00Z" {
		t.Errorf("params = %v", params)
	}
}

func TestLogVolumeSplitsLongRangesIntoDayChunksWithNarrowCountWindows(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 200, matrix())
	r := datasource.TimeRange{From: t0, To: t0.Add(72 * time.Hour)}
	if _, err := open(t, f).LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r, Step: time.Hour}); err != nil {
		t.Fatal(err)
	}
	var chunks []string
	for _, c := range f.all(rangePath) {
		if !strings.HasSuffix(c.Params.Get("query"), "[1800000ms]))") || c.Params.Get("step") != "1800" {
			t.Errorf("params = %v", c.Params)
		}
		chunks = append(chunks, c.Params.Get("start")+" "+c.Params.Get("end"))
	}
	want := []string{
		"2026-11-08T11:30:00Z 2026-11-09T11:00:00Z",
		"2026-11-07T11:30:00Z 2026-11-08T11:00:00Z",
		"2026-11-06T11:00:00Z 2026-11-07T11:00:00Z",
	}
	if !reflect.DeepEqual(chunks, want) {
		t.Errorf("chunks = %v", chunks)
	}

	for step, window := range map[time.Duration]string{
		time.Millisecond:      "[1ms]",
		45 * time.Minute:      "[1350000ms]",
		61 * time.Millisecond: "[61ms]",
		31 * time.Minute:      "[930000ms]",
	} {
		g := newFake(t)
		g.answer(rangePath, 200, matrix())
		r := datasource.TimeRange{From: t0, To: t0.Add(step * 10)}
		if _, err := open(t, g).LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: `{app="shop"}`}, Range: r, Step: step}); err != nil {
			t.Fatal(err)
		}
		if q := g.last(t, rangePath).Params.Get("query"); !strings.HasSuffix(q, window+"))") {
			t.Errorf("%v: query = %q", step, q)
		}
	}
}

func TestLogVolumeCountsOnlyWhatTheDeadlineAllows(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	r := datasource.TimeRange{From: t0, To: t0.Add(72 * time.Hour)}
	hist, err := open(t, f).LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: `{app="shop"}`, Limits: datasource.Limits{Timeout: 500 * time.Millisecond}}, Range: r, Step: time.Hour})
	if err != nil || hist.Volume().CountedFrom != r.To || len(f.recorded()) != 0 {
		t.Errorf("no time = %+v, %v", hist, err)
	}

	g := newFake(t)
	g.on(rangePath, blocking(t))
	hist, err = open(t, g).LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: `{app="shop"}`, Limits: datasource.Limits{Timeout: 1200 * time.Millisecond}}, Range: r1, Step: time.Minute})
	if err != nil || hist.Volume().CountedFrom != r1.To || !hist.Volume().Partial() {
		t.Errorf("ran out = %+v, %v", hist, err)
	}
}

func TestLogVolumeRefusesBadRequestsAndReportsFailures(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(rangePath, 503, `down`)
	d := open(t, f)
	for name, tc := range map[string]struct {
		req  datasource.VolumeRequest
		kind error
	}{
		"range":  {datasource.VolumeRequest{Query: datasource.Query{Text: `{a="b"}`}, Step: time.Minute}, datasource.ErrInvalidQuery},
		"step":   {datasource.VolumeRequest{Query: datasource.Query{Text: `{a="b"}`}, Range: r1, Step: time.Microsecond}, datasource.ErrInvalidQuery},
		"macro":  {datasource.VolumeRequest{Query: datasource.Query{Text: `{a="${"}`}, Range: r1, Step: time.Minute}, datasource.ErrInvalidQuery},
		"metric": {datasource.VolumeRequest{Query: datasource.Query{Text: `rate({a="b"}[1m])`}, Range: r1, Step: time.Minute}, datasource.ErrInvalidQuery},
		"down":   {datasource.VolumeRequest{Query: datasource.Query{Text: `{a="b"}`}, Range: r1, Step: time.Minute}, datasource.ErrUnavailable},
	} {
		if _, err := d.LogVolume(t.Context(), tc.req); !errors.Is(err, tc.kind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
