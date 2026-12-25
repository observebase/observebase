package tools_test

import (
	"fmt"
	"testing"
)

func TestCheckChangeNamesTheServicesAndWhatIsKnownAboutThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	link := func(service, url string) {
		w.ok(w.editor, "save_service", map[string]any{"service": service, "owner_email": w.editor.Email, "links": []any{map[string]any{"title": "Code", "url": url}}})
	}
	link("web", "https://github.com/acme/shop/tree/main/services/web")
	link("checkout", "https://github.com/acme/shop/tree/main/services/checkout")
	link("other", "https://github.com/acme/other")
	uid := w.sources.Visible(as(t.Context(), w.viewer))[0].UID
	const workspace = `'00000000-0000-0000-0000-000000000001'`
	w.db.Exec(t, fmt.Sprintf(`INSERT INTO service_dependencies (workspace_id, caller_id, callee_id, datasource_uid, first_seen_at, last_seen_at)
		SELECT s.workspace_id, w.id, s.id, '%s', now(), now() FROM services s, services w WHERE w.name = 'web' AND s.name = 'checkout'`, uid))
	w.db.Exec(t, `INSERT INTO alerts (workspace_id, source_kind, source_id, source_name, fingerprint, title, summary, severity, service, labels, annotations, started_at)
		VALUES (`+workspace+`, 'service_account', gen_random_uuid(), 'Alertmanager', 'a', 'Checkout is slow', '', 'critical', 'Checkout', '{}', '{}', now())`)
	w.db.Exec(t, `INSERT INTO knowledge (workspace_id, kind, title, body, services, created_by_kind, created_by_id, created_by_name, approved_by_id, approved_by_name)
		VALUES (`+workspace+`, 'lesson', 'A full pool stops checkout', 'Raise the limit first.', '{checkout}', 'user', gen_random_uuid(), 'Ada', gen_random_uuid(), 'Ada')`)

	found := w.ok(w.viewer, "check_change", map[string]any{"repository": "git@github.com:Acme/shop.git", "paths": []any{"services/checkout/pool.go", "services/checkout/pool_test.go", "docs/intro.md"}})
	wantIn(t, found, `"service":"checkout"`, `"paths":["services/checkout/pool.go","services/checkout/pool_test.go"]`, `"path_count":2`,
		`"called_by":[{"service":"web"`, `"title":"Checkout is slow"`, `"state":"firing"`, `"kind":"lesson"`, `"title":"A full pool stops checkout"`,
		`"unmatched":["docs/intro.md"]`, `"unmatched_count":1`, `"truncated":false`)
	if touched := found.list("services"); len(touched) != 1 {
		t.Errorf("services = %s", found.raw)
	}

	none := w.ok(w.viewer, "check_change", map[string]any{"repository": "https://github.com/acme/unknown", "paths": []any{"a.go"}})
	wantIn(t, none, `"services":[]`, `"unmatched":["a.go"]`)

	w.db.Exec(t, `UPDATE services SET declared = false WHERE name = 'checkout'`)
	hidden := w.ok(w.viewer, "check_change", map[string]any{"repository": "https://github.com/acme/shop", "paths": []any{"services/checkout/pool.go"}})
	wantIn(t, hidden, `"services":[]`, `"unmatched":["services/checkout/pool.go"]`)

	for name, input := range map[string]map[string]any{
		"no repository": {"repository": "shop", "paths": []any{"a.go"}},
		"no path":       {"repository": "https://github.com/acme/shop", "paths": []any{}},
		"not a list":    {"repository": "https://github.com/acme/shop", "paths": "a.go"},
	} {
		if o := w.call(w.viewer, "check_change", input); !o.IsError || o.code() != "invalid_request" {
			t.Errorf("%s = %s", name, o.raw)
		}
	}
}
