package dashboards

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspace"
)

func (e *env) reload(as, path, tag string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/dashboards"+path, nil)
	req.Header.Set("X-As", as)
	req.Header.Set("If-None-Match", tag)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func TestAVersionIsSentAgainOnceAnythingInItsBodyChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed, ann := e.user("Ed", auth.RoleEditor), e.user("Ann", auth.RoleEditor)
	vic := e.user("Vic", auth.RoleViewer)
	agent := e.d.AgentOfKind(t, ed.ID, dbtest.AgentCase{Kind: "custom", Name: "Checkout watcher"})
	run := e.d.RunOfAgent(t, ed.ID, agent)
	dash, _, _, err := e.svc.CreateRequestDashboard(e.ctx(ed), ed, e.general, []byte(board("Shop", "up")), "", run)
	if err != nil {
		t.Fatal(err)
	}
	id := uid(t, dash.ID)
	path := "/" + dash.ID + "/versions/1"
	ops := foldertest.Open(t, e.d, "Ops")
	exec := func(query string, args ...any) func() {
		return func() { e.d.Exec(t, query, args...) }
	}
	save := func(as string, parent int, title string) func() {
		return func() {
			decode[versionSavedJSON](t, e.do(as, http.MethodPost, "/"+dash.ID+"/versions", saveBody(board(title, "up"), parent, "")), http.StatusCreated)
		}
	}

	last := e.do("Vic", http.MethodGet, path, "")
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"a newer version by the same author", save("Ed", 1, "Shop")},
		{"a newer version by someone else", save("Ann", 2, "Shop")},
		{"a new title", save(ann.Name, 3, "Store")},
		{"new tags", exec(`UPDATE dashboards SET tags = '{prod}' WHERE id = $1`, id)},
		{"a move to another folder", func() { foldertest.Move(t, e.d, id, ops) }},
		{"a renamed folder", exec(`UPDATE folders SET title = 'Operations' WHERE id = $1`, ops)},
		{"a higher level on the folder", exec(`INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'edit')`, ops, vic.ID)},
		{"a lower level on the folder", exec(`UPDATE folder_permissions SET level = 'view' WHERE folder_id = $1`, ops)},
		{"a higher role", func() { vic.Role = auth.RoleAdmin; e.users["Vic"] = vic }},
		{"a renamed agent", exec(`UPDATE agents SET name = 'Till watcher' WHERE id = $1`, agent)},
		{"a lower role, which hides the agent's name", func() { vic.Role = auth.RoleViewer; e.users["Vic"] = vic }},
		{"a file that manages it", exec(`INSERT INTO provisioned_files (workspace_id, kind, path, dashboard_id, content_sha256) VALUES ('00000000-0000-0000-0000-000000000001', 'provisioned', 'shop.json', $1, 'x')`, id)},
		{"a starter", exec(`UPDATE dashboards SET created_via = 'starter' WHERE id = $1`, id)},
		{"queries left unverified", exec(`UPDATE dashboard_versions SET unverified = '{"panels":[{"panel_id":"p1","issues":[],"reason":"imported"}],"variables":[]}' WHERE dashboard_id = $1`, id)},
		{"a run that is gone", exec(`UPDATE dashboard_versions SET run_id = NULL WHERE dashboard_id = $1`, id)},
	} {
		tag := last.Header().Get("ETag")
		if again := e.reload("Vic", path, tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 || again.Header().Get("ETag") != tag {
			t.Fatalf("before %s: %d %s", step.name, again.Code, again.Body)
		}
		step.change()
		next := e.reload("Vic", path, tag)
		if next.Code != http.StatusOK || next.Header().Get("ETag") == tag || next.Body.String() == last.Body.String() {
			t.Errorf("after %s: %d, tag %s then %s\n%s", step.name, next.Code, tag, next.Header().Get("ETag"), next.Body)
		}
		if fresh := e.do("Vic", http.MethodGet, path, ""); fresh.Body.String() != next.Body.String() || fresh.Header().Get("ETag") != next.Header().Get("ETag") {
			t.Errorf("after %s, a reload and a first read differ", step.name)
		}
		last = next
	}
}

func TestATagIsNotSharedBetweenVersionsDashboardsWorkspacesOrReleases(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	other, _ := e.create(ed, e.general, board("Shop", "up"))
	decode[versionSavedJSON](t, e.do("Ed", http.MethodPost, "/"+id.String()+"/versions", saveBody(board("Shop", "up", "up"), 1, "")), http.StatusCreated)
	first := e.do("Ed", http.MethodGet, "/"+id.String()+"/versions/1", "")
	tag := first.Header().Get("ETag")
	for _, path := range []string{"/" + id.String() + "/versions/2", "/" + other.String() + "/versions/1"} {
		if rec := e.reload("Ed", path, tag); rec.Code != http.StatusOK {
			t.Errorf("%s answers %d to the tag of another version", path, rec.Code)
		}
	}

	body := decode[DashboardVersionJSON](t, first, http.StatusOK)
	here := workspace.With(t.Context(), workspace.Default())
	merged := body
	merged.Version.MergedProposalID = new(uuid.NewString())
	seen := map[string]string{}
	tagged := func(name, tag string, err error) {
		if err != nil || seen[tag] != "" {
			t.Errorf("%s has the tag of %q, %v", name, seen[tag], err)
		}
		seen[tag] = name
	}
	was, err := e.svc.versionTag(here, body)
	tagged("the version", was, err)
	there, err := e.svc.versionTag(workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()}), body)
	tagged("another workspace", there, err)
	proposed, err := e.svc.versionTag(here, merged)
	tagged("a merged proposal", proposed, err)
	e.svc.SetRelease("1.2.3 abc")
	released, err := e.svc.versionTag(here, body)
	tagged("another release", released, err)
}

func TestATagNeverAnswersForADashboardTheCallerCannotRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Vic", auth.RoleViewer)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	path := "/" + id.String()
	tag := e.do("Vic", http.MethodGet, path+"/versions/1", "").Header().Get("ETag")
	refused := func(name, as, path string, status int) {
		t.Helper()
		for _, sent := range []string{tag, "*"} {
			if rec := e.reload(as, path, sent); rec.Code != status || rec.Header().Get("ETag") != "" {
				t.Errorf("%s answers %d with tag %q to %s", name, rec.Code, rec.Header().Get("ETag"), sent)
			}
		}
	}
	refused("a missing version", "Vic", path+"/versions/2", http.StatusNotFound)
	foldertest.Move(t, e.d, id, foldertest.AdminsOnly(t, e.d, "Audit"))
	refused("a hidden dashboard", "Vic", path+"/versions/1", http.StatusNotFound)
	foldertest.Move(t, e.d, id, e.general)
	if err := e.svc.Delete(e.ctx(ed), ed, id); err != nil {
		t.Fatal(err)
	}
	refused("a dashboard in the trash", "Vic", path+"/versions/1", http.StatusNotFound)
	if _, _, err := e.svc.Undelete(e.ctx(ed), ed, id); err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `ALTER TABLE dashboard_versions RENAME TO gone_versions`)
	refused("a failed read", "Vic", path+"/versions/1", http.StatusInternalServerError)
}

func TestAReloadIsAnsweredWithoutReadingTheSpec(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	path := fmt.Sprintf("/%s/versions/1", id)
	tag := e.do("Ed", http.MethodGet, path, "").Header().Get("ETag")
	e.d.Exec(t, `UPDATE dashboard_versions SET spec = '{"panels":5}' WHERE dashboard_id = $1`, id)
	if rec := e.do("Ed", http.MethodGet, path, ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("a Spec that does not decode answers %d", rec.Code)
	}
	if rec := e.reload("Ed", path, tag); rec.Code != http.StatusNotModified {
		t.Errorf("a reload read the Spec and answers %d", rec.Code)
	}
}
