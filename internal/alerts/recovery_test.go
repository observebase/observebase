package alerts

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/objects"
)

func (e *env) after(d time.Duration) {
	now := e.service.now().Add(d)
	e.service.now = func() time.Time { return now }
}

func (e *env) checkRecoveries(recheck Recheck) {
	e.t.Helper()
	if err := e.service.CheckRecoveries(e.t.Context(), recheck); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) recovery() string {
	e.t.Helper()
	r := e.list(Query{})[0].Recovery
	if r == nil {
		return ""
	}
	return r.Result + " " + r.At.Format(time.TimeOnly)
}

func (e *env) recoveriesTold() int {
	e.t.Helper()
	return len(slices.DeleteFunc(e.events(), func(line string) bool { return !strings.HasPrefix(line, "alert.recovery_checked ") }))
}

func noRule(context.Context, pgtype.UUID, string) (string, error) {
	return "", errors.New("asked a rule about an alert from outside")
}

func TestAnAlertFromOutsideRecoveredWhenItsSenderStaysSilent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	if got := e.recovery(); got != "" {
		t.Errorf("a firing alert has the recovery %q", got)
	}
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	e.after(9 * time.Minute)
	e.checkRecoveries(noRule)
	if got := e.recovery(); got != "pending 00:10:00" || e.recoveriesTold() != 0 {
		t.Errorf("recovery after 9 minutes = %q, told %d times", got, e.recoveriesTold())
	}
	e.after(2 * time.Minute)
	e.checkRecoveries(noRule)
	e.checkRecoveries(noRule)
	if got := e.recovery(); got != "recovered 00:11:00" || e.recoveriesTold() != 1 {
		t.Errorf("recovery after 11 minutes = %q, told %d times", got, e.recoveriesTold())
	}
	card, err := e.service.Objects()[0].Card(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: e.list(Query{})[0].ID}, 0)
	if err != nil || !strings.Contains(card.Text, "Recovery check: recovered at 2026-12-26T00:11:00Z") {
		t.Errorf("card = %q, %v", card.Text, err)
	}
	e.post(firing("DiskFull", "2026-12-26T00:10:00Z"))
	if got := e.recovery(); got != "" || e.recoveriesTold() != 1 {
		t.Errorf("recovery of a new episode = %q, told %d times", got, e.recoveriesTold())
	}
}

func TestAnAlertThatFiresAgainBeforeTheCheckDidNotRecover(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	e.after(5 * time.Minute)
	e.post(firing("DiskFull", "2026-12-25T12:00:00Z"))
	e.after(time.Hour)
	e.checkRecoveries(noRule)
	if got := e.recovery(); got != "not_recovered 00:05:00" || e.recoveriesTold() != 1 {
		t.Errorf("recovery = %q, told %d times", got, e.recoveriesTold())
	}
}

func TestAnAlertThatFiresAfterAnOverdueCheckHasNoResult(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	e.after(3 * time.Hour)
	e.post(firing("DiskFull", "2026-12-26T02:00:00Z"))
	e.checkRecoveries(noRule)
	if got := e.recovery(); got != "" || e.recoveriesTold() != 0 {
		t.Errorf("recovery = %q, told %d times", got, e.recoveriesTold())
	}
}

func TestTheRecoveryOfARulesAlertIsReadFromItsRule(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rule := actor.Columns{Name: "Errors"}
	if err := rule.ID.Scan("0190a5c0-0000-7000-8000-000000000001"); err != nil {
		t.Fatal(err)
	}
	series := map[string]string{"service": "checkout"}
	report := func(in Incoming) {
		in.Labels = map[string]string{"alertname": "Errors"}
		if err := e.service.ReceiveFromRule(t.Context(), e.d.Queries(), rule, []RuleReport{{Series: series, Incoming: in}}, e.service.now()); err != nil {
			t.Fatal(err)
		}
	}
	report(Incoming{Status: StateFiring, StartsAt: "2026-12-25T10:00:00Z"})
	report(Incoming{Status: StateResolved, StartsAt: "2026-12-25T10:00:00Z", EndsAt: "2026-12-25T11:00:00Z"})
	e.after(recoveryDelay)

	if err := e.service.CheckRecoveries(t.Context(), noRule); err == nil || !strings.HasPrefix(e.recovery(), RecoveryPending) {
		t.Errorf("a failed check gave %v and left %q, want an error and another try", err, e.recovery())
	}
	e.checkRecoveries(func(_ context.Context, id pgtype.UUID, fingerprint string) (string, error) {
		if id != rule.ID || fingerprint != FingerprintOf(series) {
			t.Errorf("asked about rule %s and series %s", id, fingerprint)
		}
		return NotRecovered, nil
	})
	if got := e.recovery(); got != "not_recovered 00:10:00" || e.recoveriesTold() != 1 {
		t.Errorf("recovery = %q, told %d times", got, e.recoveriesTold())
	}
	e.d.Exec(t, `DROP TABLE alerts CASCADE`)
	if err := e.service.CheckRecoveries(t.Context(), noRule); err == nil {
		t.Error("a database that fails looks like nothing to check")
	}
}

func TestARecoveryIsReportedAndAFailedStoreIsNot(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	if body := e.do(http.MethodGet, "/alerts", "").Body.String(); !strings.Contains(body, `"recovery":{"result":"pending","at":"2026-12-26T00:10:00Z"}`) {
		t.Errorf("alerts = %s", body)
	}
	e.after(recoveryDelay)
	e.d.Exec(t, `ALTER TABLE alerts ADD CONSTRAINT refuse CHECK (recovery IS DISTINCT FROM 'recovered')`)
	if err := e.service.CheckRecoveries(t.Context(), noRule); err == nil || e.recoveriesTold() != 0 {
		t.Errorf("a result that was not stored gave %v and was told %d times", err, e.recoveriesTold())
	}
}

func TestACheckGivesWayToAnAlertThatFiredWhileItRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	e.d.Exec(t, `UPDATE alerts SET source_kind = 'alert_rule'`)
	e.after(recoveryDelay)
	e.checkRecoveries(func(context.Context, pgtype.UUID, string) (string, error) {
		e.post(firing("DiskFull", "2026-12-25T12:00:00Z"))
		return Recovered, nil
	})
	if got := e.recovery(); got != "" || e.recoveriesTold() != 0 {
		t.Errorf("recovery = %q, told %d times", got, e.recoveriesTold())
	}
}
