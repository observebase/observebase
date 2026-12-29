package modelproviders

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const (
	leakyKey = "sk-leak-7f3a9c21d4b8"
	vllm     = "http://vllm.internal.example.com:8000/v1"
)

var (
	installKey = sealed.Key("0123456789abcdef0123456789abcdef")
	otherKey   = sealed.Key("fedcba9876543210fedcba9876543210")
	serverWS   = workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}
)

type env struct {
	t       *testing.T
	d       *dbtest.Database
	svc     *Service
	logs    *logtest.Capture
	logger  *slog.Logger
	admin   auth.Principal
	editor  auth.Principal
	caller  auth.Principal
	ws      workspace.Workspace
	seen    []string
	domains *allowlist.Store
}

func envInput() catalogue.Input {
	return catalogue.Input{
		Provider: "anthropic", Models: []string{"claude-sonnet-5-5", "claude-haiku-5-5"},
		Efforts: config.LLMEfforts("anthropic"), Effort: "medium", QuestionEffort: "low",
	}
}

type options struct {
	env     catalogue.Input
	lister  Lister
	limits  Limits
	envList listing.Request
	lock    allowlist.Lock
	private egress.PrivateTargets
	key     sealed.Sealer
	prices  pricing.Table
}

func newEnv(t *testing.T, edit ...func(*options)) *env {
	t.Helper()
	opts := options{env: envInput(), key: installKey}
	for _, e := range edit {
		e(&opts)
	}
	d := dbtest.New(t)
	captured, logs := logtest.New()
	logger := slog.New(workspace.LogHandler(captured.Handler()))
	store := allowlist.New(d.DB, opts.lock, logger)
	e := &env{t: t, d: d, logs: logs, logger: logger, domains: store, ws: serverWS}
	e.svc = New(Deps{
		DB: d.DB, Key: opts.key, Domains: store, OutboundLocked: opts.lock.Locked, Private: opts.private, Env: opts.env, EnvList: opts.envList, Lister: opts.lister, Limits: opts.limits,
		EnvHost: "", Prices: opts.prices, Logger: logger,
	})
	e.admin = e.user("Ada", auth.RoleAdmin)
	e.editor = e.user("Eve", auth.RoleEditor)
	e.caller = e.admin
	return e
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	var id string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
}

func (e *env) ctx() context.Context { return workspace.With(e.t.Context(), e.ws) }

func (e *env) inWorkspace(id uuid.UUID, slug string) context.Context {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $2)`, id, slug)
	return workspace.With(e.t.Context(), workspace.Workspace{ID: id})
}

type reply struct {
	status int
	raw    string
	body   map[string]any
}

func (e *env) do(method, path, body string) reply {
	e.t.Helper()
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), e.caller))
	})
	NewHandler(e.svc, e.logger).Register(auth.NewRoutes(g))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(e.ctx(), method, "/api/v1/model-providers"+path, strings.NewReader(body)))
	out := reply{status: w.Code, raw: w.Body.String()}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	e.seen = append(e.seen, out.raw)
	return out
}

func (e *env) add(body string) string {
	e.t.Helper()
	r := e.do(http.MethodPost, "", body)
	if r.status != http.StatusCreated {
		e.t.Fatalf("add = %d %s", r.status, r.raw)
	}
	return r.body["id"].(string)
}

func (e *env) problem(r reply, status int, code string) {
	e.t.Helper()
	if r.status != status || r.body["code"] != code {
		e.t.Errorf("got %d %s, want %d %s", r.status, r.raw, status, code)
	}
}

func openAICompatible(label string) string {
	return `{"kind":"openai_compatible","label":"` + label + `","base_url":"` + vllm + `","api_key":"` + leakyKey + `","models":["llama","qwen"],"default_effort":"low"}`
}

func uidOf(e *env, id string) string {
	e.t.Helper()
	list, err := e.svc.List(e.ctx())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, p := range list {
		if p.ID == id {
			return p.UID
		}
	}
	e.t.Fatalf("no provider %s", id)
	return ""
}

func TestAnAdminAddsChangesAndRemovesAProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))

	list := e.do(http.MethodGet, "", "")
	providers := list.body["providers"].([]any)
	if list.status != http.StatusOK || len(providers) != 1 {
		t.Fatalf("list = %d %s", list.status, list.raw)
	}
	got := providers[0].(map[string]any)
	if got["label"] != "vLLM" || got["kind"] != "openai_compatible" || got["base_url"] != vllm || got["key_set"] != true || got["default_effort"] != "low" {
		t.Errorf("provider = %v", got)
	}
	if _, has := got["api_key"]; has {
		t.Errorf("the response carries a key field: %v", got)
	}
	environment := list.body["environment"].(map[string]any)
	if typed, _ := environment["typed_models"].([]any); environment["provider"] != "anthropic" || len(environment["models"].([]any)) != 2 || len(typed) != 2 {
		t.Errorf("environment = %v", environment)
	}

	changed := e.do(http.MethodPatch, "/"+id, `{"label":"Local vLLM","models":["llama"],"api_key":""}`)
	if changed.status != http.StatusOK || changed.body["label"] != "Local vLLM" || changed.body["key_set"] != false {
		t.Errorf("edit = %d %s", changed.status, changed.raw)
	}
	kept := e.do(http.MethodPatch, "/"+id, `{"default_effort":"high"}`)
	if kept.status != http.StatusOK || kept.body["label"] != "Local vLLM" || kept.body["base_url"] != vllm {
		t.Errorf("edit that names one field = %d %s", kept.status, kept.raw)
	}

	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Errorf("remove = %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNotFound {
		t.Errorf("remove again = %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodPatch, "/"+id, `{"label":"x"}`); r.status != http.StatusNotFound {
		t.Errorf("edit after removal = %d %s", r.status, r.raw)
	}
	for _, action := range []string{"model_provider.create", "model_provider.update", "model_provider.delete"} {
		if events := e.d.AuditEvents(t, action); len(events) == 0 {
			t.Errorf("no %s audit event", action)
		}
	}
}

func TestOnlyAnAdminReachesTheProviders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.caller = e.editor
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "", ""}, {http.MethodPost, "", openAICompatible("x")},
		{http.MethodPatch, "/" + uuid.NewString(), `{"label":"x"}`}, {http.MethodDelete, "/" + uuid.NewString(), ""},
	} {
		if r := e.do(c.method, c.path, c.body); r.status != http.StatusForbidden {
			t.Errorf("%s as an Editor = %d %s", c.method, r.status, r.raw)
		}
	}
}

func TestAProviderKeyNeverLeavesTheServer(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	e.do(http.MethodGet, "", "")
	e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-rotated","label":"vLLM 2"}`)
	e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-again","base_url":"http://169.254.169.254/v1"}`)
	e.do(http.MethodPost, "", `{"kind":"openai","label":"bad","api_key":"`+leakyKey+`-bad","models":[" "]}`)
	e.do(http.MethodPost, "/refresh", "")
	e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["mistral"]}`)
	lister.failures[vllmKey] = listing.FailureUnauthorized
	e.do(http.MethodPost, "/refresh", "")
	lister.echoKey = true
	e.do(http.MethodPost, "/refresh", "")
	e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-last"}`)
	lister.echoKey = false
	stored := e.oneID(`SELECT coalesce((SELECT string_agg(listed_models::text || coalesce(list_failure, '') || array_to_string(hidden_models, ','), ' ') FROM model_providers), '') || coalesce((SELECT string_agg(value, ' ') FROM workspace_settings WHERE key = 'model_list.environment'), '')`)
	e.do(http.MethodDelete, "/"+id, "")

	rotated, again, last := leakyKey+"-rotated", leakyKey+"-again", leakyKey+"-last"
	var audited strings.Builder
	for _, action := range []string{"model_provider.create", "model_provider.update", "model_provider.delete"} {
		for _, ev := range e.d.AuditEvents(t, action) {
			raw, _ := json.Marshal(ev)
			audited.Write(raw)
		}
	}
	surfaces := map[string]string{"responses": strings.Join(e.seen, "\n"), "logs": e.logs.String(), "audit": audited.String(), "stored lists": stored}
	for name, text := range surfaces {
		for _, secret := range []string{leakyKey, rotated, again, last, "-bad", "env-key"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s contain %q", name, secret)
			}
		}
	}
	if surfaces["audit"] == "" || surfaces["logs"] == "" || !strings.Contains(surfaces["logs"], "model_list_refresh_failed") {
		t.Error("the leak check read nothing")
	}
}

func TestTheStoredKeyIsSealedWithTheWorkspaceKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	var stored []byte
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT key_ciphertext FROM model_providers WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || strings.Contains(string(stored), leakyKey) {
		t.Errorf("stored key = %q", stored)
	}
	settings, named, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{Provider: "anthropic", Model: "claude-sonnet-5-5"}, StoredModel(uidOf(e, id), "llama"))
	if err != nil || !named || settings.APIKey != leakyKey {
		t.Errorf("settings = %+v %v %v", settings, named, err)
	}
}

func TestAProviderIsCheckedBeforeItIsStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct{ name, body, field string }{
		{"an unknown kind", `{"kind":"gemini","label":"x","api_key":"k","models":["m"]}`, "kind"},
		{"an empty label", `{"kind":"openai","label":" ","api_key":"k","models":["m"]}`, "label"},
		{"a model that is too long", `{"kind":"openai","label":"x","api_key":"k","models":["` + strings.Repeat("m", 101) + `"]}`, "models"},
		{"a model twice", `{"kind":"openai","label":"x","api_key":"k","models":["m","m"]}`, "models"},
		{"a model with a space", `{"kind":"openai","label":"x","api_key":"k","models":["a b"]}`, "models"},
		{"an effort the kind does not take", `{"kind":"openai","label":"x","api_key":"k","models":["m"],"default_effort":"max"}`, "default_effort"},
		{"a compatible provider without an address", `{"kind":"openai_compatible","label":"x","models":["m"]}`, "base_url"},
		{"a missing key", `{"kind":"anthropic","label":"x","models":["m"]}`, "api_key"},
		{"an address that is not http", `{"kind":"openai_compatible","label":"x","base_url":"ftp://h.example.com","models":["m"]}`, "base_url"},
		{"an address with a login", `{"kind":"openai_compatible","label":"x","base_url":"http://u:p@h.example.com","models":["m"]}`, "base_url"},
		{"an address with a query", `{"kind":"openai_compatible","label":"x","base_url":"http://h.example.com/?a=b","models":["m"]}`, "base_url"},
		{"the cloud metadata address", `{"kind":"openai_compatible","label":"x","base_url":"http://169.254.169.254/latest","models":["m"]}`, "base_url"},
		{"an IPv6 link-local address", `{"kind":"openai_compatible","label":"x","base_url":"http://[fe80::1]/v1","models":["m"]}`, "base_url"},
		{"the unspecified address", `{"kind":"openai_compatible","label":"x","base_url":"http://0.0.0.0:8000","models":["m"]}`, "base_url"},
		{"a multicast address", `{"kind":"openai_compatible","label":"x","base_url":"http://224.0.0.1","models":["m"]}`, "base_url"},
	}
	for _, c := range cases {
		r := e.do(http.MethodPost, "", c.body)
		e.problem(r, http.StatusUnprocessableEntity, "invalid_model_provider")
		fields, _ := r.body["fields"].([]any)
		named := false
		for _, f := range fields {
			named = named || f.(map[string]any)["field"] == c.field
		}
		if !named {
			t.Errorf("%s: fields = %s, want %s named", c.name, r.raw, c.field)
		}
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 0 {
		t.Errorf("%d providers were stored", len(list))
	}
	if r := e.do(http.MethodPost, "", `{"kind":"openai"}`); r.status != http.StatusBadRequest {
		t.Errorf("missing fields = %d %s", r.status, r.raw)
	}
	id := e.add(openAICompatible("vLLM"))
	e.problem(e.do(http.MethodPatch, "/"+id, `{"base_url":"http://169.254.169.254/v1"}`), http.StatusUnprocessableEntity, "invalid_model_provider")
	e.problem(e.do(http.MethodPatch, "/"+id, `{"default_effort":"nonsense"}`), http.StatusUnprocessableEntity, "invalid_model_provider")
	if r := e.do(http.MethodPatch, "/"+id, `{}`); r.status != http.StatusBadRequest {
		t.Errorf("empty edit = %d %s", r.status, r.raw)
	}
	anthropic := e.add(`{"kind":"anthropic","label":"Claude","api_key":"k","models":["claude-opus-5-5"]}`)
	e.problem(e.do(http.MethodPatch, "/"+anthropic, `{"api_key":""}`), http.StatusUnprocessableEntity, "invalid_model_provider")
}

func TestTheBaseURLFollowsTheOutboundAllowlist(t *testing.T) {
	t.Parallel()
	t.Run("an open allowlist takes the host and gives it back", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(openAICompatible("vLLM"))
		allowed, _ := e.domains.Allowed(e.ctx())
		if !allowed.Allows("vllm.internal.example.com") {
			t.Fatalf("the host was not allowed: %v", allowed)
		}
		if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
			t.Fatalf("remove = %d %s", r.status, r.raw)
		}
		allowed, _ = e.domains.Allowed(e.ctx())
		if allowed.Allows("vllm.internal.example.com") {
			t.Errorf("the host stayed allowed: %v", allowed)
		}
	})
	t.Run("a locked allowlist refuses a host that is not on it", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true} })
		e.problem(e.do(http.MethodPost, "", openAICompatible("vLLM")), http.StatusForbidden, "outbound_domain_not_allowed")
		if list, _ := e.svc.List(e.ctx()); len(list) != 0 {
			t.Errorf("%d providers were stored", len(list))
		}
	})
	t.Run("a locked allowlist refuses an address with no domain name", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true} })
		body := `{"kind":"openai_compatible","label":"x","base_url":"http://10.0.0.5:8000/v1","models":["m"]}`
		e.problem(e.do(http.MethodPost, "", body), http.StatusForbidden, "outbound_domain_not_allowed")
	})
	t.Run("a locked allowlist takes a host that is on it", func(t *testing.T) {
		t.Parallel()
		pattern, err := domains.ParsePattern("*.internal.example.com")
		if err != nil {
			t.Fatal(err)
		}
		e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true, Domains: domains.List{pattern}} })
		e.add(openAICompatible("vLLM"))
	})
	t.Run("an address with no domain name needs no entry on an open allowlist", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.add(`{"kind":"openai_compatible","label":"x","base_url":"http://10.0.0.5:8000/v1","models":["m"]}`)
		if allowed, _ := e.domains.Allowed(e.ctx()); len(allowed) != 0 {
			t.Errorf("allowed = %v", allowed)
		}
	})
	t.Run("two providers on one host keep it until both are gone", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		first := e.add(openAICompatible("one"))
		second := e.add(openAICompatible("two"))
		e.do(http.MethodDelete, "/"+first, "")
		if allowed, _ := e.domains.Allowed(e.ctx()); !allowed.Allows("vllm.internal.example.com") {
			t.Error("the host was released while another provider uses it")
		}
		e.do(http.MethodDelete, "/"+second, "")
		if allowed, _ := e.domains.Allowed(e.ctx()); allowed.Allows("vllm.internal.example.com") {
			t.Error("the host stayed after the last provider went")
		}
	})
}

func TestAProviderNeedsAKeyToSealWithButNoEnvironmentProvider(t *testing.T) {
	t.Parallel()
	t.Run("without OBSERVEBASE_LLM_PROVIDER", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.env = catalogue.Input{} })
		if offered, err := e.svc.For(e.ctx()); err != nil || !offered.Empty() {
			t.Fatalf("before any provider = %v %v", offered.Models(), err)
		}
		if _, _, err := e.svc.DefaultSettings(e.ctx(), claims.ModelSettings{}); !isUnavailable(err) {
			t.Errorf("default settings with no provider = %v", err)
		}
		if _, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, ""); !isUnavailable(err) {
			t.Errorf("a run with no provider = %v", err)
		}
		id := e.add(openAICompatible("vLLM"))
		list := e.do(http.MethodGet, "", "")
		if list.status != http.StatusOK || list.body["environment"] != nil || list.body["default_model"] != nil || list.body["agent_runtime"] != false || len(list.body["providers"].([]any)) != 1 {
			t.Errorf("list = %d %s", list.status, list.raw)
		}
		llama := StoredModel(uidOf(e, id), "llama")
		offered, err := e.svc.For(e.ctx())
		if err != nil || offered.DefaultModel() != llama {
			t.Errorf("default model = %q %v, want %q", offered.DefaultModel(), err, llama)
		}
		want := claims.ModelSettings{Provider: "openai", Model: "llama", APIKey: leakyKey, BaseURL: vllm, Effort: "low", MaxTokens: 9}
		if got, priced, err := e.svc.DefaultSettings(e.ctx(), claims.ModelSettings{MaxTokens: 9}); err != nil || priced || !reflect.DeepEqual(got, want) {
			t.Errorf("default settings = %+v %v\nwant %+v", got, err, want)
		}
		if got, named, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{MaxTokens: 9}, ""); err != nil || !named || !reflect.DeepEqual(got, want) {
			t.Errorf("a run that names no model = %+v %v %v\nwant %+v", got, named, err, want)
		}
		if _, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, "claude-sonnet-5-5"); !isUnavailable(err) {
			t.Errorf("a run on a model of an environment provider that is gone = %v", err)
		}
	})
	t.Run("without OBSERVEBASE_SECRET_KEY", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.key = sealed.Key(nil) })
		e.problem(e.do(http.MethodPost, "", openAICompatible("vLLM")), http.StatusConflict, "secret_key_missing")
	})
}

func TestTheListSaysWhetherASecretKeyIsSet(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		key  sealed.Key
		want bool
	}{{"with a key", installKey, true}, {"without a key", nil, false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, func(o *options) { o.key = c.key })
			if list := e.do(http.MethodGet, "", ""); list.status != http.StatusOK || list.body["secret_key_set"] != c.want {
				t.Errorf("list = %d %s, want secret_key_set %v", list.status, list.raw, c.want)
			}
		})
	}
}

func TestLabelsAreUniqueAndProvidersAreCapped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.add(openAICompatible("vLLM"))
	e.problem(e.do(http.MethodPost, "", openAICompatible("VLLM")), http.StatusConflict, "label_taken")
	second := e.add(openAICompatible("Other"))
	e.problem(e.do(http.MethodPatch, "/"+second, `{"label":"vllm"}`), http.StatusConflict, "label_taken")
	for i := 2; i < MaxProviders; i++ {
		e.add(`{"kind":"openai_compatible","label":"p` + strings.Repeat("x", i) + `","base_url":"` + vllm + `","models":["m"]}`)
	}
	e.problem(e.do(http.MethodPost, "", `{"kind":"openai_compatible","label":"one too many","base_url":"`+vllm+`","models":["m"]}`), http.StatusUnprocessableEntity, "too_many_model_providers")
}

func TestAProviderOfOneWorkspaceIsInvisibleInAnother(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	other := e.inWorkspace(uuid.New(), "b")

	if list, err := e.svc.List(other); err != nil || len(list) != 0 {
		t.Errorf("workspace B lists %v %v", list, err)
	}
	cat, err := e.svc.For(other)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cat.Models() {
		if strings.HasPrefix(m, uid) {
			t.Errorf("workspace B's catalogue holds %s", m)
		}
	}
	_, named, err := e.svc.ProviderSettings(other, claims.ModelSettings{Provider: "anthropic"}, StoredModel(uid, "llama"))
	var gone *claims.UnavailableError
	if !named || !errors.As(err, &gone) {
		t.Errorf("workspace B resolves A's provider: %v %v", named, err)
	}
	if _, err := e.svc.Update(other, e.admin, uuidOf(t, id), Patch{Label: ptr("stolen")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("workspace B edits A's provider: %v", err)
	}
	if err := e.svc.Delete(other, e.admin, uuidOf(t, id)); !errors.Is(err, ErrNotFound) {
		t.Errorf("workspace B removes A's provider: %v", err)
	}
	if _, err := e.svc.Create(other, e.admin, Input{Kind: KindOpenAICompatible, Label: "vLLM", BaseURL: vllm, Models: []string{"m"}}); err != nil {
		t.Errorf("workspace B cannot reuse A's label: %v", err)
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 1 {
		t.Errorf("workspace A lists %d providers", len(list))
	}
}

func TestTheCatalogueListsTheEnvironmentFirstThenEachRecord(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.add(openAICompatible("vLLM"))
	second := e.add(`{"kind":"openai","label":"OpenAI","api_key":"k","models":["gpt-5"]}`)
	one, two := uidOf(e, first), uidOf(e, second)

	cat, err := e.svc.For(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range cat.View().Models {
		ids = append(ids, m.ID)
	}
	want := []string{"anthropic/claude-sonnet-5-5", "anthropic/claude-haiku-5-5", one + "/llama", one + "/qwen", two + "/gpt-5"}
	if strings.Join(ids, " ") != strings.Join(want, " ") {
		t.Errorf("catalogue = %v, want %v", ids, want)
	}
	if def := cat.DefaultModel(); def != "claude-sonnet-5-5" {
		t.Errorf("default model = %q", def)
	}

	pick := func(model, effort string) (catalogue.Choice, error) {
		var m, f *string
		if model != "" {
			m = &model
		}
		if effort != "" {
			f = &effort
		}
		return cat.Resolve(m, f)
	}
	for name, c := range map[string]struct{ model, effort, wantModel string }{
		"a bare environment name":    {"claude-haiku-5-5", "low", "claude-haiku-5-5"},
		"a record model by its id":   {one + "/llama", "low", one + "/llama"},
		"a unique bare record model": {"gpt-5", "", two + "/gpt-5"},
		"the environment by its id":  {"anthropic/claude-haiku-5-5", "", "claude-haiku-5-5"},
	} {
		got, err := pick(c.model, c.effort)
		if err != nil || got.Model != c.wantModel {
			t.Errorf("%s: %+v %v, want %s", name, got, err, c.wantModel)
		}
	}
	if _, err := pick("claude-opus-9", ""); !errors.Is(err, catalogue.ErrModelNotAllowed) || !strings.Contains(err.Error(), one+"/llama") {
		t.Errorf("an unknown model = %v", err)
	}
	if _, err := pick(two+"/gpt-5", "xhigh-plus"); !errors.Is(err, catalogue.ErrEffortNotAllowed) {
		t.Errorf("an effort the model does not take = %v", err)
	}
	if got, err := pick(one+"/llama", "low"); err != nil || got.Effort != "low" {
		t.Errorf("an effort the model takes = %+v %v", got, err)
	}
}

func TestAnEnvironmentOnlyInstallSeesOnlyItsOwnCatalogue(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cat, err := e.svc.For(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cat.View(), catalogue.New(envInput()).View(); !jsonEqual(got, want) {
		t.Errorf("catalogue = %+v, want %+v", got, want)
	}
	base := claims.ModelSettings{Provider: "anthropic", Model: "claude-sonnet-5-5", APIKey: "env-key", Effort: "medium"}
	for _, stored := range []string{"", "claude-sonnet-5-5", "anthropic/claude-sonnet-5-5"} {
		got, named, err := e.svc.ProviderSettings(e.ctx(), base, stored)
		if err != nil || named || !reflect.DeepEqual(got, base) {
			t.Errorf("%q = %+v %v %v, want the environment's settings", stored, got, named, err)
		}
	}
	empty := newEnv(t, func(o *options) { o.env = catalogue.Input{} })
	if cat, err := empty.svc.For(empty.ctx()); err != nil || !cat.Empty() {
		t.Errorf("an install with no provider = %v %v", cat.View(), err)
	}
}

func TestARunOnARecordGetsThatProvidersSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	vllmID := e.add(openAICompatible("vLLM"))
	claudeID := e.add(`{"kind":"anthropic","label":"Claude","base_url":"https://gateway.example.com","api_key":"` + leakyKey + `-claude","models":["claude-opus-5-5"]}`)
	base := claims.ModelSettings{Provider: "anthropic", Model: "claude-sonnet-5-5", APIKey: "env-key", BaseURL: "", Effort: "medium", MaxTokens: 9, ReplayDir: "/replay"}

	got, named, err := e.svc.ProviderSettings(e.ctx(), base, StoredModel(uidOf(e, vllmID), "qwen"))
	want := base
	want.Provider, want.Model, want.APIKey, want.BaseURL, want.Effort = "openai", "qwen", leakyKey, vllm, "low"
	if err != nil || !named || !reflect.DeepEqual(got, want) {
		t.Errorf("vLLM run = %+v %v %v\nwant %+v", got, named, err, want)
	}
	got, named, err = e.svc.ProviderSettings(e.ctx(), base, StoredModel(uidOf(e, claudeID), "claude-opus-5-5"))
	want = base
	want.Provider, want.Model, want.APIKey, want.BaseURL, want.Effort = "anthropic", "claude-opus-5-5", leakyKey+"-claude", "https://gateway.example.com", ""
	if err != nil || !named || !reflect.DeepEqual(got, want) {
		t.Errorf("Claude run = %+v %v %v\nwant %+v", got, named, err, want)
	}
	if base.APIKey != "env-key" {
		t.Error("the environment's settings were changed")
	}
}

func TestAReplayInstallKeepsReplayForRecordModels(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) {
		o.env = catalogue.Input{Provider: "replay", Models: []string{"replay"}}
	})
	id := e.add(openAICompatible("vLLM"))
	base := claims.ModelSettings{Provider: "replay", Model: "replay", ReplayDir: "/replay"}
	got, named, err := e.svc.ProviderSettings(e.ctx(), base, StoredModel(uidOf(e, id), "llama"))
	if err != nil || !named || got.Provider != "replay" || got.ReplayDir != "/replay" || got.Model != "llama" || got.Effort != "low" || got.APIKey != "" || got.BaseURL != "" {
		t.Errorf("settings = %+v %v %v", got, named, err)
	}
}

func TestARunIsRefusedWhenItsProviderCannotBeReached(t *testing.T) {
	t.Parallel()
	base := claims.ModelSettings{Provider: "anthropic", Model: "claude-sonnet-5-5"}
	unavailable := func(t *testing.T, e *env, stored, wantReason string) {
		t.Helper()
		_, named, err := e.svc.ProviderSettings(e.ctx(), base, stored)
		var gone *claims.UnavailableError
		if !named || !errors.As(err, &gone) || !strings.Contains(gone.Reason, wantReason) {
			t.Errorf("got named=%v err=%v, want unavailable with %q", named, err, wantReason)
		}
		if gone != nil && strings.Contains(gone.Reason, leakyKey) {
			t.Errorf("the reason carries the key: %s", gone.Reason)
		}
	}
	t.Run("a provider that was removed", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		unavailable(t, e, "prov-aaaaaaaa/llama", "no longer exists")
	})
	t.Run("a key the install key cannot open", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(openAICompatible("vLLM"))
		e.svc.key = otherKey
		unavailable(t, e, StoredModel(uidOf(e, id), "llama"), "enter it again")
	})
	t.Run("no install key", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(openAICompatible("vLLM"))
		e.svc.key = sealed.Key(nil)
		unavailable(t, e, StoredModel(uidOf(e, id), "llama"), "OBSERVEBASE_SECRET_KEY is not set")
	})
	t.Run("a host that left the allowlist after the save", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(openAICompatible("vLLM"))
		e.d.Exec(t, `DELETE FROM outbound_domains`)
		unavailable(t, e, StoredModel(uidOf(e, id), "llama"), "is not on the outbound allowlist")
	})
	t.Run("an address that is refused now", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(openAICompatible("vLLM"))
		e.d.Exec(t, `UPDATE model_providers SET base_url = 'http://169.254.169.254/v1'`)
		unavailable(t, e, StoredModel(uidOf(e, id), "llama"), "is refused")
	})
	t.Run("a numeric address under a locked allowlist", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true} })
		id := insertRow(t, e, "http://10.0.0.5:8000/v1")
		unavailable(t, e, StoredModel(uidOf(e, id), "llama"), "set by configuration")
	})
}

func insertRow(t *testing.T, e *env, baseURL string) string {
	t.Helper()
	var id string
	err := e.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO model_providers (id, workspace_id, uid, kind, label, base_url, models) VALUES (gen_random_uuid(), $1, 'prov-bbbbbbbb', 'openai_compatible', 'raw', $2, ARRAY['llama']) RETURNING id`, serverWS.ID, baseURL).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAProviderInUseCannotBeRemovedOrLoseTheModel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	chat := e.oneID(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id`, serverWS.ID, e.admin.ID)
	e.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, state, author_kind, author_id, author_name, body, refs, model) SELECT $1, $2, 'queued', 'user', owner_id, 'Ada', 'why', '{"run_kind":"ask"}', $3 FROM conversations WHERE id = $2`, serverWS.ID, chat, StoredModel(uid, "qwen"))

	e.problem(e.do(http.MethodDelete, "/"+id, ""), http.StatusConflict, "provider_in_use")
	e.problem(e.do(http.MethodPatch, "/"+id, `{"models":["llama"]}`), http.StatusConflict, "provider_in_use")
	if r := e.do(http.MethodPatch, "/"+id, `{"models":["qwen","extra"]}`); r.status != http.StatusOK {
		t.Errorf("keeping the model in use = %d %s", r.status, r.raw)
	}
	e.d.Exec(t, `DELETE FROM messages WHERE state = 'queued'`)
	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Errorf("remove once nothing names it = %d %s", r.status, r.raw)
	}
}

func TestARunThatWaitsForAnAnswerKeepsItsProviderAndModel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	run := e.oneID(`INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, model)
		VALUES ($1, 'ask', 'ask', 'user', $2, 'Ada', 'user', 'input_required', $3) RETURNING id`, serverWS.ID, e.admin.ID, StoredModel(uidOf(e, id), "qwen"))

	e.problem(e.do(http.MethodDelete, "/"+id, ""), http.StatusConflict, "provider_in_use")
	e.problem(e.do(http.MethodPatch, "/"+id, `{"models":["llama"]}`), http.StatusConflict, "provider_in_use")
	e.d.Exec(t, `UPDATE runs SET state = 'canceled', finished_at = now() WHERE id = $1`, run)
	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Errorf("remove once the run ended = %d %s", r.status, r.raw)
	}
}

func (e *env) oneID(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func TestAModelWithNoPriceStaysListedAsUnpriced(t *testing.T) {
	t.Parallel()
	prices, err := pricing.Parse([]byte("models:\n  gpt-5:\n    input: 1\n    output: 2\n    cache_read: 0.1\n    cache_write: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(o *options) { o.prices = prices })
	e.add(`{"kind":"openai","label":"OpenAI","api_key":"k","models":["gpt-5","gpt-5-mini"]}`)
	e.add(`{"kind":"openai_compatible","label":"Gateway","base_url":"http://gw.example.com/v1","models":["gpt-5"]}`)
	cat, err := e.svc.For(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	priced := map[string]bool{}
	for _, m := range cat.View().Models {
		priced[m.ID] = m.Priced
	}
	uidOfLabel := func(label string) string {
		return uidOf(e, e.oneID(`SELECT id FROM model_providers WHERE label = $1`, label))
	}
	openai, gateway := uidOfLabel("OpenAI"), uidOfLabel("Gateway")
	if !priced[StoredModel(openai, "gpt-5")] || priced[StoredModel(openai, "gpt-5-mini")] || priced[StoredModel(gateway, "gpt-5")] {
		t.Errorf("priced = %v", priced)
	}
}

func uuidOf(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	parsed, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func ptr[T any](v T) *T { return &v }

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestEditingOtherFieldsNeedsNoAddressCheckWhenTheBaseURLIsUntouched(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true} })
	id := insertRow(t, e, "http://10.0.0.5:8000/v1")
	if r := e.do(http.MethodPatch, "/"+id, `{"label":"renamed"}`); r.status != http.StatusOK {
		t.Errorf("rename = %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodPatch, "/"+id, `{"base_url":"http://10.0.0.5:8000/v1","default_effort":"low"}`); r.status != http.StatusOK {
		t.Errorf("edit that repeats the address = %d %s", r.status, r.raw)
	}
	e.problem(e.do(http.MethodPatch, "/"+id, `{"base_url":"http://10.0.0.6:8000/v1"}`), http.StatusForbidden, "outbound_domain_not_allowed")
}

func TestAnEditKeepsTheFieldsAConcurrentEditChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	pgID := uuidOf(t, id)
	locked := make(chan struct{})
	release := make(chan struct{})
	holder := make(chan error, 1)
	go func() {
		holder <- e.d.InTx(e.ctx(), func(q *dbsqlc.Queries) error {
			if _, err := q.GetModelProviderForUpdate(e.ctx(), pgID); err != nil {
				return err
			}
			close(locked)
			<-release
			_, err := q.UpdateModelProvider(e.ctx(), dbsqlc.UpdateModelProviderParams{
				ID: pgID, Label: "vLLM", BaseUrl: pgtype.Text{String: vllm, Valid: true}, Models: []string{"mistral"},
				DefaultEffort: pgtype.Text{String: "low", Valid: true},
			})
			return err
		})
	}()
	<-locked
	edited := make(chan reply, 1)
	go func() { edited <- e.do(http.MethodPatch, "/"+id, `{"label":"Renamed"}`) }()
	for waiting := 0; waiting == 0; {
		_ = e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'`).Scan(&waiting)
	}
	close(release)
	if err := <-holder; err != nil {
		t.Fatal(err)
	}
	if r := <-edited; r.status != http.StatusOK {
		t.Fatalf("edit = %d %s", r.status, r.raw)
	}
	list, err := e.svc.List(e.ctx())
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v %v", list, err)
	}
	if got := list[0]; got.Label != "Renamed" || len(got.Models) != 1 || got.Models[0] != "mistral" {
		t.Errorf("provider = %+v", got)
	}
}

func isUnavailable(err error) bool {
	var gone *claims.UnavailableError
	return errors.As(err, &gone)
}

func TestAnAdminChoosesTheDefaultModelAndAutomaticIsTheEnvironmentModel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	qwen := StoredModel(uidOf(e, id), "qwen")
	defaultOf := func() string {
		t.Helper()
		offered, err := e.svc.For(e.ctx())
		if err != nil {
			t.Fatal(err)
		}
		return offered.DefaultModel()
	}
	if got := defaultOf(); got != "claude-sonnet-5-5" {
		t.Fatalf("automatic default = %q", got)
	}

	r := e.do(http.MethodPut, "/default-model", `{"model":"`+qwen+`"}`)
	if r.status != http.StatusOK || r.body["default_model"] != qwen || defaultOf() != qwen {
		t.Fatalf("choose a record model = %d %s, default %q", r.status, r.raw, defaultOf())
	}
	base := claims.ModelSettings{Provider: "anthropic", Model: "claude-sonnet-5-5", APIKey: "env-key", Effort: "xhigh"}
	if got, _, err := e.svc.DefaultSettings(e.ctx(), base); err != nil || got.Provider != "openai" || got.Model != "qwen" || got.APIKey != leakyKey || got.Effort != "low" {
		t.Errorf("default settings = %+v %v", got, err)
	}
	var changes string
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT data::text FROM audit_events WHERE action = 'model_provider.update' AND target_id = 'default_model'`).Scan(&changes); err != nil || !strings.Contains(changes, qwen) {
		t.Errorf("audit = %q %v", changes, err)
	}

	r = e.do(http.MethodPut, "/default-model", `{"model":"anthropic/claude-haiku-5-5"}`)
	if r.status != http.StatusOK || r.body["default_model"] != "anthropic/claude-haiku-5-5" || defaultOf() != "claude-haiku-5-5" {
		t.Errorf("choose an environment model = %d %s, default %q", r.status, r.raw, defaultOf())
	}
	haiku, _ := entryWhere(catalogue.New(envInput()), func(c catalogue.Entry) bool { return c.Model == "claude-haiku-5-5" })
	wantEffort := ""
	if haiku.DefaultEffort != nil {
		wantEffort = *haiku.DefaultEffort
	}
	if got, _, err := e.svc.DefaultSettings(e.ctx(), base); err != nil || got.Provider != "anthropic" || got.Model != "claude-haiku-5-5" || got.APIKey != "env-key" || got.Effort != wantEffort || got.Effort == "xhigh" {
		t.Errorf("default settings on the environment = %+v %v", got, err)
	}

	r = e.do(http.MethodPut, "/default-model", `{"model":null}`)
	if r.status != http.StatusOK || r.body["default_model"] != nil || defaultOf() != "claude-sonnet-5-5" {
		t.Errorf("back to automatic = %d %s, default %q", r.status, r.raw, defaultOf())
	}
}

func TestADefaultModelIsRefusedUnlessTheWorkspaceOffersIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, body := range []string{`{"model":"prov-zzzzzzzz/gone"}`, `{"model":"claude-opus-9"}`, `{"model":""}`} {
		e.problem(e.do(http.MethodPut, "/default-model", body), http.StatusUnprocessableEntity, "invalid_model_provider")
	}
	for _, body := range []string{`{}`, `{"model":7}`} {
		e.problem(e.do(http.MethodPut, "/default-model", body), http.StatusBadRequest, "invalid_request")
	}
	e.caller = e.editor
	if r := e.do(http.MethodPut, "/default-model", `{"model":null}`); r.status != http.StatusForbidden {
		t.Errorf("an editor = %d %s", r.status, r.raw)
	}
}

func TestAChosenDefaultThatIsNoLongerOfferedFallsBackToAutomatic(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	qwen := StoredModel(uidOf(e, id), "qwen")
	if r := e.do(http.MethodPut, "/default-model", `{"model":"`+qwen+`"}`); r.status != http.StatusOK {
		t.Fatalf("choose = %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Fatalf("remove = %d %s", r.status, r.raw)
	}
	offered, err := e.svc.For(e.ctx())
	if err != nil || offered.DefaultModel() != "claude-sonnet-5-5" {
		t.Errorf("default after its provider is gone = %q %v", offered.DefaultModel(), err)
	}
	if list := e.do(http.MethodGet, "", ""); list.body["default_model"] != nil {
		t.Errorf("list = %s", list.raw)
	}
}

func TestAnAnthropicRecordWithoutADefaultEffortTakesTheAnthropicDefaults(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(`{"kind":"anthropic","label":"Claude","api_key":"` + leakyKey + `","models":["claude-sonnet-5-5"]}`)
	offered, err := e.svc.For(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	stored := StoredModel(uidOf(e, id), "claude-sonnet-5-5")
	if got := offered.RunEffort(stored, "", true); got != config.DefaultQuestionEffort {
		t.Errorf("an investigation runs at %q, want %q", got, config.DefaultQuestionEffort)
	}
	if got := offered.RunEffort(stored, "", false); got != defaultAnthropicEffort {
		t.Errorf("any other run runs at %q, want %q", got, defaultAnthropicEffort)
	}
}

func TestChoosingTheSameDefaultModelAgainRecordsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for range 2 {
		if r := e.do(http.MethodPut, "/default-model", `{"model":"anthropic/claude-haiku-5-5"}`); r.status != http.StatusOK {
			t.Fatalf("choose = %d %s", r.status, r.raw)
		}
	}
	if n := e.oneID(`SELECT count(*)::text FROM audit_events WHERE action = 'model_provider.update' AND target_id = 'default_model'`); n != "1" {
		t.Errorf("%s audit events, want the one change", n)
	}
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperuserSavesAPrivateModelProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) {
		o.private = egress.PrivateTargets{Limited: true, Networks: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}}
	})
	superuser := e.admin
	superuser.Role = auth.RoleSuperuser
	in := func(label, address string) Input {
		return Input{Kind: KindOpenAICompatible, Label: label, BaseURL: address, Models: []string{"llama"}}
	}
	networks := func(p Provider) []string {
		t.Helper()
		got, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, StoredModel(p.UID, "llama"))
		if err != nil {
			t.Fatal(err)
		}
		return got.PrivateNetworks
	}
	if _, err := e.svc.Create(e.ctx(), e.admin, in("local", "http://127.0.0.1:8000/v1")); !errors.Is(err, egress.ErrPrivateAddress) {
		t.Errorf("an Admin's private provider = %v", err)
	}
	listed, err := e.svc.Create(e.ctx(), e.admin, in("listed", "http://10.20.0.5:8000/v1"))
	if err != nil {
		t.Fatalf("a provider on a listed network: %v", err)
	}
	if got := networks(listed); !slices.Equal(got, []string{"10.20.0.0/16"}) {
		t.Errorf("the harness is told %v for an Admin's provider", got)
	}
	granted, err := e.svc.Create(e.ctx(), superuser, in("shared", "http://127.0.0.1:8000/v1"))
	if err != nil {
		t.Fatalf("a Superuser's private provider: %v", err)
	}
	id := uuidOf(t, granted.ID)
	if renamed, err := e.svc.Update(e.ctx(), e.admin, id, Patch{Label: ptr("Shared")}); err != nil || networks(renamed) != nil {
		t.Errorf("an Admin's rename took the address away: %v", err)
	}
	moved := "http://127.0.0.1:9000/v1"
	if _, err := e.svc.Update(e.ctx(), e.admin, id, Patch{BaseURL: &moved}); !errors.Is(err, egress.ErrPrivateAddress) {
		t.Errorf("an Admin's new private address = %v", err)
	}
}

func TestAPricesFilePricesACompatibleProviderAndTheBuiltInTableDoesNot(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "prices.yaml")
	if err := os.WriteFile(path, []byte("models:\n  gpt-5: { input: 0, output: 0, cache_read: 0, cache_write: 0 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := pricing.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		prices pricing.Table
		priced bool
	}{
		"the prices file":    {own, true},
		"the built-in table": {pricing.Default(), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			limits := &fixedLimits{}
			e := newEnv(t, func(o *options) { o.env, o.prices, o.limits = catalogue.Input{}, tc.prices, limits })
			e.add(`{"kind":"openai_compatible","label":"Gateway","base_url":"http://gw.example.com/v1","models":["gpt-5"]}`)
			if _, priced, err := e.svc.DefaultSettings(e.ctx(), claims.ModelSettings{}); err != nil || priced != tc.priced {
				t.Errorf("without a limit: priced = %v, %v", priced, err)
			}
			limits.set(1)
			_, _, err := e.svc.DefaultSettings(e.ctx(), claims.ModelSettings{})
			if tc.priced && err != nil || !tc.priced && (err == nil || !strings.Contains(err.Error(), "OBSERVEBASE_LLM_PRICES_FILE")) {
				t.Errorf("a draft under a limit = %v", err)
			}
		})
	}
}
