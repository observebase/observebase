package audit_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/ee/audit"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type install struct {
	*testing.T
	d   *extensiontest.Database
	key keyPair
}

func newInstall(t *testing.T) install {
	t.Helper()
	return install{t, extensiontest.NewDatabaseWith(t, audit.Migrations()), newKeyPair(t)}
}

func (i install) record(retention time.Duration, keys *audit.Keys) *audit.Record {
	return audit.NewRecord(i.d.DB, extensiontest.AuditTrail(i.d, retention), keys, slog.New(slog.DiscardHandler))
}

func (i install) recordAll(r *audit.Record, events int64) audit.Report {
	i.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		if err := r.Extend(i.Context()); err != nil {
			i.Fatal(err)
		}
		report := i.verify(r)
		if report.Latest != nil && report.Latest.LastLink == events {
			return report
		}
		if time.Now().After(deadline) {
			i.Fatalf("%d events were not recorded in time: %+v", events, report)
		}
		<-time.After(50 * time.Millisecond)
	}
}

func (i install) verify(r *audit.Record) audit.Report {
	i.Helper()
	report, err := r.Verify(i.Context(), nil)
	if err != nil {
		i.Fatal(err)
	}
	return report
}

func (i install) tamper(sql string, args ...any) {
	i.Helper()
	tx, err := i.d.SQLDB(i).BeginTx(i.Context(), nil)
	if err != nil {
		i.Fatal(err)
	}
	if _, err := tx.ExecContext(i.Context(), `SET LOCAL session_replication_role = replica`); err != nil {
		i.Fatal(err)
	}
	result, err := tx.ExecContext(i.Context(), sql, args...)
	if err != nil {
		i.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		i.Fatalf("%s changed %d rows, %v", sql, n, err)
	}
	if err := tx.Commit(); err != nil {
		i.Fatal(err)
	}
}

func (i install) expect(r *audit.Record, kind audit.ProblemKind, checkpoint int64, event string) {
	i.Helper()
	p := i.verify(r).Problem
	if p == nil || p.Kind != kind || p.Checkpoint != checkpoint || event != "" && p.EventID.String() != event || !strings.Contains(p.String(), event) {
		i.Errorf("problem = %+v, want %s at checkpoint %d and event %q", p, kind, checkpoint, event)
	}
}

func TestVerificationNamesTheFirstEventThatWasEditedInsertedOrDeleted(t *testing.T) {
	i := newInstall(t)
	r := i.record(0, parse(t, i.key.private))
	if err := r.Extend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if report := i.verify(r); report.Latest != nil || report.Problem != nil {
		t.Fatalf("with no events = %+v", report)
	}
	now := time.Now()
	ids := []string{""}
	for n := range int64(5) {
		ids = append(ids, extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: now, TargetName: "Payments"})...)
		i.recordAll(r, n+1)
	}
	if report := i.verify(r); report.Problem != nil || report.Events != 5 || report.Checkpoints != 5 || report.Unrecorded != 0 {
		t.Fatalf("untouched = %+v", report)
	}

	i.tamper(`DELETE FROM audit_events WHERE id = $1`, ids[5])
	i.expect(r, audit.EventMissing, 5, ids[5])

	inserted := extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: now})[0]
	i.tamper(`UPDATE audit_events SET xid = (SELECT xid FROM audit_events WHERE id = $2) WHERE id = $1`, inserted, ids[3])
	i.expect(r, audit.EventInserted, 4, inserted)

	i.tamper(`UPDATE audit_events SET target_name = 'Refunds' WHERE id = $1`, ids[3])
	i.expect(r, audit.EventEdited, 3, ids[3])

	i.tamper(`UPDATE eeaudit_links SET digest = sha256('forged') WHERE n = 2`)
	i.expect(r, audit.RecordChanged, 2, ids[2])

	i.tamper(`UPDATE eeaudit_checkpoints SET dropped_before = now() + interval '1 day' WHERE number = 1`)
	i.expect(r, audit.RecordChanged, 1, "")
}

func samePeriods(a, b []audit.Period) bool {
	return slices.EqualFunc(a, b, func(a, b audit.Period) bool { return a.From.Equal(b.From) && a.To.Equal(b.To) })
}

func TestTheRecordShowsWhenItWasOff(t *testing.T) {
	i := newInstall(t)
	r := i.record(0, parse(t, i.key.private))
	start := time.Now().UTC().Truncate(time.Microsecond)
	at := func(after time.Duration, want ...audit.Period) {
		t.Helper()
		r.At(start.Add(after))
		if err := r.Extend(t.Context()); err != nil {
			t.Fatal(err)
		}
		if report := i.verify(r); report.Problem != nil || !samePeriods(report.Late, want) {
			t.Errorf("after %s = %v with problem %v, want %v", after, report.Late, report.Problem, want)
		}
	}
	r.At(start)
	extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: start})
	i.recordAll(r, 1)
	at(15 * time.Minute)
	at(5*time.Hour, audit.Period{From: start.Add(15 * time.Minute), To: start.Add(5 * time.Hour)})
	if got := i.verify(r).Checkpoints; got != 3 {
		t.Errorf("%d checkpoints, want one for each run without events", got)
	}

	extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: start.Add(time.Minute)})
	caughtUp := start.Add(5*time.Hour + time.Minute)
	r.At(caughtUp)
	if report := i.recordAll(r, 2); !samePeriods(report.Late, []audit.Period{{From: start.Add(time.Minute), To: caughtUp}}) {
		t.Errorf("after catching up = %v", report.Late)
	}
	r.At(caughtUp.Add(time.Hour))
	if report := i.verify(r); !samePeriods(report.Late, []audit.Period{{From: start.Add(time.Minute)}}) {
		t.Errorf("off again = %v", report.Late)
	}
	i.tamper(`UPDATE eeaudit_checkpoints SET late_since = NULL WHERE number = 3`)
	i.expect(r, audit.RecordChanged, 3, "")
}

func TestTheRecordContinuesAfterARestoreIntoANewCluster(t *testing.T) {
	i := newInstall(t)
	keys := parse(t, i.key.private)
	i.d.Exec(t, `DO $$ BEGIN PERFORM set_config('synchronous_commit', 'off', false); FOR i IN 1..20000 LOOP PERFORM pg_current_xact_id(); COMMIT; END LOOP; END $$`)
	extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: time.Now()}, extensiontest.AuditEvent{At: time.Now()})
	before := i.recordAll(i.record(0, keys), 2).Latest
	saved, err := audit.ParseSavedCheckpoint(before.Saved())
	if err != nil {
		t.Fatal(err)
	}

	url := i.d.RestoreInNewCluster(t)
	database := extensiontest.OpenMigrated(t, url, audit.Migrations())
	reader, trail, err := extension.OpenAuditTrail(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reader.Close)
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
	if _, err := conn.Exec(t.Context(), `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, status, actor_kind, actor_name, initiator, origin, server_id, server_version)
SELECT workspace_id, gen_random_uuid(), occurred_at, category, action, outcome, status, actor_kind, actor_name, initiator, origin, server_id, server_version FROM audit_events LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	var moved bool
	if err := conn.QueryRow(t.Context(), `SELECT max(xid::text::numeric) > pg_snapshot_xmax(pg_current_snapshot())::text::numeric FROM audit_events`).Scan(&moved); err != nil || !moved {
		t.Fatalf("the new cluster did not start below the old one's transactions: %v", err)
	}

	r := audit.NewRecord(database, trail, keys, slog.New(slog.DiscardHandler))
	if report := i.recordAll(r, 3); report.Problem != nil || report.Events != 3 || report.Unrecorded != 0 {
		t.Errorf("after the restore = %+v", report)
	}
	if report, err := r.Verify(t.Context(), &saved); err != nil || report.Problem != nil {
		t.Errorf("against the checkpoint saved before the restore = %+v, %v", report, err)
	}
}

func TestAnEventThatRetentionDroppedIsAnExpectedGapAndAnyOtherIsNot(t *testing.T) {
	i := newInstall(t)
	keys := parse(t, i.key.private)
	old := time.Now().UTC().Add(-5 * 24 * time.Hour)
	partition := old.Format("20060102")
	i.d.Exec(t, `SELECT audit_events_add_partition($1::date)`, old.Format(time.DateOnly))
	dropped := extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: old})[0]
	extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: time.Now()})
	forever := i.record(0, keys)
	i.recordAll(forever, 2)

	i.d.Exec(t, `DROP TABLE audit_events_`+partition)
	i.expect(forever, audit.EventMissing, 1, dropped)

	kept := i.record(48*time.Hour, keys)
	if err := kept.Extend(t.Context()); err != nil {
		t.Fatal(err)
	}
	report := i.verify(kept)
	if report.Problem != nil || report.Dropped != 1 || report.Events != 1 || report.Checkpoints != 2 || report.DroppedBefore.Before(old) {
		t.Errorf("with a retention of two days = %+v", report)
	}
	if err := kept.Extend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if again := i.verify(kept); again.Checkpoints != 2 {
		t.Errorf("an idle minute signed checkpoint %d", again.Checkpoints)
	}
	kept.At(time.Now().Add(24 * time.Hour))
	if err := kept.Extend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if next := i.verify(kept); next.Checkpoints != 3 || !next.DroppedBefore.After(report.DroppedBefore) {
		t.Errorf("a day later = %+v", next)
	}
}

func TestAKeyChangesWithoutBreakingTheRecordAndACutEndShowsAgainstASavedCheckpoint(t *testing.T) {
	i := newInstall(t)
	next := newKeyPair(t)
	extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: time.Now()})
	i.recordAll(i.record(0, parse(t, i.key.private)), 1)

	alone := i.record(0, parse(t, next.private))
	i.expect(alone, audit.KeyUnknown, 1, "")
	var logs bytes.Buffer
	logging := audit.NewRecord(i.d.DB, extensiontest.AuditTrail(i.d, 0), parse(t, next.private), slog.New(slog.NewTextHandler(&logs, nil)))
	if err := logging.Extend(t.Context()); err == nil || !strings.Contains(logs.String(), "not signed by a known key") {
		t.Errorf("extending after an unknown key = %v, logged %s", err, logs.String())
	}
	rotated := i.record(0, parse(t, next.private, i.key.public))
	last := extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: time.Now()})[0]
	report := i.recordAll(rotated, 2)
	if report.Problem != nil {
		t.Fatalf("after the key changed = %v", report.Problem)
	}
	saved, err := audit.ParseSavedCheckpoint(report.Latest.Saved())
	if err != nil {
		t.Fatal(err)
	}
	if held, err := rotated.Verify(t.Context(), &saved); err != nil || held.Problem != nil {
		t.Fatalf("against the saved checkpoint = %+v, %v", held, err)
	}

	i.tamper(`DELETE FROM audit_events WHERE id = $1`, last)
	i.tamper(`DELETE FROM eeaudit_links WHERE n = 2`)
	i.tamper(`DELETE FROM eeaudit_checkpoints WHERE number = 2`)
	if cut := i.verify(rotated); cut.Problem != nil {
		t.Errorf("a cut end alone = %v", cut.Problem)
	}
	if cut, err := rotated.Verify(t.Context(), &saved); err != nil || cut.Problem == nil || cut.Problem.Kind != audit.CheckpointMissing || cut.Problem.Checkpoint != 2 {
		t.Errorf("a cut end against the saved checkpoint = %+v, %v", cut, err)
	}

	i.tamper(`UPDATE eeaudit_links SET xid = '9000000000' WHERE n = 1`)
	if err := rotated.Extend(t.Context()); err == nil || !strings.Contains(err.Error(), "restored") {
		t.Errorf("behind the recorded transaction = %v", err)
	}
	for _, bad := range []string{"", "1", "0:" + strings.Repeat("ab", 32), "1:abcd", "x:" + strings.Repeat("ab", 32)} {
		if _, err := audit.ParseSavedCheckpoint(bad); err == nil {
			t.Errorf("%q was read as a checkpoint", bad)
		}
	}
}

func TestTheCommandAndTheRoutesReportTheSameChange(t *testing.T) {
	i := newInstall(t)
	id := extensiontest.InsertAuditEvents(t, i.d, extensiontest.AuditEvent{At: time.Now()})[0]
	r := i.record(0, parse(t, i.key.private))
	signed := time.Now().Add(-2 * time.Hour)
	r.At(signed)
	latest := i.recordAll(r, 1).Latest
	r.At(time.Now())

	path := filepath.Join(t.TempDir(), "public.pem")
	if err := os.WriteFile(path, i.key.public, 0o600); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"OBSERVEBASE_DATABASE_URL": i.d.URL(), audit.KeyFileSetting: path}
	run := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := audit.Command(t.Context(), args, func(name string) (string, bool) { v, ok := settings[name]; return v, ok }, &out, &out)
		return code, out.String()
	}
	send := func(record *audit.Record, path string, into any) int {
		t.Helper()
		handler := extensiontest.Serve(extensiontest.Superuser("", "Root"), audit.NewHandler(record, extensiontest.Workspaces(t, i.d, slog.New(slog.DiscardHandler))))
		answer := httptest.NewRecorder()
		handler.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1"+path, nil))
		if err := json.Unmarshal(answer.Body.Bytes(), into); err != nil {
			t.Fatalf("%s = %s", path, answer.Body)
		}
		return answer.Code
	}
	if code, out := run("verify", "--checkpoint", latest.Saved()); code != 0 || !strings.Contains(out, "intact") || !strings.Contains(out, latest.Saved()) || !strings.Contains(out, "recorded late: from "+signed.UTC().Format("2006-01-02T15:04")) {
		t.Errorf("intact = %d %s", code, out)
	}
	var list struct {
		Recording   bool
		Checkpoints []struct{ Hash string }
	}
	if status := send(r, "/audit/checkpoints", &list); status != http.StatusOK || !list.Recording || len(list.Checkpoints) != 1 || list.Checkpoints[0].Hash != latest.Hash.String() {
		t.Errorf("checkpoints = %d %+v", status, list)
	}

	var checked struct {
		Intact  bool
		Late    []struct{ From, To *string }
		Problem struct {
			Kind    string
			EventID string `json:"event_id"`
		}
	}
	if status := send(r, "/audit/verification", &checked); status != http.StatusOK || !checked.Intact || len(checked.Late) != 1 || checked.Late[0].From == nil || checked.Late[0].To != nil {
		t.Errorf("intact verification = %d %+v", status, checked)
	}

	i.tamper(`UPDATE audit_events SET outcome = 'denied' WHERE id = $1`, id)
	if code, out := run("verify"); code != 2 || !strings.Contains(out, "event "+id) {
		t.Errorf("edited = %d %s", code, out)
	}
	if status := send(r, "/audit/verification", &checked); status != http.StatusOK || checked.Intact || checked.Problem.Kind != "event_edited" || checked.Problem.EventID != id {
		t.Errorf("verification = %d %+v", status, checked)
	}
	var refused struct{ Code string }
	if status := send(r, "/audit/verification?checkpoint=1", &refused); status != http.StatusBadRequest {
		t.Errorf("a bad checkpoint = %d %+v", status, refused)
	}
	if status := send(i.record(0, nil), "/audit/verification", &refused); status != http.StatusConflict || refused.Code != "audit_record_off" {
		t.Errorf("with no key = %d %+v", status, refused)
	}

	for _, args := range [][]string{nil, {"repair"}, {"verify", "--checkpoint", "x"}, {"verify", "--other"}, {"verify", "more"}} {
		if code, _ := run(args...); code != 1 {
			t.Errorf("%v = %d", args, code)
		}
	}
	settings["OBSERVEBASE_DATABASE_URL"] = "postgres://someone:hidden-password@127.0.0.1:1/none"
	if code, out := run("verify"); code != 1 || strings.Contains(out, "hidden") {
		t.Errorf("no database = %d %s", code, out)
	}
	delete(settings, audit.KeyFileSetting)
	if code, out := run("verify"); code != 1 || !strings.Contains(out, audit.KeyFileSetting) {
		t.Errorf("no key = %d %s", code, out)
	}
}

func TestTheTablesOfTheRecordHoldNoWorkspaceData(t *testing.T) {
	i := newInstall(t)
	if problems := extensiontest.IsolationProblems(t, i.d, extensiontest.Tables{Shared: map[string]string{
		"eeaudit_links":       "One record covers the server's whole audit trail; a link holds an event's id, time and digest, never its content.",
		"eeaudit_checkpoints": "A checkpoint signs the one record of the server.",
	}}); len(problems) > 0 {
		t.Error(problems)
	}
}
