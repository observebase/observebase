package annotations_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/logtest"
)

type annotationJSON struct {
	ID            string   `json:"id"`
	DashboardID   *string  `json:"dashboard_id"`
	PanelID       *string  `json:"panel_id"`
	TimeFrom      string   `json:"time_from"`
	TimeTo        *string  `json:"time_to"`
	Text          string   `json:"text"`
	Tags          []string `json:"tags"`
	CreatedBy     *string  `json:"created_by"`
	CreatedByName *string  `json:"created_by_name"`
	Actor         *struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"actor"`
}

type listJSON struct {
	Annotations []annotationJSON `json:"annotations"`
	NextCursor  *string          `json:"next_cursor"`
}

type env struct {
	*world
	api     *client
	svc     *annotations.Service
	logs    *logtest.Capture
	ada     auth.Principal
	bo      auth.Principal
	viewer  auth.Principal
	admin   auth.Principal
	board   pgtype.UUID
	hidden  pgtype.UUID
	boardID string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	w := newWorld(t)
	logger, logs := logtest.New()
	e := &env{world: w, svc: annotations.New(w.db.DB, w.access, annotations.WithPanels(w.dash)), logs: logs}
	e.ada = w.user(t, "ada", auth.RoleEditor)
	e.bo = w.user(t, "bo", auth.RoleEditor)
	e.viewer = w.user(t, "vi", auth.RoleViewer)
	e.admin = w.user(t, "root", auth.RoleAdmin)
	e.board = w.dashboard(t, e.ada, w.general, "Checkout")
	e.boardID = e.board.String()
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	e.hidden = w.dashboard(t, e.admin, secret, "Hidden")
	e.api = newClient(annotations.NewHandler(e.svc, logger).Register)
	for name, p := range map[string]auth.Principal{"ada": e.ada, "bo": e.bo, "viewer": e.viewer, "admin": e.admin} {
		e.api.as(name, p)
	}
	return e
}

func (e *env) create(t *testing.T, as, body string) annotationJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodPost, "/api/v1/annotations", body)
	wantStatus(t, rec, http.StatusCreated)
	got := decode[annotationJSON](t, rec)
	if rec.Header().Get("Location") != "/api/v1/annotations/"+got.ID {
		t.Errorf("location = %q", rec.Header().Get("Location"))
	}
	return got
}

func TestAnEditorAnnotatesAPanelOfADashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	got := e.create(t, "ada", `{"dashboard_id":"`+e.boardID+`","panel_id":"note","time_from":"2024-03-01T10:00:00+02:00","time_to":"2024-03-01T09:00:00Z","text":"  Deploy\n v2  ","tags":["deploy","deploy","v2"]}`)
	if got.DashboardID == nil || *got.DashboardID != e.boardID || got.PanelID == nil || *got.PanelID != "note" ||
		got.TimeFrom != "2024-03-01T08:00:00Z" || got.TimeTo == nil || *got.TimeTo != "2024-03-01T09:00:00Z" ||
		got.Text != "Deploy\n v2" || strings.Join(got.Tags, ",") != "deploy,v2" ||
		got.CreatedBy == nil || *got.CreatedBy != e.ada.ID || got.CreatedByName == nil || *got.CreatedByName != "ada" || got.Actor == nil || got.Actor.ID != e.ada.ID {
		t.Errorf("created = %+v", got)
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'annotation.created' AND target_id = $1 AND dashboard_id = $2 AND data->>'title' = 'Deploy v2' AND data->>'panel_id' = 'note'`, got.ID, e.boardID); n != 1 {
		t.Errorf("activity rows = %d", n)
	}
	record := e.logs.Find(t, "created an annotation")
	if record["annotation_id"] != got.ID || record["dashboard_id"] != e.boardID {
		t.Errorf("log = %v", record)
	}
}

func TestAGeneralAnnotationNeedsAnEditorRoleAndDefaultsItsTime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	before := time.Now().Add(-time.Second)
	got := e.create(t, "ada", `{"text":"maintenance window"}`)
	from, err := time.Parse(time.RFC3339Nano, got.TimeFrom)
	if err != nil || from.Before(before) || got.DashboardID != nil || got.PanelID != nil || got.TimeTo != nil || got.Tags == nil {
		t.Errorf("created = %+v", got)
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'annotation.created' AND dashboard_id IS NULL`); n != 1 {
		t.Errorf("activity rows = %d", n)
	}
	rec := e.api.do(t, "viewer", http.MethodPost, "/api/v1/annotations", `{"text":"x"}`)
	got403 := decode[map[string]any](t, rec)
	if rec.Code != http.StatusForbidden || got403["code"] != "forbidden_role" || got403["needed_role"] != "editor" {
		t.Errorf("viewer = %d %s", rec.Code, rec.Body)
	}
}

func TestAViewerCannotAnnotateAVisibleDashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.api.do(t, "viewer", http.MethodPost, "/api/v1/annotations", `{"dashboard_id":"`+e.boardID+`","text":"x"}`)
	got := decode[map[string]any](t, rec)
	if rec.Code != http.StatusForbidden || got["code"] != "forbidden_role" || got["needed_access"] != "edit" || got["folder_title"] != "General" {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestAHiddenDashboardAnswersLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	unknown := "0190a5c0-0000-7000-8000-00000000abcd"
	for _, id := range []string{e.hidden.String(), unknown} {
		wantError(t, e.api.do(t, "ada", http.MethodPost, "/api/v1/annotations", `{"dashboard_id":"`+id+`","text":"x"}`), 404, "not_found", "dashboard not found")
		wantError(t, e.api.do(t, "ada", http.MethodGet, "/api/v1/annotations?dashboard_id="+id, ""), 404, "not_found", "dashboard not found")
	}
	note := e.create(t, "admin", `{"dashboard_id":"`+e.hidden.String()+`","text":"secret"}`)
	wantError(t, e.api.do(t, "ada", http.MethodPatch, "/api/v1/annotations/"+note.ID, `{"text":"y"}`), 404, "not_found", "annotation not found")
	wantError(t, e.api.do(t, "ada", http.MethodDelete, "/api/v1/annotations/"+note.ID, ""), 404, "not_found", "annotation not found")
	list := decode[listJSON](t, e.api.do(t, "admin", http.MethodGet, "/api/v1/annotations?dashboard_id="+e.hidden.String(), ""))
	if len(list.Annotations) != 1 || list.Annotations[0].Text != "secret" {
		t.Errorf("admin list = %+v", list)
	}
}

func TestACreateIsRefusedForInvalidInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	d := `"dashboard_id":"` + e.boardID + `",`
	cases := []struct {
		body   string
		status int
		code   string
	}{
		{`{"dashboard_id":"nope","text":"x"}`, 400, "invalid_request"},
		{`{"text":"x","extra":1}`, 400, "invalid_request"},
		{`{"text":"   "}`, 422, "invalid_text"},
		{`{"text":"` + strings.Repeat("a", annotations.MaxTextRunes+1) + `"}`, 422, "invalid_text"},
		{`{"text":"x","panel_id":"note"}`, 422, "invalid_panel_id"},
		{`{` + d + `"text":"x","panel_id":"bad\u0000id"}`, 422, "invalid_panel_id"},
		{`{` + d + `"text":"x","panel_id":"gone"}`, 422, "unknown_panel"},
		{`{"text":"x","time_from":"yesterday"}`, 422, "invalid_time"},
		{`{"text":"x","time_to":"2024-13-01T00:00:00Z"}`, 422, "invalid_time"},
		{`{"text":"x","time_from":"1969-12-31T23:59:59Z"}`, 422, "invalid_time"},
		{`{"text":"x","time_from":"2024-03-01T00:00:00Z","time_to":"2024-02-01T00:00:00Z"}`, 422, "invalid_time"},
		{`{"text":"x","time_from":"2024-03-01T00:00:00Z","time_to":"2100-01-01T00:00:00Z"}`, 422, "invalid_time"},
		{`{"text":"x","tags":["Upper"]}`, 422, "invalid_tags"},
		{`{"text":"x","tags":["a","b","c","d","e","f","g","h","i","j","k"]}`, 422, "invalid_tags"},
	}
	for _, c := range cases {
		wantError(t, e.api.do(t, "ada", http.MethodPost, "/api/v1/annotations", c.body), c.status, c.code, "")
	}
	if n := e.count(t, `SELECT count(*) FROM annotations`); n != 0 {
		t.Errorf("%d annotations written", n)
	}
}

func TestOnlyTheCreatorOrAnAdminChangesAnAnnotation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	note := e.create(t, "ada", `{"dashboard_id":"`+e.boardID+`","text":"first","tags":["a"]}`)
	path := "/api/v1/annotations/" + note.ID
	wantError(t, e.api.do(t, "bo", http.MethodPatch, path, `{"text":"mine"}`), 403, "not_creator", annotations.ErrNotCreator.Error())
	wantError(t, e.api.do(t, "bo", http.MethodDelete, path, ""), 403, "not_creator", annotations.ErrNotCreator.Error())

	updated := decode[annotationJSON](t, e.api.do(t, "ada", http.MethodPatch, path, `{"text":"second","tags":["b","c"]}`))
	if updated.Text != "second" || strings.Join(updated.Tags, ",") != "b,c" || updated.CreatedByName == nil || *updated.CreatedByName != "ada" {
		t.Errorf("updated = %+v", updated)
	}
	same := e.api.do(t, "admin", http.MethodPatch, path, `{"text":"second"}`)
	if got := decode[annotationJSON](t, same); same.Code != 200 || got.Text != "second" {
		t.Errorf("unchanged = %d %s", same.Code, same.Body)
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'annotation.updated' AND target_id = $1 AND data->'tags' = '["b","c"]'`, note.ID); n != 1 {
		t.Errorf("one update is recorded, the unchanged one is not: %d", n)
	}
	wantStatus(t, e.api.do(t, "admin", http.MethodDelete, path, ""), http.StatusNoContent)
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'annotation.deleted' AND target_id = $1 AND data->>'title' = 'second'`, note.ID); n != 1 {
		t.Errorf("delete activity rows = %d", n)
	}
	wantError(t, e.api.do(t, "admin", http.MethodDelete, path, ""), 404, "not_found", "annotation not found")
	wantError(t, e.api.do(t, "admin", http.MethodPatch, path, `{"text":"x"}`), 404, "not_found", "annotation not found")
}

func TestAnUpdateIsRefusedForInvalidInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	note := e.create(t, "ada", `{"text":"first"}`)
	path := "/api/v1/annotations/" + note.ID
	wantError(t, e.api.do(t, "ada", http.MethodPatch, path, `{}`), 422, "invalid_request", "give text, tags or both to change")
	wantError(t, e.api.do(t, "ada", http.MethodPatch, path, `{"text":""}`), 422, "invalid_text", "")
	wantError(t, e.api.do(t, "ada", http.MethodPatch, path, `{"tags":["-x"]}`), 422, "invalid_tags", annotations.MessageInvalidTags)
	wantError(t, e.api.do(t, "ada", http.MethodPatch, "/api/v1/annotations/nope", `{"text":"x"}`), 400, "invalid_request", "id must be a UUID")
	wantError(t, e.api.do(t, "ada", http.MethodPatch, path, `[]`), 400, "invalid_request", "")
	wantError(t, e.api.do(t, "ada", http.MethodDelete, "/api/v1/annotations/nope", ""), 400, "invalid_request", "id must be a UUID")
}

func TestTheListFiltersByDashboardWindowAndTagsAndPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i, at := range []string{"2024-03-01T01:00:00Z", "2024-03-01T02:00:00Z", "2024-03-01T03:00:00Z"} {
		tags := `["deploy"]`
		if i == 1 {
			tags = `["incident"]`
		}
		e.create(t, "ada", `{"dashboard_id":"`+e.boardID+`","time_from":"`+at+`","text":"n`+at[11:13]+`","tags":`+tags+`}`)
	}
	e.create(t, "ada", `{"time_from":"2024-03-01T04:00:00Z","text":"general"}`)

	general := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations?from=2024-01-01T00:00:00Z", ""))
	if len(general.Annotations) != 1 || general.Annotations[0].Text != "general" || general.NextCursor != nil {
		t.Errorf("without a dashboard only general annotations are listed: %+v", general)
	}
	base := "/api/v1/annotations?dashboard_id=" + e.boardID + "&limit=2"
	first := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, base, ""))
	if len(first.Annotations) != 2 || first.Annotations[0].Text != "general" || first.Annotations[1].Text != "n03" || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, base+"&cursor="+*first.NextCursor, ""))
	if len(second.Annotations) != 2 || second.Annotations[0].Text != "n02" || second.Annotations[1].Text != "n01" || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
	tagged := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations?dashboard_id="+e.boardID+"&tags=incident,x", ""))
	if len(tagged.Annotations) != 1 || tagged.Annotations[0].Text != "n02" {
		t.Errorf("tagged = %+v", tagged)
	}
	window := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations?dashboard_id="+e.boardID+"&from=2024-03-01T01:30:00Z&to=2024-03-01T02:30:00Z", ""))
	if len(window.Annotations) != 1 || window.Annotations[0].Text != "n02" {
		t.Errorf("window = %+v", window)
	}
}

func TestTheListRefusesBadParameters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for target, message := range map[string]string{
		"?limit=0":        "",
		"?dashboard_id=x": "dashboard_id must be a UUID",
		"?from=today":     "from must be an RFC 3339 time",
		"?to=today":       "to must be an RFC 3339 time",
		"?tags=A":         annotations.MessageInvalidTags,
		"?cursor=%21%21":  "cursor is not valid",
		"?from=2024-03-02T00:00:00Z&to=2024-03-01T00:00:00Z": "to must not be before from",
	} {
		wantError(t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations"+target, ""), 400, "invalid_request", message)
	}
}

func TestAccessFollowsTheDashboardOrTheCallersGeneralLevel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := ctxAs(t, e.ada)
	onBoard, err := e.svc.Create(ctx, e.ada, annotations.CreateInput{DashboardID: e.board, Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	general, err := e.svc.Create(ctx, e.ada, annotations.CreateInput{Text: "y"})
	if err != nil {
		t.Fatal(err)
	}
	id := func(s string) pgtype.UUID {
		var u pgtype.UUID
		if err := u.Scan(s); err != nil {
			t.Fatal(err)
		}
		return u
	}
	dash, abilities, err := e.svc.Access(ctx, e.viewer, id(onBoard.ID))
	if err != nil || dash != e.board || !abilities.View || abilities.Edit {
		t.Errorf("viewer on board = %v %+v %v", dash, abilities, err)
	}
	dash, abilities, err = e.svc.Access(ctx, e.ada, id(general.ID))
	if err != nil || dash.Valid || !abilities.Edit {
		t.Errorf("editor on general = %v %+v %v", dash, abilities, err)
	}
	if _, _, err := e.svc.Access(ctx, auth.Principal{ID: "not-a-uuid", Role: auth.RoleAdmin}, id(general.ID)); !errors.Is(err, annotations.ErrNotFound) {
		t.Errorf("a caller with no levels = %v", err)
	}
	hidden, err := e.svc.Create(ctx, e.admin, annotations.CreateInput{DashboardID: e.hidden, Text: "z"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.Access(ctx, e.ada, id(hidden.ID)); !errors.Is(err, annotations.ErrNotFound) {
		t.Errorf("hidden = %v", err)
	}
	if _, _, err := e.svc.Access(ctx, e.ada, id("0190a5c0-0000-7000-8000-00000000abcd")); !errors.Is(err, annotations.ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
}

func TestAKeyMayAnnotateAndIsNamedAsItsAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bot := e.key(t, "deploy-bot", auth.RoleEditor)
	e.api.as("bot", bot)
	got := e.create(t, "bot", `{"dashboard_id":"`+e.boardID+`","text":"deployed"}`)
	if got.Actor == nil || got.Actor.Kind != "service_account" || got.Actor.ID != bot.ID {
		t.Errorf("actor = %+v", got.Actor)
	}
	listed := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations?dashboard_id="+e.boardID, ""))
	if len(listed.Annotations) != 1 || listed.Annotations[0].CreatedByName == nil || *listed.Annotations[0].CreatedByName != "deploy-bot" {
		raw, _ := json.Marshal(listed)
		t.Errorf("listed = %s", raw)
	}
}

func TestADeletedDashboardTakesItsAnnotationsAndAnInsertLosingTheRaceIsNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create(t, "ada", `{"dashboard_id":"`+e.boardID+`","text":"x"}`)
	e.db.Exec(t, `DELETE FROM dashboards WHERE id = $1`, e.board)
	if n := e.count(t, `SELECT count(*) FROM annotations`); n != 0 {
		t.Errorf("%d annotations survive their dashboard", n)
	}
	_, err := annotations.New(e.db.DB, e.access).Create(ctxAs(t, e.admin), e.admin, annotations.CreateInput{DashboardID: e.board, Text: "x"})
	if !errors.Is(err, annotations.ErrNotFound) {
		t.Errorf("create on a deleted dashboard = %v", err)
	}
}

func TestAStoreFailureAnswersInternalWithoutItsText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	note := e.create(t, "ada", `{"text":"x"}`)
	e.db.Exec(t, `ALTER TABLE annotations RENAME TO annotations_gone`)
	for _, c := range []struct{ method, target, body, msg string }{
		{http.MethodGet, "/api/v1/annotations", "", "list annotations"},
		{http.MethodPost, "/api/v1/annotations", `{"text":"x"}`, "create annotation"},
		{http.MethodPatch, "/api/v1/annotations/" + note.ID, `{"text":"y"}`, "update annotation"},
		{http.MethodDelete, "/api/v1/annotations/" + note.ID, "", "delete annotation"},
	} {
		wantError(t, e.api.do(t, "admin", c.method, c.target, c.body), 500, "internal", "internal error")
		e.logs.AssertSafeFailure(t, e.logs.Find(t, c.msg), "internal", "does not exist")
	}
}

func TestAnAnnotationWithoutACreatorIsChangedOnlyByAnAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.uuid(t, `INSERT INTO annotations (workspace_id, dashboard_id, time_from, text, tags) VALUES ('00000000-0000-0000-0000-000000000001', $1, '2024-03-01T00:00:00Z', 'imported', '{}') RETURNING id`, e.board)
	listed := decode[listJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/annotations?dashboard_id="+e.boardID, ""))
	if len(listed.Annotations) != 1 || listed.Annotations[0].Actor != nil || listed.Annotations[0].CreatedBy != nil {
		t.Errorf("listed = %+v", listed)
	}
	path := "/api/v1/annotations/" + id.String()
	wantError(t, e.api.do(t, "ada", http.MethodPatch, path, `{"tags":["x"]}`), 403, "not_creator", "")
	long := strings.Repeat("é", 100)
	got := decode[annotationJSON](t, e.api.do(t, "admin", http.MethodPatch, path, `{"text":"`+long+`"}`))
	if got.Text != long {
		t.Errorf("text = %q", got.Text)
	}
	wantStatus(t, e.api.do(t, "admin", http.MethodDelete, path, ""), http.StatusNoContent)
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'annotation.deleted' AND data->>'title' = $1`, strings.Repeat("é", 79)+"…"); n != 1 {
		t.Errorf("a deleted annotation's event title is capped at 80 runes: %d", n)
	}
}
