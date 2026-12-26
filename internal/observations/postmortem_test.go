package observations_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
)

func (w *world) finding(t *testing.T, by auth.Principal, observation, title string) pgtype.UUID {
	t.Helper()
	run := w.run(t, by, nil, "why")
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: by, ObservationID: id(t, observation), Strict: true}); err != nil {
		t.Fatal(err)
	}
	w.db.Exec(t, `INSERT INTO answers (workspace_id, run_id, answer_id, observation_id, title, markdown, impact, root_cause_kind, root_cause_component, root_cause_summary, next_steps, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, $2, $3, 'It broke', 'Half of the payments failed', 'deploy', 'checkout', 'Version 2 drops connections', '{"Add a canary"}', now() - interval '1 hour', now(), 'user', $4, 'ed')`, run, observation, title, by.ID)
	return run
}

func (w *world) draft(t *testing.T, as, observation string) string {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, "/api/v1/observations/"+observation+"/postmortem-draft", "")
	wantStatus(t, rec, http.StatusCreated)
	var out []string
	for _, b := range decode[struct {
		Blocks []struct {
			State string
			Body  struct{ Markdown string }
		}
	}](t, rec).Blocks {
		if b.State != "live" {
			t.Errorf("a block is %s", b.State)
		}
		out = append(out, b.Body.Markdown)
	}
	return strings.Join(out, "\n\n")
}

func TestAPostmortemDraftTellsTheIncidentFromItsTimeline(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Checkout", textBlock("Notes")).ID
	w.alertRun(t, ed, o, "2026-12-01T10:00:00Z")
	w.db.Exec(t, `INSERT INTO observation_entries (workspace_id, observation_id, kind, happened_at, text, alert_id, key)
		SELECT workspace_id, observation_id, 'alert_resolved', '2026-12-01T10:42:00Z', text, alert_id, 'end' FROM observation_entries WHERE kind = 'alert_opened'`)
	w.db.Exec(t, `INSERT INTO annotations (workspace_id, time_from, text, tags, created_by_kind, created_by) VALUES ('00000000-0000-0000-0000-000000000001', '2026-12-01T09:55:00Z', '# checkout [v2](https://evil.test)', '{deploy}', 'user', $1)`, ed.ID)
	w.finding(t, ed, o, "A bad deploy")
	w.db.Exec(t, `UPDATE observations SET summary = '~~~ rolled back'`)
	w.db.Exec(t, `INSERT INTO observation_follow_ups (workspace_id, observation_id, title, owner_user_id, done_at) VALUES
		('00000000-0000-0000-0000-000000000001', $1, 'Roll back *v2*', $2, '2026-12-01T11:00:00Z')`, o, ed.ID)
	w.db.Exec(t, `INSERT INTO observation_follow_ups (workspace_id, observation_id, title) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Write a runbook')`, o)
	got := w.draft(t, "ed", o)
	for _, want := range []string{
		"## Incident summary\n\n- Resolved with: ~~~ rolled back\n- First alert: 2026-12-01 10:00 UTC\n- Last alert resolved: 2026-12-01 10:42 UTC\n- From the first alert to the last one resolved: 42m",
		"## Impact\n\n- From the latest finding: Half of the payments failed\n- Services with an alert: checkout\n- Severity of the alerts: critical",
		"## Timeline\n\n- 2026-12-01 09:55 UTC Deploy: \\# checkout \\[v2\\](https://evil.test)\n- 2026-12-01 10:00 UTC Alert fired: HighErrorRate\n- 2026-12-01 10:42 UTC Alert resolved: HighErrorRate\n",
		"## Root cause\n\n- Latest finding: A bad deploy\n- Cause it gives: Version 2 drops connections\n- Component: checkout",
		"## What helped and what slowed us down\n\n_Say what",
		"## Follow-ups\n\n- Roll back \\*v2\\*. Owner: ed. Done: 2026-12-01 11:00 UTC\n- Write a runbook\n- Suggested by the latest finding: Add a canary",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the draft lacks %q:\n%s", want, got)
		}
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o+"/postmortem-draft", ""), 409, "postmortem_exists", "")
	if _, err := w.svc.Publish(ctxAs(t, ed), ed, id(t, o)); err != nil {
		t.Errorf("publish the draft: %v", err)
	}
}

func TestAPostmortemDraftHoldsOnlyWhatEveryReaderMaySee(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Checkout").ID
	w.finding(t, co, o, "Only requested")
	kept := w.finding(t, ed, o, "Kept with Admins")
	w.db.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, kept)
	got := w.draft(t, "ed", o)
	for _, secret := range []string{"Only requested", "Kept with Admins", "payments", "canary", "Version 2"} {
		if strings.Contains(got, secret) {
			t.Errorf("the draft holds %q:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "## Timeline\n\n_Nothing is recorded yet._") || strings.Contains(got, "First alert") {
		t.Errorf("a draft without entries:\n%s", got)
	}
}

func TestAPostmortemDraftNeedsEditAndRoom(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Checkout", textBlock("Notes"))
	path := "/api/v1/observations/"
	wantStatus(t, w.api.do(t, "co", http.MethodPost, path+o.ID+"/postmortem-draft", ""), http.StatusForbidden)
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+unknownID+"/postmortem-draft", ""), http.StatusNotFound)
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+"x/postmortem-draft", ""), http.StatusBadRequest)
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name)
		SELECT workspace_id, observation_id, kind, n, body, created_by_kind, created_by_id, created_by_name FROM observation_blocks, generate_series(1, 95) n WHERE observation_id = $1`, o.ID)
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+o.ID+"/postmortem-draft", ""), 422, "too_many_blocks", "")
	if n := w.count(t, `SELECT count(*) FROM observation_blocks WHERE observation_id = $1`, o.ID); n != 96 {
		t.Errorf("%d blocks after a refused draft, want 96", n)
	}
}

func TestAPostmortemDraftLeavesOutChatMessages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Checkout").ID
	w.alertRun(t, ed, o, "2026-12-01T10:00:00Z")
	shared := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'shared') RETURNING id`, o)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'message', 'user', $2, 'ed', 'lunch first?')`, shared, ed.ID)
	got := w.draft(t, "ed", o)
	if !strings.Contains(got, "Alert fired: HighErrorRate") || strings.Contains(got, "lunch") {
		t.Errorf("draft:\n%s", got)
	}
}

func TestALongTimelineLeavesOutItsOldestEntriesFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Checkout").ID
	w.alertRun(t, ed, o, "2026-12-01T10:00:00Z")
	w.db.Exec(t, `INSERT INTO observation_entries (workspace_id, observation_id, kind, happened_at, text, alert_id, key)
		SELECT workspace_id, observation_id, 'alert_resolved', happened_at + n * interval '1 second', 'end ' || n || ' ' || repeat('x', 300), alert_id, 'end ' || n
		FROM observation_entries, generate_series(1, 4000) n WHERE kind = 'alert_opened'`)
	started := time.Now()
	got := w.draft(t, "ed", o)
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("a draft of 4,000 entries held the observation for %s", took)
	}
	if !strings.Contains(got, "end 4000 ") || strings.Contains(got, "end 1 ") || !strings.Contains(got, "of 4001 entries._") {
		t.Errorf("draft:\n%s", got)
	}
}

func TestADraftOfManyFollowUpsAndServicesFitsItsBlocks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Checkout").ID
	w.alertRun(t, ed, o, "2026-12-01T10:00:00Z")
	w.db.Exec(t, `INSERT INTO observation_entries (workspace_id, observation_id, kind, happened_at, text, service, alert_id, key)
		SELECT workspace_id, observation_id, kind, happened_at, text, repeat('s', 90) || n, alert_id, 'more' || n FROM observation_entries, generate_series(1, 100) n WHERE kind = 'alert_opened'`)
	w.db.Exec(t, `INSERT INTO observation_follow_ups (workspace_id, observation_id, title)
		SELECT '00000000-0000-0000-0000-000000000001', $1, repeat('*', 195) || n FROM generate_series(1, 50) n`, o)
	got := w.draft(t, "ed", o)
	for _, block := range strings.Split(got, "\n\n## ") {
		if n := utf8.RuneCountInString("## " + block); n > observations.MaxTextRunes {
			t.Errorf("a block of %d runes: %.40q", n, block)
		}
	}
	for _, want := range []string{"\n\n_Left out for length: 30 of 50 lines._", "...\n- Severity of the alerts: critical"} {
		if !strings.Contains(got, want) {
			t.Errorf("the draft lacks %q:\n%s", want, got)
		}
	}
}
