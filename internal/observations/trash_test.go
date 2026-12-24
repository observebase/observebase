package observations_test

import (
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/workspace"
)

func TestADeletedObservationWaitsInTheTrashUntilItsDeleterRestoresIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "other", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	w.user(t, "root", auth.RoleAdmin)
	o := w.create(t, ed, w.general, "Incident", textBlock("what happened"), panelBlock(errorsPanel))
	w.publish(t, "ed", o.ID)
	path := "/api/v1/observations/" + o.ID

	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, path, ""), http.StatusNoContent)
	wantError(t, w.api.do(t, "ed", http.MethodGet, path, ""), 404, "not_found", "observation not found")
	wantError(t, w.api.do(t, "ed", http.MethodGet, path+"/rcas/1", ""), 404, "not_found", "")
	wantError(t, w.api.do(t, "ed", http.MethodDelete, path, ""), 404, "not_found", "observation not found")
	if got := decode[struct {
		Observations []map[string]any `json:"observations"`
	}](t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations", "")).Observations; len(got) != 0 {
		t.Errorf("the list still shows the deleted observation: %v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.deleted'`, o.ID); n != 1 {
		t.Errorf("deleted events = %d", n)
	}
	if by := w.text(t, `SELECT deleted_by_kind || ':' || deleted_by_name FROM observations WHERE id = $1`, o.ID); by != "user:ed" {
		t.Errorf("deleted by %q", by)
	}

	wantError(t, w.api.do(t, "vi", http.MethodPost, path+"/restore", ""), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "other", http.MethodPost, path+"/restore", ""), 403, "forbidden_role", "")
	rec := w.api.do(t, "ed", http.MethodPost, path+"/restore", "")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[struct {
		Observation struct {
			Title string `json:"title"`
		} `json:"observation"`
	}](t, rec).Observation; got.Title != "Incident" {
		t.Errorf("restored = %s", rec.Body)
	}
	if blocks := w.blocks(t, "ed", o.ID); len(blocks) != 2 {
		t.Errorf("restored with %d blocks, want 2", len(blocks))
	}
	wantStatus(t, w.api.do(t, "vi", http.MethodGet, path+"/rcas/1", ""), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.undeleted'`, o.ID); n != 1 {
		t.Errorf("undeleted events = %d", n)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/restore", ""), 404, "not_found", "observation not found")

	wantStatus(t, w.api.do(t, "root", http.MethodDelete, path, ""), http.StatusNoContent)
	if err := w.svc.Purge(ctxAs(t, ed), ed, id(t, o.ID)); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM observations WHERE id = $1`, o.ID) + w.count(t, `SELECT count(*) FROM observation_blocks WHERE observation_id = $1`, o.ID) + w.count(t, `SELECT count(*) FROM observation_rcas WHERE observation_id = $1`, o.ID); n != 0 {
		t.Errorf("%d rows outlived the purge", n)
	}
	if err := w.svc.Purge(ctxAs(t, ed), ed, id(t, o.ID)); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("a second purge = %v", err)
	}
}

func TestAnObservationInAFolderTheCallerCannotSeeAnswersNotFoundFromTheTrash(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	other := w.user(t, "other", auth.RoleEditor)
	personal := w.uuid(t, `SELECT id FROM folders WHERE personal AND owner_id = $1`, ed.ID)
	o := w.create(t, ed, personal, "Private")
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+o.ID, ""), http.StatusNoContent)
	wantError(t, w.api.do(t, "other", http.MethodPost, "/api/v1/observations/"+o.ID+"/restore", ""), 404, "not_found", "observation not found")
	if err := w.svc.Purge(ctxAs(t, other), other, id(t, o.ID)); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("a stranger's purge = %v", err)
	}
	wantError(t, w.api.do(t, "other", http.MethodPost, "/api/v1/observations/"+unknownID+"/restore", ""), 404, "not_found", "observation not found")
}

func TestAWithdrawnRevisionComesBackAndItsNumberIsNeverGivenAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Incident", textBlock("what happened"))
	w.publish(t, "ed", o.ID)
	if _, err := w.svc.Resolve(ctxAs(t, ed), ed, id(t, o.ID), "found it"); err != nil {
		t.Fatal(err)
	}
	w.publish(t, "ed", o.ID)
	path := "/api/v1/observations/" + o.ID + "/rcas/2"
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, path, ""), http.StatusNoContent)
	if got := w.api.do(t, "vi", http.MethodGet, "/api/v1/observations/"+o.ID+"/rcas/1", ""); decode[struct {
		RCA rcaJSON `json:"rca"`
	}](t, got).RCA.State != "published" {
		t.Errorf("with 2 withdrawn, revision 1 reads %s", got.Body)
	}
	if third := w.publish(t, "ed", o.ID); third.Revision != 3 {
		t.Errorf("the next publish took revision %d, want 3", third.Revision)
	}

	wantError(t, w.api.do(t, "vi", http.MethodPost, path+"/restore", ""), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/rcas/3/restore", ""), 404, "not_found", "RCA revision not found")
	rec := w.api.do(t, "ed", http.MethodPost, path+"/restore", "")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[struct {
		RCA rcaJSON `json:"rca"`
	}](t, rec).RCA; got.Revision != 2 || got.State != "superseded" {
		t.Errorf("restored = %s", rec.Body)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1 AND type = 'observation.rca_undeleted'`, o.ID); n != 1 {
		t.Errorf("rca undeleted events = %d", n)
	}

	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, path, ""), http.StatusNoContent)
	rca := w.uuid(t, `SELECT id FROM observation_rcas WHERE observation_id = $1 AND revision = 2`, o.ID)
	vi := auth.Principal{Kind: auth.KindUser, ID: w.text(t, `SELECT id::text FROM users WHERE name = 'vi'`), Name: "vi", Role: auth.RoleViewer}
	if err := w.svc.PurgeRCA(ctxAs(t, vi), vi, rca); err == nil {
		t.Error("a viewer purged a revision")
	}
	if err := w.svc.PurgeRCA(ctxAs(t, ed), ed, rca); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM observation_rcas WHERE id = $1`, rca); n != 0 {
		t.Errorf("the revision outlived its purge")
	}
}

func TestThePurgeDeletesOnlyWhatOutlivedTheRetention(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	old := w.create(t, ed, w.general, "Old", textBlock("gone"))
	recent := w.create(t, ed, w.general, "Recent")
	kept := w.create(t, ed, w.general, "Kept", textBlock("stays"))
	w.publish(t, "ed", kept.ID)
	if _, err := w.svc.Resolve(ctxAs(t, ed), ed, id(t, kept.ID), "found it"); err != nil {
		t.Fatal(err)
	}
	w.publish(t, "ed", kept.ID)
	for _, o := range []string{old.ID, recent.ID} {
		wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+o, ""), http.StatusNoContent)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+kept.ID+"/rcas/1", ""), http.StatusNoContent)
	w.db.Exec(t, `UPDATE observations SET deleted_at = now() - interval '31 days' WHERE id = $1`, old.ID)
	w.db.Exec(t, `UPDATE observation_rcas SET deleted_at = now() - interval '31 days' WHERE observation_id = $1 AND revision = 1`, kept.ID)

	if err := w.svc.PurgeTrash(t.Context(), time.Now().Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM observations WHERE id = $1`, old.ID) + w.count(t, `SELECT count(*) FROM observation_blocks WHERE observation_id = $1`, old.ID); n != 0 {
		t.Errorf("%d rows of the expired observation outlived the purge", n)
	}
	if n := w.count(t, `SELECT count(*) FROM observations WHERE id = $1 AND deleted_at IS NOT NULL`, recent.ID); n != 1 {
		t.Errorf("the recent observation left the trash early")
	}
	if n := w.count(t, `SELECT count(*) FROM observation_rcas WHERE observation_id = $1`, kept.ID); n != 1 {
		t.Errorf("%d revisions kept, want only revision 2", n)
	}
}

func TestThePurgeDeletesAnObservationWhoseDiscussionHasAnAgentThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Discussed")
	w.db.Exec(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ($1, 'observation', $2, 'shared') ON CONFLICT DO NOTHING`, workspace.DefaultID, o.ID)
	root := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body)
		SELECT $1, c.id, 'message', 'user', $2, 'ed', 'Why?' FROM conversations c WHERE c.observation_id = $3 AND c.visibility = 'shared' RETURNING id`, workspace.DefaultID, ed.ID, o.ID)
	run := w.uuid(t, `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, conversation_id, thread_id, message_id, input)
		SELECT $1, 'investigate', 'ask', 'user', $2, 'ed', 'user', 'succeeded', m.conversation_id, m.id, m.id, '{}' FROM messages m WHERE m.id = $3 RETURNING id`, workspace.DefaultID, ed.ID, root)
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+o.ID, ""), http.StatusNoContent)
	if err := w.svc.Purge(ctxAs(t, ed), ed, id(t, o.ID)); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND conversation_id IS NULL AND thread_id IS NULL`, run); n != 1 {
		t.Errorf("%d runs kept outside a chat, want the discussion's run", n)
	}
}

func TestTheTrashRefusesWhatTheCallerMayNotDoAndWhatDoesNotExist(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	vi := w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Incident", textBlock("what happened"))
	w.publish(t, "ed", o.ID)
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+o.ID, ""), http.StatusNoContent)
	if err := w.svc.Purge(ctxAs(t, vi), vi, id(t, o.ID)); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("a viewer's purge = %v", err)
	}
	for _, revision := range []int{0, -1, math.MaxInt32 + 1} {
		if _, err := w.svc.UndeleteRCA(ctxAs(t, ed), ed, id(t, o.ID), revision); !errors.Is(err, observations.ErrRevisionNotFound) {
			t.Errorf("restoring revision %d = %v", revision, err)
		}
	}
	if err := w.svc.PurgeRCA(ctxAs(t, ed), ed, id(t, unknownID)); !errors.Is(err, observations.ErrRevisionNotFound) {
		t.Errorf("purging an unknown revision = %v", err)
	}
}

func TestThePurgeReportsAnExpiredListItCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	cutoff := time.Now()
	w.db.Exec(t, `ALTER TABLE observation_rcas RENAME TO observation_rcas_gone`)
	if err := w.svc.PurgeTrash(t.Context(), cutoff); err == nil {
		t.Error("a purge that cannot list revisions reported nothing")
	}
}

func TestThePurgeReportsAnExpiredObservationListItCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	cutoff := time.Now()
	w.db.Exec(t, `ALTER TABLE observations RENAME TO observations_gone`)
	if err := w.svc.PurgeTrash(t.Context(), cutoff); err == nil {
		t.Error("a purge that cannot list observations reported nothing")
	}
}
