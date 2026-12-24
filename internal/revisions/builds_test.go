package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type builds struct {
	w    *world
	view error
	save error
}

func (b *builds) ViewBuild(_ context.Context, _ auth.Principal, id pgtype.UUID) (BuildView, error) {
	if b.view != nil {
		return BuildView{}, b.view
	}
	return BuildView{RequestID: id.String(), Saves: 2, Panels: 1, PlannedPanels: 3, Spec: json.RawMessage(`{"title":"x"}`), UpdatedAt: "2026-01-01T00:00:00Z"}, nil
}

func (b *builds) SaveDraft(context.Context, auth.Principal, pgtype.UUID) (SavedBuild, error) {
	return SavedBuild{}, ErrNotADraft
}

func (b *builds) DiscardDraft(context.Context, auth.Principal, pgtype.UUID) error {
	return ErrNotADraft
}

func (b *builds) SaveStoppedBuild(ctx context.Context, _ auth.Principal, id pgtype.UUID) (SavedBuild, error) {
	if b.save != nil {
		return SavedBuild{}, b.save
	}
	var dash pgtype.UUID
	if err := b.w.d.SQLDB(b.w.t).QueryRowContext(ctx, `SELECT dashboard_id FROM dashboard_versions WHERE run_id = $1`, id).Scan(&dash); err == nil {
		return SavedBuild{DashboardID: dash.String(), Version: 1, Replayed: true}, nil
	}
	err := b.w.d.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.CreateDashboard(ctx, dbsqlc.CreateDashboardParams{Title: "Saved build", Tags: []string{}, CreatedByKind: "user", CreatedByID: uuidOf(uuid.New()), CreatedByName: "seed", CreatedVia: "direct"})
		if err != nil {
			return err
		}
		dash = row.ID
		if _, err := q.InsertDashboardVersion(ctx, dbsqlc.InsertDashboardVersionParams{
			DashboardID: dash, Version: 1, Spec: []byte(`{"title":"Saved build","panels":[]}`), Summary: "Saved", AuthorKind: "user", AuthorID: uuidOf(uuid.New()), AuthorName: "seed", RunID: id,
		}); err != nil {
			return err
		}
		kept, err := KeepBuild(ctx, q, id, dash, 1)
		if err == nil && !kept {
			return ErrBuildNotSavable
		}
		return err
	})
	if err != nil {
		return SavedBuild{}, err
	}
	return SavedBuild{DashboardID: dash.String(), Version: 1}, nil
}

func (w *world) stoppedBuild(p auth.Principal) string {
	w.t.Helper()
	id := w.ask(p, fmt.Sprintf("Build me a dashboard %d", w.n))
	w.n++
	if err := w.exec(`INSERT INTO run_drafts (workspace_id, run_id, kind, body) VALUES ('00000000-0000-0000-0000-000000000001', $1::uuid, 'build', '{"spec":{"title":"x","panels":[]},"summary":"one panel","panels":1,"saves":1}')`, mustUUID(w.t, id)); err != nil {
		w.t.Fatal(err)
	}
	w.failWith(id, FailureCallCeiling)
	return id
}

func TestAStoppedBuildIsReadByItsRequesterAndSavedOrContinuedOnce(t *testing.T) {
	t.Parallel()
	b := &builds{}
	w := newWorldWith(t, ObservebaseOptions{DashboardURL: func(_ context.Context, id, _ string) string { return "/d/" + id }}, func(s *Service) { s.builds = b })
	b.w = w
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")

	running := w.ask(ada, "Build a running dashboard")
	w.claim(builtin)
	if got := w.want(ada, http.MethodPost, "/runs/"+running+"/build/save", nil, http.StatusConflict); got["code"] != "build_running" {
		t.Errorf("saving a running build = %v", got)
	}
	build := w.want(ada, http.MethodGet, "/runs/"+running+"/build", nil, http.StatusOK)["build"].(map[string]any)
	if build["request_id"] != running || build["dashboard_id"] != nil || build["planned_panels"] != 3.0 {
		t.Errorf("build = %v", build)
	}
	w.want(root, http.MethodGet, "/runs/"+running+"/build", nil, http.StatusOK)
	w.want(grace, http.MethodGet, "/runs/"+running+"/build", nil, http.StatusNotFound)

	saved := w.stoppedBuild(ada)
	if got := w.get(ada, saved)["build_state"]; got != "stopped" {
		t.Errorf("build_state = %v", got)
	}
	w.want(grace, http.MethodPost, "/runs/"+saved+"/build/save", nil, http.StatusNotFound)
	w.want(root, http.MethodPost, "/runs/"+saved+"/build/save", nil, http.StatusForbidden)
	first := w.want(ada, http.MethodPost, "/runs/"+saved+"/build/save", nil, http.StatusCreated)
	if first["version"] != 1.0 || first["url"] != "/d/"+first["dashboard_id"].(string) || first["replayed"] != false {
		t.Errorf("saved build = %v", first)
	}
	if again := w.want(ada, http.MethodPost, "/runs/"+saved+"/build/save", nil, http.StatusOK); again["replayed"] != true {
		t.Errorf("saving twice = %v", again)
	}
	view := w.get(ada, saved)
	if view["state"] != "failed" || view["build_saved_at"] == nil || view["result_version"] != 1.0 {
		t.Errorf("a saved stopped build reads %v", view)
	}
	if got := w.want(ada, http.MethodPost, "/runs/"+saved+"/continue", nil, http.StatusConflict); got["code"] != "invalid_transition" && got["code"] != CodeNotContinuable {
		t.Errorf("continuing a saved build = %v", got)
	}

	moved := w.stoppedBuild(ada)
	next := w.want(ada, http.MethodPost, "/runs/"+moved+"/continue", map[string]any{"note": "add errors"}, http.StatusCreated)["request"].(map[string]any)
	if next["continues_id"] != moved || next["build"] == nil || next["continue_note"] != "add errors" {
		t.Errorf("continued build = %v", next)
	}
	var moves int
	if err := w.d.SQLDB(w.t).QueryRow(`SELECT count(*) FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, next["id"]).Scan(&moves); err != nil || moves != 1 {
		t.Errorf("the moved draft belongs to the successor: %v %v", moves, err)
	}
	if got := w.get(ada, moved); got["continued_by"] != next["id"] || got["build_state"] == "stopped" {
		t.Errorf("the stopped run after continue = %v", got)
	}
	w.want(ada, http.MethodPost, "/runs/"+next["id"].(string)+"/cancel", nil, http.StatusOK)

	for _, c := range []struct {
		err  error
		code int
		want string
	}{
		{&BuildConflictError{Latest: 4}, http.StatusConflict, "version_conflict"},
		{ErrBuildEmpty, http.StatusConflict, "build_empty"},
		{ErrBuildRunning, http.StatusConflict, "build_running"},
		{ErrBuildNotSavable, http.StatusConflict, "build_not_savable"},
		{ErrNoBuild, http.StatusNotFound, "not_found"},
		{folders.ErrNoAccess, http.StatusNotFound, "not_found"},
		{folders.ErrForbidden, http.StatusForbidden, "forbidden_role"},
		{ErrAssigneeUnavailable, http.StatusConflict, "assignee_unavailable"},
		{ErrNotRequester, http.StatusForbidden, "forbidden"},
		{folders.ErrRestrictedAnswer, http.StatusConflict, folders.CodeRestrictedAnswer},
		{errors.New("disk on fire"), http.StatusInternalServerError, "internal"},
	} {
		b.save, b.view = c.err, c.err
		id := w.stoppedBuild(ada)
		got := w.want(ada, http.MethodPost, "/runs/"+id+"/build/save", nil, c.code)
		if got["code"] != c.want {
			t.Errorf("save failing with %v = %v", c.err, got)
		}
		if c.want == "version_conflict" && got["latest_version"] != 4.0 {
			t.Errorf("a conflict names %v", got["latest_version"])
		}
		if got := w.want(ada, http.MethodGet, "/runs/"+id+"/build", nil, c.code); got["code"] != c.want {
			t.Errorf("read failing with %v = %v", c.err, got)
		}
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "save stopped agent request build"), "internal", "disk on fire")
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "get agent request build"), "internal", "disk on fire")
}

func TestAnAnswerIsSavedOnlyByItsRequester(t *testing.T) {
	t.Parallel()
	var saveErr error
	saveOutcome := AnswerCreated
	w := newWorldWith(t, ObservebaseOptions{
		ObservationURL: func(_ context.Context, id string) string { return "/o/" + id },
		SaveAnswer: func(context.Context, auth.Principal, pgtype.UUID) (SavedAnswer, error) {
			return SavedAnswer{ObservationID: "obs-1", Outcome: saveOutcome}, saveErr
		},
	})
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	path := "/runs/" + id

	w.want(grace, http.MethodPost, path+"/observation", nil, http.StatusNotFound)
	for _, c := range []struct {
		outcome string
		code    int
	}{{AnswerCreated, http.StatusCreated}, {AnswerUnchanged, http.StatusOK}} {
		saveOutcome = c.outcome
		got := w.want(ada, http.MethodPost, path+"/observation", nil, c.code)
		if got["url"] != "/o/obs-1" || got["outcome"] != c.outcome || got["replayed"] != (c.outcome == AnswerUnchanged) {
			t.Errorf("save %s = %v", c.outcome, got)
		}
	}
	saveErr = ErrNoAnswer
	if got := w.want(ada, http.MethodPost, path+"/observation", nil, http.StatusConflict); got["code"] != "no_answer" {
		t.Errorf("saving no answer = %v", got)
	}
}
