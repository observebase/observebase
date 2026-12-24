package revisions

import (
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func (w *world) finding(run Run, change any) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO answers (workspace_id, answer_id, run_id, dashboard_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name, suggested_change)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, $2, 'Slow checkout', 'Checkout is slow because the cache is cold.', now() - interval '1 hour', now(), 'user', $3, 'Ada', $4) RETURNING id`,
		run.ID, run.DashboardID, run.RequestedByID, change).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) answered(p auth.Principal, body map[string]any, change any) (Run, pgtype.UUID) {
	w.t.Helper()
	id := w.start(p, body)["id"].(string)
	held := w.claim(builtin)
	if held.Request.ID != id {
		w.t.Fatalf("claimed %s, want %s", held.Request.ID, id)
	}
	finding := w.finding(held.Row, change)
	ended, err := w.svc.End(w.t.Context(), held.Row, Ending{})
	if err != nil || ended.State != "succeeded" {
		w.t.Fatalf("ended %s, %v", ended.State, err)
	}
	return ended, finding
}

func TestAnAnswersSuggestedChangeIsAppliedOnceAsARevision(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleCommenter), w.user("Grace", auth.RoleCommenter)
	dash, other := w.dashboard("Checkout", pgtype.UUID{}), w.dashboard("Search", pgtype.UUID{})
	question := map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash.String()}
	run, finding := w.answered(ada, question, "Add a cache hit ratio panel")
	plainRun, plain := w.answered(ada, map[string]any{"prompt": "Is it the cache?", "dashboard_id": dash.String(), "chat_id": run.ChatID.String()}, nil)

	apply := func(extra map[string]any) map[string]any {
		body := map[string]any{"kind": "revise", "dashboard_id": dash.String(), "applies_finding_id": run.ID.String()}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	unknown := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}.String()
	for _, c := range []struct {
		name string
		by   auth.Principal
		body map[string]any
		code int
		want string
	}{
		{"a prompt too", ada, apply(map[string]any{"prompt": "x"}), http.StatusBadRequest, "invalid_request"},
		{"an ask", ada, apply(map[string]any{"kind": "ask"}), http.StatusBadRequest, "invalid_request"},
		{"no dashboard", ada, map[string]any{"kind": "revise", "applies_finding_id": run.ID.String()}, http.StatusBadRequest, "invalid_request"},
		{"a bad finding id", ada, apply(map[string]any{"applies_finding_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"a bad dashboard id", ada, apply(map[string]any{"dashboard_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"an unknown finding", ada, apply(map[string]any{"applies_finding_id": unknown}), http.StatusNotFound, "not_found"},
		{"another dashboard", ada, apply(map[string]any{"dashboard_id": other.String()}), http.StatusBadRequest, "invalid_request"},
		{"another chat", ada, apply(map[string]any{"chat_id": unknown}), http.StatusBadRequest, "invalid_request"},
		{"a bad chat id", ada, apply(map[string]any{"chat_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"no suggested change", ada, apply(map[string]any{"applies_finding_id": plainRun.ID.String()}), http.StatusBadRequest, "invalid_request"},
		{"the answer's row id", ada, apply(map[string]any{"applies_finding_id": finding.String()}), http.StatusNotFound, "not_found"},
		{"someone who cannot read the answer", grace, apply(nil), http.StatusNotFound, "not_found"},
	} {
		if got := w.want(c.by, http.MethodPost, "/runs", c.body, c.code); got["code"] != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}

	applied := w.start(ada, apply(map[string]any{"chat_id": run.ChatID.String()}))
	if applied["prompt"] != "Add a cache hit ratio panel" || applied["intent"] != "apply" || applied["chat_id"] != run.ChatID.String() {
		t.Errorf("applied = %v", applied)
	}
	if again := w.want(ada, http.MethodPost, "/runs", apply(nil), http.StatusOK)["request"].(map[string]any); again["id"] != applied["id"] || again["replayed"] != true {
		t.Errorf("applying twice = %v replayed %v", again["id"], again["replayed"])
	}
	if row, found, err := w.svc.RunApplying(t.Context(), finding); err != nil || !found || row.ID.String() != applied["id"] {
		t.Errorf("RunApplying = %v, %v, %v", row.ID, found, err)
	}
	if _, found, err := w.svc.RunApplying(t.Context(), plain); found || err != nil {
		t.Errorf("RunApplying of an unapplied answer = %v, %v", found, err)
	}

	err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.svc.EnqueueApply(t.Context(), q, ApplyParams{FindingID: finding, DashboardID: dash, Answered: run, Change: "again", By: grace})
		return err
	})
	if !errors.Is(err, ErrFindingApplied) {
		t.Errorf("a second apply = %v", err)
	}
	err = w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.svc.EnqueueApply(t.Context(), q, ApplyParams{FindingID: plain, DashboardID: pgtype.UUID{Bytes: [16]byte{4}, Valid: true}, Answered: run, Change: "x", By: grace})
		return err
	})
	if !errors.Is(err, ErrDashboardNotFound) {
		t.Errorf("applying to an unknown dashboard = %v", err)
	}
	var started Run
	err = w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		var err error
		started, err = w.svc.EnqueueApply(t.Context(), q, ApplyParams{FindingID: plain, DashboardID: other, Answered: run, Change: "Add a panel", PanelID: "p1", By: grace})
		return err
	})
	if err != nil || started.Input.Prompt != "Add a panel" || started.Input.BaseVersion.Int32 != 1 || started.AppliesFindingID != plain {
		t.Errorf("EnqueueApply = %+v, %v", started, err)
	}

	next := w.ask(ada, "And the database?")
	w.d.Exec(t, `UPDATE runs SET conversation_id = $1, thread_id = NULL WHERE id = $2`, run.ChatID, mustUUID(t, next))
	w.want(ada, http.MethodPost, "/runs/"+applied["id"].(string)+"/cancel", nil, http.StatusOK)
	w.want(grace, http.MethodPost, "/runs/"+started.ID.String()+"/cancel", nil, http.StatusOK)
	held := w.claim(builtin)
	if held.Request.ID != next {
		t.Fatalf("claimed %s", held.Request.ID)
	}
}
