package alerts

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/origin"
)

func TestAVerdictNeedsAnActionAndAShortReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   Verdict
		want string
	}{
		{Verdict{Action: "ignore", Reason: "x"}, "verdict.action must be act_now, act_later or fix_alert"},
		{Verdict{Action: ActNow, Reason: "  "}, "verdict.reason must not be empty; enter 1 to 300 characters"},
		{Verdict{Action: ActNow, Reason: strings.Repeat("x", 301)}, "verdict.reason must be at most 300 characters; shorten it"},
	} {
		if _, err := tc.in.Check(); err == nil || err.Error() != tc.want {
			t.Errorf("Check(%.20v) = %v, want %q", tc.in, err, tc.want)
		}
	}
	if got, err := (Verdict{Action: FixAlert, Reason: " The threshold is below normal load. "}).Check(); err != nil || got.Reason != "The threshold is below normal load." {
		t.Errorf("Check = %+v, %v", got, err)
	}
}

func TestTheVerdictsOfAnAlertWithoutRunsAreEmptyAndAnUnknownAlertIsNotFound(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	e.post(firing("HighErrorRate", "2026-12-25T10:00:00Z"))
	id := e.list(Query{})[0].ID
	if rec := e.do(http.MethodGet, "/alerts/"+id+"/verdicts", ""); rec.Code != http.StatusOK || rec.Body.String() != `{"verdicts":[]}` {
		t.Errorf("verdicts = %d %s", rec.Code, rec.Body)
	}
	if rec := e.do(http.MethodGet, "/alerts/0190a5c0-0000-7000-8000-000000000001/verdicts", ""); rec.Code != http.StatusNotFound {
		t.Errorf("verdicts of an unknown alert = %d %s", rec.Code, rec.Body)
	}
}

func (e *env) runInAnObservation() (run, observation pgtype.UUID) {
	e.t.Helper()
	run = e.d.RunOfAgent(e.t, e.as.ID, pgtype.UUID{})
	observation = run
	e.d.Exec(e.t, `INSERT INTO observations (workspace_id, id, folder_id, title, created_by_kind, created_by_id, created_by_name) SELECT workspace_id, $1, id, 'Disk', 'service_account', $2, 'x' FROM folders WHERE title = 'Checkout'`, observation, e.as.ID)
	e.d.Exec(e.t, `UPDATE runs SET observation_id = $1 WHERE id = $1`, run)
	e.d.Exec(e.t, `INSERT INTO observation_blocks (workspace_id, observation_id, run_id, kind, position, body, created_by_kind, created_by_id, created_by_name) SELECT workspace_id, $1, $1, 'run', 0, '{}', 'service_account', $2, 'x' FROM runs WHERE id = $1`, run, e.as.ID)
	return run, observation
}

func TestAVerdictIsKeptAndToldWithoutItsReason(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	id, err := db.ParseUUID(e.list(Query{})[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	foldertest.Open(t, e.d, "Checkout")
	run, observation := e.runInAnObservation()
	by := actor.Of(e.as, origin.Origin{}, "")
	verdict := Verdict{Action: ActNow, Reason: "The disk fills within the hour."}
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, VerdictOn{AlertID: run, Verdict: verdict}, run, observation); err != nil {
		t.Errorf("a verdict on a deleted alert failed: %v", err)
	}
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, VerdictOn{AlertID: id, Verdict: verdict}, run, observation); err != nil {
		t.Fatal(err)
	}
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, VerdictOn{AlertID: id, Verdict: verdict}, run, observation); err == nil {
		t.Error("a second verdict of one run was stored")
	}
	if got := e.results(observation); got != "verdict act_now The disk fills within the hour." {
		t.Errorf("timeline = %q", got)
	}
	if told := strings.Join(e.events(), "\n"); !strings.Contains(told, `"verdict": "act_now"`) || strings.Contains(told, "within the hour") {
		t.Errorf("event data = %s", told)
	}
	rec := e.do(http.MethodGet, "/alerts/"+id.String()+"/verdicts", "")
	for _, want := range []string{`"verdict":"act_now"`, `"reason":"The disk fills within the hour."`, observation.String(), run.String()} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("verdicts = %d %s, want %s", rec.Code, rec.Body, want)
		}
	}
	card, err := e.service.Objects()[0].Card(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: id.String()}, 0)
	if err != nil || !strings.Contains(card.Text, "act_now. The disk fills within the hour.") {
		t.Errorf("card = %q, %v", card.Text, err)
	}

	e.d.Exec(t, `UPDATE folders SET admins_only = true WHERE title = 'Checkout'`)
	admin := auth.Principal{Kind: e.as.Kind, ID: e.as.ID, Name: "ada", Role: auth.RoleAdmin}
	if given, err := e.service.Verdicts(t.Context(), admin, id); err != nil || len(given) != 1 {
		t.Errorf("an Admin reads %+v, %v, want the verdict in the Admin-only folder", given, err)
	}
	if card, err := e.service.Objects()[0].Card(t.Context(), admin, objects.Ref{Kind: ObjectKind, ID: id.String()}, 0); err != nil || strings.Contains(card.Text, "within the hour") {
		t.Errorf("card = %q, %v, want no Admin-only verdict", card.Text, err)
	}
	e.d.Exec(t, `UPDATE folders SET admins_only = false WHERE title = 'Checkout'`)

	e.d.Exec(t, `UPDATE observation_blocks SET state = 'requested'`)
	if given, err := e.service.Verdicts(t.Context(), e.as, id); err != nil || len(given) != 0 {
		t.Errorf("the verdict of a block that isn't live is read as %+v, %v", given, err)
	}
	e.d.Exec(t, `DROP TABLE alert_verdicts CASCADE`)
	if rec := e.do(http.MethodGet, "/alerts/"+id.String()+"/verdicts", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("verdicts without their table = %d %s", rec.Code, rec.Body)
	}
	if _, err := e.service.Objects()[0].Card(t.Context(), e.as, objects.Ref{Kind: ObjectKind, ID: id.String()}, 0); err == nil {
		t.Error("a card without its verdicts was drawn as if there were none")
	}
	e.d.Exec(t, `DROP TABLE alerts CASCADE`)
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, VerdictOn{AlertID: id, Verdict: verdict}, run, observation); err == nil {
		t.Error("a verdict was given without the alerts")
	}
}

func TestAVerdictThatOnlyAdminsReadIsNotTold(t *testing.T) {
	t.Parallel()
	e := newAPI(t, slog.DiscardHandler)
	e.post(firing("DiskFull", "2026-12-25T10:00:00Z"))
	id, err := db.ParseUUID(e.list(Query{})[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	foldertest.Open(t, e.d, "Checkout")
	run, observation := e.runInAnObservation()
	on := VerdictOn{AlertID: id, Verdict: Verdict{Action: ActNow, Reason: "The disk fills within the hour."}}
	by := actor.Of(e.as, origin.Origin{}, "")
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, on, run, pgtype.UUID{}); err != nil {
		t.Errorf("a finding outside an observation failed: %v", err)
	}
	e.d.Exec(t, `UPDATE runs SET read_restricted = true`)
	if err := GiveVerdict(t.Context(), e.d.Queries(), by, on, run, observation); err != nil {
		t.Fatal(err)
	}
	if told := strings.Join(e.events(), " "); strings.Contains(told, "verdict") {
		t.Errorf("events = %s", told)
	}
	if given, err := e.service.Verdicts(t.Context(), e.as, id); err != nil || len(given) != 0 {
		t.Errorf("a Commenter reads %+v, %v", given, err)
	}
}
