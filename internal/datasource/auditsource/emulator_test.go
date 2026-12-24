package auditsource

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/logtest"
)

type countingStore struct{ total int64 }

func (s countingStore) Rows(context.Context, filter.Query, filter.Window, filter.Page) ([]trail.Event, error) {
	return nil, nil
}

func (s countingStore) Count(context.Context, filter.Query, filter.Window, int) (int64, error) {
	return s.total, nil
}

func (s countingStore) ReadAggregation(context.Context, trail.Prepared) (trail.Aggregation, error) {
	return trail.Aggregation{}, nil
}

func roundTrip(t *testing.T, e *emulator, method, path, body string) (int, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, "http://audit.invalid"+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := e.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

const millisWindow = `{"range":{"occurred_at":{"gte":0,"lte":"1000","format":"epoch_millis"}}}`

func TestTheEmulatorRefusesSearchesItCannotRead(t *testing.T) {
	t.Parallel()
	logger, _ := logtest.New()
	e := &emulator{store: countingStore{total: 20000}, logger: logger}
	search := "/" + Index + "/_search"
	for name, tc := range map[string]struct {
		method, path, body string
		status             int
		want               string
	}{
		"unknown path":     {http.MethodGet, "/_cat/indices", "", 400, `the audit datasource does not support GET \"/_cat/indices\"`},
		"too large":        {http.MethodPost, search, strings.Repeat(" ", maxRequestBody+1), 400, "the request body is larger than"},
		"not an object":    {http.MethodPost, search, `[1]`, 400, `"parsing_exception"`},
		"trailing data":    {http.MethodPost, search, `{} {}`, 400, "unexpected data after the request body"},
		"no query":         {http.MethodPost, search, `{"size":1}`, 400, "needs a query with a range on occurred_at"},
		"no range":         {http.MethodPost, search, `{"query":{"match_all":{}}}`, 400, "at the top of the query or in its bool filter"},
		"no format":        {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":0,"lte":1}}}}`, 400, "at the top of the query"},
		"other format":     {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":0,"lte":1,"format":"basic_date"}}}}`, 400, `not \"basic_date\"`},
		"one bound":        {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":0,"format":"epoch_millis"}}}}`, 400, "needs a lower and an upper bound"},
		"odd bound key":    {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":0,"lt":1,"boost":2,"format":"epoch_millis"}}}}`, 400, `unsupported key \"boost\"`},
		"bad millis":       {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":"x","lt":1,"format":"epoch_millis"}}}}`, 400, "whole number of milliseconds"},
		"bad time":         {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gte":"x","lt":"y","format":"strict_date_optional_time"}}}}`, 400, "must be an RFC 3339 time"},
		"bad filter range": {http.MethodPost, search, `{"query":{"bool":{"filter":[{"range":{"occurred_at":{"gte":0,"lt":1,"format":"nope"}}}]}}}`, 400, "not \\\"nope\\\""},
		"bad size":         {http.MethodPost, search, `{"query":` + millisWindow + `,"size":-1}`, 400, "size must be a whole number of 0 or more"},
		"bad from":         {http.MethodPost, search, `{"query":` + millisWindow + `,"from":"a"}`, 400, "from must be a whole number of 0 or more"},
		"past window":      {http.MethodPost, search, `{"query":` + millisWindow + `,"from":9995,"size":10}`, 400, "Result window is too large"},
		"bad tracking":     {http.MethodPost, search, `{"query":` + millisWindow + `,"track_total_hits":"yes"}`, 400, "track_total_hits must be true, false or a whole number"},
		"both aggs":        {http.MethodPost, search, `{"query":` + millisWindow + `,"aggs":{},"aggregations":{}}`, 400, "use aggs or aggregations, not both"},
		"aggs not object":  {http.MethodPost, search, `{"query":` + millisWindow + `,"aggregations":[]}`, 400, "aggs must be an object"},
		"agg not object":   {http.MethodPost, search, `{"query":` + millisWindow + `,"aggs":{"a":1}}`, 400, `aggregation \"a\" must be an object`},
		"bad lucene":       {http.MethodPost, search, `{"query":{"bool":{"filter":[` + millisWindow + `,{"query_string":{"query":"nofield:x"}}]}}}`, 400, "nofield"},
		"tracked":          {http.MethodPost, search, `{"query":` + millisWindow + `,"size":0,"track_total_hits":true}`, 200, `"total":{"relation":"gte","value":10000}`},
		"tracked up to":    {http.MethodPost, search, `{"query":` + millisWindow + `,"size":0,"track_total_hits":50}`, 200, `"total":{"relation":"gte","value":50}`},
		"untracked":        {http.MethodPost, search, `{"query":{"bool":{"filter":[` + millisWindow + `]}},"track_total_hits":false}`, 200, `"hits":{"hits":[],"max_score":null}`},
		"bounds by gt":     {http.MethodPost, search, `{"query":{"range":{"occurred_at":{"gt":"1970-01-01T00:00:00Z","lte":"1970-01-01T00:00:01Z","format":"strict_date_optional_time_nanos"}}},"size":0}`, 200, `"timed_out":false`},
		"validate":         {http.MethodPost, "/" + Index + "/_validate/query", `{"query":{"query_string":{"query":"outcome:success","fields":["a"]}}}`, 200, `"valid":false`},
		"validate bad":     {http.MethodPost, "/" + Index + "/_validate/query", `[`, 400, "not a JSON object"},
	} {
		status, body := roundTrip(t, e, tc.method, tc.path, tc.body)
		if status != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s = %d %s", name, status, body)
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(body), &decoded); err != nil {
			t.Errorf("%s: body is not JSON: %s", name, body)
		}
	}
}
