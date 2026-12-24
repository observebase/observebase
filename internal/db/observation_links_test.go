package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestObservationLinksKeepTheirUniquenessByKindAndBlock(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	for position := range int32(2) {
		if err := blockIn(w.a, q, obs.ID, w.user, pgtype.UUID{}, position); err != nil {
			t.Fatal(err)
		}
	}
	var blocks []pgtype.UUID
	for _, id := range []string{"0", "1"} {
		blocks = append(blocks, pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM observation_blocks WHERE observation_id = $1 AND position = $2`, obs.ID, id)))
	}
	link := func(block pgtype.UUID) error {
		return q.InsertObservationDashboard(w.a, dbsqlc.InsertObservationDashboardParams{ObservationID: obs.ID, BlockID: block, DashboardID: board.ID, CreatedByKind: "user", CreatedByID: w.user})
	}

	if err := link(pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if err := link(pgtype.UUID{}); sqlState(err) != uniqueViolationState {
		t.Errorf("a second observation link by the same creator = %v, want a unique violation", err)
	}
	if err := link(blocks[0]); err != nil {
		t.Errorf("a block link beside the observation link: %v", err)
	}
	if err := link(blocks[0]); sqlState(err) != uniqueViolationState {
		t.Errorf("a second link of one block by the same creator = %v, want a unique violation", err)
	}
	if err := link(blocks[1]); err != nil {
		t.Errorf("a link of another block: %v", err)
	}
	get := dbsqlc.GetObservationDashboardParams{ObservationID: obs.ID, BlockID: blocks[0], CreatedByKind: "user", CreatedByID: w.user}
	if got, err := q.GetObservationDashboard(w.a, get); err != nil || got != board.ID {
		t.Errorf("the block link reads as %v, %v, want the dashboard", got, err)
	}
	if err := q.DeleteObservationDashboard(w.a, dbsqlc.DeleteObservationDashboardParams(get)); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetObservationDashboard(w.a, get); err == nil {
		t.Error("the block link is still there after its delete")
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM observation_links WHERE kind = 'link' AND observation_id = $1`, obs.ID); n != 2 {
		t.Errorf("%d links left, want the observation's and the second block's", n)
	}
}

func TestAnObservationPinIsKeptOncePerDashboardAndLeavesLinksAlone(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	annotation, err := q.InsertAnnotation(w.a, dbsqlc.InsertAnnotationParams{DashboardID: board.ID, TimeFrom: pgtype.Timestamptz{Time: time.Now(), Valid: true}, Text: "deploy", Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.InsertObservationDashboard(w.a, dbsqlc.InsertObservationDashboardParams{ObservationID: obs.ID, DashboardID: board.ID, CreatedByKind: "user", CreatedByID: w.user}); err != nil {
		t.Fatal(err)
	}
	pin := dbsqlc.InsertObservationPinParams{ObservationID: obs.ID, DashboardID: board.ID, AnnotationID: annotation.ID}
	if err := q.InsertObservationPin(w.a, pin); err != nil {
		t.Fatalf("a pin beside a link of the same dashboard: %v", err)
	}
	if err := q.InsertObservationPin(w.a, pin); sqlState(err) != uniqueViolationState {
		t.Errorf("a second pin of one dashboard = %v, want a unique violation", err)
	}
	if got, err := q.GetObservationPin(w.a, dbsqlc.GetObservationPinParams{ObservationID: obs.ID, DashboardID: board.ID}); err != nil || got.AnnotationID != annotation.ID {
		t.Errorf("the pin reads as %+v, %v", got, err)
	}
	if ids, err := q.ListObservationPinAnnotations(w.a, obs.ID); err != nil || len(ids) != 1 || ids[0] != annotation.ID {
		t.Errorf("pinned annotations = %v, %v, want the one", ids, err)
	}
}
