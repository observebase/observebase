package alertrules

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
)

func (e *env) id(r Rule) pgtype.UUID {
	e.t.Helper()
	id, err := db.ParseUUID(r.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestChangingWhatARuleWatchesResolvesItsAlerts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change Input
		state  string
	}{
		"rename":         {Input{Name: new("Errors"), Severity: new("critical"), Source: json.RawMessage(`{"signal":"error_rate","datasource_uid":"prom"}`)}, "firing"},
		"new threshold":  {Input{Threshold: new(6.0)}, "resolved"},
		"another source": {Input{Source: json.RawMessage(`{"datasource_uid":"prom","signal":"request_rate"}`)}, "resolved"},
		"pause":          {Input{State: new(StatePaused)}, "resolved"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			id := e.id(e.make())
			e.check(0, map[string]float64{"checkout": 7})
			if _, err := e.rules.Update(t.Context(), id, c.change); err != nil {
				t.Fatal(err)
			}
			if got := e.alerts(); len(got) != 1 || !strings.Contains(got[0], "|"+c.state+"|") {
				t.Errorf("alerts = %q, want one %s", got, c.state)
			}
		})
	}
}

func TestADeletedRuleLeavesItsAlertsResolved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.id(e.make())
	e.check(0, map[string]float64{"checkout": 7})
	if err := e.rules.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	e.wantAlerts(checkoutResolved)
	_, unread := e.rules.Get(t.Context(), id)
	_, unchanged := e.rules.Update(t.Context(), id, Input{Threshold: new(1.0)})
	for _, err := range []error{unread, unchanged, e.rules.Delete(t.Context(), id)} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("a deleted rule answers %v", err)
		}
	}
}
