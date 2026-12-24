package extensiontest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type singleSignOn struct{ extension.SignInProvider }

func (singleSignOn) Label(context.Context) (string, bool) { return "Test", true }

type route struct{ path string }

func (r route) Register(api extension.Routes) {
	api.GET(r.path, extension.RoleInstallManager, extension.Read, func(c *gin.Context) { c.Status(http.StatusNoContent) })
}

func TestAnEditionServesANewWorkspaceItsWebPagesAndTheInstallAudit(t *testing.T) {
	var core atomic.Pointer[workspaces.Service]
	var usage extension.Usage
	set := extension.Set{
		Name: "test-edition",
		Web:  fstest.MapFS{"index.html": {Data: []byte("the edition's page")}},
		Configure: func(context.Context, extension.ConfigureEnv) (extension.Edition, error) {
			return extension.Edition{MultiWorkspace: true}, nil
		},
		Start: func(_ context.Context, env extension.Env) (extension.Parts, error) {
			usage = env.Usage
			core.Store(env.Workspaces)
			return extension.Parts{
				API:    []extension.Registrar{env.InstallAudit},
				SignIn: singleSignOn{},
				RoleGuard: func(context.Context, extension.RoleGrant) error {
					return &extension.RoleRefusedError{NeededRole: extension.RoleAdmin}
				},
			}, nil
		},
	}
	s := extensiontest.Run(t, set)
	root, plain := s.SignIn(t, "root", true), s.SignIn(t, "pat", false)

	if n, err := usage.ActiveAccounts(workspaces.In(t.Context(), workspaces.First)); err != nil || n != 2 {
		t.Errorf("the edition counts %d active accounts, %v, want 2", n, err)
	}

	if got := s.Send(t, "", http.MethodGet, "/api/v1/auth/session", "").Body; string(got) != `{"authenticated":false,"sign_in_off":false,"sso_label":"Test"}` {
		t.Errorf("signed out = %s", got)
	}
	var pat extension.Principal
	if err := json.Unmarshal(s.Send(t, plain, http.MethodGet, "/w/default/api/v1/me", "").Body, &pat); err != nil {
		t.Fatal(err)
	}
	if got := s.Send(t, root, http.MethodPatch, "/w/default/api/v1/users/"+pat.ID, `{"role":"viewer"}`); got.Status != http.StatusForbidden || !strings.Contains(string(got.Body), `"needed_role":"admin"`) {
		t.Errorf("a role change the edition refuses = %d %s", got.Status, got.Body)
	}

	added := extensiontest.AddWorkspace(t, s.DB, "payments")
	if got := s.Send(t, root, http.MethodGet, "/w/payments/api/v1/dashboards", "").Status; got != http.StatusNotFound {
		t.Errorf("a workspace the server has not read yet = %d", got)
	}
	core.Load().Refresh(t.Context())
	if err := core.Load().SetUp(t.Context(), added); err != nil {
		t.Errorf("set up: %v", err)
	}
	core.Load().Record(t.Context(), extension.Principal{}, workspaces.EventUpdated, added, "payments", map[string]any{"slug": "payments"})
	if got := s.DB.AuditEvents(t, workspaces.EventUpdated); len(got) != 1 || got[0].TargetID != added.String() || got[0].ActorKind != "system" {
		t.Errorf("recorded %+v", got)
	}
	if got := s.Send(t, root, http.MethodGet, "/w/payments/api/v1/dashboards", "").Status; got != http.StatusOK {
		t.Errorf("the added workspace = %d", got)
	}
	if got := s.Send(t, root, http.MethodGet, "/api/v1/install/audit/events", "").Status; got != http.StatusOK {
		t.Errorf("a Superuser reads the install audit = %d", got)
	}
	if got := s.SendFromCLI(t, s.SignInFromCLI(t, "root", extension.Read), http.MethodGet, "/api/v1/install/audit/events", "").Status; got != http.StatusOK {
		t.Errorf("a Superuser's read-only CLI sign-in reads the install audit = %d", got)
	}
	if got := s.Send(t, plain, http.MethodGet, "/api/v1/install/audit/events", "").Status; got != http.StatusForbidden {
		t.Errorf("an Admin reads the install audit = %d", got)
	}
	if got := s.Send(t, root, http.MethodGet, "/login", "").Body; string(got) != "the edition's page" {
		t.Errorf("login page = %q", got)
	}
}

func TestADatabaseWithAnEditionsMigrationsHoldsItsTables(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"00001_widgets.sql": {Data: []byte("-- +goose Up\nCREATE TABLE te_widgets (id int);\n")}}
	d := extensiontest.NewDatabaseWith(t, extension.MigrationSet{Prefix: "te_", Files: files})
	shared := extensiontest.Tables{Shared: map[string]string{"te_widgets": "A test edition's table."}}
	if problems := extensiontest.IsolationProblems(t, d, shared); len(problems) > 0 {
		t.Error(problems)
	}
}

func TestServeHoldsTheRoleFloorsAndWorkspacesReachesTheDatabase(t *testing.T) {
	t.Parallel()
	d := extensiontest.NewDatabase(t)
	logger, _ := extensiontest.NewLogger()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := extensiontest.Workspaces(t, d, logger).DestroyKeys(ctx, workspaces.First); err != nil {
		t.Errorf("destroy keys: %v", err)
	}
	for _, c := range []struct {
		caller extension.Principal
		want   int
	}{
		{extensiontest.Superuser(uuid.NewString(), "root"), http.StatusNoContent},
		{extension.Principal{ID: uuid.NewString(), Role: extension.RoleAdmin}, http.StatusForbidden},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/thing", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := answer(extensiontest.Serve(c.caller, route{"/thing"}), req); got != c.want {
			t.Errorf("%s = %d, want %d", c.caller.Name, got, c.want)
		}
	}
}

func answer(h http.Handler, r *http.Request) int {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}
