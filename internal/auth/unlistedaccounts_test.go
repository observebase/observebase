package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnAccountTheFileNoLongerListsIsDeletedAndItsKeyRefusedAndTheSameFileBringsItBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	admin := adminSession{e, e.signIn("root@example.com")}
	_, manual := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"manual"}`)
	_, manualKey := admin.do(http.MethodPost, "/api/v1/service-accounts/"+manual["id"].(string)+"/keys", `{"name":"k"}`)

	kept := FileAccount{Name: "kept", Role: "viewer", Key: newFileKey(t)}
	removed := FileAccount{Name: "removed", Role: "editor", TakesRuns: true, Key: newFileKey(t)}
	provision := func(accounts ...FileAccount) {
		t.Helper()
		if err := e.svc.EnsureProvisioned(ctx, accounts); err != nil {
			t.Fatal(err)
		}
	}
	signsIn := func(token string) bool {
		t.Helper()
		return e.do(req{path: "/api/v1/me", header: bearer(token)}).Code == http.StatusOK
	}
	provision(kept, removed)
	owner := e.one(`SELECT id FROM users WHERE email = 'root@example.com'`)
	agent := e.d.AgentOfKind(t, owner, dbtest.AgentCase{Kind: "service_account", Name: "placeholder"})
	e.d.Exec(t, `UPDATE agents SET service_account_id = (SELECT id FROM service_accounts WHERE name = 'removed') WHERE id = $1`, agent)
	e.d.Exec(t, `DELETE FROM service_accounts WHERE name = 'placeholder'`)
	run := e.d.RunOfAgent(t, owner, agent)
	removedID := e.one(`SELECT id FROM service_accounts WHERE name = 'removed'`)

	provision(kept)
	if signsIn(string(removed.Key.(fileKey))) {
		t.Error("the key of an account the file no longer lists still works")
	}
	if !signsIn(string(kept.Key.(fileKey))) || !signsIn(manualKey["token"].(string)) {
		t.Error("another account lost its key")
	}
	if got := e.one(`SELECT string_agg(name, ' ' ORDER BY name) FROM service_accounts`); got != "kept manual" {
		t.Errorf("accounts = %s", got)
	}
	if got := e.one(`SELECT agent_id FROM runs WHERE id = $1`, run); got != agent.String() {
		t.Errorf("the run of the deleted account belongs to %s, want %s", got, agent)
	}
	if n := strings.Count(e.logs.String(), "deleted a service account that the service-accounts file no longer lists"); n != 1 {
		t.Errorf("%d log lines about the deleted account: %s", n, e.logs)
	}

	provision(kept, removed)
	if !signsIn(string(removed.Key.(fileKey))) {
		t.Error("the same name and key did not come back")
	}
	if e.one(`SELECT id FROM service_accounts WHERE name = 'removed'`) == removedID {
		t.Error("the account came back as the old one")
	}

	provision()
	if got := e.one(`SELECT string_agg(name, ' ') FROM service_accounts`); got != "manual" {
		t.Errorf("accounts without a file = %s", got)
	}
}
