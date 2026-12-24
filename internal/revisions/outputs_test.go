package revisions

import (
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/health/repairprompt"
)

func (w *world) savedBy(run, dashboard pgtype.UUID, version int32, by auth.Principal) {
	w.t.Helper()
	q := w.d.Queries()
	if _, err := q.InsertDashboardVersion(w.t.Context(), dbsqlc.InsertDashboardVersionParams{
		DashboardID: dashboard, Version: version, ParentVersion: pgtype.Int4{Int32: version - 1, Valid: true},
		Spec: []byte(`{"title":"Checkout fixed","panels":[]}`), Summary: "Repaired",
		AuthorKind: "user", AuthorID: mustUUID(w.t, by.ID), AuthorName: by.Name, RunID: run,
	}); err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `UPDATE dashboards SET latest_version = $2 WHERE id = $1`, dashboard, version)
}

func TestACanceledRepairThatSavedEndsSucceededWithItsVersionAndReadsRepairedInTheInbox(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	prompt := repairprompt.Prefix + "\n" + repairprompt.PanelLine("p1", "Errors", "fails")
	id := w.start(ada, map[string]any{"prompt": prompt, "kind": "revise", "dashboard_id": dash.String()})["id"].(string)
	held := w.claim(builtin)
	w.savedBy(held.Row.ID, dash, 2, ada)
	if _, err := w.svc.Cancel(t.Context(), held.Row.ID, ada); err != nil {
		t.Fatal(err)
	}
	w.expireLease(held.Row.ID)
	w.sweep()

	if got := w.get(ada, id); got["state"] != "succeeded" || got["result_kind"] != "version" || got["result_version"] != 2.0 {
		t.Errorf("a canceled run that saved reads %v %v v%v", got["state"], got["result_kind"], got["result_version"])
	}
	var reason string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(inbox_reason(a, $2::uuid, '{}', $3), 'none') FROM activity a WHERE a.run_id = $1 AND a.type = 'run.succeeded'`,
		held.Row.ID, mustUUID(t, ada.ID), repairprompt.Prefix).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "repaired" {
		t.Errorf("the requester's Inbox reason = %s", reason)
	}
}

func TestARunThatProposesOutsideABuildEndsWithItsProposal(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	id := w.start(ada, map[string]any{"prompt": "Rename the dashboard", "kind": "revise", "dashboard_id": dash.String()})["id"].(string)
	held := w.claim(builtin)
	q := w.d.Queries()
	proposal, err := q.InsertProposal(t.Context(), dbsqlc.InsertProposalParams{
		DashboardID: dash, Title: "Rename", AuthorKind: "user", AuthorID: mustUUID(t, ada.ID), AuthorName: "Ada", RunID: held.Row.ID, Awaits: "requester",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.InsertProposalRevision(t.Context(), dbsqlc.InsertProposalRevisionParams{ProposalID: proposal.ID, Revision: 1, BaseVersion: 1, Spec: []byte(`{"title":"Renamed","panels":[]}`), Summary: "Rename"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{}); err != nil {
		t.Fatal(err)
	}

	if got := w.want(ada, http.MethodGet, "/runs/"+id, nil, http.StatusOK)["request"].(map[string]any); got["state"] != "succeeded" || got["result_kind"] != "proposal" {
		t.Errorf("a run that proposed reads %v %v", got["state"], got["result_kind"])
	}
}

func TestOutputWritersOnOneRunTakeTheirTurnsAndDistinctSeqs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	run := mustUUID(t, w.ask(ada, "Why is checkout slow?"))
	observation := w.observation(pgtype.UUID{}, ada)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	ctx := t.Context()

	held, release, first := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		first <- w.d.InTx(ctx, func(q *dbsqlc.Queries) error {
			if _, err := q.InsertRunResult(ctx, dbsqlc.InsertRunResultParams{RunID: run, Body: []byte(`{}`)}); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-first:
		t.Fatalf("the first writer ended before holding its output: %v", err)
	}
	waiters := make(chan error, 2)
	go func() {
		waiters <- w.d.Queries().SetRunObservation(ctx, dbsqlc.SetRunObservationParams{ID: run, ObservationID: observation})
	}()
	go func() {
		_, err := w.d.Queries().InsertPlacementPin(ctx, dbsqlc.InsertPlacementPinParams{
			RunID: run, EvidenceID: "e1", RefKind: "dashboard", RefID: dash, RefVersion: pgtype.Int4{Int32: 1, Valid: true}, PlacedByID: mustUUID(t, ada.ID),
		})
		waiters <- err
	}()
	eventually(t, "the block and the pin to wait on the run", func() bool {
		var waiting int
		err := w.d.SQLDB(t).QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'
			AND (query LIKE '%SetRunObservation%' OR query LIKE '%InsertPlacementPin%')`).Scan(&waiting)
		return err == nil && waiting == 2
	})
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("the first writer = %v", err)
	}
	for range 2 {
		if err := <-waiters; err != nil {
			t.Fatalf("a waiting writer = %v", err)
		}
	}

	var outputs string
	if err := w.d.SQLDB(t).QueryRowContext(ctx, `SELECT string_agg(o.seq::text, ',' ORDER BY o.seq) || '; ' || string_agg(o.kind, ',' ORDER BY o.kind)
		|| '; first ' || min(o.kind) FILTER (WHERE o.seq = 1) || '; last ' || max(n.last_output_seq)
		FROM run_outputs o JOIN runs n ON n.id = o.run_id WHERE o.run_id = $1`, run).Scan(&outputs); err != nil {
		t.Fatal(err)
	}
	if outputs != "1,2,3; block,placement,result; first result; last 3" {
		t.Errorf("outputs = %s", outputs)
	}
}

func TestAnAnswerKeepsItsRunIdAsItsPublicIdAfterItsRunIsDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	run := mustUUID(t, w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash.String()})["id"].(string))
	q := w.d.Queries()
	held, elsewhere := w.observation(pgtype.UUID{}, ada), w.observation(pgtype.UUID{}, ada)
	answer := func(run, observation pgtype.UUID) dbsqlc.InsertFindingRow {
		t.Helper()
		row, err := q.InsertFinding(t.Context(), dbsqlc.InsertFindingParams{
			RunID: run, ObservationID: observation, Title: "Slow checkout", Markdown: "The cache is cold.", Evidence: []byte(`[]`),
			TimeFrom: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}, TimeTo: pgtype.Timestamptz{Time: time.Now(), Valid: true},
			CreatedByKind: "user", CreatedByID: mustUUID(t, ada.ID), CreatedByName: "Ada",
		})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	saved, runless := answer(run, held), answer(pgtype.UUID{}, w.observation(pgtype.UUID{}, ada))
	for _, o := range []pgtype.UUID{held, elsewhere} {
		w.d.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, 'run', 'live', 0, 'full', jsonb_build_object('run_id', $2::text, 'cites', '[]'::jsonb), 'user', $3, 'Ada', $2::uuid)`, o, run, ada.ID)
	}
	if saved.AnswerID != run || saved.ID == run || runless.AnswerID != runless.ID {
		t.Fatalf("answer ids: saved %v (run %v, row %v), runless %v (row %v)", saved.AnswerID, run, saved.ID, runless.AnswerID, runless.ID)
	}

	w.d.Exec(t, `DELETE FROM runs WHERE id = $1`, run)
	var kept pgtype.UUID
	var runGone bool
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT answer_id, run_id IS NULL FROM answers WHERE id = $1`, saved.ID).Scan(&kept, &runGone); err != nil {
		t.Fatal(err)
	}
	if !runGone || kept != run {
		t.Errorf("after the run went: run gone %v, answer id %v, want %v", runGone, kept, run)
	}
	var blocks string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(coalesce(run_id::text, 'none') || '/' || (body ->> 'run_id'), ',' ORDER BY observation_id = $1 DESC)
		FROM observation_blocks WHERE observation_id IN ($1, $2)`, held, elsewhere).Scan(&blocks); err != nil {
		t.Fatal(err)
	}
	if want := "none/" + run.String() + ",none/" + run.String(); blocks != want {
		t.Errorf("run blocks after the run went = %s, want %s", blocks, want)
	}
}
