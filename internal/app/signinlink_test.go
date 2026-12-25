package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/pkg/extension"
)

func printedLink(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := SignInLink(t.Context(), args, lookupOf(env), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func fragmentOf(t *testing.T, printed, name string) string {
	t.Helper()
	_, token, found := strings.Cut(printed, "/login#"+name+"=")
	if !found {
		t.Fatalf("printed %q, want a link with #%s=", printed, name)
	}
	return strings.TrimSpace(token)
}

func startWith(t *testing.T, env map[string]string) (string, func()) {
	t.Helper()
	addr := apptest.FreeAddr(t)
	env["OBSERVEBASE_HTTP_ADDR"] = addr
	setSettings(t, env)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, extension.Set{}) }()
	base := "http://" + addr
	eventually(t, "readiness", done, func() bool {
		resp, err := http.Get(base + "/readyz") //nolint:noctx // a probe loop
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	return base, func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("run = %v", err)
		}
	}
}

func post(t *testing.T, base, path, body string, session *http.Cookie) (int, map[string]any, *http.Cookie) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	if session != nil {
		req.AddCookie(session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	for _, c := range resp.Cookies() {
		if c.MaxAge > 0 {
			return resp.StatusCode, out, c
		}
	}
	return resp.StatusCode, out, nil
}

func TestAServerWithOnlyADatabaseTakesAnAdminAndKeepsTheirSecrets(t *testing.T) {
	d := dbtest.NewUnmigrated(t)
	env := map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_DATA_DIR": filepath.Join(t.TempDir(), "data"), "OBSERVEBASE_BUILTIN_AGENT": "off"}
	if code, _, stderr := printedLink(t, env); code != 1 || !strings.Contains(stderr, "start the server first") {
		t.Errorf("a link before the first start = %d %s", code, stderr)
	}

	base, stop := startWith(t, env)
	code, printed, stderr := printedLink(t, env)
	if code != 0 || !strings.Contains(printed, base+"/login#setup=") {
		t.Fatalf("setup link = %d %s %s", code, printed, stderr)
	}
	body := `{"token":"` + fragmentOf(t, printed, "setup") + `","email":"ada@example.com","name":"Ada"}`
	status, answer, session := post(t, base, "/api/v1/auth/link", body, nil)
	if status != http.StatusNoContent || session == nil {
		t.Fatalf("using the setup link = %d %v", status, answer)
	}
	status, made, _ := post(t, base, "/api/v1/datasources", `{"uid":"prom","name":"Prometheus","type":"prometheus","address":"http://127.0.0.1:1","secrets":{"bearer_token":"hunter2"}}`, session)
	if status != http.StatusCreated {
		t.Fatalf("saving a datasource with a credential = %d %v", status, made)
	}
	stop()

	base, stop = startWith(t, env)
	defer stop()
	if status, answer, _ := post(t, base, "/api/v1/auth/link", body, nil); status != http.StatusForbidden || answer["code"] != "link_refused" {
		t.Errorf("the used link after a restart = %d %v", status, answer)
	}
	code, printed, stderr = printedLink(t, env, "ada@example.com")
	if code != 0 {
		t.Fatalf("a link for the Admin = %d %s", code, stderr)
	}
	if status, answer, _ := post(t, base, "/api/v1/auth/link", `{"token":"`+fragmentOf(t, printed, "sign_in")+`"}`, nil); status != http.StatusNoContent {
		t.Errorf("signing in again = %d %v", status, answer)
	}
	if code, _, stderr := printedLink(t, env, "eve@example.com"); code != 1 || !strings.Contains(stderr, "ada@example.com") {
		t.Errorf("a link for nobody = %d %s", code, stderr)
	}

	env["OBSERVEBASE_DATA_DIR"] = t.TempDir()
	env["OBSERVEBASE_HTTP_ADDR"] = apptest.FreeAddr(t)
	setSettings(t, env)
	record, _ := exitRecord(t, Run(t.Context(), extension.Set{}))
	if record["error_code"] != "secret_key_unavailable" || !strings.Contains(record["detail"].(string), "OBSERVEBASE_DATA_DIR") {
		t.Errorf("a start without the key = %v", record)
	}
}

func TestTheLinkCommandLearnsFromTheRunningServerThatAProviderSignsIn(t *testing.T) {
	t.Parallel()
	for answer, want := range map[string]bool{
		`{"authenticated":false,"sign_in_off":false,"sso_label":"Test"}`: true,
		`{"authenticated":false,"sign_in_off":true}`:                     false,
		`{"authenticated":false}`:                                        false,
		`not json`:                                                       false,
	} {
		running := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/auth/session" {
				_, _ = w.Write([]byte(answer))
			}
		}))
		addr := running.Listener.Addr().String()
		if got := providerOfRunningServer(t.Context(), addr); got != want {
			t.Errorf("%s = %v, want %v", answer, got, want)
		}
		running.Close()
		if providerOfRunningServer(t.Context(), addr) {
			t.Error("a stopped server signs users in")
		}
	}
	if providerOfRunningServer(t.Context(), "no port") {
		t.Error("an address without a port signs users in")
	}
}

func TestASignInLinkSaysWhyItWasNotMade(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	env := func(extra ...string) map[string]string {
		out := map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL()}
		for i := 0; i < len(extra); i += 2 {
			out[extra[i]] = extra[i+1]
		}
		return out
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"too many arguments", env(), []string{"a", "b"}, "usage: observebase-server sign-in-link"},
		{"bad settings", map[string]string{}, nil, "OBSERVEBASE_DATABASE_URL is required"},
		{"no database", map[string]string{"OBSERVEBASE_DATABASE_URL": "postgres://observebase:" + dbPassword + "@127.0.0.1:1/shop?connect_timeout=5"}, nil, "database_unavailable"},
		{"a provider", env("OBSERVEBASE_OIDC_ISSUER_URL", "https://id.example.com", "OBSERVEBASE_OIDC_CLIENT_ID", "c", "OBSERVEBASE_OIDC_CLIENT_SECRET", "s", "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "example.com"), nil, "identity provider"},
	} {
		code, printed, stderr := printedLink(t, tc.env, tc.args...)
		if code != 1 || printed != "" || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, dbPassword) {
			t.Errorf("%s = %d %q %q, want %q", tc.name, code, printed, stderr, tc.want)
		}
	}
	if _, err := config.Load(lookupOf(env())); err != nil {
		t.Errorf("a database URL alone does not load: %v", err)
	}
}
