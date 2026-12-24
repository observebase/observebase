package tools_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/pkg/spec"
)

func TestTheRegistrysHelpersCheckLikeItsTools(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ctx := as(t.Context(), w.viewer)

	if got := w.reg.DatasourceTypes(ctx); !slices.Equal(got, []spec.DatasourceType{spec.Prometheus}) {
		t.Errorf("DatasourceTypes = %v", got)
	}
	from, to := time.Now().Add(-time.Hour), time.Now()
	if err := w.reg.CheckPanel(ctx, w.viewer, observations.PanelBody{Panel: rawJSON(upPanel), From: &from, To: &to}, nil, nil); err != nil {
		t.Errorf("CheckPanel of a panel with data = %v", err)
	}
	var invalid *observations.InvalidInputError
	empty := rawJSON(`{"type":"timeseries","title":"None","datasource":"prom","queries":[{"query":"absent_x"}]}`)
	if err := w.reg.CheckPanel(ctx, w.viewer, observations.PanelBody{Panel: empty}, &from, &to); !errors.As(err, &invalid) || invalid.Code != "invalid_spec" {
		t.Errorf("CheckPanel of an empty panel = %v", err)
	}
	if err := w.reg.CheckPanel(ctx, w.viewer, observations.PanelBody{Panel: rawJSON(`{"type":"text","title":"T","options":{"mode":"html","content":"<b>x</b>"}}`)}, &from, &to); !errors.As(err, &invalid) {
		t.Errorf("CheckPanel of an HTML panel = %v", err)
	}

	bad, good := "sum(", "vector(1)"
	var refused *savedsearches.InvalidInputError
	if _, err := w.reg.GuardSavedSearch(ctx, w.viewer, savedsearches.CreateInput{Kind: savedsearches.KindMetrics, DatasourceUID: "prom", Query: &bad}); !errors.As(err, &refused) || refused.Code != savedsearches.CodeQueryInvalid {
		t.Errorf("GuardSavedSearch of a broken query = %v", err)
	}
	if found, err := w.reg.GuardSavedSearch(ctx, w.viewer, savedsearches.CreateInput{Kind: savedsearches.KindMetrics, Title: "Up", DatasourceUID: "prom", Query: &good}); err != nil || found != nil {
		t.Errorf("GuardSavedSearch of a new search = %v, %v", found, err)
	}

	noted, ranges := tools.NotingRanges(ctx)
	w.callCtx(noted, "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "now-2h", "to": "now-1h"})
	if got := ranges(); len(got) != 1 || got[0].To.Sub(got[0].From) != time.Hour {
		t.Errorf("noted ranges = %v", got)
	}

	for err, code := range map[error]string{
		tools.ErrResultTooLarge:                      tools.FailureResultTooLarge,
		fmt.Errorf("wrapped: %w", tools.ErrPanicked): tools.FailurePanicked,
		errors.New("anything else"):                  tools.FailureToolFailed,
	} {
		if got := tools.FailureCode(err); got != code {
			t.Errorf("FailureCode(%v) = %q, want %q", err, got, code)
		}
	}
}
