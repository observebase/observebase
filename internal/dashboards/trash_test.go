package dashboards

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
)

func TestADeletedDashboardWaitsInTheTrashAndComesBackWithItsVersions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Vi", auth.RoleViewer)
	id, _ := e.create(ed, e.general, board("Shop", "up"))
	path := "/" + id.String()
	e.do("Ed", "POST", path+"/versions", saveBody(board("Shop", "up", "rate"), 1, ""))

	if rec := e.do("Ed", "DELETE", path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{path, path + "/versions", path + "/versions/1"} {
		if rec := e.do("Ed", "GET", p, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s in the trash = %d", p, rec.Code)
		}
	}
	if list := decode[dashboardListJSON](t, e.do("Ed", "GET", "", ""), http.StatusOK); len(list.Dashboards) != 0 {
		t.Errorf("the list shows %d dashboards", len(list.Dashboards))
	}
	if rec := e.do("Ed", "DELETE", path, ""); rec.Code != http.StatusNotFound {
		t.Errorf("a second delete = %d", rec.Code)
	}
	if got := e.activity(id); got != "dashboard.created@General dashboard.version_created@General dashboard.deleted@General" {
		t.Errorf("activity = %q", got)
	}

	if rec := e.do("Vi", "POST", path+"/restore", ""); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's restore = %d %s", rec.Code, rec.Body)
	}
	restored := decode[DashboardVersionJSON](t, e.do("Ed", "POST", path+"/restore", ""), http.StatusOK)
	if restored.Dashboard.Title != "Shop" || restored.Version.Version != 2 {
		t.Errorf("restored = %+v", restored)
	}
	if n := e.scalar(`SELECT count(*)::text FROM dashboard_versions WHERE dashboard_id = $1`, id); n != "2" {
		t.Errorf("%s versions after the restore", n)
	}
	if got := e.activity(id); got != "dashboard.created@General dashboard.version_created@General dashboard.deleted@General dashboard.undeleted@General" {
		t.Errorf("activity = %q", got)
	}
	if rec := e.do("Ed", "POST", path+"/restore", ""); rec.Code != http.StatusNotFound {
		t.Errorf("restoring a live dashboard = %d", rec.Code)
	}
	if err := e.svc.Purge(e.ctx(ed), ed, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("purging a live dashboard = %v", err)
	}
}

func TestADashboardInAFolderTheCallerCannotSeeAnswersNotFoundFromTheTrash(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	other := e.user("Other", auth.RoleEditor)
	id, _ := e.create(ed, e.personal(ed), board("Mine", "up"))
	if err := e.svc.Delete(e.ctx(ed), ed, id); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("Other", "POST", "/"+id.String()+"/restore", ""); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger's restore = %d", rec.Code)
	}
	if err := e.svc.Purge(e.ctx(other), other, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger's purge = %v", err)
	}
	vi := e.user("Vi", auth.RoleViewer)
	shared, _ := e.create(ed, e.general, board("Shared", "up"))
	if err := e.svc.Delete(e.ctx(ed), ed, shared); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Purge(e.ctx(vi), vi, shared); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("a viewer's purge = %v", err)
	}
}

func TestPurgingADashboardRunsTheDeleteCascades(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	old, _ := e.create(ed, e.general, board("Old", "up"))
	recent, _ := e.create(ed, e.general, board("Recent", "up"))
	for _, id := range []string{old.String(), recent.String()} {
		if rec := e.do("Ed", "DELETE", "/"+id, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("delete = %d", rec.Code)
		}
	}
	e.d.Exec(t, `UPDATE dashboards SET deleted_at = now() - interval '31 days' WHERE id = $1`, old)

	if err := e.svc.PurgeTrash(e.ctx(ed), time.Now().Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(`SELECT ((SELECT count(*) FROM dashboards WHERE id = $1) + (SELECT count(*) FROM dashboard_versions WHERE dashboard_id = $1))::text`, old); n != "0" {
		t.Errorf("%s rows outlived the purge", n)
	}
	if n := e.scalar(`SELECT count(*)::text FROM dashboards WHERE id = $1 AND deleted_at IS NOT NULL`, recent); n != "1" {
		t.Errorf("the recent dashboard left the trash early")
	}
	if err := e.svc.Purge(e.ctx(ed), ed, recent); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM dashboards WHERE id = $1`, recent); n != "0" {
		t.Errorf("the dashboard outlived its purge")
	}
	if err := e.svc.Purge(e.ctx(ed), ed, recent); !errors.Is(err, ErrNotFound) {
		t.Errorf("a second purge = %v", err)
	}
}
