package conversations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) suggest(t *testing.T, by auth.Principal, board, run pgtype.UUID, change string) string {
	t.Helper()
	w.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	f, _, err := w.answers.Save(ctxAs(t, by), by, answers.SaveInput{AgentRequestID: run, AskDashboardID: board, Title: "Cache", Markdown: "Cold.", From: from, To: to, SuggestedChange: change})
	if err != nil {
		t.Fatal(err)
	}
	return f.ID
}

func TestApplyingASuggestedChangeStartsOneRevisionRunInTheThreadItWasGivenIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	finding := w.suggest(t, ed, board, run, "Ask @observer to add a cache panel for @[Ed](user:"+ed.ID+")")
	apply := "/api/v1/threads/" + thread + "/apply"

	rec := w.api.do(t, "ed", "POST", apply, `{"finding_id":"`+finding+`"}`)

	wantStatus(t, rec, http.StatusCreated)
	got := decode[opened](t, rec)
	if got.To != "agent" || got.Replayed || got.Message.Body != "Revise the dashboard: Ask observer to add a cache panel for Ed" || got.Message.Run == nil || got.Message.Run.AssignedKind != "builtin" {
		t.Fatalf("applied = %+v", got)
	}
	row := w.text(t, `SELECT id::text FROM answers WHERE run_id = $1`, run)
	if finding != run.String() || row == finding {
		t.Errorf("the answer is named %s, want its run %s and not its row %s", finding, run, row)
	}
	if stored := w.text(t, `SELECT concat_ws('|', intent, (SELECT a.id FROM answers a WHERE a.run_id = applies_run_id)::text, base_version, run_comment_id(input)::text) FROM runs WHERE id = $1`, got.Message.Run.ID); stored != "apply|"+row+"|1|"+thread {
		t.Errorf("run = %q", stored)
	}
	if n := w.count(t, `SELECT count(*) FROM audit_events WHERE action = 'finding.apply' AND target_kind = 'run' AND target_id = $1 AND data->>'run_id' = $2`, run.String(), got.Message.Run.ID); n != 1 {
		t.Errorf("finding.apply naming the answered run = %d, want 1", n)
	}

	rec = w.api.do(t, "ed", "POST", apply, `{"finding_id":"`+finding+`"}`)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[opened](t, rec); !again.Replayed || again.Message.ID != got.Message.ID || again.Message.Run == nil || again.Message.Run.ID != got.Message.Run.ID {
		t.Errorf("again = %+v", again)
	}
	wantStatus(t, w.api.do(t, "ed", "POST", apply, `{"finding_id":"`+row+`"}`), http.StatusNotFound)

	otherThread, otherRun := w.asked(t, "ed", board, "@observer other")
	plain := w.suggest(t, ed, board, otherRun, "")
	obs := w.observation(t, ed, w.general, "Outage")
	onObs := w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"page"}`).Thread.ID
	for _, tc := range []struct {
		name, as, path, body string
		status               int
		code, message        string
	}{
		{"an answer given in another thread", "ed", "/api/v1/threads/" + otherThread + "/apply", `{"finding_id":"` + finding + `"}`, 404, "not_found", "no answer with this id was given in this thread"},
		{"an unknown answer", "ed", apply, `{"finding_id":"` + unknownID + `"}`, 404, "not_found", "no answer with this id was given in this thread"},
		{"an answer with no change", "ed", "/api/v1/threads/" + otherThread + "/apply", `{"finding_id":"` + plain + `"}`, 422, "no_suggested_change", "this answer suggests no change to the dashboard"},
		{"a finding id that is not a UUID", "ed", apply, `{"finding_id":"x"}`, 400, "invalid_request", "finding_id must be a UUID"},
		{"a thread on an observation", "ed", "/api/v1/threads/" + onObs + "/apply", `{"finding_id":"` + finding + `"}`, 422, "invalid_thread", "a suggested change is applied from a thread on the dashboard it is about"},
		{"a viewer", "vi", apply, `{"finding_id":"` + finding + `"}`, 403, "forbidden_role", ""},
		{"a bad thread id", "ed", "/api/v1/threads/x/apply", `{"finding_id":"` + finding + `"}`, 400, "invalid_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, tc.as, "POST", tc.path, tc.body), tc.status, tc.code, tc.message)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE intent = 'apply'`); n != 1 {
		t.Errorf("apply runs = %d", n)
	}
}

func TestApplyingAChangeAgainWhileItsRunWaitsForAnAnswerShowsThatRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	apply, body := "/api/v1/threads/"+thread+"/apply", `{"finding_id":"`+w.suggest(t, ed, board, run, "Add a cache panel")+`"}`
	rec := w.api.do(t, "ed", "POST", apply, body)
	wantStatus(t, rec, http.StatusCreated)
	first := decode[opened](t, rec)
	w.exec(t, `UPDATE runs SET state = 'input_required', attempt = 1, claim_epoch = 1, started_at = now() WHERE id = $1`, id(t, first.Message.Run.ID))

	rec = w.api.do(t, "ed", "POST", apply, body)
	wantStatus(t, rec, http.StatusOK)
	if again := decode[opened](t, rec); !again.Replayed || again.Message.ID != first.Message.ID || again.Message.Run == nil || again.Message.Run.ID != first.Message.Run.ID {
		t.Errorf("again = %+v", again)
	}
}

func TestApplyingAChangeFromAnAgentThatStoppedTakingRunsIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	thread, run := w.asked(t, "ed", board, "@[P](service_account:"+pager.String()+") why")
	finding := w.suggest(t, ed, board, run, "Add a panel")
	w.exec(t, `UPDATE service_accounts SET takes_runs = false WHERE id = $1`, pager)

	rec := w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/apply", `{"finding_id":"`+finding+`"}`)

	wantError(t, rec, http.StatusConflict, "assignee_unavailable", revisions.ErrAssigneeUnavailable.Error())
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, thread); n != 1 {
		t.Errorf("messages = %d, want the refused apply rolled back", n)
	}

	w.exec(t, `UPDATE service_accounts SET takes_runs = true WHERE id = $1`, pager)
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/apply", `{"finding_id":"`+finding+`"}`), http.StatusCreated)
}
