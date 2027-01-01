package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type env struct {
	t       *testing.T
	d       *dbtest.Database
	service *Service
	as      auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	e := &env{t: t, d: d, service: New(d.DB, folders.NewAccess(d.DB))}
	e.service.now = func() time.Time { return at("2026-12-26T00:00:00Z") }
	e.as = e.sender("alertmanager", auth.RoleCommenter)
	return e
}

func (e *env) sender(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	row, err := e.d.Queries().CreateServiceAccount(e.t.Context(), dbsqlc.CreateServiceAccountParams{Name: name, Role: string(role)})
	if err != nil {
		e.t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: name, Role: role}
}

func (e *env) post(alerts ...string) Received {
	e.t.Helper()
	var in []Incoming
	if err := json.Unmarshal([]byte("["+strings.Join(alerts, ",")+"]"), &in); err != nil {
		e.t.Fatal(err)
	}
	got, err := e.service.Receive(e.t.Context(), e.as, in)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func (e *env) list(q Query) []Alert {
	e.t.Helper()
	q.Limit = 50
	page, err := e.service.List(e.t.Context(), q)
	if err != nil {
		e.t.Fatal(err)
	}
	return page.Alerts
}

func at(raw string) time.Time {
	t, _ := time.Parse(time.RFC3339, raw)
	return t
}

func (e *env) events() []string {
	e.t.Helper()
	rows, err := e.d.SQLDB(e.t).QueryContext(e.t.Context(), `SELECT type || ' ' || data::text FROM activity WHERE target_kind = 'alert' ORDER BY seq`)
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
	return out
}

func firing(name, startsAt string) string {
	return fmt.Sprintf(`{"status":"firing","labels":{"alertname":%q,"severity":"Critical","service":"checkout"},"annotations":{"summary":"Checkout is failing"},"startsAt":%q,"endsAt":"0001-01-01T00:00:00Z","generatorURL":"https://prom.example.com/graph?g0.expr=up","fingerprint":"ignored"}`, name, startsAt)
}

func resolved(name, startsAt, endsAt string) string {
	return fmt.Sprintf(`{"status":"resolved","labels":{"alertname":%q,"severity":"Critical","service":"checkout"},"startsAt":%q,"endsAt":%q}`, name, startsAt, endsAt)
}

func TestARepeatedAlertStaysOneAlertAndOpensOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z")); got != (Received{Opened: 1}) {
		t.Fatalf("first post = %+v", got)
	}
	for range 3 {
		if got := e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z")); got != (Received{Unchanged: 1}) {
			t.Fatalf("repeat = %+v", got)
		}
	}
	got := e.list(Query{})
	if len(got) != 1 {
		t.Fatalf("%d alerts, want 1", len(got))
	}
	a := got[0]
	if a.Title != "HighErrorRate" || a.Summary != "Checkout is failing" || a.State != StateFiring || a.Count != 1 || !a.StartedAt.Equal(at("2026-12-25T10:00:00Z")) || a.EndedAt != nil {
		t.Errorf("alert = %+v", a)
	}
	if a.Severity != "critical" || a.Service != "checkout" || a.URL == "" || a.Source != (Source{Kind: "service_account", ID: e.as.ID, Name: "alertmanager"}) {
		t.Errorf("alert = %+v", a)
	}
	if events := e.events(); len(events) != 1 || events[0] != `alert.opened {"title": "HighErrorRate", "service": "checkout", "severity": "critical"}` {
		t.Errorf("events = %v", events)
	}
}

func TestAnAlertResolvesAndOpensAgainWhenItFiresAnew(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	if got := e.post(resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T10:20:00Z")); got != (Received{Resolved: 1}) {
		t.Fatalf("resolve = %+v", got)
	}
	if a := e.list(Query{State: StateResolved}); len(a) != 1 || a[0].EndedAt == nil || !a[0].EndedAt.Equal(at("2026-12-25T10:20:00Z")) {
		t.Fatalf("resolved = %+v", a)
	}
	if got := e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z")); got != (Received{Unchanged: 1}) {
		t.Fatalf("a late message of the ended episode = %+v", got)
	}
	if got := e.post(resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T10:20:00Z")); got != (Received{Unchanged: 1}) {
		t.Fatalf("a repeated resolve = %+v", got)
	}
	if got := e.post(firing("HighErrorRate", "2026-12-25T11:00:00Z")); got != (Received{Opened: 1}) {
		t.Fatalf("fires anew = %+v", got)
	}
	a := e.list(Query{State: StateFiring})
	if len(a) != 1 || a[0].Count != 2 || !a[0].StartedAt.Equal(at("2026-12-25T11:00:00Z")) || a[0].EndedAt != nil {
		t.Fatalf("reopened = %+v", a)
	}
	var types []string
	for _, line := range e.events() {
		types = append(types, strings.Fields(line)[0])
	}
	if got := strings.Join(types, " "); got != "alert.opened alert.resolved alert.opened alert.recovery_checked" {
		t.Errorf("events = %s", got)
	}
}

func TestALateMessageOfAnEarlierEpisodeChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	e.post(resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T10:20:00Z"))
	e.post(firing("HighErrorRate", "2026-12-25T11:00:00Z"))
	e.d.Exec(t, `UPDATE alerts SET received_at = now() - interval '91 days'`)
	old := strings.Replace(firing("HighErrorRate", "2026-12-25T10:00:00Z"), "Checkout is failing", "Old text", 1)
	for _, message := range []string{old, resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T10:20:00Z"), resolved("HighErrorRate", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z")} {
		if got := e.post(message); got != (Received{Unchanged: 1}) {
			t.Errorf("a late message = %+v", got)
		}
	}
	if a := e.list(Query{})[0]; a.State != StateFiring || a.Count != 2 || a.Summary != "Checkout is failing" || time.Since(a.ReceivedAt) > time.Hour {
		t.Errorf("alert = %+v", a)
	}
	if got := e.post(resolved("HighErrorRate", "2026-12-25T10:59:00Z", "2026-12-25T11:30:00Z")); got != (Received{Resolved: 1}) {
		t.Errorf("a resolve that ends the current episode = %+v", got)
	}
}

func TestAStartInTheFutureIsReadAsNow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2099-01-01T00:00:00Z"))
	if a := e.list(Query{})[0]; !a.StartedAt.Equal(at("2026-12-26T00:00:00Z")) {
		t.Errorf("started at %s", a.StartedAt)
	}
	e.post(resolved("HighErrorRate", "2099-01-01T00:00:00Z", ""))
	if got := e.post(firing("HighErrorRate", "2026-12-26T00:03:00Z")); got != (Received{Opened: 1}) {
		t.Errorf("fires anew = %+v", got)
	}
}

func TestTwoSendersOfTheSameLabelsKeepTwoAlerts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	e.as = e.sender("staging", auth.RoleCommenter)
	if got := e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z")); got != (Received{Opened: 1}) {
		t.Errorf("second sender = %+v", got)
	}
}

func TestWhatCannotBeReadAsAnAlertIsCountedAndTheRestIsKept(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got := e.post(`{"status":"firing","labels":{}}`, `{"status":"odd","labels":{"alertname":"x"}}`, resolved("NeverFired", "", ""), `{"labels":{"alertname":"Plain"},"annotations":null,"generatorURL":"javascript:alert(1)"}`)
	if got != (Received{Opened: 1, Ignored: 3}) {
		t.Fatalf("received = %+v", got)
	}
	if a := e.list(Query{})[0]; a.Title != "Plain" || a.URL != "" || a.Severity != "" || a.Service != "" {
		t.Errorf("alert = %+v", a)
	}
	many := make([]string, maxPerRequest+5)
	for i := range many {
		many[i] = fmt.Sprintf(`{"status":"resolved","labels":{"alertname":"a%d"}}`, i)
	}
	if got := e.post(many...); got.Ignored != maxPerRequest+5 {
		t.Errorf("received = %+v", got)
	}
}

func TestHostileTextIsStoredPlainAndShort(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	labels := map[string]string{"alertname\u200b": "Impostor", "alertname": "High\x00\u202e\nError " + strings.Repeat("é", 400), "severity": strings.Repeat("s", 90)}
	for i := range 100 {
		labels[fmt.Sprintf("a%03d", i)] = strings.Repeat("v", 900)
	}
	raw, err := json.Marshal(map[string]any{"labels": labels, "annotations": map[string]string{"summary": strings.Repeat("s", 5000)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.post(string(raw)); got.Opened != 1 {
		t.Fatalf("received = %+v", got)
	}
	a := e.list(Query{})[0]
	if !strings.HasPrefix(a.Title, "High Error é") || len([]rune(a.Title)) != maxTitleRunes || len([]rune(a.Severity)) != maxSeverityRunes {
		t.Errorf("title %q, severity %q", a.Title, a.Severity)
	}
	if len(a.Labels) != maxPairs || len([]rune(a.Labels["a000"])) != maxLabelRunes || len([]rune(a.Summary)) != maxTextRunes {
		t.Errorf("%d labels, %d runes, summary %d", len(a.Labels), len([]rune(a.Labels["a000"])), len([]rune(a.Summary)))
	}
}

func TestAlertsNotHeardOfFor90DaysArePruned(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("Old", "2026-12-25T10:00:00Z"), firing("Older", "2026-12-25T10:00:00Z"), firing("Fresh", "2026-12-25T10:00:00Z"))
	e.d.Exec(t, `UPDATE alerts SET received_at = now() - interval '91 days' WHERE title <> 'Fresh'`)
	if err := prune(t.Context(), e.d.Queries(), time.Now().Add(-retention), 1); err != nil {
		t.Fatal(err)
	}
	if got := e.list(Query{}); len(got) != 1 || got[0].Title != "Fresh" {
		t.Errorf("kept = %+v", got)
	}
	if err := PruneJob(e.d.DB)(t.Context()); err != nil {
		t.Error(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := PruneJob(e.d.DB)(gone); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped prune = %v", err)
	}
}

func TestAlertsPageNewestFirstAndFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 5 {
		e.post(firing(fmt.Sprintf("A%d", i), fmt.Sprintf("2026-12-25T1%d:00:00Z", i%3)))
	}
	e.post(`{"labels":{"alertname":"Other","job":"cart","severity":"warning"},"startsAt":"2026-12-25T09:00:00Z"}`)
	var seen []string
	for q := (Query{Limit: 2}); ; {
		page, err := e.service.List(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range page.Alerts {
			seen = append(seen, a.Title)
		}
		if page.Next == nil {
			break
		}
		q.After = page.Next
	}
	if len(seen) != 6 || seen[0] != "A2" || seen[5] != "Other" {
		t.Errorf("pages = %v", seen)
	}
	if got := e.list(Query{Severity: "warning", Service: "cart"}); len(got) != 1 || got[0].Title != "Other" {
		t.Errorf("filtered = %+v", got)
	}
}

func TestOneAlertIsReadByItsID(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	want := e.list(Query{})[0]
	id, err := db.ParseUUID(want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.service.Get(t.Context(), id); err != nil || got.Title != "HighErrorRate" || got.Fingerprint != want.Fingerprint {
		t.Errorf("alert = %+v, %v", got, err)
	}
	e.d.Exec(t, `DELETE FROM alerts`)
	if _, err := e.service.Get(t.Context(), id); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted alert = %v", err)
	}
}

func TestAnAlertWhoseTimelineEntryFailsIsNotStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `DROP FUNCTION observation_entry_key`)
	if _, err := e.service.Receive(t.Context(), e.as, []Incoming{{Labels: map[string]string{"alertname": "x"}}}); err == nil {
		t.Error("no error")
	}
	if got := e.list(Query{}); len(got) != 0 || len(e.events()) != 0 {
		t.Errorf("alerts = %+v, events = %q", got, e.events())
	}
}

func TestReceivingNeedsAnAlertAndADatabase(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.service.Receive(t.Context(), e.as, nil); !errors.Is(err, ErrNoAlerts) {
		t.Errorf("no alerts = %v", err)
	}
	e.d.Exec(t, `DROP TABLE alerts CASCADE`)
	if _, err := e.service.Receive(t.Context(), e.as, []Incoming{{Labels: map[string]string{"alertname": "x"}}}); err == nil {
		t.Error("an alert was received without a table")
	}
	if _, err := e.service.List(t.Context(), Query{Limit: 1}); err == nil {
		t.Error("alerts were listed without a table")
	}
	if _, err := e.service.Count(t.Context(), Query{}); err == nil {
		t.Error("alerts were counted without a table")
	}
}

func TestOnlyAnAlertThatOpensNotifiesTheOwnerOfItsService(t *testing.T) {
	e := newEnv(t)
	e.d.Exec(t, `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', 'grace', 'grace@example.com', 'Grace') RETURNING id),
		m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'viewer' FROM u)
		INSERT INTO services (workspace_id, name, owner_user_id) SELECT $1, 'checkout', id FROM u`, workspace.DefaultID)
	e.d.Exec(t, `INSERT INTO mail_servers (workspace_id, host, port, security, from_address, updated_by_name) VALUES ($1, 'smtp.example.com', 587, 'starttls', 'a@example.com', 'Ada')`, workspace.DefaultID)
	firing := `{"status":"firing","labels":{"alertname":"Slow","service":"checkout"},"startsAt":"2026-12-25T10:00:00Z"}`
	resolved := `{"status":"resolved","labels":{"alertname":"Slow","service":"checkout"},"startsAt":"2026-12-25T10:00:00Z","endsAt":"2026-12-25T11:00:00Z"}`
	for i, tc := range []struct {
		alert string
		want  int
	}{{firing, 1}, {firing, 1}, {resolved, 1}, {strings.Replace(firing, "T10", "T12", 1), 2}} {
		e.post(tc.alert)
		if count, err := e.d.Queries().CountNotifications(t.Context()); err != nil || int(count) != tc.want {
			t.Errorf("after step %d: %d notifications (%v), want %d", i, count, err, tc.want)
		}
		e.d.Exec(t, `UPDATE notifications SET attempts = 1`)
	}
}
