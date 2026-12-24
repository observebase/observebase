package revisions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/pkg/spec"
)

const minimalSpec = `{"specVersion":"0","title":"Minimal","time":{"from":"now-15m","to":"now"},"panels":[
 {"id":"p1","type":"stat","title":"Log rows","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"ch","queries":[{"query":"SELECT count() FROM otel_logs"}]}]}`

type specReader struct{ err error }

func (r specReader) VersionSpec(context.Context, pgtype.UUID, int) (*spec.Dashboard, error) {
	if r.err != nil {
		return nil, r.err
	}
	return spec.Parse([]byte(minimalSpec))
}

type panelChecker map[string]bool

func (p panelChecker) HasPanel(_ context.Context, _ pgtype.UUID, _ int, id string) (bool, error) {
	if id == "broken" {
		return false, fmt.Errorf("spec unreadable")
	}
	return p[id], nil
}

func (w *world) restrictedFolder(owner auth.Principal) pgtype.UUID {
	w.t.Helper()
	q := w.d.Queries()
	folder, err := q.CreateFolder(w.t.Context(), dbsqlc.CreateFolderParams{Title: fmt.Sprintf("Private %d", w.n), CreatedByKind: pgtype.Text{String: "user", Valid: true}, CreatedByID: mustUUID(w.t, owner.ID), CreatedByName: pgtype.Text{String: owner.Name, Valid: true}})
	if err != nil {
		w.t.Fatal(err)
	}
	w.n++
	if err := q.InsertFolderPermission(w.t.Context(), dbsqlc.InsertFolderPermissionParams{FolderID: folder.ID, UserID: mustUUID(w.t, owner.ID), Level: "edit"}); err != nil {
		w.t.Fatal(err)
	}
	return folder.ID
}

func TestARevisionNeedsCommentOnAVisibleDashboardAndQueuesUpToTheCap(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada, vic, root := w.user("Ada", auth.RoleCommenter), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	shared := w.dashboard("Checkout", pgtype.UUID{})
	hidden := w.dashboard("Payroll", w.restrictedFolder(root))
	revise := func(dashboard pgtype.UUID, extra map[string]any) map[string]any {
		body := map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": dashboard.String()}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}

	first := w.start(ada, revise(shared, nil))
	if first["intent"] != "apply" || first["base_version"] != 1.0 || first["dashboard_id"] != shared.String() || first["kind"] != "build" {
		t.Errorf("revise = %v", first)
	}
	for _, c := range []struct {
		name string
		by   auth.Principal
		body map[string]any
		code int
		want string
	}{
		{"a viewer", vic, revise(shared, nil), http.StatusForbidden, "forbidden_role"},
		{"a hidden dashboard", ada, revise(hidden, nil), http.StatusNotFound, "not_found"},
		{"an unknown dashboard", ada, revise(pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, nil), http.StatusNotFound, "not_found"},
		{"a future base version", ada, revise(shared, map[string]any{"base_version": 2}), http.StatusNotFound, "not_found"},
		{"a zero base version", ada, revise(shared, map[string]any{"base_version": 0}), http.StatusBadRequest, "invalid_request"},
		{"a panel", ada, revise(shared, map[string]any{"panel_id": "p1"}), http.StatusBadRequest, "invalid_request"},
		{"an observation", ada, revise(shared, map[string]any{"observation_id": shared.String()}), http.StatusBadRequest, "invalid_request"},
		{"as_of", root, revise(shared, map[string]any{"as_of": "2026-01-01T00:00:00Z"}), http.StatusBadRequest, "invalid_request"},
		{"no dashboard", ada, map[string]any{"prompt": "x", "kind": "revise"}, http.StatusBadRequest, "invalid_request"},
		{"a bad dashboard id", ada, map[string]any{"prompt": "x", "kind": "revise", "dashboard_id": "nope"}, http.StatusBadRequest, "invalid_request"},
		{"base_version on an ask", ada, map[string]any{"prompt": "x", "base_version": 1}, http.StatusBadRequest, "invalid_request"},
		{"panel_id on an ask", ada, map[string]any{"prompt": "x", "panel_id": "p1"}, http.StatusBadRequest, "invalid_request"},
		{"an unknown kind", ada, map[string]any{"prompt": "x", "kind": "paint"}, http.StatusBadRequest, "invalid_request"},
	} {
		if got := w.want(c.by, http.MethodPost, "/runs", c.body, c.code); got["code"] != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	for range MaxActive - 1 {
		w.start(ada, revise(shared, map[string]any{"new_chat": true}))
	}
	if got := w.want(ada, http.MethodPost, "/runs", revise(shared, map[string]any{"new_chat": true}), http.StatusTooManyRequests); got["code"] != "too_many_revisions" {
		t.Errorf("a revision past the cap = %v", got)
	}

	listed := w.want(vic, http.MethodGet, "/dashboards/"+shared.String()+"/revisions?limit=2", nil, http.StatusOK)
	revs := listed["revisions"].([]any)
	if len(revs) != 2 || listed["next_cursor"] == nil {
		t.Fatalf("first page = %v", listed)
	}
	if r := revs[0].(map[string]any); r["redacted"] != true || r["prompt"] != "" || r["intent"] != "apply" {
		t.Errorf("another reader sees %v", r)
	}
	next := w.want(vic, http.MethodGet, "/dashboards/"+shared.String()+"/revisions?limit=50&cursor="+listed["next_cursor"].(string), nil, http.StatusOK)
	if got := len(next["revisions"].([]any)); got != MaxActive-2 || next["next_cursor"] != nil {
		t.Errorf("second page holds %d, next %v", got, next["next_cursor"])
	}
	w.want(vic, http.MethodGet, "/dashboards/"+shared.String()+"/revisions?cursor=bad", nil, http.StatusBadRequest)

	path := "/dashboards/" + shared.String() + "/revisions/" + first["id"].(string)
	mine := w.want(ada, http.MethodGet, path, nil, http.StatusOK)["revision"].(map[string]any)
	if mine["prompt"] != "Add a latency panel" || mine["redacted"] != false || fmt.Sprint(mine["allowed_actions"]) != "[cancel pin archive]" {
		t.Errorf("the requester reads %v", mine)
	}
	w.want(ada, http.MethodGet, "/dashboards/"+shared.String()+"/revisions/"+hidden.String(), nil, http.StatusNotFound)
	unknown := w.want(ada, http.MethodGet, "/dashboards/"+pgtype.UUID{Bytes: [16]byte{2}, Valid: true}.String()+"/revisions", nil, http.StatusNotFound)
	secret := w.want(ada, http.MethodGet, "/dashboards/"+hidden.String()+"/revisions", nil, http.StatusNotFound)
	if fmt.Sprint(unknown) != fmt.Sprint(secret) {
		t.Errorf("a hidden dashboard answers %v, an unknown one %v", secret, unknown)
	}
	if got := w.want(root, http.MethodGet, "/dashboards/"+hidden.String()+"/revisions", nil, http.StatusOK)["revisions"].([]any); len(got) != 0 {
		t.Errorf("an empty dashboard lists %v", got)
	}
}

func TestASuggestionChecksTheDraftAndIsReadOnlyByItsRequester(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithSpecs(specReader{}))
	ed, other, com := w.user("Ed", auth.RoleEditor), w.user("Other", auth.RoleEditor), w.user("Com", auth.RoleCommenter)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	path := "/dashboards/" + dash.String() + "/suggestions"
	body := func(panel string, extra map[string]any) map[string]any {
		out := map[string]any{"version": 1, "panel_id": panel, "prompt": "Show errors too"}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	for _, c := range []struct {
		name string
		by   auth.Principal
		body any
		code int
		want string
	}{
		{"a commenter", com, body("p1", nil), http.StatusForbidden, "forbidden_role"},
		{"no version", ed, map[string]any{"panel_id": "p1", "prompt": "x"}, http.StatusBadRequest, "invalid_request"},
		{"version zero", ed, body("p1", map[string]any{"version": 0}), http.StatusBadRequest, "invalid_request"},
		{"a bad panel id", ed, body("", nil), http.StatusBadRequest, "invalid_request"},
		{"an empty prompt", ed, body("p1", map[string]any{"prompt": " "}), http.StatusBadRequest, "invalid_request"},
		{"a panel array", ed, body("p1", map[string]any{"panel": []int{1}}), http.StatusBadRequest, "invalid_request"},
		{"an unlisted model", ed, body("p1", map[string]any{"model": "gpt"}), http.StatusBadRequest, CodeModelNotAllowed},
		{"an unknown panel", ed, body("p9", nil), http.StatusUnprocessableEntity, "unknown_panel"},
		{"a future version", ed, body("p1", map[string]any{"version": 3}), http.StatusNotFound, "not_found"},
		{"a draft with another id", ed, body("p1", map[string]any{"panel": map[string]any{"id": "p2"}}), http.StatusUnprocessableEntity, "invalid_spec"},
		{"an invalid draft", ed, body("p1", map[string]any{"panel": map[string]any{"id": "p1", "type": "stat", "gridPos": map[string]any{"x": 0, "y": 0, "w": 6, "h": 4}, "bogus": true}}), http.StatusUnprocessableEntity, "invalid_spec"},
		{"a huge draft", ed, body("p1", map[string]any{"panel": map[string]any{"id": "p1", "title": strings.Repeat("t", MaxDraftBytes)}}), http.StatusRequestEntityTooLarge, "too_large"},
	} {
		if got := w.want(c.by, http.MethodPost, path, c.body, c.code); got["code"] != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}

	draft := json.RawMessage(`{"id":"p1","type":"stat","title":"Log rows and errors","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"ch","queries":[{"query":"SELECT count() FROM otel_logs"}]}`)
	first := w.want(ed, http.MethodPost, path, body("p1", map[string]any{"panel": draft}), http.StatusAccepted)["suggestion"].(map[string]any)
	if first["state"] != "queued" || first["panel_id"] != "p1" || first["base_version"] != 1.0 || first["panel"] != nil {
		t.Errorf("suggestion = %v", first)
	}
	second := w.want(ed, http.MethodPost, path, body("p1", map[string]any{"panel": nil}), http.StatusAccepted)["suggestion"].(map[string]any)
	if got := w.want(ed, http.MethodPost, path, body("p1", nil), http.StatusTooManyRequests); got["code"] != "too_many_suggestions" {
		t.Errorf("a third suggestion = %v", got)
	}

	held := w.claim(builtin)
	if held.Request.ID != first["id"] || held.Request.Intent != IntentSuggest {
		t.Fatalf("claimed %+v", held.Request)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Suggestion: draft}); err != nil {
		t.Fatal(err)
	}
	held = w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Suggestion: json.RawMessage(`"no"`)}); err != nil {
		t.Fatal(err)
	}
	done := w.want(ed, http.MethodGet, path+"/"+first["id"].(string), nil, http.StatusOK)["suggestion"].(map[string]any)
	if done["state"] != "succeeded" || done["panel"].(map[string]any)["title"] != "Log rows and errors" {
		t.Errorf("the finished suggestion = %v", done)
	}
	failed := w.want(ed, http.MethodGet, path+"/"+second["id"].(string), nil, http.StatusOK)["suggestion"].(map[string]any)
	if failed["state"] != "failed" || failed["failure_code"] != string(FailureNoSuggestion) || failed["error"] != noSuggestionMessage {
		t.Errorf("a suggestion without a panel = %v", failed)
	}
	for _, action := range []string{"run.start", "run.finish"} {
		if got := w.d.AuditEvents(t, action); len(got) != 2 || got[0].TargetID != first["id"] || got[0].Data["intent"] != "suggest" {
			t.Errorf("%s events of two suggestions = %+v", action, got)
		}
	}
	var listed int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM activity WHERE target_kind = 'run'`).Scan(&listed); err != nil || listed != 0 {
		t.Errorf("%d activity rows of suggestions, %v; want none", listed, err)
	}
	w.want(other, http.MethodGet, path+"/"+first["id"].(string), nil, http.StatusNotFound)
	w.want(ed, http.MethodGet, path+"/"+dash.String(), nil, http.StatusNotFound)
}
