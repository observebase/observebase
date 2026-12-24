package tools_test

import (
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
)

func TestAPublicLinkIsMadeAndListedOnlyByWhoeverManagesTheFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team")
	dash := w.dashboard(w.editor, team, "Status")
	expires := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)

	created := w.ok(w.editor, "create_public_link", map[string]any{"dashboard_id": dash, "label": "Wall", "expires_at": expires})
	link, _ := created.body["link"].(map[string]any)
	url := created.str("url")
	if !strings.HasPrefix(url, "https://observebase.example.com/p/pub_") || link["label"] != "Wall" || link["variables"] != "frozen" || link["state"] != "active" || link["usable"] != true {
		t.Fatalf("create_public_link = %s", created.raw)
	}
	if created.Step != "Created a public link to dashboard "+dash {
		t.Errorf("step = %q", created.Step)
	}
	listed := w.ok(w.editor, "list_public_links", map[string]any{"dashboard_id": dash})
	if links := listed.list("public_links"); len(links) != 1 || links[0].(map[string]any)["id"] != link["id"] {
		t.Errorf("list_public_links = %s", listed.raw)
	}
	if token := strings.TrimPrefix(url, "https://observebase.example.com/p/"); strings.Contains(listed.raw, token) {
		t.Errorf("the list shows the token: %s", listed.raw)
	}

	secret := w.folder(w.editor, "Secret")
	w.exec(`INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'view')`, secret, w.admin.ID)
	hidden := w.dashboard(w.editor, secret, "Hidden")
	for _, tool := range []string{"create_public_link", "list_public_links"} {
		t.Run(tool, func(t *testing.T) {
			denied := w.call(w.viewer, tool, map[string]any{"dashboard_id": dash})
			wantCode(t, denied, "forbidden_role")
			if denied.str("needed_access") != "manage" {
				t.Errorf("a Viewer's refusal = %s", denied.raw)
			}
			unknown := w.call(w.viewer, tool, map[string]any{"dashboard_id": unknownID})
			wantCode(t, unknown, "not_found")
			if got := w.call(w.viewer, tool, map[string]any{"dashboard_id": hidden}); got.raw != unknown.raw {
				t.Errorf("a hidden dashboard answers %s, an unknown one %s", got.raw, unknown.raw)
			}
			wantCode(t, w.call(w.editor, tool, map[string]any{"dashboard_id": w.dashboard(w.editor, w.privateFolder(w.editor), "Mine")}), "personal_folder")
		})
	}
	if n := w.count(`SELECT count(*) FROM public_links WHERE dashboard_id = $1`, dash); n != 1 {
		t.Errorf("%d links after the refusals", n)
	}

	account := w.text(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('bot', 'editor', '00000000-0000-0000-0000-000000000001') RETURNING id::text`)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "bot", Role: auth.RoleEditor}
	wantCode(t, w.call(key, "create_public_link", map[string]any{"dashboard_id": dash}), "forbidden_role")
	own := w.dashboard(key, w.folder(key, "Bots"), "Bot status")
	made := w.ok(key, "create_public_link", map[string]any{"dashboard_id": own, "variables": "free"})
	if by, _ := made.body["link"].(map[string]any)["created_by"].(map[string]any); by["kind"] != "service_account" || by["id"] != account {
		t.Errorf("a key's link = %s", made.raw)
	}
}

func TestACreatePublicLinkCallIsRefusedWithWhatToChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	dash := w.dashboard(w.editor, w.folder(w.editor, "Team"), "Status")
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
		says  string
	}{
		{"no target", map[string]any{}, "invalid_request", "exactly one of dashboard_id and observation_id"},
		{"two targets", map[string]any{"dashboard_id": dash, "observation_id": unknownID, "revision": 1}, "invalid_request", "exactly one"},
		{"a revision of a dashboard", map[string]any{"dashboard_id": dash, "revision": 1}, "invalid_request", "only with observation_id"},
		{"an observation without a revision", map[string]any{"observation_id": unknownID}, "invalid_request", "revision is required"},
		{"a bad dashboard id", map[string]any{"dashboard_id": "x"}, "invalid_request", "dashboard_id must be a UUID"},
		{"a bad observation id", map[string]any{"observation_id": "x", "revision": 1}, "invalid_request", "observation_id must be a UUID"},
		{"a bad expiry", map[string]any{"dashboard_id": dash, "expires_at": "tomorrow"}, "invalid_request", "RFC 3339"},
		{"a past expiry", map[string]any{"dashboard_id": dash, "expires_at": past}, "invalid_expiry", "future"},
		{"an unknown mode", map[string]any{"dashboard_id": dash, "variables": "open"}, "invalid_request", "frozen or free"},
		{"a long label", map[string]any{"dashboard_id": dash, "label": strings.Repeat("x", 81)}, "invalid_request", "80 characters"},
		{"an unknown variable", map[string]any{"dashboard_id": dash, "selections": map[string]any{"env": []string{"prod"}}}, "unknown_variable", "does not declare"},
		{"an RCA link with a label", map[string]any{"observation_id": unknownID, "revision": 1, "label": "x"}, "invalid_request", "takes only expires_at"},
		{"an unknown observation", map[string]any{"observation_id": unknownID, "revision": 1}, "not_found", "observation not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := w.call(w.editor, "create_public_link", tc.input)
			wantCode(t, got, tc.code)
			wantIn(t, got, tc.says)
		})
	}
	for range 20 {
		w.ok(w.editor, "create_public_link", map[string]any{"dashboard_id": dash})
	}
	wantCode(t, w.call(w.editor, "create_public_link", map[string]any{"dashboard_id": dash}), "too_many_links")
}

func TestAnRCARevisionGetsItsOwnPublicLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	team := w.folder(w.editor, "Team").String()
	oid := w.ok(w.editor, "create_observation", map[string]any{"title": "Checkout", "folder_id": team, "blocks": []any{map[string]any{"kind": "text", "markdown": "OOM"}}}).str("observation_id")
	w.ok(w.editor, "publish_rca", map[string]any{"observation_id": oid})

	created := w.ok(w.editor, "create_public_link", map[string]any{"observation_id": oid, "revision": 1})
	link, _ := created.body["link"].(map[string]any)
	if !strings.HasPrefix(created.str("url"), "https://observebase.example.com/rca/pub_") || link["revision"] != 1.0 || link["expires_at"] != nil {
		t.Fatalf("create_public_link = %s", created.raw)
	}
	if created.Step != "Created a public link to revision 1 of observation "+oid {
		t.Errorf("step = %q", created.Step)
	}
	listed := w.ok(w.editor, "list_public_links", map[string]any{"observation_id": oid, "revision": 1})
	if links := listed.list("public_links"); len(links) != 1 || links[0].(map[string]any)["id"] != link["id"] || listed.Step != "Listed 1 public link" {
		t.Errorf("list_public_links = %s", listed.raw)
	}
	wantCode(t, w.call(w.editor, "list_public_links", map[string]any{"observation_id": oid, "revision": 9}), "not_found")
	wantCode(t, w.call(w.viewer, "create_public_link", map[string]any{"observation_id": oid, "revision": 1}), "forbidden_role")
	wantCode(t, w.call(w.viewer, "list_public_links", map[string]any{"observation_id": oid, "revision": 1}), "forbidden_role")
}
