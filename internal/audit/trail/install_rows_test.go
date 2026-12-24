package trail

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
)

func (e *env) insertInstallRow(at time.Time, target string) string {
	e.t.Helper()
	id := trailtest.IDAt(at)
	e.d.Exec(e.t, `INSERT INTO audit_events (workspace_id, scope, id, occurred_at, category, action, outcome, actor_kind, initiator, origin, target_name, server_id, server_version)
		VALUES (NULL, 'install', $1, $2, 'auth', 'login.refused', 'denied', 'anonymous', 'user', 'api', $3, 'test', 'test')`, id, at, target)
	return id.String()
}

func TestAnInstallAuditRowIsInvisibleToAWorkspaceAdminAndLeftOutOfTheExport(t *testing.T) {
	e := newEnv(t)
	e.insert(trailtest.Event{At: e.ago(3 * time.Minute), TargetName: "in-workspace"})
	installRow := e.insertInstallRow(e.ago(2*time.Minute), "install-only")
	e.insert(trailtest.Event{At: e.ago(time.Minute), TargetName: "in-workspace-2"})

	window := filter.Window{From: e.ago(time.Hour), To: e.now}
	seen, err := e.reader.Rows(t.Context(), filter.Query{}, window, filter.Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(seen); !slices.Equal(got, []string{"in-workspace-2", "in-workspace"}) {
		t.Errorf("a workspace Admin reads %v, want only the workspace's own rows", got)
	}
	if n, err := e.reader.Count(t.Context(), filter.Query{}, window, 0); err != nil || n != 2 {
		t.Errorf("a workspace Admin counts %d rows, %v, want 2", n, err)
	}

	if r := e.get("/events"); r.status != http.StatusOK || len(decode[SearchJSON](t, r.body).Events) != 2 {
		t.Errorf("a workspace Admin's search = %d %s, want the 2 workspace rows", r.status, r.body)
	}
	if r := e.get("/events", "q", "install-only"); r.status != http.StatusOK || len(decode[SearchJSON](t, r.body).Events) != 0 {
		t.Errorf("a workspace Admin's search for the install row = %d %s, want nothing", r.status, r.body)
	}
	if r := e.get("/events/" + installRow); r.status != http.StatusNotFound {
		t.Errorf("a workspace Admin reading the install row = %d %s", r.status, r.body)
	}
	if r := e.get("/facets", "field", "target_name"); r.status != http.StatusOK || slices.ContainsFunc(decode[FacetsJSON](t, r.body).Values, func(f Facet) bool { return f.Value == "install-only" }) {
		t.Errorf("a workspace Admin's facets = %d %s, want no install row", r.status, r.body)
	}

	exported, err := e.reader.Since(t.Context(), filter.Position{}, 10)
	if err != nil || len(exported) != 2 {
		t.Fatalf("since = %d rows, %v, want the 2 workspace rows", len(exported), err)
	}
	for _, x := range exported {
		if x.Event.WorkspaceID == "" || str(x.Event.TargetName) == "install-only" {
			t.Errorf("the export reads %q in workspace %q, want only workspace rows", str(x.Event.TargetName), x.Event.WorkspaceID)
		}
	}
}
