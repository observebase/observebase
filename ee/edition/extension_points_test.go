package edition

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

type exampleSignIn struct{ nonce string }

func (*exampleSignIn) Label(context.Context) (string, bool) { return "Example SSO", true }

func (p *exampleSignIn) Begin(_ context.Context, attempt extension.SignInAttempt) (string, error) {
	p.nonce = attempt.Nonce
	return "https://idp.example/start?RelayState=" + url.QueryEscape(attempt.State), nil
}

func (p *exampleSignIn) Finish(_ context.Context, attempt extension.SignInAttempt, answer *http.Request) (extension.SignInIdentity, error) {
	if answer.PostFormValue("SAMLResponse") != "signed" || attempt.Nonce != p.nonce {
		return extension.SignInIdentity{}, errors.New("the answer is not signed")
	}
	return extension.SignInIdentity{Issuer: "idp", Subject: "kim", Email: "kim@example.com", EmailVerified: true, Name: "Kim"}, nil
}

func TestAnEnterpriseFeaturePlugsIntoEveryExtensionPoint(t *testing.T) {
	var core extension.Env
	var granted atomic.Pointer[uuid.UUID]
	s := extensiontest.Run(t, extension.Set{Name: "enterprise", Start: func(_ context.Context, env extension.Env) (extension.Parts, error) {
		core = env
		return extension.Parts{
			SignIn: &exampleSignIn{},
			RoleGuard: func(_ context.Context, grant extension.RoleGrant) error {
				if grant.To == extension.RoleAdmin && !grant.By.InstallSuperuser {
					return &extension.RoleRefusedError{NeededRole: extension.RoleInstallSuperuser}
				}
				return nil
			},
			DatasourceGrants: func(_ context.Context, userID uuid.UUID) ([]string, error) {
				if holder := granted.Load(); holder != nil && *holder == userID {
					return []string{"orders"}, nil
				}
				return nil, nil
			},
		}, nil
	}})
	root, admin := s.SignIn(t, "root", true), s.SignIn(t, "pat", false)

	kim := signInKim(t, s)
	var me extension.Principal
	if err := json.Unmarshal(s.Send(t, kim, http.MethodGet, "/api/v1/me", "").Body, &me); err != nil || me.Name != "Kim" {
		t.Fatalf("the session of a single sign-on = %+v, %v", me, err)
	}
	id := uuid.MustParse(me.ID)

	restricted := `{"uid":"orders","type":"prometheus","name":"Orders","address":"http://127.0.0.1:1","audience":"admins"}`
	if got := s.Send(t, admin, http.MethodPost, "/api/v1/datasources", restricted); got.Status != http.StatusCreated {
		t.Fatalf("create a datasource = %d %s", got.Status, got.Body)
	}
	seen := func() bool {
		return strings.Contains(string(s.Send(t, kim, http.MethodGet, "/api/v1/datasources", "").Body), `"uid":"orders"`)
	}
	if seen() {
		t.Error("a user without a grant sees a restricted datasource")
	}
	granted.Store(&id)
	if !seen() {
		t.Error("a user with a grant does not see the datasource")
	}
	granted.Store(nil)
	if seen() {
		t.Error("a user keeps a datasource after the grant is gone")
	}

	for _, c := range []struct {
		session, role string
		want          int
	}{
		{admin, "editor", http.StatusOK}, {admin, "admin", http.StatusForbidden}, {root, "admin", http.StatusOK},
	} {
		got := s.Send(t, c.session, http.MethodPatch, "/api/v1/users/"+id.String(), `{"role":"`+c.role+`"}`)
		if got.Status != c.want || got.Status == http.StatusForbidden && !strings.Contains(string(got.Body), `"needed_role":"superuser"`) {
			t.Errorf("role %s = %d %s, want %d", c.role, got.Status, got.Body, c.want)
		}
	}

	ctx := workspaces.In(t.Context(), workspaces.First)
	accounts := func() int {
		n, err := core.Usage.ActiveAccounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	directory := extension.Principal{Kind: "service_account", ID: uuid.NewString(), Name: "directory", Role: extension.RoleAdmin}
	if got := accounts(); got != 3 {
		t.Errorf("%d active accounts, want 3", got)
	}
	if err := core.Provisioning.Deactivate(ctx, directory, id); err != nil {
		t.Fatal(err)
	}
	if got := s.Send(t, kim, http.MethodGet, "/api/v1/me", "").Status; got != http.StatusUnauthorized || accounts() != 2 {
		t.Errorf("a deactivated account's session = %d with %d active accounts", got, accounts())
	}
	if err := core.Provisioning.Reactivate(ctx, directory, id); err != nil || accounts() != 3 {
		t.Errorf("reactivate = %v with %d active accounts", err, accounts())
	}
}

func signInKim(t *testing.T, s extensiontest.Server) string {
	t.Helper()
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(method, path, body string, cookies []*http.Cookie) (location string, set []*http.Cookie) {
		req, err := http.NewRequestWithContext(t.Context(), method, s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.Header.Get("Location"), resp.Cookies()
	}
	provider, state := send(http.MethodGet, "/api/v1/auth/sso/login", "", nil)
	to, err := url.Parse(provider)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"RelayState": {to.Query().Get("RelayState")}, "SAMLResponse": {"signed"}}
	landed, session := send(http.MethodPost, extension.SignInCallbackPath, form.Encode(), state)
	for _, c := range session {
		if c.Name == "observebase_session" {
			return c.Value
		}
	}
	t.Fatalf("no session, sent to %q", landed)
	return ""
}
