package timeline_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/timeline"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type env struct {
	t      *testing.T
	d      *dbtest.Database
	sender auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	row, err := d.Queries().CreateServiceAccount(t.Context(), dbsqlc.CreateServiceAccountParams{Name: "alertmanager", Role: string(auth.RoleCommenter)})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, d: d, sender: auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: "alertmanager", Role: auth.RoleCommenter}}
}

func (e *env) id(query string, args ...any) pgtype.UUID {
	e.t.Helper()
	var raw string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), query, args...).Scan(&raw); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) observation() pgtype.UUID {
	return e.id(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', general_folder_id(), 'Checkout', 'service_account', $1, 'alertmanager') RETURNING id`, e.sender.ID)
}

func (e *env) run(alert pgtype.UUID) pgtype.UUID {
	return e.id(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', jsonb_build_object('prompt', 'why', 'context', jsonb_build_array(jsonb_build_object('kind', 'alert', 'id', $1::uuid))), 'service_account', $2, 'alertmanager', 'user')
		RETURNING id`, alert, e.sender.ID)
}

func (e *env) report(status, startsAt, endsAt string) pgtype.UUID {
	e.t.Helper()
	in := alerts.Incoming{Status: status, Labels: map[string]string{"alertname": "HighErrorRate", "severity": "critical", "service": "checkout"}, StartsAt: startsAt, EndsAt: endsAt}
	if _, err := alerts.New(e.d.DB, nil).Receive(e.t.Context(), e.sender, []alerts.Incoming{in}); err != nil {
		e.t.Fatal(err)
	}
	return e.id(`SELECT id FROM alerts`)
}

func (e *env) open(observation, run pgtype.UUID) {
	e.t.Helper()
	if err := timeline.RunOpened(e.t.Context(), e.d.Queries(), observation, run); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) entries(observation pgtype.UUID) string {
	e.t.Helper()
	rows, err := e.d.SQLDB(e.t).QueryContext(e.t.Context(), `SELECT kind || ' ' || to_char(happened_at AT TIME ZONE 'UTC', 'HH24:MI') FROM observation_entries WHERE observation_id = $1 ORDER BY happened_at, created_at`, observation)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, line)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return strings.Join(out, ", ")
}

func clock(at string) string {
	return time.Now().UTC().Add(-24*time.Hour).Format(time.DateOnly) + "T" + at + ":00Z"
}

func alertChanges(entries string) string {
	return regexp.MustCompile(`, recovery [0-9:]+`).ReplaceAllString(entries, "")
}

func TestAnAlertThatARunIsAboutIsFollowedInItsObservation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alert := e.report("firing", clock("10:00"), "")
	observation, other := e.observation(), e.observation()
	run := e.run(alert)
	e.open(observation, run)
	e.open(observation, run)
	e.report("firing", clock("10:00"), "")
	if got := e.entries(observation); got != "alert_opened 10:00" {
		t.Fatalf("after the run = %q", got)
	}
	e.report("resolved", clock("10:00"), clock("10:20"))
	e.report("firing", clock("11:00"), "")
	if got := alertChanges(e.entries(observation)); got != "alert_opened 10:00, alert_resolved 10:20, alert_opened 11:00" {
		t.Errorf("after it fired again = %q", got)
	}
	e.d.Exec(t, `UPDATE observations SET state = 'resolved', summary = 'done', resolved_at = now() WHERE id = $1`, observation)
	e.report("resolved", clock("11:00"), clock("11:20"))
	e.report("firing", clock("12:00"), "")
	if got := alertChanges(e.entries(observation)); got != "alert_opened 10:00, alert_resolved 10:20, alert_opened 11:00, alert_resolved 11:20" {
		t.Errorf("after the observation was resolved = %q", got)
	}
	if got := e.entries(other); got != "" {
		t.Errorf("an observation without the alert = %q", got)
	}
}

func TestARunAboutAnEndedAlertAddsBothItsStartAndItsEnd(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.report("firing", clock("10:00"), "")
	alert := e.report("resolved", clock("10:00"), clock("10:20"))
	observation := e.observation()
	run := e.run(alert)
	conversation := e.id(`INSERT INTO conversations (workspace_id, id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'home', 'private', 'service_account', $2) RETURNING id`, run, e.sender.ID)
	message := e.id(`INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, refs)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'service_account', $2, 'alertmanager', 'why', jsonb_build_object('objects', jsonb_build_array(jsonb_build_object('kind', 'alert', 'id', $3::uuid)))) RETURNING id`, conversation, e.sender.ID, alert)
	e.d.Exec(t, `UPDATE runs SET conversation_id = $2, message_id = $3, input = '{}' WHERE id = $1`, run, conversation, message)
	e.open(observation, run)
	if got := e.entries(observation); got != "alert_opened 10:00, alert_resolved 10:20" {
		t.Errorf("entries = %q", got)
	}
}

func TestAResultAboutAnAlertGoesOnceToEachObservationThatHoldsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alert := e.report("firing", clock("10:00"), "")
	first, second, other := e.observation(), e.observation(), e.observation()
	e.open(first, e.run(alert))
	e.open(second, e.run(alert))
	at, err := time.Parse(time.RFC3339, clock("10:30"))
	if err != nil {
		t.Fatal(err)
	}
	entry := timeline.Entry{Kind: timeline.KindRecovery, At: at, Outcome: "recovered", Text: "Back\n  to " + strings.Repeat("é", 600), Key: "recovery:1", Actor: actor.Of(e.sender, origin.Origin{}, "")}
	for range 2 {
		if err := timeline.AddToAlert(t.Context(), e.d.Queries(), alert, at, entry); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[pgtype.UUID]string{first: "alert_opened 10:00, recovery 10:30", second: "alert_opened 10:00, recovery 10:30", other: ""} {
		if got := e.entries(name); got != want {
			t.Errorf("entries = %q, want %q", got, want)
		}
	}
	ruled := entry
	ruled.At, ruled.Key, ruled.Actor.Kind = at.Add(time.Minute), "recovery:2", actor.KindAlertRule
	if err := timeline.AddToAlert(t.Context(), e.d.Queries(), alert, at, ruled); err != nil {
		t.Errorf("an entry by an alert rule: %v", err)
	}
	var text string
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT text FROM observation_entries WHERE kind = 'recovery' LIMIT 1`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if want := "Back to " + strings.Repeat("é", timeline.MaxTextRunes-9) + "…"; text != want {
		t.Errorf("text = %q", text)
	}
}

func TestAnEntryThatCannotBeStoredIsAnError(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alert := e.report("firing", clock("10:00"), "")
	observation := e.observation()
	e.open(observation, e.run(alert))
	who := actor.Of(e.sender, origin.Origin{}, "")
	q, ctx := e.d.Queries(), t.Context()
	for name, entry := range map[string]timeline.Entry{
		"no actor":           {ObservationID: observation, Kind: timeline.KindResolved, At: time.Now(), Key: "a"},
		"no outcome":         {Kind: timeline.KindRecovery, At: time.Now(), Key: "b", Actor: who},
		"a kind read live":   {ObservationID: observation, Kind: timeline.KindFinding, At: time.Now(), Key: "c", Actor: who},
		"a verdict no alert": {ObservationID: observation, Kind: timeline.KindVerdict, Outcome: "act_now", At: time.Now(), Key: "d", Actor: who},
	} {
		add := timeline.Add
		if entry.Kind == timeline.KindRecovery {
			if timeline.AddToAlert(ctx, q, alert, time.Now(), entry) == nil {
				t.Errorf("%s was stored on an alert", name)
			}
			continue
		}
		if add(ctx, q, entry) == nil {
			t.Errorf("%s was stored", name)
		}
	}
	e.d.Exec(t, `DROP TABLE observation_entries`)
	for name, err := range map[string]error{
		"hold":    timeline.HoldReports(ctx, q, alert, []string{"x"}),
		"changed": timeline.AlertChanged(ctx, q, alert),
		"opened":  timeline.RunOpened(ctx, q, observation, alert),
		"add":     timeline.AddToAlert(ctx, q, alert, time.Now(), timeline.Entry{}),
	} {
		if err == nil {
			t.Errorf("%s: no error without a table", name)
		}
	}
}
