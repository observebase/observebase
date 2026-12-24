package workspaces

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestOnlyCreatingAWorkspaceAsksForAdmissionAndARefusalCreatesNothing(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	id := a.add("payments").String()
	var answer error
	a.svc.admit = func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET name = 'touched by a refused create'`); err != nil {
			t.Error(err)
		}
		return answer
	}
	service := extensiontest.Workspaces(t, a.d, a.svc.logger)
	a.routes = extensiontest.Serve(extensiontest.Superuser(a.root, "root"), NewHandler(a.svc, a.d.DB, service))

	answer = &NotAdmittedError{Code: "license_expired", Message: "the license ended, so this server takes no new workspaces"}
	refused := a.expect(http.MethodPost, "/workspaces", `{"slug":"search","name":"Search"}`, http.StatusConflict, "license_expired")
	if refused["error"] != answer.Error() {
		t.Errorf("refused = %v", refused)
	}
	answer = errors.New("the limits could not be read")
	a.expect(http.MethodPost, "/workspaces", `{"slug":"search","name":"Search"}`, http.StatusInternalServerError, "internal")
	if got := a.one(`SELECT string_agg(slug || ':' || name, ' ' ORDER BY slug) FROM workspaces WHERE slug = 'payments' OR name LIKE 'touched%' OR slug = 'search'`); got != "payments:payments" {
		t.Errorf("workspaces after two refused creates = %s", got)
	}

	for _, step := range []struct{ method, body string }{
		{http.MethodPatch, `{"name":"Pay"}`},
		{http.MethodPatch, `{"state":"suspended"}`},
		{http.MethodPatch, `{"state":"active"}`},
		{http.MethodDelete, ""},
	} {
		a.expect(step.method, "/workspaces/"+id, step.body, http.StatusOK, "")
	}
}
