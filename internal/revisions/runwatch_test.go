package revisions

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestManyRunsAreReadableExactlyAsEachOneIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, ed := w.user("Ada", auth.RoleEditor), w.user("Ed", auth.RoleEditor)
	admins := []auth.Principal{w.user("Ann", auth.RoleAdmin), w.superuser("Root")}
	shared, secret := w.observation(pgtype.UUID{}, ada), w.observation(w.restrictedFolder(ada), ada)
	deleted := w.observation(pgtype.UUID{}, ada)
	investigate := func(observation pgtype.UUID) pgtype.UUID {
		var id pgtype.UUID
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, observation_id)
			VALUES ('00000000-0000-0000-0000-000000000001', 'investigate', 'ask', 'user', $1, 'Ada', 'user', $2) RETURNING id`, ada.ID, observation).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ids := []pgtype.UUID{investigate(shared), investigate(secret), investigate(deleted), mustUUID(t, w.ask(ada, "Why is checkout slow?")), w.observation(pgtype.UUID{}, ada)}
	w.d.Exec(t, `UPDATE observations SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = $2, deleted_by_name = 'Ada' WHERE id = $1`, deleted, ada.ID)
	for _, by := range append(admins, ada, ed) {
		together, err := w.svc.MayReadRuns(t.Context(), by, append(ids, ids...))
		if err != nil {
			t.Fatal(err)
		}
		for i, id := range ids {
			_, _, err := w.svc.pageOf(t.Context(), by, id).resolve(id)
			if alone := err == nil; together[id] != alone {
				t.Errorf("%s reads run %d together: %t, alone: %t", by.Name, i, together[id], alone)
			}
		}
		if want := by.Name != "Ed"; !together[ids[0]] || together[ids[1]] != want {
			t.Errorf("%s reads the shared run: %t, the secret one: %t", by.Name, together[ids[0]], together[ids[1]])
		}
	}
}

func TestOnlyAReaderOfTheRunMayWatchItAndARedactedOneGetsNoText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, vic, root := w.user("Ada", auth.RoleEditor), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	private := mustUUID(t, w.ask(ada, "Why is checkout slow?"))
	revise := mustUUID(t, w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": w.dashboard("Checkout", pgtype.UUID{}).String()})["id"].(string))

	watch := func(by auth.Principal, id pgtype.UUID) (WatchedRun, error) {
		t.Helper()
		opened, err := w.svc.OpenRun(t.Context(), by, id)
		again, againErr := w.svc.RecheckRun(t.Context(), by, id)
		if opened != again || !errors.Is(againErr, err) {
			t.Errorf("%s opens %+v, %v but the check says %+v, %v", by.Name, opened, err, again, againErr)
		}
		if may, mayErr := w.svc.MayReadRuns(t.Context(), by, []pgtype.UUID{id}); mayErr != nil || may[id] != (err == nil) {
			t.Errorf("%s opens with %v but may read the run: %v, %v", by.Name, err, may, mayErr)
		}
		return opened, err
	}
	for _, by := range []auth.Principal{ada, root} {
		if got, err := watch(by, private); err != nil || got != (WatchedRun{State: StateQueued, ShowsText: true}) {
			t.Errorf("%s watches the private run as %+v, %v", by.Name, got, err)
		}
	}
	if got, err := watch(vic, private); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("another user watches the private run: %+v, %v", got, err)
	}
	if got, err := watch(vic, revise); err != nil || got.ShowsText {
		t.Errorf("a redacted reader watches as %+v, %v", got, err)
	}
	w.d.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, revise)
	if got, err := watch(vic, revise); !errors.Is(err, ErrRequestNotFound) {
		t.Errorf("a reader still watches a run that read Admin-only data: %+v, %v", got, err)
	}
	if got, err := watch(ada, revise); err != nil || !got.ShowsText {
		t.Errorf("the requester watches as %+v, %v", got, err)
	}
}
