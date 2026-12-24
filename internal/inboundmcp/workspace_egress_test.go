package inboundmcp

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestASourceIsCalledOnlyThroughTheAllowlistOfItsOwnWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	inB := workspace.With(t.Context(), other)
	body := `{"uid":"tools","url":"` + toolsURL + `","secret_header":"X-Api-Key","secret":"` + apiKey + `"}`

	for _, ctx := range []struct {
		name string
		in   workspace.Workspace
	}{{"A", workspace.Default()}, {"B", other}} {
		decode[sourceJSON](t, e.apiIn(workspace.With(t.Context(), ctx.in), "Root", http.MethodPost, "", body), http.StatusCreated)
	}
	e.d.Exec(t, `DELETE FROM outbound_domains WHERE workspace_id = $1`, other.ID)

	if found := decode[discoveryJSON](t, e.api("Root", http.MethodPost, "/tools/discover", ""), http.StatusOK); found.Tally.Found == 0 {
		t.Errorf("workspace A discovered nothing: %+v", found.Tally)
	}
	refused := decode[discoveryJSON](t, e.apiIn(inB, "Root", http.MethodPost, "/tools/discover", ""), http.StatusOK)
	if refused.Source.State != "unreachable" || refused.Source.Failure == nil || *refused.Source.Failure != FailureNotAllowed || refused.Tally.Found != 0 {
		t.Errorf("workspace B discovered through workspace A's allowlist: %+v", refused)
	}
}
