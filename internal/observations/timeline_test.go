package observations_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/timeline"
)

func (w *world) timeline(t *testing.T, as, observation, query string) observations.TimelineJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+observation+"/timeline"+query, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[observations.TimelineJSON](t, rec)
}

func lines(page observations.TimelineJSON) string {
	out := make([]string, len(page.Entries))
	for i, e := range page.Entries {
		out[i] = e.Kind + " " + e.Text
	}
	return strings.Join(out, " | ")
}

func (w *world) alertRun(t *testing.T, by auth.Principal, observation, startedAt string) {
	t.Helper()
	alert := w.uuid(t, `INSERT INTO alerts (workspace_id, source_kind, source_id, source_name, fingerprint, title, summary, severity, service, labels, annotations, url, started_at)
		VALUES ('00000000-0000-0000-0000-000000000001', 'user', $1, 'ed', 'f', 'HighErrorRate', '', 'critical', 'checkout', '{}', '{}', '', $2) RETURNING id`, by.ID, startedAt)
	run := w.run(t, by, nil, "why")
	w.db.Exec(t, `UPDATE runs SET input = input || jsonb_build_object('context', jsonb_build_array(jsonb_build_object('kind', 'alert', 'id', $2::uuid))) WHERE id = $1`, run, alert)
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: by, ObservationID: id(t, observation), Strict: true}); err != nil {
		t.Fatal(err)
	}
}

func TestTheTimelineOrdersWhatHappenedAroundAnObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	started := time.Now().UTC().Add(-30 * time.Minute).Truncate(time.Second)
	o := w.create(t, ed, w.general, "Checkout").ID
	w.alertRun(t, ed, o, started.Format(time.RFC3339))
	for _, note := range []struct {
		ago  time.Duration
		text string
		tags string
	}{{10 * time.Minute, "checkout v2", "{deploy}"}, {2 * time.Hour, "too early", "{deploy}"}, {5 * time.Minute, "not a deploy", "{note}"}} {
		w.db.Exec(t, `INSERT INTO annotations (workspace_id, time_from, text, tags, created_by_kind, created_by) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3::text[], 'user', $4)`,
			started.Add(-note.ago), note.text, note.tags, ed.ID)
	}
	path := "/api/v1/observations/" + o
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+"/resolve", `{"summary":"Rolled back"}`), http.StatusOK)
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+"/reopen", ""), http.StatusOK)

	page := w.timeline(t, "vi", o, "")
	if got := lines(page); got != "reopened  | resolved Rolled back | alert_opened HighErrorRate | deploy checkout v2" {
		t.Fatalf("timeline = %q", got)
	}
	alert, resolved := page.Entries[2], page.Entries[1]
	if alert.Actor != nil || alert.AlertID == nil || *alert.Severity != "critical" || *alert.Service != "checkout" || alert.Outcome != nil {
		t.Errorf("alert = %+v", alert)
	}
	if resolved.Actor == nil || resolved.Actor.Name != "ed" || resolved.AlertID != nil {
		t.Errorf("resolved = %+v", resolved)
	}
	if page.Entries[3].Actor == nil || page.Entries[3].Actor.Name != "ed" {
		t.Errorf("deploy = %+v", page.Entries[3])
	}

	first := w.timeline(t, "vi", o, "?limit=3")
	if first.NextCursor == nil || len(first.Entries) != 3 {
		t.Fatalf("first page = %+v", first)
	}
	if second := w.timeline(t, "vi", o, "?limit=3&cursor="+*first.NextCursor); lines(second) != "deploy checkout v2" || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
}

func TestTheTimelineShowsOnlyWhatItsReaderMaySee(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Checkout")
	run := w.run(t, co, nil, "why")
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: co, ObservationID: id(t, o.ID), Strict: true}); err != nil {
		t.Fatal(err)
	}
	w.db.Exec(t, `INSERT INTO answers (workspace_id, run_id, answer_id, observation_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, gen_random_uuid(), $2, 'A bad deploy', 'It broke', now() - interval '1 hour', now(), 'user', $3, 'co')`, run, o.ID, co.ID)
	verdict := timeline.Entry{
		ObservationID: id(t, o.ID), Kind: timeline.KindVerdict, At: time.Now().Add(-time.Minute), Text: "Errors go up", Outcome: "act_now",
		AlertID: id(t, unknownID), RunID: run, Key: "verdict", Actor: actor.Of(co, origin.Origin{}, ""),
	}
	if err := timeline.Add(t.Context(), w.db.Queries(), verdict); err != nil {
		t.Fatal(err)
	}
	both := "finding A bad deploy | verdict Errors go up"
	for as, want := range map[string]string{"ed": both, "co": both, "vi": ""} {
		if got := lines(w.timeline(t, as, o.ID, "")); got != want {
			t.Errorf("%s reads %q, want %q", as, got, want)
		}
	}
	w.db.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run)
	if got := lines(w.timeline(t, "ed", o.ID, "")); got != "" {
		t.Errorf("a finding and a verdict kept with Admins are read as %q", got)
	}
	w.db.Exec(t, `UPDATE runs SET read_restricted = false WHERE id = $1`, run)
	w.db.Exec(t, `UPDATE observation_blocks SET state = 'live' WHERE run_id = $1`, run)
	if got := lines(w.timeline(t, "vi", o.ID, "")); got != both {
		t.Errorf("a Viewer reads %q of a live block, want %q", got, both)
	}
	w.db.Exec(t, `DELETE FROM answers WHERE run_id = $1`, run)
	w.db.Exec(t, `UPDATE observation_entries SET run_id = NULL WHERE kind = 'verdict'`)
	if got := lines(w.timeline(t, "ed", o.ID, "")); got != "" {
		t.Errorf("a verdict without its run is read as %q", got)
	}
	shared := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'shared') RETURNING id`, o.ID)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'message', 'user', $2, 'ed', 'Rolling back')`, shared, ed.ID)
	if got := lines(w.timeline(t, "vi", o.ID, "")); got != "message Rolling back" {
		t.Errorf("a shared message is read as %q", got)
	}
	path := "/api/v1/observations/"
	wantError(t, w.api.do(t, "vi", http.MethodGet, path+unknownID+"/timeline", ""), 404, "not_found", "")
	wantError(t, w.api.do(t, "vi", http.MethodGet, path+"x/timeline", ""), 400, "invalid_request", "")
	wantError(t, w.api.do(t, "vi", http.MethodGet, path+o.ID+"/timeline?limit=0", ""), 400, "invalid_request", "")
	wantStatus(t, w.api.do(t, "vi", http.MethodGet, path+o.ID+"/timeline?cursor=x", ""), http.StatusBadRequest)
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, path+o.ID, ""), http.StatusNoContent)
	wantStatus(t, w.api.do(t, "ed", http.MethodGet, path+o.ID+"/timeline", ""), http.StatusNotFound)
}
