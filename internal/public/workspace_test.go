package public_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAPublicLinkOfAnotherWorkspaceServesThatWorkspacesDashboard(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, other)
	admin := w.user(t, "admin", auth.RoleAdmin)
	w.db.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	ctxB := workspace.With(ctxAs(t, admin), other)
	folder, err := w.db.Queries().CreateFolder(ctxB, dbsqlc.CreateFolderParams{Title: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	inB, _, err := w.dash.Create(ctxB, admin, folder.ID, []byte(strings.Replace(boardSpec, `"Shop"`, `"Shop of B"`, 1)), "")
	if err != nil {
		t.Fatal(err)
	}
	linkB, err := w.links.Create(ctxB, admin, id(t, inB.ID), public.CreateInput{Mode: public.Mode("frozen")})
	if err != nil {
		t.Fatal(err)
	}
	inA := w.dashboard(t, admin, w.general, boardSpec)
	linkA := w.create(t, "admin", inA, `{"variables":"frozen"}`)

	got := decode[map[string]any](t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+linkB.Token, ""))
	if got["dashboard_id"] != inB.ID || got["title"] != "Shop of B" {
		t.Errorf("a link of workspace B serves %v, want B's dashboard", got)
	}
	got = decode[map[string]any](t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+linkA.Token, ""))
	if got["dashboard_id"] != inA.String() || got["title"] != "Shop" {
		t.Errorf("a link of the default workspace serves %v, want its dashboard", got)
	}
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/pub_"+strings.Repeat("b", 43), ""), 404, "not_found", "public link not found")
	if n := w.count(t, `SELECT count(*) FROM public_links WHERE last_viewed_at IS NOT NULL AND workspace_id = $1`, other.ID); n != 1 {
		t.Errorf("viewed links of workspace B = %d, want 1", n)
	}
}

func TestAPublicLinkOfAWorkspaceThisServerDoesNotServeIsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	other := workspace.Workspace{ID: uuid.New()}
	w.db.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	ctxB := workspace.With(ctxAs(t, admin), other)
	folder, err := w.db.Queries().CreateFolder(ctxB, dbsqlc.CreateFolderParams{Title: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	inB, _, err := w.dash.Create(ctxB, admin, folder.ID, []byte(boardSpec), "")
	if err != nil {
		t.Fatal(err)
	}
	linkB, err := w.links.Create(ctxB, admin, id(t, inB.ID), public.CreateInput{Mode: public.Mode("frozen")})
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+linkB.Token, ""), 404, "not_found", "public link not found")
}

func TestAPublicLinkUnderAWorkspacePathIsFoundOnlyInThatWorkspace(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	w := newWorld(t, other)
	admin := w.user(t, "admin", auth.RoleAdmin)
	w.db.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, other.ID)
	ctxB := workspace.With(ctxAs(t, admin), other)
	folder, err := w.db.Queries().CreateFolder(ctxB, dbsqlc.CreateFolderParams{Title: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	inB, _, err := w.dash.Create(ctxB, admin, folder.ID, []byte(boardSpec), "")
	if err != nil {
		t.Fatal(err)
	}
	linkB, err := w.links.Create(ctxB, admin, id(t, inB.ID), public.CreateInput{Mode: public.Mode("frozen")})
	if err != nil {
		t.Fatal(err)
	}
	inA := w.dashboard(t, admin, w.general, boardSpec)
	linkA := w.create(t, "admin", inA, `{"variables":"frozen"}`)

	if got := decode[map[string]any](t, w.api.getIn(t, "also-0", "/api/v1/public/"+linkB.Token)); got["dashboard_id"] != inB.ID {
		t.Errorf("B's link under B's path serves %v", got)
	}
	if got := decode[map[string]any](t, w.api.getIn(t, "default", "/api/v1/public/"+linkA.Token)); got["dashboard_id"] != inA.String() {
		t.Errorf("the default workspace's link under its path serves %v", got)
	}
	for _, slug := range []string{"default", "no-such"} {
		wantError(t, w.api.getIn(t, slug, "/api/v1/public/"+linkB.Token), 404, "not_found", "public link not found")
	}
	wantError(t, w.api.getIn(t, "also-0", "/api/v1/public/"+linkA.Token), 404, "not_found", "public link not found")
}
