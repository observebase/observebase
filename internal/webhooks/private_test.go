package webhooks

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/egress"
)

func TestOnlyAnAllowedWebhookTakesPlainHTTPAndAnotherPort(t *testing.T) {
	const private = "http://hooks.example.com:8080/in"
	e := newEnv(t)
	body := func(rest string) string {
		return `{"name":"x","event_types":["webhook.updated"],"url":"` + private + `"` + rest + `}`
	}
	if r := e.do(e.router, http.MethodPost, "", body("")); r.status != http.StatusBadRequest {
		t.Fatalf("create without the allowance = %d %s", r.status, r.raw)
	}
	for _, bad := range []string{"http://u:p@hooks.example.com/in", "http://hooks.example.com/in#part", "http:hooks.example.com", "http:///in", "ftp://hooks.example.com/in"} {
		if r := e.do(e.router, http.MethodPost, "", strings.Replace(body(`,"allow_private":true`), private, bad, 1)); r.status != http.StatusBadRequest {
			t.Errorf("create with %s = %d %s", bad, r.status, r.raw)
		}
	}
	r := e.do(e.router, http.MethodPost, "", body(`,"allow_private":true`))
	if r.status != http.StatusCreated {
		t.Fatalf("create = %d %s", r.status, r.raw)
	}
	hook := r.body["webhook"].(map[string]any)
	id := hook["id"].(string)
	if hook["url"] != private || hook["allow_private"] != true {
		t.Errorf("created = %s", r.raw)
	}
	if r := e.do(e.router, http.MethodPost, "/"+id+"/test", ""); r.status != http.StatusOK {
		t.Fatalf("test = %d %s", r.status, r.raw)
	}
	if sent := e.recv.take(); len(sent) != 1 || sent[0].URL != private || sent[0].Reach != egress.ReachWorkspace {
		t.Errorf("sent = %+v", sent)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"allow_private":false}`); r.status != http.StatusBadRequest {
		t.Errorf("turning it off under an http address = %d %s", r.status, r.raw)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"allow_private":false,"url":"`+hookURL+`"}`); r.status != http.StatusOK || r.body["allow_private"] != false {
		t.Errorf("turning it off with a public address = %d %s", r.status, r.raw)
	}
	e.rename(id, "again")
	for _, sent := range e.pass() {
		if sent.Reach != egress.ReachPublic {
			t.Errorf("sent with reach %v after the allowance ended", sent.Reach)
		}
	}
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperuserSavesAPrivateWebhook(t *testing.T) {
	e := newEnv(t)
	limited := egress.PrivateTargets{Limited: true}
	e.svc.mayReach = func(ctx context.Context, _ string, saving egress.Saving) (bool, error) {
		return limited.Grant(ctx, "10.9.0.5", saving)
	}
	root := e.user("Root", auth.RoleAdmin)
	root.Role = auth.RoleSuperuser
	in := Input{Name: "x", URL: hookURL, EventTypes: []string{"webhook.updated"}, AllowPrivate: true}

	refused := e.do(e.router, http.MethodPost, "", `{"name":"x","event_types":["webhook.updated"],"url":"`+hookURL+`","allow_private":true}`)
	if refused.status != http.StatusForbidden || refused.body["code"] != egress.CodePrivateAddress {
		t.Errorf("an Admin saves a private address: %d %s", refused.status, refused.raw)
	}
	created, err := e.svc.Create(t.Context(), root, in)
	if err != nil {
		t.Fatal(err)
	}
	id := created.Webhook.ID
	e.rename(id, "renamed by an Admin")
	if _, err := e.svc.Test(t.Context(), uuidOf(t, id)); err != nil {
		t.Fatal(err)
	}
	if sent := e.recv.take(); len(sent) != 1 || sent[0].Reach != egress.ReachPrivate {
		t.Errorf("sent = %+v, want the Superuser's grant kept", sent)
	}
	moved := e.do(e.router, http.MethodPatch, "/"+id, `{"url":"`+strings.Replace(hookURL, "/in/", "/other/", 1)+`"}`)
	if moved.status != http.StatusForbidden || moved.body["code"] != egress.CodePrivateAddress {
		t.Errorf("an Admin moves a granted address: %d %s", moved.status, moved.raw)
	}
}
