package mcp

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

func (w *world) addWorkspace(other workspace.Workspace, folder string) {
	w.t.Helper()
	w.d.Exec(w.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'Other')`, other.ID, "w-"+other.ID.String()[:8])
	w.d.Exec(w.t, `INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, other.ID)
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, user_id, role FROM workspace_members WHERE workspace_id = '00000000-0000-0000-0000-000000000001'`, other.ID)
	w.d.Exec(w.t, `INSERT INTO folders (workspace_id, title) VALUES ($1, $2)`, other.ID, folder)
}

func (w *world) runTokenIn(other workspace.Workspace, by auth.Principal) string {
	w.t.Helper()
	ctx := workspace.With(w.t.Context(), other)
	prompt := "Checkout latency by pod"
	if _, err := w.runs.Start(ctx, by, revisions.StartRequest{Prompt: &prompt}); err != nil {
		w.t.Fatal(err)
	}
	offer, err := w.claims.Claim(ctx, w.claims.BuiltIn(), 0)
	if err != nil || offer.Session == nil {
		w.t.Fatalf("claim in the workspace of the run = %+v, %v", offer, err)
	}
	return offer.Session.Token
}

func TestARunTokenOfAnotherWorkspaceServesItsToolsInThatWorkspace(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, options{served: []workspace.Workspace{other}})
	w.addWorkspace(other, "Only in the other workspace")
	w.d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, 'Only in the default workspace')`, workspace.DefaultID)
	ed := w.user("ed", auth.RoleEditor)
	token := w.runTokenIn(other, ed)

	listed := w.connect(token, nil).call("list_folders", map[string]any{}, nil)
	if listed.IsError || !strings.Contains(text(listed), "Only in the other workspace") {
		t.Errorf("a run of workspace B lists %s, want workspace B's folders", text(listed))
	}
	if strings.Contains(text(listed), "Only in the default workspace") {
		t.Errorf("a run of workspace B lists the default workspace's folders: %s", text(listed))
	}
}

func TestARunTokenOfAWorkspaceThisServerDoesNotServeIsRefusedLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	unserved := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, options{served: []workspace.Workspace{unserved}})
	w.addWorkspace(unserved, "Elsewhere")
	token := w.runTokenIn(unserved, w.user("ed", auth.RoleEditor))
	w.served.Retire(unserved)
	for name, bearer := range map[string]string{"a token of an unserved workspace": token, "an unknown token": "obt_" + strings.Repeat("a", 43)} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, w.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, res.StatusCode)
		}
	}
}
