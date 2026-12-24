package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestAKeyOrAUserWithManageMakesPublicLinksAndARunNeverSeesTheTools(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, admin := w.key("ops", auth.RoleAdmin, false)
	_, editor := w.key("bot", auth.RoleEditor, false)
	_, viewer := w.oauthGrant(w.user("vic", auth.RoleViewer), "Cursor", "direct")
	byAdmin := w.connect(admin, nil)

	listed := byAdmin.names()
	for name, readOnly := range map[string]bool{"create_public_link": false, "list_public_links": true} {
		tool, ok := listed[name]
		if !ok || tool.Annotations.ReadOnlyHint == nil || *tool.Annotations.ReadOnlyHint != readOnly || (!readOnly && (tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint)) {
			t.Errorf("%s is listed %v with %+v", name, ok, tool.Annotations)
		}
	}
	created := body(t, byAdmin.call("create_dashboard", map[string]any{"spec": json.RawMessage(textSpec), "folder_id": w.general.String()}, nil))
	dash, _ := created["dashboard_id"].(string)
	link := byAdmin.call("create_public_link", map[string]any{"dashboard_id": dash, "label": "Wall"}, nil)
	if got := body(t, link); link.IsError || !strings.HasPrefix(got["url"].(string), "https://observebase.example/p/pub_") {
		t.Fatalf("create_public_link by an Admin key = %s", text(link))
	}
	if got := body(t, byAdmin.call("list_public_links", map[string]any{"dashboard_id": dash}, nil)); len(got["public_links"].([]any)) != 1 {
		t.Errorf("list_public_links = %v", got)
	}

	for _, tc := range []struct {
		name, token, dashboard, code string
	}{
		{"an Editor key", editor, dash, "forbidden_role"},
		{"a Viewer's client", viewer, dash, "forbidden_role"},
		{"an unknown dashboard", viewer, "8f6a0d0c-7c0e-4f5c-9d33-2f1b8b8f0d11", "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := w.connect(tc.token, nil).call("create_public_link", map[string]any{"dashboard_id": tc.dashboard}, nil)
			if got := body(t, res); !res.IsError || got["code"] != tc.code {
				t.Errorf("create_public_link = %v", got)
			}
		})
	}

	w.start(w.user("ed", auth.RoleEditor), "Checkout latency")
	run := w.claimToken()
	inRun := w.connect(run, nil).names()
	for _, name := range []string{"create_public_link", "list_public_links"} {
		if _, ok := inRun[name]; ok {
			t.Errorf("a run lists %s", name)
		}
	}
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_public_link","arguments":{"dashboard_id":"` + dash + `"}}}`
	if res := w.raw(raw{header: "Bearer " + run, body: call}); !strings.Contains(string(res.body), "tool 'create_public_link' not found") {
		t.Errorf("a run calling create_public_link = %d %s", res.StatusCode, res.body)
	}
	if n := w.count(`SELECT count(*) FROM public_links WHERE dashboard_id = $1`, dash); n != 1 {
		t.Errorf("%d links, want only the Admin key's", n)
	}
}
