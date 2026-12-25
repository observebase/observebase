package alertrules

import (
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/db"
)

func TestARecheckReadsTheSeriesOfTheAlertAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id, err := db.ParseUUID(e.make().ID)
	if err != nil {
		t.Fatal(err)
	}
	recheck := func(service string) string {
		t.Helper()
		got, err := e.rules.Recheck(t.Context(), id, alerts.FingerprintOf(map[string]string{"service": service}))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	e.reads.values = map[string]float64{"checkout": 9, "cart": 1}
	for service, want := range map[string]string{"checkout": alerts.NotRecovered, "cart": alerts.Recovered, "gone": alerts.RecoveryUnknown} {
		if got := recheck(service); got != want {
			t.Errorf("%s = %s, want %s", service, got, want)
		}
	}
	e.reads.cut = true
	if got := recheck("cart"); got != alerts.RecoveryUnknown {
		t.Errorf("a cut answer counts as %s", got)
	}
	e.reads.cut, e.reads.err = false, errors.New("down")
	if got := recheck("cart"); got != alerts.RecoveryUnknown {
		t.Errorf("a failed read counts as %s", got)
	}
	e.d.Exec(t, `DELETE FROM alert_rules`)
	if got := recheck("cart"); got != alerts.RecoveryUnknown {
		t.Errorf("a deleted rule counts as %s", got)
	}
	e.d.Exec(t, `DROP TABLE alert_rules CASCADE`)
	if _, err := e.rules.Recheck(t.Context(), id, ""); err == nil {
		t.Error("a database that fails was taken for a result")
	}
}
