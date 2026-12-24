package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func servedSet(ws ...workspace.Workspace) *workspace.Served {
	s := workspace.NewServed()
	for _, w := range ws {
		s.Serve(w, "")
	}
	s.Order(ws)
	return s
}

func TestAUsersHomeIsTheFirstWorkspaceTheyBelongToOrTheirOldestActiveServedOne(t *testing.T) {
	t.Parallel()
	first, b, c, retired := workspace.Default(), workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	s := &Service{cfg: Config{Multi: true, Served: servedSet(first, b, c)}}
	member := func(w workspace.Workspace, slug, state string) dbsqlc.ListUserWorkspacesRow {
		return dbsqlc.ListUserWorkspacesRow{ID: pgtype.UUID{Bytes: w.ID, Valid: true}, Slug: slug, State: state}
	}
	all := []dbsqlc.ListUserWorkspacesRow{member(c, "c", "active"), member(first, "default", "active"), member(b, "b", "suspended"), member(retired, "retired", "active")}
	for _, tc := range []struct {
		name   string
		joined []dbsqlc.ListUserWorkspacesRow
		last   string
		want   string
	}{
		{"no membership", nil, "", ""},
		{"no membership with a last workspace", nil, "c", ""},
		{"first among others", []dbsqlc.ListUserWorkspacesRow{member(c, "c", "active"), member(first, "default", "active"), member(b, "b", "active")}, "", "default"},
		{"oldest served", []dbsqlc.ListUserWorkspacesRow{member(retired, "retired", "active"), member(c, "c", "active"), member(b, "b", "active")}, "", "c"},
		{"suspended skipped", []dbsqlc.ListUserWorkspacesRow{member(first, "default", "suspended"), member(b, "b", "active")}, "", "b"},
		{"only retired or suspended", []dbsqlc.ListUserWorkspacesRow{member(retired, "retired", "active"), member(c, "c", "suspended")}, "", ""},
		{"last workspace before the first", all, "c", "c"},
		{"last workspace suspended", all, "b", "default"},
		{"last workspace not served", all, "retired", "default"},
		{"last workspace not joined", all, "elsewhere", "default"},
	} {
		got, found := s.homeOf(tc.joined, tc.last)
		if got != tc.want || found != (tc.want != "") {
			t.Errorf("%s: %q %v, want %q", tc.name, got, found, tc.want)
		}
	}
}

func TestAnythingButAKeyRunsNowhereWithoutALookup(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	s := &Service{cfg: Config{Multi: true, Served: servedSet(workspace.Default())}}
	for _, header := range []string{"", "Bearer obt_anything", "Basic abc", "Bearer obk_short"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		if header != "" {
			c.Request.Header.Set("Authorization", header)
		}
		if got := s.KeyWorkspace(c); got != workspace.Nowhere() {
			t.Errorf("%q ran in %v", header, got.ID)
		}
	}
}
