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
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/origin"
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

func TestAnAlertThatStillFiresAfterAnActionDidNotRecover(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	foldertest.Open(t, e.d, "Checkout")
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	observation := e.observationSince("open", "2026-12-25T10:00:00Z")
	run := e.d.RunOfAgent(t, e.as.ID, pgtype.UUID{})
	e.d.Exec(t, `UPDATE runs SET input = jsonb_build_object('context', jsonb_build_array(jsonb_build_object('kind', 'alert', 'id', (SELECT id FROM alerts)))) WHERE id = $1`, run)
	for range 2 {
		if err := CheckAfterAction(t.Context(), e.d.Queries(), run); err != nil {
			t.Fatal(err)
		}
		e.d.Exec(t, `UPDATE alerts SET recovery_at = $1 WHERE recovery = 'pending'`, e.service.now().Add(recoveryDelay))
		e.after(5 * time.Minute)
		e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
		e.after(5 * time.Minute)
		e.checkRecoveries(noRule)
	}
	still := "recovery not_recovered DiskFull"
	if got := e.recovery(); got != "not_recovered 00:20:00" || e.recoveriesTold() != 2 || e.results(observation) != still+", "+still {
		t.Errorf("recovery = %q, told %d times, timeline %q", got, e.recoveriesTold(), e.results(observation))
	}
	for _, broken := range []string{`ALTER TABLE alerts ADD CONSTRAINT refuse CHECK (recovery <> 'pending')`, `DROP TABLE alerts CASCADE`} {
		e.d.Exec(t, broken)
		if err := CheckAfterAction(t.Context(), e.d.Queries(), run); err == nil {
			t.Errorf("%s: a check that could not be planned gave no error", broken)
		}
	}
}

func TestPlanningChecksHoldsOneAlertAtATime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("A", "2026-12-25T10:00:00Z"))
	e.post(firing("B", "2026-12-25T10:00:00Z"))
	run := e.d.RunOfAgent(t, e.as.ID, pgtype.UUID{})
	e.d.Exec(t, `UPDATE runs SET input = jsonb_build_object('context', (SELECT jsonb_agg(jsonb_build_object('kind', 'alert', 'id', id)) FROM alerts)) WHERE id = $1`, run)
	ids, err := e.d.Queries().ListAlertsToCheckOfRun(t.Context(), run)
	if err != nil || len(ids) != 2 {
		t.Fatalf("alerts = %v, %v", ids, err)
	}
	report, err := e.d.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = report.Rollback() }()
	touch := func(id pgtype.UUID) {
		t.Helper()
		if _, err := report.ExecContext(t.Context(), `UPDATE alerts SET count = count + 1 WHERE id = $1`, id.String()); err != nil {
			t.Fatal(err)
		}
	}
	touch(ids[1])
	planned := make(chan error, 1)
	go func() { planned <- CheckAfterAction(t.Context(), e.d.Queries(), run) }()
	for first := ""; first != RecoveryPending; {
		time.Sleep(10 * time.Millisecond)
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(recovery, '') FROM alerts WHERE id = $1`, ids[0].String()).Scan(&first); err != nil {
			t.Fatal(err)
		}
	}
	touch(ids[0])
	if err := report.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-planned; err != nil {
		t.Error(err)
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

func (e *env) observationSince(state, startedAt string) pgtype.UUID {
	e.t.Helper()
	_, observation := e.runInAnObservation()
	e.d.Exec(e.t, `UPDATE observations SET state = $2, summary = 'x', resolved_at = CASE $2 WHEN 'resolved' THEN now() END WHERE id = $1`, observation, state)
	e.d.Exec(e.t, `INSERT INTO observation_entries (workspace_id, observation_id, kind, happened_at, alert_id, key)
		SELECT workspace_id, $1, 'alert_opened', $2::timestamptz, id, observation_entry_key('alert_opened', id, $2::timestamptz) FROM alerts`, observation, startedAt)
	return observation
}

func (e *env) results(observation pgtype.UUID) string {
	e.t.Helper()
	var out string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `SELECT coalesce(string_agg(kind || ' ' || outcome || ' ' || text, ', ' ORDER BY created_at), '')
		FROM observation_entries WHERE observation_id = $1 AND outcome IS NOT NULL`, observation).Scan(&out)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestARecoveryIsOnTheTimelinesThatFollowTheAlert(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	foldertest.Open(t, e.d, "Checkout")
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	open := e.observationSince("open", "2026-12-24T10:00:00Z")
	resolvedSince := e.observationSince("resolved", "2026-12-25T10:00:00Z")
	earlier := e.observationSince("resolved", "2026-12-24T10:00:00Z")
	want := func(when, first, second, third string) {
		t.Helper()
		if a, b, c := e.results(open), e.results(resolvedSince), e.results(earlier); a != first || b != second || c != third {
			t.Errorf("%s: open = %q, resolved = %q, of an earlier episode = %q", when, a, b, c)
		}
	}
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	want("before the check", "", "", "")
	e.post(firing("DiskFull", "2026-12-25T12:00:00Z"))
	again := "recovery not_recovered DiskFull"
	want("after it fired again", again, again, "")
	e.post(resolved("DiskFull", "2026-12-25T12:00:00Z", "2026-12-25T13:00:00Z"))
	e.after(recoveryDelay)
	e.checkRecoveries(noRule)
	e.checkRecoveries(noRule)
	want("after the check", again+", recovery recovered DiskFull", again, "")
}

func TestAResultWhoseTimelineEntryFailsIsNotStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	foldertest.Open(t, e.d, "Checkout")
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	observation := e.observationSince("open", "2026-12-25T10:00:00Z")
	e.post(resolved("DiskFull", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z"))
	e.after(recoveryDelay)
	alert, err := db.ParseUUID(e.list(Query{})[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	on := VerdictOn{AlertID: alert, Verdict: Verdict{Action: ActNow, Reason: "The disk is full."}}
	for _, broken := range []string{`ALTER TABLE observation_entries ADD CONSTRAINT refuse CHECK (outcome IS NULL)`, `DROP TABLE observation_entries CASCADE`} {
		e.d.Exec(t, broken)
		if err := e.service.CheckRecoveries(t.Context(), noRule); err == nil || !strings.HasPrefix(e.recovery(), RecoveryPending) || e.recoveriesTold() != 0 {
			t.Errorf("%s: err = %v, recovery = %q, told %d times", broken, err, e.recovery(), e.recoveriesTold())
		}
		if err := GiveVerdict(t.Context(), e.d.Queries(), actor.Of(e.as, origin.Origin{}, ""), on, observation, observation); err == nil {
			t.Errorf("%s: a verdict without its entry was stored", broken)
		}
	}
}
