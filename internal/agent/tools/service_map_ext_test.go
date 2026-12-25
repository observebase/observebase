package tools_test

import (
	"fmt"
	"testing"
)

func TestTheServiceToolsReadTheMapAndSaveOwnersAndLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.db.Exec(t, `INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', 'Payments')`)

	wantCode(t, w.call(w.viewer, "save_service", map[string]any{"service": "web", "links": []any{}}), "forbidden_role")
	wantCode(t, w.call(w.viewer, "get_service_map", map[string]any{"service": "web"}), "not_found")
	made := w.ok(w.editor, "save_service", map[string]any{"service": "web", "owner_user_group": "payments"})
	wantIn(t, made, `"owner":{"kind":"user_group"`, `"name":"Payments"`, `"links":[]`)
	changed := w.ok(w.editor, "save_service", map[string]any{"service": "WEB", "owner_email": w.viewer.Email, "links": []any{map[string]any{"title": "Runbook", "url": "https://e.com"}}})
	wantIn(t, changed, `"owner":{"kind":"user"`, `"title":"Runbook"`)
	for name, input := range map[string]map[string]any{
		"two owners":    {"service": "web", "owner_email": "a@example.com", "owner_user_group": "Payments"},
		"unknown owner": {"service": "web", "owner_email": "nobody@example.com"},
		"no change":     {"service": "web"},
		"bad link":      {"service": "web", "links": []any{map[string]any{"title": "x", "url": "ftp://e.com"}}},
		"not an object": {"service": 7},
	} {
		if o := w.call(w.editor, "save_service", input); !o.IsError || o.code() != "invalid_request" {
			t.Errorf("%s = %s", name, o.raw)
		}
	}
	wantCode(t, w.call(w.editor, "get_service_map", map[string]any{"service": 7}), "invalid_request")

	uid := "seen-by-all"
	for _, in := range w.sources.Visible(as(t.Context(), w.viewer)) {
		uid = in.UID
	}
	w.db.Exec(t, fmt.Sprintf(`INSERT INTO services (workspace_id, name, declared) SELECT '00000000-0000-0000-0000-000000000001', 'service-with-a-long-name-' || n, true FROM generate_series(1, 400) n;
		INSERT INTO service_dependencies (workspace_id, caller_id, callee_id, datasource_uid, first_seen_at, last_seen_at)
		SELECT s.workspace_id, w.id, s.id, '%s', now(), now() FROM services s, services w WHERE w.name = 'web' AND s.id <> w.id;
		INSERT INTO service_sources (workspace_id, service_id, datasource_uid, signal, first_seen_at, last_seen_at)
		SELECT workspace_id, id, '%s', 'traces', now(), now() FROM services`, uid, uid))
	whole := w.ok(w.viewer, "get_service_map", nil)
	if calls := whole.list("calls"); len(calls) == 0 || len(calls) >= 400 || whole.body["truncated"] != true {
		t.Errorf("the whole map has %d calls, truncated %v", len(calls), whole.body["truncated"])
	}
	one := w.ok(w.viewer, "get_service_map", map[string]any{"service": "web"})
	if calls := one.list("calls"); len(calls) == 0 || len(one.list("called_by")) != 0 || one.body["last_seen_at"] == nil {
		t.Errorf("web = %s", one.raw)
	}
	callee := w.ok(w.viewer, "get_service_map", map[string]any{"service": "service-with-a-long-name-1"})
	wantIn(t, callee, `"called_by":[{"service":"web","owner":"vic"`)
}
