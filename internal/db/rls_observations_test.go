package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
)

func observationIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, folder, by pgtype.UUID, title string) dbsqlc.Observation {
	t.Helper()
	row, err := q.CreateObservation(ctx, dbsqlc.CreateObservationParams{FolderID: folder, Title: title, CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada"})
	if err != nil {
		t.Fatalf("create observation %s: %v", title, err)
	}
	return row
}

func blockIn(ctx context.Context, q *dbsqlc.Queries, observation, by, snapshot pgtype.UUID, position int32) error {
	kind := "text"
	if snapshot.Valid {
		kind = "snapshot"
	}
	_, err := q.InsertBlock(ctx, dbsqlc.InsertBlockParams{ObservationID: observation, Kind: kind, State: "live", Position: position, Width: "full", Body: []byte(`{}`), SnapshotID: snapshot, CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada"})
	return err
}

func snapshotIn(ctx context.Context, q *dbsqlc.Queries, observation, by pgtype.UUID) (dbsqlc.Snapshot, error) {
	now := time.Now()
	return q.InsertSnapshot(ctx, dbsqlc.InsertSnapshotParams{
		ObservationID: observation, Panel: []byte(`{}`), Query: []byte(`[]`), Frames: []byte(`{}`),
		TimeFrom: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}, TimeTo: pgtype.Timestamptz{Time: now, Valid: true},
		CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada", DatasourceUids: []string{},
	})
}

func findingIn(ctx context.Context, q *dbsqlc.Queries, by, dashboard, observation pgtype.UUID) error {
	now := time.Now()
	_, err := q.InsertFinding(ctx, dbsqlc.InsertFindingParams{
		DashboardID: dashboard, ObservationID: observation, Title: "Cause", Markdown: "text", Evidence: []byte(`[]`),
		TimeFrom: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}, TimeTo: pgtype.Timestamptz{Time: now, Valid: true},
		CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada",
	})
	return err
}

func rcaIn(ctx context.Context, q *dbsqlc.Queries, observation, by pgtype.UUID, revision int32) (dbsqlc.ObservationRca, error) {
	return q.InsertRCA(ctx, dbsqlc.InsertRCAParams{ObservationID: observation, Revision: revision, Title: "RCA", ObservationState: "open", Content: []byte(`{}`), CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada"})
}

func TestObservationsAndFindingsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsA := folderIn(w.a, t, q, "Ops")
	opsB := folderIn(w.b, t, q, "Ops")
	boardA := dashboardIn(w.a, t, q, opsA.ID, w.user, "Board")
	boardB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Board")
	annotationB, err := q.InsertAnnotation(w.b, dbsqlc.InsertAnnotationParams{DashboardID: boardB.ID, TimeFrom: pgtype.Timestamptz{Time: time.Now(), Valid: true}, Text: "deploy", Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}

	obsA := observationIn(w.a, t, q, opsA.ID, w.user, "Outage")
	obsB := observationIn(w.b, t, q, opsB.ID, w.user, "Outage")
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM observations WHERE id = $1`, obsB.ID); got != w.bID {
		t.Errorf("an observation created in workspace B landed in %s", got)
	}
	if _, err := q.ObservationByID(w.a, obsB.ID); err == nil {
		t.Error("workspace A reads workspace B's observation")
	}
	if n, err := q.DeleteObservation(w.a, obsB.ID); err != nil || n != 0 {
		t.Errorf("workspace A deleted %d of workspace B's observations, %v", n, err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM observations`); n != 1 {
		t.Errorf("workspace A sees %d observations, want its own 1", n)
	}
	if _, err := q.CreateObservation(w.a, dbsqlc.CreateObservationParams{FolderID: opsB.ID, Title: "Stray", CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"}); sqlState(err) != foreignKeyViolation {
		t.Errorf("an observation of workspace A in workspace B's folder = %v, want a foreign key refusal", err)
	}

	if err := blockIn(w.b, q, obsB.ID, w.user, pgtype.UUID{}, 0); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM observation_blocks WHERE observation_id = $1`, obsB.ID); got != w.bID {
		t.Errorf("a block made in workspace B landed in %s", got)
	}
	if err := blockIn(w.a, q, obsB.ID, w.user, pgtype.UUID{}, 1); sqlState(err) != foreignKeyViolation {
		t.Errorf("a block from workspace A on workspace B's observation = %v, want a foreign key refusal", err)
	}
	snapshotB, err := snapshotIn(w.b, q, obsB.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotIn(w.a, q, obsB.ID, w.user); sqlState(err) != foreignKeyViolation {
		t.Errorf("a snapshot from workspace A on workspace B's observation = %v, want a foreign key refusal", err)
	}
	if err := blockIn(w.a, q, obsA.ID, w.user, snapshotB.ID, 0); sqlState(err) != foreignKeyViolation {
		t.Errorf("a block of workspace A showing workspace B's snapshot = %v, want a foreign key refusal", err)
	}
	if err := blockIn(w.b, q, obsB.ID, w.user, snapshotB.ID, 2); err != nil {
		t.Errorf("workspace B shows its own snapshot: %v", err)
	}

	if err := findingIn(w.b, q, w.user, boardB.ID, obsB.ID); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM answers WHERE observation_id = $1`, obsB.ID); got != w.bID {
		t.Errorf("a finding saved in workspace B landed in %s", got)
	}
	if err := findingIn(w.a, q, w.user, boardA.ID, obsB.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a finding from workspace A on workspace B's observation = %v, want a foreign key refusal", err)
	}
	if err := findingIn(w.a, q, w.user, boardB.ID, obsA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a finding from workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM answers`); n != 0 {
		t.Errorf("workspace A sees %d findings of workspace B", n)
	}

	if err := q.InsertObservationDashboard(w.a, dbsqlc.InsertObservationDashboardParams{ObservationID: obsA.ID, DashboardID: boardB.ID, CreatedByKind: "user", CreatedByID: w.user}); sqlState(err) != foreignKeyViolation {
		t.Errorf("an output of workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if err := q.InsertObservationDashboard(w.b, dbsqlc.InsertObservationDashboardParams{ObservationID: obsB.ID, DashboardID: boardB.ID, CreatedByKind: "user", CreatedByID: w.user}); err != nil {
		t.Errorf("workspace B records its own output: %v", err)
	}
	if err := q.InsertObservationPin(w.a, dbsqlc.InsertObservationPinParams{ObservationID: obsA.ID, DashboardID: boardA.ID, AnnotationID: annotationB.ID}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a pin of workspace A on workspace B's annotation = %v, want a foreign key refusal", err)
	}
	if err := q.InsertObservationPin(w.b, dbsqlc.InsertObservationPinParams{ObservationID: obsB.ID, DashboardID: boardB.ID, AnnotationID: annotationB.ID}); err != nil {
		t.Errorf("workspace B pins its own annotation: %v", err)
	}

	rcaB, err := rcaIn(w.b, q, obsB.ID, w.user, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rcaIn(w.a, q, obsB.ID, w.user, 2); sqlState(err) != foreignKeyViolation {
		t.Errorf("an RCA from workspace A on workspace B's observation = %v, want a foreign key refusal", err)
	}
	if _, err := q.CreateRCAPublicLink(w.a, dbsqlc.CreateRCAPublicLinkParams{RcaID: rcaB.ID, TokenHash: opaquetoken.Hash("pub_a"), DisplayPrefix: "pub_a", CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a public link of workspace A on workspace B's RCA = %v, want a foreign key refusal", err)
	}
	if _, err := q.CreatePublicLink(w.a, dbsqlc.CreatePublicLinkParams{DashboardID: boardB.ID, TokenHash: opaquetoken.Hash("pub_b"), DisplayPrefix: "pub_b", Variables: "frozen", Selections: []byte(`{}`), CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a public link of workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	hash := opaquetoken.Hash("pub_inb")
	if _, err := q.CreatePublicLink(w.b, dbsqlc.CreatePublicLinkParams{DashboardID: boardB.ID, TokenHash: hash, DisplayPrefix: "pub_inb", Variables: "frozen", Selections: []byte(`{}`), CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.PublicLinkWorkspace(w.a, hash); err == nil {
		t.Error("workspace A looks up workspace B's public link by its token")
	}
	if got, err := q.PublicLinkWorkspace(w.b, hash); err != nil || got.String() != w.bID {
		t.Errorf("workspace B finds its link's workspace as %v, %v, want %s", got, err, w.bID)
	}

	if n, err := q.DeleteObservation(w.b, obsB.ID); err != nil || n != 1 {
		t.Fatalf("workspace B deleted %d of its observations, %v", n, err)
	}
	for _, table := range []string{"observation_blocks", "snapshots", "observation_rcas", "observation_links", "answers"} {
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM `+table+` WHERE workspace_id = $1`, w.bID); n != 0 {
			t.Errorf("deleting the observation left %d rows in %s", n, table)
		}
	}
}

func TestPlacementPinsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsA := folderIn(w.a, t, q, "Ops")
	opsB := folderIn(w.b, t, q, "Ops")
	obsA := observationIn(w.a, t, q, opsA.ID, w.user, "Outage")
	obsB := observationIn(w.b, t, q, opsB.ID, w.user, "Outage")
	blockA, err := q.InsertBlock(w.a, dbsqlc.InsertBlockParams{ObservationID: obsA.ID, Kind: "text", State: "live", Width: "full", Body: []byte(`{}`), CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	blockB, err := q.InsertBlock(w.b, dbsqlc.InsertBlockParams{ObservationID: obsB.ID, Kind: "text", State: "live", Width: "full", Body: []byte(`{}`), CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	runIn := func(workspaceID string) pgtype.UUID {
		return pgUUID(t, rawScalar[string](t, raw, `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ($1, 'ask', 'ask', 'user', $2, 'Ada', 'user') RETURNING id::text`, workspaceID, w.user))
	}
	runA, runB := runIn(w.aID), runIn(w.bID)

	pin := func(ctx context.Context, run, observation, block pgtype.UUID) error {
		_, err := q.InsertPlacementPin(ctx, dbsqlc.InsertPlacementPinParams{RunID: run, EvidenceID: "e1", RefKind: "observation", RefID: observation, BlockID: block, PlacedByID: w.user})
		return err
	}
	if err := pin(w.b, runB, obsB.ID, blockB.ID); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM run_outputs WHERE kind = 'placement'`); got != w.bID {
		t.Errorf("a pin made in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM run_outputs WHERE kind = 'placement'`); n != 0 {
		t.Errorf("workspace A sees %d pins of workspace B", n)
	}
	if err := pin(w.a, runB, obsA.ID, blockA.ID); err == nil {
		t.Error("a pin of workspace A naming workspace B's run was accepted")
	}
	if err := pin(w.a, runA, obsA.ID, blockA.ID); err != nil {
		t.Errorf("workspace A pins its own block: %v", err)
	}
}

func TestDeletingAnObservationKeepsItsRunAndMarksTheRunRestrictedInAnAdminsOnlyFolder(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	for _, in := range []struct {
		name        string
		ctx         context.Context
		workspaceID string
		owner       bool
	}{{"through the app role in workspace B", w.b, w.bID, false}, {"on the owner path", w.a, w.aID, true}} {
		ops := folderIn(in.ctx, t, q, "Admins "+in.name)
		raw.Exec(t, `UPDATE folders SET admins_only = true WHERE id = $1`, ops.ID)
		obs := observationIn(in.ctx, t, q, ops.ID, w.user, "Outage")
		run := rawScalar[string](t, raw, `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ($1, 'investigate', 'ask', 'user', $2, 'Ada', 'user') RETURNING id::text`, in.workspaceID, w.user)
		raw.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body) VALUES ($1, $2, 1, 'block', 'observation', $3, '{}')`, in.workspaceID, run, obs.ID)
		raw.Exec(t, `UPDATE runs SET observation_id = $2 WHERE id = $1`, run, obs.ID)

		remove := func(queries *dbsqlc.Queries, ctx context.Context) (int64, error) {
			return queries.DeleteObservation(ctx, obs.ID)
		}
		var n int64
		var err error
		if in.owner {
			err = raw.InOwnerTx(t.Context(), func(owner *dbsqlc.Queries) error {
				n, err = remove(owner, t.Context())
				return err
			})
		} else {
			n, err = remove(q, in.ctx)
		}
		if err != nil || n != 1 {
			t.Fatalf("deleting the observation %s removed %d rows, %v", in.name, n, err)
		}
		if got := rawScalar[bool](t, raw, `SELECT read_restricted FROM runs WHERE id = $1`, run); !got {
			t.Errorf("the run of an observation in an admins-only folder is not restricted after the delete %s", in.name)
		}
		if got := rawScalar[bool](t, raw, `SELECT observation_id IS NULL FROM runs WHERE id = $1`, run); !got {
			t.Errorf("the run still names the deleted observation %s", in.name)
		}
	}
}
