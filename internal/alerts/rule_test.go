package alerts

import (
	"context"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestAnAlertOfARuleFollowsItsSeriesWhenTheRuleIsRenamed(t *testing.T) {
	t.Parallel()
	e, rule := newEnv(t), actor.Columns{Name: "Errors"}
	if err := rule.ID.Scan(e.as.ID); err != nil {
		t.Fatal(err)
	}
	report := func(ctx context.Context, title, status string) error {
		in := RuleReport{Series: map[string]string{"service": "cart"}, Incoming: Incoming{Status: status, Labels: map[string]string{"alertname": title}}}
		return e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			return e.service.ReceiveFromRule(ctx, q, rule, activity.By(ctx, e.as), []RuleReport{in}, time.Now())
		})
	}
	if err := report(t.Context(), "Errors", StateFiring); err != nil {
		t.Fatal(err)
	}
	if err := report(t.Context(), "Cart errors", StateResolved); err != nil {
		t.Fatal(err)
	}
	got := e.list(Query{Limit: 5})
	if len(got) != 1 || got[0].State != StateResolved || got[0].Title != "Cart errors" || got[0].Source.Kind != SourceRule || len(e.events()) != 2 {
		t.Errorf("alerts = %+v, events = %q", got, e.events())
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if report(stopped, "Errors", StateFiring) == nil {
		t.Error("an alert was stored after the check stopped")
	}
	e.d.Exec(t, `DROP FUNCTION observation_entry_key`)
	if report(t.Context(), "Errors", StateFiring) == nil {
		t.Error("an alert was stored without its timeline entry")
	}
	e.d.Exec(t, `DROP TABLE alerts`)
	if report(t.Context(), "Errors", StateFiring) == nil {
		t.Error("an alert was stored without a table")
	}
}
