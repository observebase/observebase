package services_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/services"
)

func (w *api) group(name string) string {
	w.Helper()
	var id string
	if err := w.db.SQLDB(w.T).QueryRowContext(w.Context(), `INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', $1) RETURNING id::text`, name).Scan(&id); err != nil {
		w.Fatal(err)
	}
	return id
}

func TestAServiceHasAnOwnerAndLinksThatAnEditorChanges(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	group := w.group("Payments")
	w.do("viewer", http.MethodPost, "", `{"name":"checkout"}`, http.StatusForbidden)
	made := w.do("editor", http.MethodPost, "", `{"name":" checkout ","owner":{"kind":"user_group","id":"`+group+`"},"links":[{"title":"Runbook","url":"https://wiki.example.com/checkout"}]}`, http.StatusCreated)
	id := "/" + made["id"].(string)
	want(t, "owner", made["owner"], any(object{"id": group, "kind": "user_group", "name": "Payments"}))
	if made["name"] != "checkout" || made["last_seen_at"] != nil {
		t.Errorf("made = %v", made)
	}
	want(t, "code", w.do("editor", http.MethodPost, "", `{"name":"Checkout"}`, http.StatusConflict)["code"], any("service_exists"))
	viewer := w.users["viewer"].ID
	changed := w.do("editor", http.MethodPatch, id, `{"owner":{"kind":"user","id":"`+viewer+`"}}`, http.StatusOK)
	want(t, "owner", changed["owner"], any(object{"id": viewer, "kind": "user", "name": "viewer"}))
	want(t, "links kept", len(changed["links"].([]any)), 1)
	want(t, "of the user", w.listed("viewer", "?owner=user:"+viewer), []string{"checkout"})
	want(t, "of the group", w.listed("viewer", "?owner=user_group:"+group), []string{})
	w.do("viewer", http.MethodPatch, id, `{"links":[]}`, http.StatusForbidden)
	cleared := w.do("editor", http.MethodPatch, id, `{"owner":null,"links":[]}`, http.StatusOK)
	want(t, "cleared", []any{cleared["owner"], cleared["links"]}, []any{nil, []any{}})
	w.do("editor", http.MethodPatch, id, `{"links":[]}`, http.StatusOK)
	w.do("viewer", http.MethodDelete, id, "", http.StatusForbidden)
	w.do("editor", http.MethodDelete, id, "", http.StatusNoContent)
	w.do("viewer", http.MethodGet, id, "", http.StatusNotFound)

	var events string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(type || ' ' || data::text, E'\n' ORDER BY seq) FROM activity WHERE target_kind = 'service'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if want := "service.created {\"title\": \"checkout\"}\nservice.updated {\"title\": \"checkout\", \"changed\": [\"owner\"]}\nservice.updated {\"title\": \"checkout\", \"changed\": [\"owner\", \"links\"]}\nservice.deleted {\"title\": \"checkout\"}"; events != want {
		t.Errorf("events = %s", events)
	}
}

func TestAnOwnerWhoLeavesNoLongerOwns(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	group := w.group("Payments")
	viewer := w.users["viewer"].ID
	byUser := w.do("editor", http.MethodPost, "", `{"name":"a","owner":{"kind":"user","id":"`+viewer+`"}}`, http.StatusCreated)["id"].(string)
	byGroup := w.do("editor", http.MethodPost, "", `{"name":"b","owner":{"kind":"user_group","id":"`+group+`"}}`, http.StatusCreated)["id"].(string)
	w.db.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, viewer)
	want(t, "a deactivated user", []any{w.do("editor", http.MethodGet, "/"+byUser, "", http.StatusOK)["owner"], w.listed("editor", "?owner=user:"+viewer)}, []any{nil, []string{}})
	w.do("editor", http.MethodPatch, "/"+byGroup, `{"owner":{"kind":"user","id":"`+viewer+`"}}`, http.StatusUnprocessableEntity)
	w.db.Exec(t, `UPDATE users SET deactivated_at = NULL WHERE id = $1`, viewer)
	w.db.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, viewer)
	w.db.Exec(t, `DELETE FROM teams WHERE id = $1`, group)
	for _, id := range []string{byUser, byGroup} {
		if owner := w.do("editor", http.MethodGet, "/"+id, "", http.StatusOK)["owner"]; owner != nil {
			t.Errorf("owner = %v", owner)
		}
	}
	w.do("editor", http.MethodPatch, "/"+byGroup, `{"owner":{"kind":"user","id":"`+viewer+`"}}`, http.StatusUnprocessableEntity)
	w.do("editor", http.MethodPatch, "/"+byUser, `{"owner":{"kind":"user_group","id":"`+group+`"}}`, http.StatusUnprocessableEntity)
}

func TestAChangeThatBreaksARuleIsRefused(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	id := "/" + w.do("editor", http.MethodPost, "", `{"name":"a"}`, http.StatusCreated)["id"].(string)
	for body, status := range map[string]int{
		`{}`:             http.StatusBadRequest,
		`{"name":"b"}`:   http.StatusBadRequest,
		`{"owner":"me"}`: http.StatusUnprocessableEntity,
		`{"owner":{"kind":"team","id":"` + w.users["editor"].ID + `"}}`:                                           http.StatusUnprocessableEntity,
		`{"links":[{"title":"","url":"https://example.com"}]}`:                                                    http.StatusUnprocessableEntity,
		`{"links":[{"title":"x","url":""}]}`:                                                                      http.StatusUnprocessableEntity,
		`{"links":[{"title":"x","url":"javascript:alert(1)"}]}`:                                                   http.StatusUnprocessableEntity,
		`{"links":[{"title":"x","url":"https://me:secret@example.com"}]}`:                                         http.StatusUnprocessableEntity,
		`{"links":[` + strings.TrimSuffix(strings.Repeat(`{"title":"x","url":"https://e.com"},`, 21), ",") + `]}`: http.StatusUnprocessableEntity,
	} {
		w.do("editor", http.MethodPatch, id, body, status)
	}
	w.do("editor", http.MethodPost, "", `{"name":""}`, http.StatusUnprocessableEntity)
	w.do("editor", http.MethodPost, "", `{"name":"b","links":[{"title":"x","url":"ftp://e.com"}]}`, http.StatusUnprocessableEntity)
	w.do("editor", http.MethodPost, "", `{"name":"b","owner":7}`, http.StatusUnprocessableEntity)
	w.do("editor", http.MethodPost, "", `[]`, http.StatusBadRequest)
	w.do("editor", http.MethodPatch, id, `[]`, http.StatusBadRequest)
	w.do("viewer", http.MethodGet, "?owner=me", "", http.StatusBadRequest)
	w.do("viewer", http.MethodGet, "?limit=0", "", http.StatusBadRequest)
	unknown := "/" + w.users["editor"].ID
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		w.do("editor", method, "/x", `{"links":[]}`, http.StatusBadRequest)
		w.do("editor", method, unknown, `{"links":[]}`, http.StatusNotFound)
	}
}

func TestOwnersAreFoundByNameOrEmail(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	w.group("Editors")
	w.do("viewer", http.MethodGet, "/owners", "", http.StatusForbidden)
	want(t, "all", names(w.do("editor", http.MethodGet, "/owners", "", http.StatusOK)["owners"]), []string{"Editors", "admin", "editor", "viewer"})
	want(t, "editors", names(w.do("editor", http.MethodGet, "/owners?search=EDITOR", "", http.StatusOK)["owners"]), []string{"Editors", "editor"})
}

func TestARunThatReadAdminOnlyDataChangesNoService(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	id := "/" + w.do("editor", http.MethodPost, "", `{"name":"a"}`, http.StatusCreated)["id"].(string)
	editor := w.users["editor"]
	var run string
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, read_restricted)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{}', 'user', $1, 'editor', 'user', true) RETURNING id::text`, editor.ID).Scan(&run); err != nil {
		t.Fatal(err)
	}
	w.run = run
	want(t, "create", w.do("editor", http.MethodPost, "", `{"name":"b"}`, http.StatusConflict)["code"], any("restricted_answer"))
	want(t, "update", w.do("editor", http.MethodPatch, id, `{"links":[]}`, http.StatusConflict)["code"], any("restricted_answer"))
}

func TestAWriteTellsNothingOfAHiddenService(t *testing.T) {
	t.Parallel()
	w := newAPI(t, source("closed", datasource.AudienceAdmins, &graphSource{fakeSource: fakeSource{kind: "jaeger", listed: []string{"vault"}}, edges: []datasource.ServiceDependency{edge("web", "vault")}}))
	w.discover()
	vault := "/" + w.stored(`SELECT id::text FROM services WHERE name = 'vault'`)[0]
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		want(t, method, w.do("editor", method, vault, `{"links":[]}`, http.StatusNotFound), w.do("editor", method, "/"+w.users["editor"].ID, `{"links":[]}`, http.StatusNotFound))
	}
	made := w.do("editor", http.MethodPost, "", `{"name":"Vault"}`, http.StatusCreated)
	want(t, "what the Editor sees of it", []any{made["name"], made["called_by"], made["sources"], made["last_seen_at"]}, []any{"Vault", []any{}, []any{}, nil})
	w.do("editor", http.MethodPost, "", `{"name":"vault"}`, http.StatusConflict)
}

func TestDeletingAServiceThatNobodyAddedIsOnlyAudited(t *testing.T) {
	t.Parallel()
	w := newAPI(t, source("closed", datasource.AudienceAdmins, &fakeSource{kind: "jaeger", listed: []string{"vault"}}))
	w.discover()
	w.do("admin", http.MethodDelete, "/"+w.stored(`SELECT id::text FROM services`)[0], "", http.StatusNoContent)
	added := w.do("editor", http.MethodPost, "", `{"name":"web"}`, http.StatusCreated)["id"].(string)
	w.do("editor", http.MethodDelete, "/"+added, "", http.StatusNoContent)
	want(t, "what everyone reads", w.stored(`SELECT type || ' ' || (data->>'title') FROM activity ORDER BY seq`), []string{"service.created web", "service.deleted web"})
	want(t, "the audit record", w.stored(`SELECT target_name FROM audit_events WHERE action = 'service.delete' ORDER BY target_name`), []string{"vault", "web"})
}

func TestAnAddedServiceIsRefusedAtTheLimit(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	w.db.Exec(t, `INSERT INTO services (workspace_id, name, declared) SELECT '00000000-0000-0000-0000-000000000001', 'service-' || n, n > 1 FROM generate_series(1, 5000) n`)
	w.do("editor", http.MethodPost, "", `{"name":"a"}`, http.StatusCreated)
	want(t, "one too many", w.do("editor", http.MethodPost, "", `{"name":"b"}`, http.StatusUnprocessableEntity)["code"], any("too_many_services"))
}

func TestAServiceAndItsOwnerAreFoundByName(t *testing.T) {
	t.Parallel()
	w := newAPI(t, source("closed", datasource.AudienceAdmins, &fakeSource{kind: "loki", listed: []string{"vault"}}))
	w.discover()
	w.group("Editors")
	editor, ctx := w.users["editor"], w.as("editor")
	if created, err := w.directory.Save(ctx, editor, "batch", services.Change{}); err != nil || !created.Valid {
		t.Errorf("save a new one = %v, %v", created, err)
	}
	if created, err := w.directory.Save(ctx, editor, "Batch", services.Change{Links: &[]services.Link{{Title: "Code", URL: "https://git.example.com"}}}); err != nil || created.Valid {
		t.Errorf("save = %v, %v", created, err)
	}
	if _, err := w.directory.Save(ctx, editor, "", services.Change{}); err == nil {
		t.Error("saved a service without a name")
	}
	if found, _, err := w.directory.Named(ctx, "BATCH"); err != nil || len(found.Links) != 1 {
		t.Errorf("batch = %+v, %v", found, err)
	}
	if _, _, err := w.directory.Named(ctx, "vault"); !errors.Is(err, services.ErrNotFound) {
		t.Errorf("a hidden service = %v", err)
	}
	for kind, name := range map[services.OwnerKind]string{services.OwnerUser: "Viewer@example.com", services.OwnerUserGroup: "editors"} {
		if owner, err := w.directory.OwnerNamed(ctx, editor, kind, name); err != nil || owner.Kind != kind {
			t.Errorf("%s = %v, %v", name, owner, err)
		}
	}
	var bad *services.InvalidError
	if _, err := w.directory.OwnerNamed(ctx, editor, services.OwnerUser, "nobody@example.com"); !errors.As(err, &bad) {
		t.Errorf("nobody = %v", err)
	}
	if _, err := w.directory.OwnerNamed(ctx, w.users["viewer"], services.OwnerUser, "x"); !errors.Is(err, services.ErrRoleTooLow) {
		t.Errorf("as a viewer = %v", err)
	}
}

func TestReadingWhatAnAdminOnlyDatasourceShowsIsNoted(t *testing.T) {
	t.Parallel()
	w := newAPI(t,
		source("open", datasource.AudienceEveryone, &fakeSource{kind: "loki", listed: []string{"web", "cart"}}),
		source("closed", datasource.AudienceAdmins, &graphSource{fakeSource: fakeSource{kind: "jaeger"}, edges: []datasource.ServiceDependency{edge("web", "vault")}}),
	)
	w.discover()
	for name, noted := range map[string]bool{"cart": false, "vault": true, "web": true} {
		ctx, restricted := datasource.NotingRestrictedReads(w.as("admin"))
		if _, _, err := w.directory.Named(ctx, name); err != nil || restricted() != noted {
			t.Errorf("%s = %v, noted %t", name, err, restricted())
		}
	}
	for as, noted := range map[string]bool{"admin": true, "editor": false} {
		ctx, restricted := datasource.NotingRestrictedReads(w.as(as))
		if _, err := w.directory.Map(ctx); err != nil || restricted() != noted {
			t.Errorf("the map as %s = %v, noted %t", as, err, restricted())
		}
	}
}

func TestAWriteThatCannotBeSavedFails(t *testing.T) {
	t.Parallel()
	w := newAPI(t)
	w.db.Exec(t, `DROP TABLE service_dependencies, service_sources, services`)
	id := "/" + w.users["editor"].ID
	w.do("editor", http.MethodPatch, id, `{"links":[]}`, http.StatusInternalServerError)
	w.do("editor", http.MethodDelete, id, "", http.StatusInternalServerError)
	w.do("editor", http.MethodPost, "", `{"name":"a"}`, http.StatusInternalServerError)
	w.db.Exec(t, `DROP TABLE team_members, teams CASCADE`)
	w.do("editor", http.MethodGet, "/owners", "", http.StatusInternalServerError)
}
