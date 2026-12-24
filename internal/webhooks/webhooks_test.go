package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const (
	hookURL   = "https://hooks.example.com/in/T0-private-path?token=receiver-token"
	adminName = "Ada <ops> & co"
)

var (
	testKey  = sealed.Key("0123456789abcdef0123456789abcdef")
	otherKey = sealed.Key("fedcba9876543210fedcba9876543210")
)

type users struct {
	mu  sync.Mutex
	by  map[string]auth.Principal
	err error
}

func (p *users) Principal(_ context.Context, _ auth.PrincipalKind, id string) (auth.Principal, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return auth.Principal{}, p.err
	}
	found, ok := p.by[id]
	if !ok {
		return auth.Principal{}, auth.ErrPrincipalGone
	}
	return found, nil
}

func (p *users) set(fn func(*users)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p)
}

type receiver struct {
	mu     sync.Mutex
	sent   []egress.SendRequest
	answer func() (egress.SendResult, error)
	got    chan struct{}
}

func (r *receiver) Send(_ context.Context, req egress.SendRequest) (egress.SendResult, error) {
	r.mu.Lock()
	r.sent = append(r.sent, req)
	answer := r.answer
	r.mu.Unlock()
	select {
	case r.got <- struct{}{}:
	default:
	}
	if answer == nil {
		return egress.SendResult{Status: http.StatusNoContent}, nil
	}
	return answer()
}

func (r *receiver) take() []egress.SendRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	sent := r.sent
	r.sent = nil
	return sent
}

func (r *receiver) reply(status int, retryAfter time.Duration, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = func() (egress.SendResult, error) {
		return egress.SendResult{Status: status, RetryAfter: retryAfter}, err
	}
}

type allowlist struct{ err error }

func (a allowlist) Allowed(context.Context) (domains.List, error) {
	if a.err != nil {
		return nil, a.err
	}
	p, err := domains.ParsePattern("hooks.example.com")
	return domains.List{p}, err
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	store  *activity.Store
	users  *users
	recv   *receiver
	logger *slog.Logger
	logs   *logtest.Capture
	svc    *Service
	worker *Worker
	admin  auth.Principal
	caller auth.Principal
	router *gin.Engine
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	e := &env{
		t: t, d: d, store: activity.NewStore(d.DB, folders.NewAccess(d.DB)), users: &users{by: map[string]auth.Principal{}},
		recv: &receiver{got: make(chan struct{}, 1)}, logger: logger, logs: logs,
	}
	e.admin = e.user(adminName, auth.RoleAdmin)
	e.caller = e.admin
	e.svc = e.service(testKey, allowlist{})
	e.worker = e.newWorker(testKey)
	e.router = e.routerFor(e.svc)
	return e
}

func (e *env) service(key sealed.Key, list egress.Allowlist) *Service {
	return NewService(Deps{DB: e.d.DB, Activity: e.store, Principals: e.users, Domains: list, Sender: e.recv, Key: key, Logger: e.logger})
}

func (e *env) newWorker(key sealed.Sealer) *Worker {
	return NewWorker(WorkerDeps{DB: e.d.DB, Activity: e.store, Principals: e.users, Sender: e.recv, Key: key, InstanceID: "test", Logger: e.logger, Served: workspace.NewServed(workspace.Default())})
}

func (e *env) routerFor(svc *Service) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.caller))
	})
	NewHandler(svc, e.logger).Register(auth.NewRoutes(r.Group("/api/v1")))
	return r
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	var id string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, md5($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	e.users.set(func(p2 *users) { p2.by[id] = p })
	return p
}

type reply struct {
	status int
	body   map[string]any
	raw    string
}

func (e *env) do(router *gin.Engine, method, path, body string) reply {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), method, "/api/v1/webhooks"+path, strings.NewReader(body))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return reply{status: w.Code, body: out, raw: w.Body.String()}
}

func (e *env) create(name, format string, types ...string) (string, string) {
	e.t.Helper()
	created, err := e.svc.Create(e.t.Context(), e.admin, Input{Name: name, URL: hookURL, Format: format, EventTypes: types})
	if err != nil {
		e.t.Fatal(err)
	}
	return created.Webhook.ID, created.Secret
}

func (e *env) update(id string, p Patch) Webhook {
	e.t.Helper()
	w, err := e.svc.Update(e.t.Context(), e.admin, uuidOf(e.t, id), p)
	if err != nil {
		e.t.Fatal(err)
	}
	return w
}

func (e *env) rename(id, name string) { e.update(id, Patch{Name: &name}) }

func (e *env) disable(id string) {
	off := false
	e.update(id, Patch{Enabled: &off})
}

func uuidOf(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	u, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) hook(id string) Webhook {
	e.t.Helper()
	row, err := e.d.Queries().GetWebhook(e.t.Context(), uuidOf(e.t, id))
	if err != nil {
		e.t.Fatal(err)
	}
	return webhookOf(row)
}

func (e *env) retriesIn(id string) time.Duration {
	e.t.Helper()
	var seconds float64
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `SELECT extract(epoch FROM next_attempt_at - clock_timestamp())::double precision FROM webhooks WHERE id = $1`, id).Scan(&seconds)
	if err != nil {
		e.t.Fatal(err)
	}
	return time.Duration(seconds * float64(time.Second))
}

func (e *env) runPostgresBehindTheServer(by time.Duration) {
	e.t.Helper()
	e.d.Exec(e.t, fmt.Sprintf(`CREATE SCHEMA late;
		CREATE FUNCTION late.clock_timestamp() RETURNS timestamptz LANGUAGE sql VOLATILE AS $$ SELECT pg_catalog.clock_timestamp() - interval '%d seconds' $$;
		GRANT USAGE ON SCHEMA late TO PUBLIC`, int(by.Seconds())))
	late, err := db.Open(e.t.Context(), db.Config{URL: e.d.URL() + "&search_path=late,pg_catalog,public", TestWorkspace: workspace.Default()}, e.logger)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(late.Close)
	e.d.DB = late
	e.store = activity.NewStore(late, folders.NewAccess(late))
	e.svc = e.service(testKey, allowlist{})
	e.worker = e.newWorker(testKey)
}

func (e *env) attempts(id string) []string {
	e.t.Helper()
	listing, err := e.svc.Deliveries(e.t.Context(), uuidOf(e.t, id), httpapi.PageRequest{Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, d := range slices.Backward(listing.Deliveries) {
		parts := []string{d.EventType, d.Outcome}
		if d.ErrorCode != "" {
			parts = append(parts, d.ErrorCode)
		}
		if d.StatusCode != nil {
			parts = append(parts, fmt.Sprint(*d.StatusCode))
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

func (e *env) pass() []egress.SendRequest {
	e.t.Helper()
	e.worker.pass(e.t.Context())
	return e.recv.take()
}

func TestAnAdminSetsUpAWebhookWhoseSecretIsShownOnlyOnce(t *testing.T) {
	e := newEnv(t)
	r := e.do(e.router, http.MethodPost, "", `{"name":"  Ops alerts ","url":"https://Hooks.Example.com:443/in/T0-private-path?token=receiver-token","event_types":["webhook.updated"]}`)
	if r.status != http.StatusCreated {
		t.Fatalf("create = %d %s", r.status, r.raw)
	}
	hook := r.body["webhook"].(map[string]any)
	secret, _ := r.body["secret"].(string)
	id, _ := hook["id"].(string)
	owner := hook["owner"].(map[string]any)
	if hook["name"] != "Ops alerts" || hook["url"] != hookURL || hook["format"] != FormatGeneric || fmt.Sprint(hook["event_types"]) != "[webhook.updated]" ||
		hook["enabled"] != true || hook["state"] != StateSending || hook["disabled_reason"] != nil || hook["disabled_at"] != nil ||
		hook["consecutive_failures"] != 0.0 || hook["waiting_events"] != nil || owner["id"] != e.admin.ID || owner["kind"] != "user" {
		t.Errorf("created = %s", r.raw)
	}
	if !strings.HasPrefix(secret, secretPrefix) || len(secret) != len(secretPrefix)+43 {
		t.Errorf("secret = %q", secret)
	}
	var stored []byte
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT secret_ciphertext FROM webhooks WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(secret)) || bytes.Contains(stored, []byte(secret[len(secretPrefix):])) {
		t.Error("the secret is stored in the clear")
	}
	if opened, err := openSecret(t.Context(), testKey, uuidOf(t, id), stored); err != nil || opened != secret {
		t.Errorf("the stored secret opens to %q, %v", opened, err)
	}
	if _, err := openSecret(t.Context(), otherKey, uuidOf(t, id), stored); !errors.Is(err, ErrSecretUnreadable) {
		t.Errorf("another key = %v", err)
	}

	list := e.do(e.router, http.MethodGet, "", "")
	if list.status != http.StatusOK || len(list.body["webhooks"].([]any)) != 1 || strings.Contains(list.raw, "secret") || strings.Contains(list.raw, secretPrefix) {
		t.Errorf("list = %d %s", list.status, list.raw)
	}
	off := e.do(e.router, http.MethodPatch, "/"+id, `{"name":"Renamed","format":"slack","enabled":false}`)
	if off.body["state"] != StateDisabled || off.body["disabled_reason"] != ReasonManual || off.body["format"] != FormatSlack || off.body["disabled_at"] == nil {
		t.Errorf("disabled = %s", off.raw)
	}
	if again := e.do(e.router, http.MethodPatch, "/"+id, `{"enabled":false}`); again.body["disabled_at"] != off.body["disabled_at"] {
		t.Errorf("disabling twice keeps the first time: %s", again.raw)
	}
	if on := e.do(e.router, http.MethodPatch, "/"+id, `{"enabled":true,"url":"https://hooks.example.com/moved","event_types":["webhook.deleted","webhook.updated"]}`); on.body["state"] != StateSending || on.body["url"] != "https://hooks.example.com/moved" {
		t.Errorf("enabled = %s", on.raw)
	}
	if same := e.do(e.router, http.MethodPatch, "/"+id, `{}`); same.status != http.StatusOK {
		t.Errorf("an empty patch = %d", same.status)
	}
	rotated := e.do(e.router, http.MethodPost, "/"+id+"/secret", "")
	newSecret, _ := rotated.body["secret"].(string)
	if rotated.status != http.StatusOK || newSecret == secret || !strings.HasPrefix(newSecret, secretPrefix) {
		t.Errorf("rotate = %d %s", rotated.status, rotated.raw)
	}
	if r := e.do(e.router, http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Errorf("delete = %d", r.status)
	}
	if r := e.do(e.router, http.MethodDelete, "/"+id, ""); r.status != http.StatusNotFound || r.raw != `{"code":"not_found","error":"webhook not found"}` {
		t.Errorf("delete again = %d %s", r.status, r.raw)
	}

	rows, err := e.d.SQLDB(t).QueryContext(t.Context(), `SELECT type, data::text FROM activity WHERE target_id = $1 ORDER BY seq`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var types, data []string
	for rows.Next() {
		var typ, d string
		if err := rows.Scan(&typ, &d); err != nil {
			t.Fatal(err)
		}
		types, data = append(types, typ), append(data, d)
	}
	want := []string{activity.TypeWebhookCreated, activity.TypeWebhookUpdated, activity.TypeWebhookUpdated, activity.TypeWebhookSecretRotated, activity.TypeWebhookDeleted}
	if !slices.Equal(types, want) {
		t.Errorf("activity = %v, want %v (an unchanged patch records nothing)", types, want)
	}
	if !strings.Contains(data[2], `"url_changed": true`) || !strings.Contains(data[2], `"enabled": {"to": true, "from": false}`) || !strings.Contains(data[0], `"host": "hooks.example.com"`) {
		t.Errorf("activity data = %v", data)
	}
	for _, leak := range []string{"T0-private-path", "receiver-token", secret, newSecret} {
		if strings.Contains(strings.Join(data, ""), leak) {
			t.Errorf("activity holds %q", leak)
		}
	}
	e.logs.Find(t, "webhook created")
	e.logs.Find(t, "webhook secret rotated")
	e.logs.Find(t, "webhook deleted")
	e.logs.AssertAbsent(t, "T0-private-path", "receiver-token", "/moved", secret, newSecret)
}

func TestEveryWebhookRouteRefusesABadRequestWithItsProblem(t *testing.T) {
	e := newEnv(t)
	id, _ := e.create("hook", "", "webhook.updated")
	unknown := "/00000000-0000-4000-8000-000000000001"
	body := func(name, url, format, types string) string {
		raw, _ := json.Marshal(map[string]any{"name": name, "url": url, "format": format, "event_types": json.RawMessage(types)})
		return string(raw)
	}
	ok := `["webhook.updated"]`
	cases := []struct {
		method, path, body string
		status             int
		code, msg          string
	}{
		{"POST", "", `{`, 400, "invalid_request", ""},
		{"POST", "", `{"name":"x","url":"https://hooks.example.com"}`, 400, "invalid_request", "name, url and event_types are required"},
		{"POST", "", body(" ", hookURL, "", ok), 400, "invalid_request", "name must be 1 to 100 characters without control characters"},
		{"POST", "", body("a\u0007b", hookURL, "", ok), 400, "invalid_request", "name must be 1 to 100 characters without control characters"},
		{"POST", "", body(strings.Repeat("é", 101), hookURL, "", ok), 400, "invalid_request", "name must be 1 to 100 characters without control characters"},
		{"POST", "", body("x", " ", "", ok), 400, "invalid_request", "url is required"},
		{"POST", "", body("x", "https://hooks.example.com/"+strings.Repeat("a", 2048), "", ok), 400, "invalid_request", "url can be at most 2048 characters"},
		{"POST", "", body("x", "https://%zz", "", ok), 400, "invalid_request", "url is not a valid address; write it like https://hooks.example.com/observebase"},
		{"POST", "", body("x", "http://hooks.example.com/", "", ok), 400, "invalid_request", `url must start with https://, got "http"`},
		{"POST", "", body("x", "https:hooks", "", ok), 400, "invalid_request", "url must be a full address with a domain after https://"},
		{"POST", "", body("x", "https://u:p@hooks.example.com/", "", ok), 400, "invalid_request", "url must not contain a user name or password"},
		{"POST", "", body("x", "https://hooks.example.com/#", "", ok), 400, "invalid_request", "url must not contain a # fragment"},
		{"POST", "", body("x", "https://hooks.example.com:8443/", "", ok), 400, "invalid_request", "url must use port 443, got 8443"},
		{"POST", "", body("x", hookURL, "xml", ok), 400, "invalid_request", "format must be generic, slack or teams"},
		{"POST", "", body("x", hookURL, "", `[]`), 400, "invalid_request", fmt.Sprintf("event_types must hold 1 to %d activity types", len(activity.Types()))},
		{"POST", "", body("x", hookURL, "", `["nope"]`), 400, "invalid_request", `"nope" is not an activity type`},
		{"POST", "", body("x", hookURL, "", `["webhook.updated","webhook.updated"]`), 400, "invalid_request", `event type "webhook.updated" is listed twice`},
		{"POST", "", body("x", "https://evil.example.net/x", "", ok), 403, "outbound_domain_not_allowed", "evil.example.net is not on the outbound allowlist."},
		{"PATCH", "/" + id, `{"owner":"you"}`, 400, "invalid_request", `owner can only be "me"`},
		{"PATCH", "/" + id, `{"url":"http://x"}`, 400, "invalid_request", `url must start with https://, got "http"`},
		{"PATCH", "/" + id, `{"name":""}`, 400, "invalid_request", "name must be 1 to 100 characters without control characters"},
		{"PATCH", "/" + id, `{"format":"x"}`, 400, "invalid_request", "format must be generic, slack or teams"},
		{"PATCH", "/" + id, `{"event_types":[]}`, 400, "invalid_request", fmt.Sprintf("event_types must hold 1 to %d activity types", len(activity.Types()))},
		{"PATCH", "/" + id, `{"url":"https://evil.example.net/"}`, 403, "outbound_domain_not_allowed", "evil.example.net is not on the outbound allowlist."},
		{"PATCH", "/nope", `{}`, 400, "invalid_request", "id must be a UUID"},
		{"PATCH", "/" + id, `[`, 400, "invalid_request", ""},
		{"PATCH", unknown, `{}`, 404, "not_found", "webhook not found"},
		{"DELETE", "/nope", ``, 400, "invalid_request", "id must be a UUID"},
		{"POST", "/nope/secret", ``, 400, "invalid_request", "id must be a UUID"},
		{"POST", unknown + "/secret", ``, 404, "not_found", "webhook not found"},
		{"POST", "/nope/test", ``, 400, "invalid_request", "id must be a UUID"},
		{"POST", unknown + "/test", ``, 404, "not_found", "webhook not found"},
		{"POST", "/nope/skip", ``, 400, "invalid_request", "id must be a UUID"},
		{"POST", unknown + "/skip", ``, 404, "not_found", "webhook not found"},
		{"POST", "/" + id + "/skip", ``, 409, "nothing_to_skip", "the webhook has no failing event to skip; skipping applies only while it is retrying"},
		{"GET", "/nope/deliveries", ``, 400, "invalid_request", "id must be a UUID"},
		{"GET", unknown + "/deliveries", ``, 404, "not_found", "webhook not found"},
		{"GET", "/" + id + "/deliveries?limit=251", ``, 400, "invalid_request", "limit must be an integer from 1 to 250"},
		{"GET", "/" + id + "/deliveries?offset=1&cursor=MQ", ``, 400, "invalid_request", "use cursor or offset, not both"},
		{"GET", "/" + id + "/deliveries?cursor=!!", ``, 400, "invalid_request", "cursor is not valid"},
		{"GET", "/" + id + "/deliveries?cursor=MA", ``, 400, "invalid_request", "cursor is not valid"},
	}
	for _, c := range cases {
		r := e.do(e.router, c.method, c.path, c.body)
		if r.status != c.status || r.body["code"] != c.code || c.msg != "" && r.body["error"] != c.msg {
			t.Errorf("%s %s %.60s = %d %s, want %d %s %s", c.method, c.path, c.body, r.status, r.raw, c.status, c.code, c.msg)
		}
	}

	for range maxWebhooks - 1 {
		e.create("more", "", "webhook.updated")
	}
	if r := e.do(e.router, http.MethodPost, "", body("x", hookURL, "", ok)); r.status != 422 || r.raw != `{"code":"too_many_webhooks","error":"at most 20 webhooks can be set up"}` {
		t.Errorf("the 21st webhook = %d %s", r.status, r.raw)
	}

	keyless := e.routerFor(e.service(nil, allowlist{}))
	for _, c := range []struct{ method, path, body string }{
		{"POST", "", body("x", hookURL, "", ok)}, {"POST", "/" + id + "/secret", ""}, {"POST", "/" + id + "/test", ""},
	} {
		if r := e.do(keyless, c.method, c.path, c.body); r.status != 409 || r.body["code"] != "secret_key_missing" || r.body["error"] != ErrNoSecretKey.Error() {
			t.Errorf("%s %s without a key = %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	if r := e.do(e.routerFor(e.service(otherKey, allowlist{})), http.MethodPost, "/"+id+"/test", ""); r.status != 409 || r.body["code"] != "secret_unreadable" {
		t.Errorf("a test with another key = %d %s", r.status, r.raw)
	}
	broken := e.routerFor(e.service(testKey, allowlist{err: errors.New("allowlist store down")}))
	if r := e.do(broken, http.MethodPost, "", body("x", hookURL, "", ok)); r.status != 500 || r.raw != `{"code":"internal","error":"internal error"}` {
		t.Errorf("a broken allowlist = %d %s", r.status, r.raw)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "create webhook"), "internal", "allowlist store down", "T0-private-path", "receiver-token")

	e.caller = e.user("Ed", auth.RoleEditor)
	for _, c := range []struct{ method, path string }{
		{"GET", ""}, {"POST", ""}, {"PATCH", "/" + id}, {"DELETE", "/" + id}, {"POST", "/" + id + "/secret"},
		{"POST", "/" + id + "/test"}, {"POST", "/" + id + "/skip"}, {"GET", "/" + id + "/deliveries"},
	} {
		if r := e.do(e.router, c.method, c.path, "{}"); r.status != http.StatusForbidden || r.body["code"] != "forbidden_role" {
			t.Errorf("an Editor %s %s = %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	if len(e.recv.take()) != 0 {
		t.Error("a refused request reached the receiver")
	}
}

func TestNoAgentOrMCPToolReachesAWebhook(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for path, item := range doc.Paths.Map() {
		if !strings.HasPrefix(path, "/webhooks") {
			continue
		}
		for method, op := range item.Operations() {
			seen++
			raw, _ := json.Marshal(op.Extensions["x-surfaces"])
			var surfaces map[string]any
			if err := json.Unmarshal(raw, &surfaces); err != nil || surfaces["cli"] == nil {
				t.Errorf("%s %s surfaces = %s", method, path, raw)
			}
			if _, mcp := surfaces["mcp"]; mcp {
				t.Errorf("%s %s is offered to agents as an MCP tool: %s", method, path, raw)
			}
		}
	}
	if seen != 8 {
		t.Errorf("found %d webhook operations, want 8", seen)
	}
}

func signedBy(secret string, req egress.SendRequest) bool {
	stamp, mac, ok := strings.Cut(strings.TrimPrefix(req.Header.Get("X-Observebase-Signature"), "t="), ",v1=")
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(stamp + "."))
	h.Write(req.Body)
	return ok && hmac.Equal([]byte(mac), []byte(hex.EncodeToString(h.Sum(nil))))
}

func TestTheWorkerSendsEachEventOnceSignedAndInOrder(t *testing.T) {
	e := newEnv(t)
	generic, secret := e.create("generic", "", activity.TypeWebhookUpdated)
	slack, _ := e.create("slack", FormatSlack, activity.TypeWebhookUpdated)
	teams, _ := e.create("teams", FormatTeams, activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "first")
	e.rename(src, "second")

	byHook := map[string][]egress.SendRequest{}
	for _, req := range e.pass() {
		hook, _, _ := strings.Cut(req.Header.Get("X-Observebase-Delivery"), ".")
		byHook[hook] = append(byHook[hook], req)
	}
	if len(byHook) != 3 || len(byHook[generic]) != 2 || len(byHook[slack]) != 2 || len(byHook[teams]) != 2 {
		t.Fatalf("sent = %v", byHook)
	}
	var names []string
	for _, req := range byHook[generic] {
		var body struct {
			DeliveryID string `json:"delivery_id"`
			WebhookID  string `json:"webhook_id"`
			Type       string `json:"type"`
			Event      struct {
				Seq   int64 `json:"seq"`
				Actor struct {
					ID string `json:"id"`
				} `json:"actor"`
				Data struct {
					Name string `json:"name"`
				} `json:"data"`
			} `json:"event"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		names = append(names, body.Event.Data.Name)
		if req.Method != http.MethodPost || req.URL != hookURL || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("X-Observebase-Event") != activity.TypeWebhookUpdated ||
			body.DeliveryID != fmt.Sprintf("%s.%d", generic, body.Event.Seq) || req.Header.Get("X-Observebase-Delivery") != body.DeliveryID ||
			body.WebhookID != generic || body.Type != activity.TypeWebhookUpdated || body.Event.Actor.ID != e.admin.ID || !signedBy(secret, req) {
			t.Errorf("generic delivery = %v %s", req.Header, req.Body)
		}
	}
	if !slices.Equal(names, []string{"first", "second"}) {
		t.Errorf("order = %v", names)
	}
	var text map[string]string
	if err := json.Unmarshal(byHook[slack][0].Body, &text); err != nil || len(text) != 1 || text["text"] != "Ada &lt;ops&gt; &amp; co: webhook.updated" {
		t.Errorf("slack = %s", byHook[slack][0].Body)
	}
	var card struct {
		Type        string `json:"type"`
		Attachments []struct {
			ContentType string `json:"contentType"`
			Content     struct {
				Body []struct {
					Text string `json:"text"`
				} `json:"body"`
			} `json:"content"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal(byHook[teams][0].Body, &card); err != nil || card.Type != "message" || card.Attachments[0].ContentType != adaptive || card.Attachments[0].Content.Body[0].Text != adminName+": webhook.updated" {
		t.Errorf("teams = %s", byHook[teams][0].Body)
	}
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("a second pass sent %d again", len(sent))
	}
	if got := e.attempts(generic); !slices.Equal(got, []string{"webhook.updated delivered 204", "webhook.updated delivered 204"}) {
		t.Errorf("attempts = %v", got)
	}

	first := e.do(e.router, http.MethodGet, "/"+generic+"/deliveries?limit=1", "")
	list := first.body["deliveries"].([]any)
	d := list[0].(map[string]any)
	if len(list) != 1 || first.body["next_cursor"] == nil || d["outcome"] != "delivered" || d["status_code"] != 204.0 || d["error_code"] != nil || d["activity_seq"] == nil || d["event_type"] != "webhook.updated" {
		t.Fatalf("first page = %s", first.raw)
	}
	second := e.do(e.router, http.MethodGet, "/"+generic+"/deliveries?limit=1&cursor="+first.body["next_cursor"].(string), "")
	if len(second.body["deliveries"].([]any)) != 1 || second.body["next_cursor"] != nil || second.raw == first.raw || first.body["total_count"] != 2.0 || second.body["total_count"] != 2.0 {
		t.Errorf("second page = %s", second.raw)
	}
	byOffset := e.do(e.router, http.MethodGet, "/"+generic+"/deliveries?limit=1&offset=1", "")
	if len(byOffset.body["deliveries"].([]any)) != 1 || byOffset.body["next_cursor"] != nil || byOffset.body["total_count"] != 2.0 {
		t.Errorf("an offset page = %s", byOffset.raw)
	}
	e.logs.AssertAbsent(t, "T0-private-path", "receiver-token", secret)
}

func TestAFailingReceiverIsRetriedInOrderUntilSkippedOrGone(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	e.rename(src, "two")
	e.recv.reply(http.StatusInternalServerError, 0, nil)
	if sent := e.pass(); len(sent) != 1 {
		t.Fatalf("a failure stops the claim: sent %d", len(sent))
	}
	h := e.hook(hook)
	if h.ConsecutiveFailures != 1 || stateOf(h.Enabled, h.ConsecutiveFailures) != StateRetrying || time.Until(h.NextAttemptAt) < 3*time.Second {
		t.Errorf("after a failure = %+v", h)
	}
	rec := e.logs.Find(t, "webhook delivery failed")
	if rec["status_code"] != 500.0 || rec["error_code"] != errorStatus || rec["webhook_id"] != hook {
		t.Errorf("log = %v", rec)
	}
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("a retry before its time sent %d", len(sent))
	}
	list := e.do(e.router, http.MethodGet, "", "")
	if !strings.Contains(list.raw, `"state":"retrying"`) || !strings.Contains(list.raw, `"waiting_events":{"count":2,"more":false}`) {
		t.Errorf("list = %s", list.raw)
	}

	e.d.Exec(t, `UPDATE webhooks SET lease_id = gen_random_uuid(), leased_by = 'other', lease_until = now() + interval '1 minute' WHERE id = $1`, hook)
	if r := e.do(e.router, http.MethodPost, "/"+hook+"/skip", ""); r.status != 409 || r.raw != `{"code":"webhook_busy","error":"the webhook is sending right now; try again in a few seconds"}` {
		t.Errorf("skip while leased = %d %s", r.status, r.raw)
	}
	e.d.Exec(t, `UPDATE webhooks SET lease_id = NULL, leased_by = NULL, lease_until = NULL WHERE id = $1`, hook)
	skipped := e.do(e.router, http.MethodPost, "/"+hook+"/skip", "")
	if skipped.status != 200 || !strings.Contains(skipped.raw, `"outcome":"skipped"`) || !strings.Contains(skipped.raw, `"error_code":"skipped_by_admin"`) || !strings.Contains(skipped.raw, `"state":"sending"`) {
		t.Errorf("skip = %d %s", skipped.status, skipped.raw)
	}
	e.logs.Find(t, "webhook event skipped")

	e.recv.reply(http.StatusGone, 0, nil)
	sent := e.pass()
	if len(sent) != 1 || !strings.Contains(string(sent[0].Body), `"name":"two"`) {
		t.Fatalf("after the skip = %d", len(sent))
	}
	if h := e.hook(hook); h.Enabled || h.DisabledReason != ReasonGone {
		t.Errorf("410 = %+v", h)
	}
	if rec := e.logs.Find(t, "webhook disabled"); rec["reason"] != ReasonGone {
		t.Errorf("disabled log = %v", rec)
	}
	if got := e.attempts(hook); !slices.Equal(got, []string{"webhook.updated failed status 500", "webhook.updated skipped skipped_by_admin", "webhook.updated failed status 410"}) {
		t.Errorf("attempts = %v", got)
	}
	if r := e.do(e.router, http.MethodPost, "/"+hook+"/skip", ""); r.status != 409 || r.body["code"] != "nothing_to_skip" {
		t.Errorf("skip a disabled webhook = %d %s", r.status, r.raw)
	}
	e.logs.AssertAbsent(t, "T0-private-path", "receiver-token")
}

func TestEachDeliveryErrorIsRecordedWithItsCodeAndRetryTime(t *testing.T) {
	e := newEnv(t)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	for i, c := range []struct {
		status     int
		retryAfter time.Duration
		err        error
		failures   int32
		attempt    string
		retryIn    time.Duration
		disabled   string
	}{
		{429, 30 * time.Second, nil, 0, "failed status 429", 30 * time.Second, ""},
		{503, 0, nil, 0, "failed status 503", firstRetry, ""},
		{500, 0, nil, 4, "failed status 500", 80 * time.Second, ""},
		{0, 0, &egress.HostError{Host: "hooks.example.com", Err: egress.ErrBlockedAddress}, 0, "failed blocked_address", firstRetry, ""},
		{0, 0, &egress.HostError{Host: "hooks.example.com", Err: egress.ErrNotAllowed}, 0, "failed domain_not_allowed", firstRetry, ""},
		{0, 0, errors.New("dial tcp: connection refused"), 0, "failed unreachable", firstRetry, ""},
		{0, 0, egress.ErrTooLarge, 0, "skipped too_large", 0, ""},
		{500, 0, nil, failingAfter - 1, "failed status 500", 0, ReasonFailing},
	} {
		hook, _ := e.create(fmt.Sprint("case ", i), "", activity.TypeWebhookUpdated)
		e.d.Exec(t, `UPDATE webhooks SET consecutive_failures = $2 WHERE id = $1`, hook, c.failures)
		e.rename(src, fmt.Sprint("event ", i))
		e.recv.reply(c.status, c.retryAfter, c.err)
		e.pass()
		h := e.hook(hook)
		got := e.attempts(hook)
		if !slices.Equal(got, []string{"webhook.updated " + c.attempt}) || h.DisabledReason != c.disabled {
			t.Errorf("case %d = %v, disabled %q", i, got, h.DisabledReason)
		}
		if wait := e.retriesIn(hook); c.retryIn > 0 && (wait > c.retryIn || wait < c.retryIn-5*time.Second) {
			t.Errorf("case %d retries in %v, want %v", i, wait, c.retryIn)
		}
		if c.retryIn == 0 && c.disabled == "" && h.ConsecutiveFailures != 0 {
			t.Errorf("case %d counts a skip as a failure", i)
		}
		if h.Enabled {
			e.disable(hook)
		}
	}
	if rec := e.logs.Find(t, "webhook disabled"); rec["reason"] != ReasonFailing {
		t.Errorf("log = %v", rec)
	}
	e.logs.AssertAbsent(t, "T0-private-path", "receiver-token", "connection refused")
}

func TestTheWorkerStopsWhenTheOwnerIsNoLongerAnAdmin(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	demoted := e.admin
	demoted.Role = auth.RoleEditor
	e.users.set(func(p *users) { p.by[e.admin.ID] = demoted })
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("sent %d for an Editor", len(sent))
	}
	if h := e.hook(hook); h.DisabledReason != ReasonOwner {
		t.Errorf("demoted owner = %+v", h)
	}
	if got := e.do(e.router, http.MethodGet, "", ""); !strings.Contains(got.raw, `"disabled_reason":"owner"`) {
		t.Errorf("list = %s", got.raw)
	}

	bea := e.user("Bea", auth.RoleAdmin)
	e.caller = bea
	on := e.do(e.router, http.MethodPatch, "/"+hook, `{"enabled":true}`)
	if owner := on.body["owner"].(map[string]any); owner["id"] != bea.ID || on.body["state"] != StateSending {
		t.Fatalf("re-enabled = %s", on.raw)
	}
	if sent := e.pass(); len(sent) != 2 {
		t.Errorf("the new owner's webhook sent %d, want the held event and its own re-enabling", len(sent))
	}

	e.users.set(func(p *users) { delete(p.by, bea.ID) })
	e.users.set(func(p *users) { p.by[e.admin.ID] = e.admin })
	e.rename(src, "two")
	e.pass()
	if h := e.hook(hook); h.DisabledReason != ReasonOwner {
		t.Errorf("gone owner = %+v", h)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+src, `{"owner":"me"}`); r.body["owner"].(map[string]any)["id"] != bea.ID {
		t.Errorf("take ownership = %s", r.raw)
	}

	e.caller = e.admin
	e.do(e.router, http.MethodPatch, "/"+hook, `{"enabled":true}`)
	e.users.set(func(p *users) { p.err = errors.New("directory down: secret-dsn") })
	e.rename(src, "three")
	e.pass()
	if h := e.hook(hook); !h.Enabled {
		t.Errorf("a failed owner lookup disabled the webhook: %+v", h)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read webhook owner"), "webhook_owner_failed", "secret-dsn")
	if got := e.do(e.router, http.MethodGet, "", ""); got.status != 200 {
		t.Errorf("a list while owners cannot be read = %d", got.status)
	}
}

func TestAWebhookIsDueByTheClockOfPostgresWhenItRunsBehindTheServer(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	const behind = time.Minute
	e.runPostgresBehindTheServer(behind)
	e.rename(src, "one")
	e.disable(hook)
	on, moved := true, hookURL+"&moved=1"

	e.update(hook, Patch{Enabled: &on})
	if sent := e.pass(); len(sent) != 3 {
		t.Errorf("enabled again: sent %d at once, want the held event and its own two changes", len(sent))
	}
	e.update(hook, Patch{URL: &moved})
	if sent := e.pass(); len(sent) != 1 || sent[0].URL != moved {
		t.Errorf("a new address: sent %d at once, want its own change", len(sent))
	}

	e.recv.reply(http.StatusInternalServerError, 0, nil)
	e.rename(src, "two")
	if sent := e.pass(); len(sent) != 1 {
		t.Fatalf("a failure = %d sent", len(sent))
	}
	if wait := e.retriesIn(hook) + behind; wait > firstRetry || wait < firstRetry-5*time.Second {
		t.Errorf("the retry is due in %v by the clock of Postgres, want %v", wait, firstRetry)
	}
}

func TestASecretThatCannotBeReadOrAnExpiredEventIsNeverSent(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	e.rename(src, "two")
	e.worker = e.newWorker(otherKey)
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("sent %d with an unreadable secret", len(sent))
	}
	if h := e.hook(hook); h.DisabledReason != ReasonSecretUnreadable {
		t.Errorf("unreadable = %+v", h)
	}

	e.worker = e.newWorker(testKey)
	e.worker.Now = func() time.Time { return time.Now().Add(expiry + time.Hour) }
	e.do(e.router, http.MethodPatch, "/"+hook, `{"enabled":true}`)
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("sent %d expired events", len(sent))
	}
	if got := e.attempts(hook); !slices.Equal(got, []string{"webhook.updated skipped expired", "webhook.updated skipped expired", "webhook.updated skipped expired"}) {
		t.Errorf("attempts = %v", got)
	}
	e.worker.Now = time.Now
	e.rename(src, "three")
	if sent := e.pass(); len(sent) != 1 || !strings.Contains(string(sent[0].Body), `"name":"three"`) {
		t.Errorf("after the expired run = %d", len(sent))
	}
}

type failingLookup struct{ sealed.Key }

func (failingLookup) Open(context.Context, string, pgtype.UUID, []byte) ([]byte, error) {
	return nil, fmt.Errorf("%w: connection reset", sealed.ErrKeyLookup)
}

func TestAFailedKeyLookupDoesNotDisableAWebhookAndTheDeliveryGoesOutLater(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	e.worker = e.newWorker(failingLookup{testKey})
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("sent %d while the key could not be looked up", len(sent))
	}
	if h := e.hook(hook); !h.Enabled || h.DisabledReason != "" {
		t.Errorf("a failed key lookup disabled the webhook: %+v", h)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "open webhook secret"), "webhook_secret_lookup_failed")
	e.worker = e.newWorker(testKey)
	if sent := e.pass(); len(sent) != 1 {
		t.Errorf("after the lookup recovered = %d sent", len(sent))
	}
}

func TestATestDeliveryReachesTheReceiverAndIsRecorded(t *testing.T) {
	e := newEnv(t)
	hook, secret := e.create("hook", "", activity.TypeWebhookUpdated)
	slack, _ := e.create("slack", FormatSlack, activity.TypeWebhookUpdated)
	r := e.do(e.router, http.MethodPost, "/"+hook+"/test", "")
	d := r.body["delivery"].(map[string]any)
	sent := e.recv.take()
	if r.status != 200 || d["event_type"] != typeTest || d["activity_seq"] != nil || d["status_code"] != 204.0 || d["outcome"] != "delivered" || len(sent) != 1 {
		t.Fatalf("test = %d %s", r.status, r.raw)
	}
	var body map[string]any
	_ = json.Unmarshal(sent[0].Body, &body)
	if body["type"] != typeTest || body["event"] != nil || body["delivery_id"] != d["delivery_id"] || !strings.HasPrefix(d["delivery_id"].(string), hook+".test.") || !signedBy(secret, sent[0]) {
		t.Errorf("test body = %s", sent[0].Body)
	}
	e.do(e.router, http.MethodPost, "/"+slack+"/test", "")
	if got := string(e.recv.take()[0].Body); got != `{"text":"`+testText+`"}` {
		t.Errorf("slack test = %s", got)
	}
	e.recv.reply(0, 0, errors.New("dial tcp 10.0.0.1:443: refused"))
	failed := e.do(e.router, http.MethodPost, "/"+hook+"/test", "")
	if !strings.Contains(failed.raw, `"outcome":"failed"`) || !strings.Contains(failed.raw, `"error_code":"unreachable"`) || !strings.Contains(failed.raw, `"status_code":null`) {
		t.Errorf("failed test = %s", failed.raw)
	}
	if h := e.hook(hook); h.ConsecutiveFailures != 0 {
		t.Errorf("a test changes the delivery state: %+v", h)
	}
}

type followers struct{ err error }

func (f followers) Follow(context.Context) (*events.Follower, error) { return nil, f.err }

func TestTheWorkerRunsAPassOnEveryWake(t *testing.T) {
	e := newEnv(t)
	broker := events.NewBroker(e.d.Listen, e.logger, workspace.NewServed(workspace.Default()))
	ctx, cancel := context.WithCancel(workspace.With(context.Background(), workspace.Default()))
	ready, err := broker.Follow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	brokerDone := make(chan struct{})
	go func() {
		defer close(brokerDone)
		broker.Run(ctx)
	}()
	defer func() {
		broker.Close()
		cancel()
		<-brokerDone
	}()
	select {
	case <-ready.Wakes():
		ready.Close()
	case <-time.After(10 * time.Second):
		t.Fatal("the broker never started listening")
	}
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.worker.Followers = broker
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		e.worker.Run(ctx)
	}()
	e.rename(src, "woken")
	select {
	case <-e.recv.got:
	case <-time.After(10 * time.Second):
		t.Fatal("the change never woke the worker")
	}
	cancel()
	<-runDone
	if sent := e.recv.take(); len(sent) != 1 || !strings.HasPrefix(sent[0].Header.Get("X-Observebase-Delivery"), hook) {
		t.Errorf("sent = %v", sent)
	}

	done, stop := context.WithCancel(context.Background())
	stop()
	e.worker.Followers = followers{err: events.ErrClosed}
	e.worker.Run(done)
	e.worker.Followers = followers{err: errors.New("listen failed")}
	e.worker.Run(done)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "webhook worker cannot follow activity"), "follow_failed", "listen failed")
}

func TestOldDeliveryAttemptsArePrunedInBatches(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	e.d.Exec(t, `INSERT INTO webhook_deliveries (webhook_id, delivery_id, event_type, attempted_at, duration_ms, status_code, outcome, workspace_id)
SELECT $1, 'd' || n, 'webhook.test', now() - (n || ' days')::interval, 1, 204, 'delivered', '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 12) n`, hook)
	n, err := prune(t.Context(), e.d.Queries(), time.Now().Add(-attemptRetention), 2)
	if err != nil || n != 6 {
		t.Errorf("pruned %d, %v; want the 6 a week old or older", n, err)
	}
	e.d.Exec(t, `UPDATE webhook_deliveries SET attempted_at = now() - interval '30 days'`)
	if err := PruneJob(e.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.attempts(hook); len(got) != 0 {
		t.Errorf("left = %v", got)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := prune(canceled, e.d.Queries(), time.Now(), 1); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled prune = %v", err)
	}
}

func TestRetryTimesPayloadTextAndCursors(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		failures, status int
		retryAfter, want time.Duration
	}{
		{0, 500, 0, firstRetry}, {1, 500, 0, firstRetry}, {2, 500, 0, 10 * time.Second}, {4, 500, 0, 40 * time.Second},
		{9, 500, 0, longestRetry}, {50, 500, 0, longestRetry}, {1, 429, time.Second, shortestAsked}, {1, 503, 2 * time.Hour, longestAsked},
		{3, 503, 90 * time.Second, 90 * time.Second}, {3, 500, time.Minute, 20 * time.Second},
	} {
		if got := nextAttempt(c.failures, c.status, c.retryAfter); got != c.want {
			t.Errorf("nextAttempt(%d, %d, %v) = %v, want %v", c.failures, c.status, c.retryAfter, got, c.want)
		}
	}
	long := strings.Repeat("ü", maxTitle+5)
	for data, want := range map[string]string{
		`{"title":"  Checkout  "}`:                   "Bob: dashboard.created - Checkout",
		`{"title":" ","dashboard_title":"Payments"}`: "Bob: dashboard.created - Payments",
		`{}`:                       "Bob: dashboard.created",
		`{"title":"` + long + `"}`: "Bob: dashboard.created - " + strings.Repeat("ü", maxTitle) + "...",
		`not json`:                 "Bob: dashboard.created",
		`{"title":"<b>&</b>","dashboard_title":"no"}`: "Bob: dashboard.created - <b>&</b>",
	} {
		e := activity.EventJSON{Type: activity.TypeDashboardCreated, Data: json.RawMessage(data)}
		e.Actor.Label = "Bob"
		if got := eventText(e); got != want {
			t.Errorf("text of %s = %q, want %q", data, got, want)
		}
	}
	if got := slackEscape("<b>&</b>"); got != "&lt;b&gt;&amp;&lt;/b&gt;" {
		t.Errorf("slack escape = %q", got)
	}
	for raw, ok := range map[string]bool{"": true, encodeCursor(7): true, "!!": false, "MA": false, "LTE": false, "eA": false} {
		if _, err := decodeCursor(raw); (err == nil) != ok {
			t.Errorf("cursor %q = %v", raw, err)
		}
	}
	at := time.Unix(1700000000, 0)
	if got := signature("whsec_x", at, []byte("{}")); !strings.HasPrefix(got, "t=1700000000,v1=") || len(got) != len("t=1700000000,v1=")+64 {
		t.Errorf("signature = %q", got)
	}
	if !signedBy("whsec_x", egress.SendRequest{Body: []byte("{}"), Header: http.Header{"X-Observebase-Signature": {signature("whsec_x", at, []byte("{}"))}}}) {
		t.Error("the signature does not verify")
	}
	for state, want := range map[[2]int]string{{0, 0}: StateDisabled, {1, 0}: StateSending, {1, 3}: StateRetrying, {0, 3}: StateDisabled} {
		if got := stateOf(state[0] == 1, state[1]); got != want {
			t.Errorf("stateOf%v = %q", state, got)
		}
	}
	if hostOf("://") != "" || hostOf(hookURL) != "hooks.example.com" {
		t.Error("hostOf")
	}
}

func TestAClaimSendsAtMostFiftyEventsAndAuditsEachDelivery(t *testing.T) {
	e := newEnv(t)
	rec := audit.New(audit.Config{DB: e.d.DB})
	audit.Install(rec)
	t.Cleanup(func() { audit.Install(nil) })
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	for i := range maxPerClaim + 1 {
		e.rename(src, fmt.Sprint("event ", i))
	}
	if sent := e.pass(); len(sent) != maxPerClaim {
		t.Errorf("one claim sent %d", len(sent))
	}
	if sent := e.pass(); len(sent) != 1 || !strings.Contains(string(sent[0].Body), fmt.Sprintf(`"name":"event %d"`, maxPerClaim)) {
		t.Errorf("the next claim sent %d", len(sent))
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	rec.Run(stopped)
	audited := e.d.AuditEvents(t, "webhook.deliver")
	if len(audited) != maxPerClaim+1 || audited[0].Outcome != "success" || audited[0].TargetKind != "webhook" || audited[0].TargetID != hook || audited[0].Data["event_type"] != activity.TypeWebhookUpdated {
		t.Errorf("audited %d: %+v", len(audited), audited[0])
	}

	closed, err := db.Open(t.Context(), db.Config{URL: e.d.URL(), TestWorkspace: workspace.Default()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	broken := e.routerFor(NewService(Deps{DB: closed, Activity: e.store, Principals: e.users, Domains: allowlist{}, Sender: e.recv, Key: testKey, Logger: e.logger}))
	if r := e.do(broken, http.MethodGet, "", ""); r.status != 500 || r.raw != `{"code":"internal","error":"internal error"}` {
		t.Errorf("a broken list = %d %s", r.status, r.raw)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "list webhooks"), "internal", e.d.URL())
	e.worker = NewWorker(WorkerDeps{DB: closed, Activity: e.store, Principals: e.users, Sender: e.recv, Key: testKey, InstanceID: "test", Logger: e.logger, Served: workspace.NewServed(workspace.Default())})
	e.worker.pass(t.Context())
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "claim webhook"), "webhook_claim_failed", e.d.URL())
}

func TestAnAdminKeyManagesWebhooksAndAnEditorKeyCannot(t *testing.T) {
	e := newEnv(t)
	key := func(name string, role auth.Role) auth.Principal {
		var id string
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO service_accounts (name, role, workspace_id) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001') RETURNING id`, name, string(role)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		p := auth.Principal{Kind: auth.KindServiceAccount, ID: id, Name: name, Role: role}
		e.users.set(func(p2 *users) { p2.by[id] = p })
		return p
	}
	bot := key("ops-bot", auth.RoleAdmin)
	e.caller = bot
	r := e.do(e.router, http.MethodPost, "", `{"name":"Bot hook","url":"`+hookURL+`","event_types":["webhook.updated"]}`)
	if r.status != http.StatusCreated {
		t.Fatalf("an Admin key creates = %d %s", r.status, r.raw)
	}
	owner := r.body["webhook"].(map[string]any)["owner"].(map[string]any)
	if owner["id"] != bot.ID || owner["kind"] != "service_account" {
		t.Errorf("owner = %v", owner)
	}
	if r := e.do(e.router, http.MethodGet, "", ""); r.status != http.StatusOK || len(r.body["webhooks"].([]any)) != 1 {
		t.Errorf("an Admin key lists = %d %s", r.status, r.raw)
	}

	e.caller = key("ci-bot", auth.RoleEditor)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if r := e.do(e.router, method, "", "{}"); r.status != http.StatusForbidden || r.body["code"] != "forbidden_role" {
			t.Errorf("an Editor key %s = %d %s", method, r.status, r.raw)
		}
	}
}

type recordingFollowers struct {
	mu   sync.Mutex
	seen []workspace.Workspace
}

func (f *recordingFollowers) Follow(ctx context.Context) (*events.Follower, error) {
	w, _ := workspace.From(ctx)
	f.mu.Lock()
	f.seen = append(f.seen, w)
	f.mu.Unlock()
	return nil, events.ErrClosed
}

func TestTheWorkerStopsWhenTheOwnerIsRemovedFromTheWorkspace(t *testing.T) {
	e := newEnv(t)
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "http", Host: "observebase.test"}}, e.d.Queries(), e.logger)
	if err != nil {
		t.Fatal(err)
	}
	e.worker = NewWorker(WorkerDeps{DB: e.d.DB, Activity: e.store, Principals: principals, Sender: e.recv, Key: testKey, InstanceID: "test", Logger: e.logger, Served: workspace.NewServed(workspace.Default())})
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	if sent := e.pass(); len(sent) == 0 {
		t.Fatal("an Admin member's webhook sent nothing")
	}

	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, e.admin.ID)
	e.rename(src, "two")
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("sent %d for an owner who left the workspace", len(sent))
	}
	if h := e.hook(hook); h.DisabledReason != ReasonOwner {
		t.Errorf("removed owner = %+v", h)
	}
}

func TestTheWorkerFollowsEveryServedWorkspace(t *testing.T) {
	e := newEnv(t)
	other := workspace.Workspace{ID: uuid.New()}
	rec := &recordingFollowers{}
	worker := NewWorker(WorkerDeps{DB: e.d.DB, Activity: e.store, Principals: e.users, Sender: e.recv, Key: testKey, InstanceID: "test", Logger: e.logger,
		Followers: rec, Served: workspace.NewServed(workspace.Default(), other)})
	ctx, stop := context.WithCancel(context.Background())
	stop()
	worker.Run(ctx)
	if len(rec.seen) != 2 || !slices.Contains(rec.seen, workspace.Default()) || !slices.Contains(rec.seen, other) {
		t.Errorf("followed %v, want the default and the other served workspace", rec.seen)
	}
}

func TestNothingIsSentWhileWebhooksAreOffAndTheRecentBacklogGoesOutWhenTheyAreOnAgain(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	on := false
	e.worker.On = func(context.Context) bool { return on }
	e.rename(src, "while off")
	before := e.hook(hook)
	if sent := e.pass(); len(sent) != 0 || len(e.attempts(hook)) != 0 {
		t.Errorf("off: sent %d, attempts %v", len(sent), e.attempts(hook))
	}
	if after := e.hook(hook); !reflect.DeepEqual(after, before) {
		t.Errorf("off: the webhook changed from %+v to %+v", before, after)
	}
	on = true
	if sent := e.pass(); len(sent) != 1 || !strings.Contains(string(sent[0].Body), `"name":"while off"`) {
		t.Errorf("on again: sent %d", len(sent))
	}
}

func TestTurningWebhooksOffStopsADeliveryThatWasAlreadyClaimed(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	var asked atomic.Int32
	e.worker.On = func(context.Context) bool { return asked.Add(1) == 1 }
	if sent := e.pass(); len(sent) != 0 || len(e.attempts(hook)) != 0 {
		t.Errorf("sent %d, attempts %v", len(sent), e.attempts(hook))
	}
}
