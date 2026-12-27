package revisions

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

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
		if may, mayErr := w.svc.MayReadWholeRun(t.Context(), by, id); mayErr != nil || may != opened.ShowsText {
			t.Errorf("%s opens %+v but may read the whole run: %v, %v", by.Name, opened, may, mayErr)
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
