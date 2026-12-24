package public_test

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestALinkStopsOpeningWhileItsDashboardOrObservationIsInTheTrash(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, boardSpec)
	link := w.create(t, "admin", board, `{"variables":"frozen"}`)
	incident := w.observation(t, admin, w.general, "Incident")
	w.publish(t, admin, incident)
	rca := w.shareRCA(t, "admin", incident, 1, `{}`)
	w.db.Exec(t, `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = $1, deleted_by_name = 'admin' WHERE id = $2`, admin.ID, board)
	w.db.Exec(t, `UPDATE observations SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = $1, deleted_by_name = 'admin' WHERE id = $2`, admin.ID, incident)

	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+link.Token, ""), 404, "not_found", "public link not found")
	wantError(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+rca.Token+"/rca", ""), 404, "not_found", "public link not found")

	w.db.Exec(t, `UPDATE dashboards SET deleted_at = NULL, deleted_by_kind = NULL, deleted_by_id = NULL, deleted_by_name = NULL WHERE id = $1`, board)
	w.db.Exec(t, `UPDATE observations SET deleted_at = NULL, deleted_by_kind = NULL, deleted_by_id = NULL, deleted_by_name = NULL WHERE id = $1`, incident)
	wantStatus(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+link.Token, ""), http.StatusOK)
	wantStatus(t, w.api.do(t, "", http.MethodGet, "/api/v1/public/"+rca.Token+"/rca", ""), http.StatusOK)
}
