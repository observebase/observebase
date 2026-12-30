package notifications

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const password = "hunter2-mail"

var testKey = sealed.Key("0123456789abcdef0123456789abcdef")

type allowlist struct{}

func (allowlist) Allowed(context.Context) (domains.List, error) {
	p, err := domains.ParsePattern("*.example.com")
	return domains.List{p}, err
}

type outbox struct {
	mu   sync.Mutex
	sent []egress.Mail
	err  error
	stop func()
	hang bool
	left time.Duration
}

func (o *outbox) SendMail(ctx context.Context, m egress.Mail) error {
	o.keep(ctx, m)
	if o.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	if o.stop != nil {
		o.stop()
		return context.Canceled
	}
	return o.err
}

func (o *outbox) keep(ctx context.Context, m egress.Mail) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, m)
	if until, ok := ctx.Deadline(); ok {
		o.left = time.Until(until)
	}
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	svc    *Service
	worker *Worker
	out    *outbox
	logs   *logtest.Capture
	router *gin.Engine
	caller auth.Principal
}

func newEnv(t *testing.T, key sealed.Key) *env {
	t.Helper()
	logger, logs := logtest.New()
	e := &env{t: t, d: dbtest.New(t), out: &outbox{}, logs: logs, caller: auth.Principal{Kind: auth.KindUser, ID: uuid.NewString(), Name: "Ada", Role: auth.RoleAdmin}}
	e.svc = NewService(Deps{DB: e.d.DB, Domains: allowlist{}, Key: key, Logger: logger})
	e.worker = e.workerWith(key, logger)
	e.router = gin.New()
	e.router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.caller))
	})
	NewHandler(e.svc, logger).Register(auth.NewRoutes(e.router.Group("/api/v1")))
	return e
}

func (e *env) workerWith(key sealed.Key, logger *slog.Logger) *Worker {
	return NewWorker(WorkerDeps{DB: e.d.DB, Sender: e.out, Key: key, Served: workspace.NewServed(workspace.Default()), Logger: logger,
		Base: func(context.Context) *url.URL { return &url.URL{Scheme: "https", Host: "observebase.example.com"} }})
}

func (e *env) do(method, path, body string) (int, map[string]any) {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, httptest.NewRequestWithContext(e.t.Context(), method, "/api/v1"+path, strings.NewReader(body)))
	if strings.Contains(w.Body.String(), password) {
		e.t.Errorf("%s %s returns the password: %s", method, path, w.Body)
	}
	out := map[string]any{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			e.t.Fatal(err)
		}
	}
	return w.Code, out
}

func (e *env) want(method, path, body string, status int, code string) map[string]any {
	e.t.Helper()
	got, out := e.do(method, path, body)
	if got != status || (code != "" && out["code"] != code) {
		e.t.Errorf("%s %s %s = %d %v, want %d %s", method, path, body, got, out, status, code)
	}
	return out
}

func server(change string) string {
	fields := map[string]any{"host": "smtp.example.com", "port": 587, "security": "starttls", "username": "ops", "password": password, "from_address": "Observebase <alerts@example.com>"}
	changed := map[string]any{}
	if err := json.Unmarshal([]byte("{"+change+"}"), &changed); err != nil {
		panic(err)
	}
	for name, value := range changed {
		if value == nil {
			delete(fields, name)
			continue
		}
		fields[name] = value
	}
	raw, _ := json.Marshal(fields)
	return string(raw)
}

func TestAnAdminSetsAMailServerWhosePasswordIsNeverShown(t *testing.T) {
	e := newEnv(t, testKey)
	if got := e.want(http.MethodGet, "/mail-server", "", http.StatusOK, ""); got["mail_server"] != nil || got["secret_key_set"] != true {
		t.Errorf("before = %v", got)
	}
	e.want(http.MethodDelete, "/mail-server", "", http.StatusNotFound, "mail_server_missing")
	saved := e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	if saved["password_set"] != true || saved["host"] != "smtp.example.com" || saved["updated_by"] != "Ada" || saved["from_address"] != "Observebase <alerts@example.com>" {
		t.Errorf("saved = %v", saved)
	}
	stored := func() []byte {
		var raw []byte
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT password_ciphertext FROM mail_servers`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	first := stored()
	if len(first) == 0 || strings.Contains(string(first), password) {
		t.Error("the password is stored in the clear")
	}
	e.want(http.MethodPut, "/mail-server", server(`"password":null,"from_address":"pager@example.com"`), http.StatusOK, "")
	if string(stored()) != string(first) {
		t.Error("saving without a password changed it")
	}
	for _, moved := range []string{`"host":"evil.example.com"`, `"port":2525`, `"security":"tls"`, `"username":"root"`, `"allow_private":true`} {
		e.want(http.MethodPut, "/mail-server", server(`"password":null,`+moved), http.StatusBadRequest, "invalid_request")
	}
	open := e.want(http.MethodPut, "/mail-server", server(`"password":null,"username":null,"security":"none","port":25`), http.StatusOK, "")
	if open["password_set"] != false || open["username"] != nil || stored() != nil {
		t.Errorf("a server without a sign-in = %v", open)
	}
	e.want(http.MethodDelete, "/mail-server", "", http.StatusNoContent, "")
	e.logs.AssertAbsent(t, password)
}

func TestAMailServerThatCannotBeUsedIsRefused(t *testing.T) {
	e := newEnv(t, testKey)
	for _, change := range []string{
		`"host":"10.0.0.5"`, `"host":"localhost"`, `"port":0`, `"port":65536`, `"security":"ssl"`, `"security":"none"`, `"username":null`, `"password":""`, `"password":null`,
		`"username":"a\r\nb"`, `"from_address":"nobody"`, `"from_address":"a@example.com\r\nBcc: b@example.com"`, `"from_address":"` + strings.Repeat("a", 320) + `@example.com"`,
	} {
		e.want(http.MethodPut, "/mail-server", server(change), http.StatusBadRequest, "invalid_request")
	}
	e.want(http.MethodPut, "/mail-server", server(`"host":"smtp.example.net"`), http.StatusForbidden, "outbound_domain_not_allowed")
	e.want(http.MethodGet, "/mail-server", "", http.StatusOK, "")

	keyless := newEnv(t, nil)
	keyless.want(http.MethodPut, "/mail-server", server(""), http.StatusConflict, "secret_key_missing")

	e.caller.Role = auth.RoleEditor
	for _, route := range [][2]string{{"GET", "/mail-server"}, {"PUT", "/mail-server"}, {"DELETE", "/mail-server"}, {"GET", "/notifications"}, {"POST", "/notifications/test"}} {
		e.want(route[0], route[1], server(""), http.StatusForbidden, "forbidden_role")
	}
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperuserSavesAPrivateMailServer(t *testing.T) {
	e := newEnv(t, testKey)
	limited := egress.PrivateTargets{Limited: true}
	e.svc.mayReach = func(ctx context.Context, _ string, saving egress.Saving) (bool, error) {
		return limited.Grant(ctx, "10.9.0.5", saving)
	}
	private := server(`"allow_private":true`)
	e.want(http.MethodPut, "/mail-server", private, http.StatusForbidden, egress.CodePrivateAddress)
	e.caller.Role = auth.RoleSuperuser
	e.want(http.MethodPut, "/mail-server", private, http.StatusOK, "")
	e.caller.Role = auth.RoleAdmin
	e.want(http.MethodPut, "/mail-server", server(`"allow_private":true,"from_address":"pager@example.com"`), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	e.worker.pass(t.Context())
	if len(e.out.sent) != 1 || e.out.sent[0].Reach != egress.ReachPrivate {
		t.Errorf("sent = %+v, want the Superuser's grant kept", e.out.sent)
	}
	e.want(http.MethodPut, "/mail-server", server(`"allow_private":true,"host":"other.example.com"`), http.StatusForbidden, egress.CodePrivateAddress)
}
