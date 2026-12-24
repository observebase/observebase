//go:build e2e

package e2e

import (
	"net/http"
	"regexp"
	"slices"
	"testing"
)

type frames struct {
	Frames []struct {
		Labels map[string]string
		Fields []struct {
			Name, Type string
			Values     []any
		}
	}
	Meta struct{ Rows int }
}

func (f frames) column(name string) []any {
	var values []any
	for _, frame := range f.Frames {
		for _, field := range frame.Fields {
			if field.Name == name {
				values = append(values, field.Values...)
			}
		}
	}
	return values
}

func (f frames) numbers() []float64 {
	var numbers []float64
	for _, frame := range f.Frames {
		for _, field := range frame.Fields {
			for _, value := range field.Values {
				if n, ok := value.(float64); ok && field.Type == "number" {
					numbers = append(numbers, n)
				}
			}
		}
	}
	return numbers
}

func (f frames) positive() bool {
	return slices.ContainsFunc(f.numbers(), func(n float64) bool { return n > 0 })
}

var connectionDetail = regexp.MustCompile(`prometheus:9090|clickhouse:9000|loki:3100|tempo:3200|observebase_ro|(?i:password)`)

func TestEveryDatasourceIsHealthyAndItsListHoldsNoConnectionDetail(t *testing.T) {
	t.Parallel()
	key := adminKey(t)
	listed := eventually(t, dataLimit, "every datasource healthy, the four of the stack among them", func() (answer, bool) {
		got := key.get(t, "/api/v1/datasources").want(t, http.StatusOK)
		missing := map[string]bool{"ch": true, "loki": true, "prom": true, "tempo": true}
		for _, source := range read[struct {
			Datasources []struct {
				UID     string
				Healthy bool
			}
		}](t, got).Datasources {
			if !source.Healthy {
				return got, false
			}
			delete(missing, source.UID)
		}
		return got, len(missing) == 0
	})
	listed.must(t, !connectionDetail.Match(listed.body), "no connection detail")
}

func TestEveryDatasourceAnswersAQueryOverTheShopsData(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uid, kind, query, want string
		holds                  func(frames) bool
	}{
		{
			"prom", "range", `sum(rate(traces_span_metrics_calls_total{service_name="frontend",span_kind="SPAN_KIND_SERVER"}[$__rate_interval]))`,
			"a request rate above 0", frames.positive,
		},
		{
			"ch", "instant", `SELECT ServiceName, count() AS n FROM otel_traces WHERE $__timeFilter(Timestamp) GROUP BY ServiceName`,
			"spans of checkout and payment", func(f frames) bool {
				services := f.column("ServiceName")
				return slices.Contains(services, any("checkout")) && slices.Contains(services, any("payment"))
			},
		},
		{
			"loki", "instant", `{service_name="frontend"}`,
			"log lines of the frontend", func(f frames) bool { return f.Meta.Rows > 0 },
		},
		{
			"tempo", "instant", `{resource.service.name="checkout"}`,
			"traces of checkout", func(f frames) bool { return f.Meta.Rows > 0 },
		},
	} {
		t.Run(tc.uid, func(t *testing.T) {
			t.Parallel()
			key := adminKey(t)
			eventually(t, dataLimit, tc.want, func() (answer, bool) {
				got := key.post(t, "/api/v1/datasources/"+tc.uid+"/query", map[string]any{"query": tc.query, "kind": tc.kind, "from": "now-15m", "to": "now"})
				return got, got.status == http.StatusOK && tc.holds(read[frames](t, got))
			})
		})
	}
}
