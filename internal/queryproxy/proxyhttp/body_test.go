package proxyhttp

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

type marshaledBody struct {
	Frames    json.RawMessage `json:"frames"`
	Exemplars json.RawMessage `json:"exemplars,omitempty"`
	Meta      dataMeta        `json:"meta"`
}

func TestThePanelDataBodyIsByteForByteWhatMarshalingItWouldWrite(t *testing.T) {
	t.Parallel()
	at := time.Date(2024, 3, 1, 8, 4, 5, 6000, time.FixedZone("x", 3600))
	awkward := "<b>a & b</b> \u2028\u2029 \"q\" \\ \x00\x1f \xff é 日本 \U0001F600"
	marshal := func(frames ...datasource.Frame) []byte {
		t.Helper()
		raw, err := queryproxy.MarshalFrames([]queryproxy.QueryResult{{Ref: "A&<B>", Frames: frames}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	odd := marshal(datasource.Frame{Name: awkward, Labels: map[string]string{"<k>": awkward, "a": ""}, Fields: []datasource.Field{
		{Name: "time", Type: datasource.FieldTime, Values: []any{at, nil}},
		{Name: awkward, Type: datasource.FieldNumber, Values: []any{math.NaN(), math.Inf(1), math.Inf(-1), 1e300, math.Copysign(0, -1), nil}},
		{Name: "line", Type: datasource.FieldString, Values: []any{awkward, `{"nested": "<json>"}`, ""}},
	}})
	total := int64(0)
	cases := map[string]dataEntry{
		"no queries":        noQueriesEntry(queryproxy.KindRange, alignment{rng: datasource.TimeRange{From: at, To: at.Add(time.Hour)}, maxDataPoints: 100}, at),
		"no frames":         {frames: marshal()},
		"no exemplars left": {frames: odd, exemplars: joinFrames([][]byte{marshal()})},
		"joined parts":      {frames: joinFrames([][]byte{odd, marshal(), odd}), exemplars: joinFrames([][]byte{odd, odd})},
		"every query field": {frames: odd, queries: []queryMeta{
			{Ref: "A", Kind: queryproxy.KindRange, StepMS: 30000, Exemplars: awkward, Executed: `rate(x{a!="<b>"}[5m]) > 1 && 2`},
			{Ref: awkward},
		}},
		"every meta field": {frames: odd, exemplars: odd, queries: []queryMeta{}, kind: queryproxy.KindInstant, from: at, to: at.Add(time.Hour), step: 90 * time.Second, canPage: true, meta: resultMeta{
			page:      &pageMeta{Page: 2, PageSize: 50, Total: &total, TotalRelation: awkward, HasNext: true, HasPrev: true, Next: awkward, Prev: "p", Window: 3, Plain: true},
			truncated: true, partial: true, warning: awkward, hint: awkward, unapplied: []string{awkward, "x"}, seriesShown: 10, seriesTotal: 20,
			rows: 5, rowsTotal: 6, oldest: at, newest: at.Add(time.Minute), jobsDone: 1, jobsTotal: 2, inspectedBytes: math.MaxInt64, bytes: 4, elapsed: 1500 * time.Millisecond,
		}},
	}
	for name, entry := range cases {
		for _, cached := range []bool{true, false} {
			for _, source := range []string{"", awkward} {
				want, err := json.Marshal(marshaledBody{Frames: entry.frames, Exemplars: entry.exemplars, Meta: entry.wireMeta(cached, at, source)})
				if err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				writeData(c, entry, cached, at, source)
				if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" || rec.Body.String() != string(want) {
					t.Errorf("%s (cached %v, source %q): %d %v\n got %s\nwant %s", name, cached, source, rec.Code, rec.Header(), rec.Body, want)
				}
			}
		}
	}
}
