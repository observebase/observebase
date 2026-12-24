package revisions

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type observationsFake struct {
	mu     sync.Mutex
	opened []RunObservationOpen
	open   func(RunObservationOpen) (pgtype.UUID, error)
}

func (o *observationsFake) OpenForRun(_ context.Context, _ *dbsqlc.Queries, in RunObservationOpen) (pgtype.UUID, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, in)
	return o.open(in)
}

func (w *world) observation(folder pgtype.UUID, by auth.Principal) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', coalesce($1, general_folder_id()), 'Checkout errors', 'user', $2, $3) RETURNING id`, folder, mustUUID(w.t, by.ID), by.Name).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) block(observation pgtype.UUID, by auth.Principal) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 0, '{"markdown":"x"}', 'user', $2, $3) RETURNING id`, observation, mustUUID(w.t, by.ID), by.Name).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestAnInvestigationFilesIntoAnObservationOnlyForAnEditor(t *testing.T) {
	t.Parallel()
	fake := &observationsFake{}
	w := newWorld(t, WithObservations(fake))
	ed, vic := w.user("Ed", auth.RoleEditor), w.user("Vic", auth.RoleViewer)
	obs := w.observation(pgtype.UUID{}, ed)
	fake.open = func(in RunObservationOpen) (pgtype.UUID, error) {
		switch in.Run.Input.Prompt {
		case "lost":
			return pgtype.UUID{}, nil
		case "refused":
			return pgtype.UUID{}, folders.ErrForbidden
		case "broken":
			return pgtype.UUID{}, errors.New("observation store down")
		}
		return in.ObservationID, nil
	}
	investigate := func(prompt string) map[string]any {
		return map[string]any{"prompt": prompt, "kind": "investigate", "observation_id": obs.String()}
	}

	filed := w.start(ed, investigate("Why do checkouts fail?"))
	if filed["observation_id"] != obs.String() || filed["investigation"] != true || filed["chat_id"] == nil {
		t.Errorf("filed = %v", filed)
	}
	if len(fake.opened) != 1 || !fake.opened[0].Strict || fake.opened[0].ObservationID != obs {
		t.Errorf("opened = %+v", fake.opened)
	}
	if got := w.want(vic, http.MethodPost, "/runs", investigate("x"), http.StatusForbidden); got["code"] != "forbidden_role" {
		t.Errorf("a viewer filing = %v", got)
	}
	w.want(ed, http.MethodPost, "/runs", investigate("refused"), http.StatusForbidden)
	w.want(ed, http.MethodPost, "/runs", investigate("broken"), http.StatusInternalServerError)
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "enqueue agent request"), "internal", "observation store down", "broken")

	lost := w.start(ed, investigate("lost"))
	if lost["observation_id"] != nil {
		t.Errorf("an unopened observation = %v", lost["observation_id"])
	}
	steps := w.get(ed, lost["id"].(string))["steps"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["message"] != noObservationMessage {
		t.Errorf("seeded steps = %v", steps)
	}
	w.start(ed, investigate("Third"))
	if got := w.want(ed, http.MethodPost, "/runs", investigate("x"), http.StatusTooManyRequests); got["code"] != "too_many_requests" {
		t.Errorf("a fourth investigation = %v", got)
	}

	held := w.claim(builtin)
	if held.Request.ObservationID != obs.String() || !held.Request.Investigation {
		t.Errorf("claimed %+v", held.Request)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureCallCeiling}); err != nil {
		t.Fatal(err)
	}
	next := w.want(ed, http.MethodPost, "/runs/"+held.Request.ID+"/continue", map[string]any{"extra_calls": 2}, http.StatusCreated)["request"].(map[string]any)
	if next["observation_id"] != obs.String() || next["extra_calls"] != 2.0 {
		t.Errorf("continued = %v", next)
	}
	if last := fake.opened[len(fake.opened)-1]; last.Strict || last.ObservationID != obs {
		t.Errorf("a continue opened %+v", last)
	}

	held = w.claim(builtin)
	if held.Request.ID != lost["id"] {
		t.Fatalf("claimed %s", held.Request.ID)
	}
	if got := w.row(held.Request.ID); !w.svc.saysNoObservation(t.Context(), got) {
		steps, _ := got.Steps(t.Context(), w.d.Queries())
		t.Errorf("steps after claim = %+v", steps)
	}
}

func TestAnAskAboutAnObservationNeedsCommentAndASeenBlock(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	com, vic, root := w.user("Com", auth.RoleCommenter), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	obs := w.observation(pgtype.UUID{}, com)
	hidden := w.observation(w.restrictedFolder(root), root)
	block := w.block(obs, com)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	ask := func(extra map[string]any) map[string]any {
		body := map[string]any{"prompt": "What changed here?"}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	unknown := pgtype.UUID{Bytes: [16]byte{9}, Valid: true}.String()
	anchor := map[string]any{"kind": "text", "pos": map[string]any{"x": 0.5, "y": 0.5}, "quote": "x"}

	got := w.start(com, ask(map[string]any{"observation_id": obs.String(), "block_id": block.String(), "anchor": anchor}))
	if got["subject_observation_id"] != obs.String() || got["block_id"] != block.String() || got["anchor"].(map[string]any)["quote"] != "x" || got["investigation"] != false {
		t.Errorf("an anchored ask = %v", got)
	}
	panel := w.start(com, ask(map[string]any{"dashboard_id": dash.String(), "panel_id": "p1", "from": "now-1h", "to": "now"}))
	if panel["panel_id"] != "p1" || panel["dashboard_id"] != dash.String() || panel["from"] == nil {
		t.Errorf("a panel ask = %v", panel)
	}
	for _, c := range []struct {
		name string
		by   auth.Principal
		body map[string]any
		code int
		want string
	}{
		{"a viewer", vic, ask(map[string]any{"observation_id": obs.String()}), http.StatusForbidden, "forbidden_role"},
		{"a hidden observation", com, ask(map[string]any{"observation_id": hidden.String()}), http.StatusNotFound, "not_found"},
		{"an unknown observation", com, ask(map[string]any{"observation_id": unknown}), http.StatusNotFound, "not_found"},
		{"an unknown block", com, ask(map[string]any{"observation_id": obs.String(), "block_id": unknown}), http.StatusNotFound, "not_found"},
		{"a block without an observation", com, ask(map[string]any{"block_id": block.String()}), http.StatusBadRequest, "invalid_request"},
		{"an anchor without a subject", com, ask(map[string]any{"anchor": anchor}), http.StatusBadRequest, "invalid_request"},
		{"a bad anchor", com, ask(map[string]any{"dashboard_id": dash.String(), "anchor": map[string]any{"kind": "nope"}}), http.StatusBadRequest, "invalid_request"},
		{"a variable anchor on a block", com, ask(map[string]any{"observation_id": obs.String(), "block_id": block.String(), "anchor": map[string]any{"kind": "variable", "pos": map[string]any{"x": 0, "y": 0}, "id": "v"}}), http.StatusBadRequest, "invalid_request"},
		{"a bad block id", com, ask(map[string]any{"observation_id": obs.String(), "block_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"both subjects", com, ask(map[string]any{"observation_id": obs.String(), "dashboard_id": dash.String()}), http.StatusBadRequest, "invalid_request"},
		{"an unknown panel", com, ask(map[string]any{"dashboard_id": dash.String(), "panel_id": "p2"}), http.StatusUnprocessableEntity, "unknown_panel"},
		{"an unreadable panel", com, ask(map[string]any{"dashboard_id": dash.String(), "panel_id": "broken"}), http.StatusInternalServerError, "internal"},
		{"a panel without a dashboard", com, ask(map[string]any{"observation_id": obs.String(), "panel_id": "p1"}), http.StatusBadRequest, "invalid_request"},
		{"a long panel id", com, ask(map[string]any{"dashboard_id": dash.String(), "panel_id": string(make([]byte, 65))}), http.StatusBadRequest, "invalid_request"},
		{"an unpaired window", com, ask(map[string]any{"dashboard_id": dash.String(), "from": "now-1h"}), http.StatusBadRequest, "invalid_request"},
		{"a bad chat id", com, ask(map[string]any{"dashboard_id": dash.String(), "chat_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"a bad observation id", com, ask(map[string]any{"observation_id": "x"}), http.StatusBadRequest, "invalid_request"},
		{"base_version", com, ask(map[string]any{"dashboard_id": dash.String(), "base_version": 1}), http.StatusBadRequest, "invalid_request"},
	} {
		if got := w.want(c.by, http.MethodPost, "/runs", c.body, c.code); got["code"] != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if got := w.get(root, got["id"].(string)); got["read_only"] != true {
		t.Errorf("an Admin reads %v", got["read_only"])
	}
	w.want(vic, http.MethodGet, "/runs/"+got["id"].(string), nil, http.StatusNotFound)
}
