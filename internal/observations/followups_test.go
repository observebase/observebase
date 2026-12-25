package observations_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

type followUpList struct {
	FollowUps []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Owner *struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"owner"`
		DoneAt *string `json:"done_at"`
	} `json:"follow_ups"`
}

func (w *world) followUps(t *testing.T, as, method, path, body string, status int) followUpList {
	t.Helper()
	rec := w.api.do(t, as, method, path, body)
	wantStatus(t, rec, status)
	return decode[followUpList](t, rec)
}

func TestAFollowUpHasAnOwnerAndIsMarkedDone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	vi := w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Incident")
	base := "/api/v1/observations/" + o.ID + "/follow-ups"
	group := w.text(t, `INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', 'Payments') RETURNING id::text`)

	w.followUps(t, "ed", http.MethodPost, base, `{"title":" Alert on disk growth ","owner":{"kind":"user_group","id":"`+group+`"}}`, http.StatusCreated)
	added := w.followUps(t, "ed", http.MethodPost, base, `{"title":"Raise the limit"}`, http.StatusCreated).FollowUps
	if len(added) != 2 || added[0].Title != "Alert on disk growth" || added[0].Owner == nil || added[0].Owner.Kind != "user_group" || added[0].Owner.Name != "Payments" || added[1].Owner != nil || added[1].DoneAt != nil {
		t.Fatalf("follow-ups = %+v", added)
	}
	one := base + "/" + added[1].ID
	owned := w.followUps(t, "ed", http.MethodPatch, one, `{"title":"Raise the memory limit","owner":{"kind":"user","id":"`+vi.ID+`"}}`, http.StatusOK).FollowUps[1]
	if owned.Title != "Raise the memory limit" || owned.Owner == nil || owned.Owner.ID != vi.ID || owned.DoneAt != nil {
		t.Errorf("changed = %+v", owned)
	}
	done := w.followUps(t, "ed", http.MethodPatch, one, `{"done":true}`, http.StatusOK).FollowUps[1]
	if done.DoneAt == nil || done.Owner == nil || done.Title != owned.Title {
		t.Errorf("done = %+v, want the title and the owner kept", done)
	}
	if again := w.followUps(t, "ed", http.MethodPatch, one, `{"done":true}`, http.StatusOK).FollowUps[1]; *again.DoneAt != *done.DoneAt {
		t.Errorf("done a second time moved done_at from %s to %s", *done.DoneAt, *again.DoneAt)
	}
	if open := w.followUps(t, "ed", http.MethodPatch, one, `{"done":false,"owner":null}`, http.StatusOK).FollowUps[1]; open.DoneAt != nil || open.Owner != nil {
		t.Errorf("reopened = %+v", open)
	}
	if told := w.text(t, `SELECT string_agg(data::text, ' ') FROM activity WHERE type = 'observation.follow_up_changed'`); strings.Contains(told, "limit") || !strings.Contains(told, `"change": "done"`) {
		t.Errorf("events = %s", told)
	}

	w.db.Exec(t, `DELETE FROM teams WHERE id = $1`, group)
	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, one, ""), http.StatusNoContent)
	left := w.followUps(t, "vi", http.MethodGet, base, "", http.StatusOK).FollowUps
	if len(left) != 1 || left[0].Owner != nil {
		t.Errorf("left = %+v, want one without the deleted user group", left)
	}
}

func TestAFollowUpIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Incident")
	base := "/api/v1/observations/" + o.ID + "/follow-ups"
	other := "/api/v1/observations/" + w.create(t, ed, w.general, "Another").ID + "/follow-ups/"
	kept := w.followUps(t, "ed", http.MethodPost, base, `{"title":"Keep"}`, http.StatusCreated).FollowUps[0].ID
	const nobody = "0a1b2c3d-0000-4000-8000-000000000000"
	for _, tc := range []struct {
		as, method, path, body string
		status                 int
		code                   string
	}{
		{"vi", http.MethodPost, base, `{"title":"No"}`, http.StatusForbidden, "forbidden_role"},
		{"vi", http.MethodDelete, base + "/" + kept, "", http.StatusForbidden, "forbidden_role"},
		{"ed", http.MethodPost, base, `{"title":" "}`, http.StatusUnprocessableEntity, "invalid_title"},
		{"ed", http.MethodPost, base, `{"title":"No","owner":"me"}`, http.StatusUnprocessableEntity, "invalid_follow_up"},
		{"ed", http.MethodPost, base, `{"title":"No","owner":{"kind":"user","id":"` + nobody + `"}}`, http.StatusUnprocessableEntity, "invalid_follow_up"},
		{"ed", http.MethodPatch, base + "/" + kept, `{"owner":{"kind":"user_group","id":"` + nobody + `"}}`, http.StatusUnprocessableEntity, "invalid_follow_up"},
		{"ed", http.MethodPatch, base + "/" + kept, `{"owner":{"kind":"team","id":"` + nobody + `"}}`, http.StatusUnprocessableEntity, "invalid_follow_up"},
		{"ed", http.MethodPatch, base + "/" + kept, `{"title":""}`, http.StatusUnprocessableEntity, "invalid_title"},
		{"ed", http.MethodPatch, base + "/" + kept, `{}`, http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodPatch, base + "/x", `{}`, http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodDelete, base + "/x", "", http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodPost, base, `{`, http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodPatch, base + "/" + kept, `{`, http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodGet, "/api/v1/observations/x/follow-ups", "", http.StatusBadRequest, "invalid_request"},
		{"ed", http.MethodPatch, other + kept, `{"done":true}`, http.StatusNotFound, "not_found"},
		{"ed", http.MethodDelete, other + kept, "", http.StatusNotFound, "not_found"},
		{"ed", http.MethodGet, "/api/v1/observations/" + nobody + "/follow-ups", "", http.StatusNotFound, "not_found"},
	} {
		rec := w.api.do(t, tc.as, tc.method, tc.path, tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Errorf("%s %s %s = %d %s, want %d %s", tc.method, tc.path, tc.body, rec.Code, rec.Body, tc.status, tc.code)
		}
	}

	w.db.Exec(t, `INSERT INTO observation_follow_ups (workspace_id, observation_id, title) SELECT workspace_id, id, 'more' FROM observations, generate_series(1, 49) WHERE id = $1`, o.ID)
	if rec := w.api.do(t, "ed", http.MethodPost, base, `{"title":"One too many"}`); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "too_many_follow_ups") {
		t.Errorf("the 51st = %d %s", rec.Code, rec.Body)
	}
	if left := w.followUps(t, "vi", http.MethodGet, base, "", http.StatusOK).FollowUps; len(left) != 50 {
		t.Errorf("%d follow-ups are left, want 50", len(left))
	}
}
