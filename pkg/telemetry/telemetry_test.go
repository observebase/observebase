package telemetry_test

import (
	"slices"
	"testing"

	"github.com/observebase/observebase/pkg/telemetry"
)

func TestSignalsFollowTheDatasourceType(t *testing.T) {
	t.Parallel()
	for typ, want := range map[string][]string{
		"loki": {"logs"}, "elasticsearch": {"logs"}, "opensearch": {"logs"}, "tempo": {"traces"}, "jaeger": {"traces"},
		"prometheus": {"metrics"}, "clickhouse": {"logs", "traces"}, "other": nil,
	} {
		if got := telemetry.SignalsOf(typ); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", typ, got, want)
		}
	}
}
