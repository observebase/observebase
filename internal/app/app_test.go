package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/modelproviders"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
	"github.com/observebase/observebase/pkg/extension"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.MainOnDemand(m))
}

const dbPassword = "hunter2-db-password"

func lookupOf(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
}

func TestPoolFloorGrowsWithTheWorkers(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	previous := 0
	for _, tc := range []struct {
		workers  string
		want     int
		maxConns int32
	}{
		{"1", 1, 16},
		{"", 8, 24},
		{"20", 20, 48},
		{"64", 64, 136},
	} {
		env := map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_PUBLIC_URL": "http://observebase.test", "OBSERVEBASE_AGENT_WORKERS": tc.workers}
		cfg, err := config.Load(lookupOf(env))
		if err != nil || cfg.Agent.Workers != tc.want {
			t.Fatalf("workers %q = %d, %v", tc.workers, cfg.Agent.Workers, err)
		}
		floor := poolFloor(cfg.Agent.Workers)
		if floor <= previous || floor < 2*cfg.Agent.Workers+8 {
			t.Errorf("%d workers set the floor to %d after %d", cfg.Agent.Workers, floor, previous)
		}
		previous = floor
		pool, err := db.Open(t.Context(), db.Config{URL: d.URL(), MaxConnsFloor: floor}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		if got := pool.Stat().MaxConns(); got != tc.maxConns {
			t.Errorf("%d workers open a pool of %d connections, want %d", cfg.Agent.Workers, got, tc.maxConns)
		}
		pool.Close()
	}
	for _, refused := range []string{"0", "65", "eight"} {
		env := map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_PUBLIC_URL": "http://observebase.test", "OBSERVEBASE_AGENT_WORKERS": refused}
		if _, err := config.Load(lookupOf(env)); err == nil || !strings.Contains(err.Error(), "OBSERVEBASE_AGENT_WORKERS: must be a whole number from 1 to 64") {
			t.Errorf("workers %q = %v", refused, err)
		}
	}
}

func TestTheHealthcheckSubcommandPassesOnlyWhenReadyzAnswers200(t *testing.T) {
	t.Parallel()
	statuses := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(statuses[r.Host])
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	statuses["127.0.0.1:"+port] = http.StatusOK
	statuses["localhost:"+port] = http.StatusServiceUnavailable
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := closed.Addr().String()
	_ = closed.Close()
	for _, tc := range []struct {
		addr string
		want int
	}{
		{"127.0.0.1:" + port, 0},
		{":" + port, 0},
		{"0.0.0.0:" + port, 0},
		{"localhost:" + port, 1},
		{gone, 1},
		{"127.0.0.1", 1},
		{"127.0.0.1:0", 1},
	} {
		if got := Healthcheck(lookupOf(map[string]string{"OBSERVEBASE_HTTP_ADDR": tc.addr})); got != tc.want {
			t.Errorf("healthcheck on %q = %d, want %d", tc.addr, got, tc.want)
		}
	}
	for addr, want := range map[string]string{":8080": "http://127.0.0.1:8080/readyz", "[::]:9": "http://127.0.0.1:9/readyz", "[::1]:9": "http://[::1]:9/readyz", "10.0.0.5:80": "http://10.0.0.5:80/readyz"} {
		if got, err := localURL(addr, "/readyz"); err != nil || got != want {
			t.Errorf("localURL(%q) = %q, %v", addr, got, err)
		}
	}
	if _, err := localURL("nonsense", "/readyz"); err == nil {
		t.Error("localURL accepted an address without a port")
	}
}

func exitRecord(t *testing.T, err error) (map[string]any, *logtest.Capture) {
	t.Helper()
	logger, logs := logtest.New()
	logger.Error("server exiting", ExitAttrs(err)...)
	return logs.Find(t, "server exiting"), logs
}

func TestAFatalStartupErrorKeepsItsTextOnlyThroughDescribed(t *testing.T) {
	inUse := &db.SetMigrationError{Prefix: "ee_", Err: fmt.Errorf("%w: %q", db.ErrPrefixInUse, "ee_")}
	t.Parallel()
	databaseURL := "postgres://observebase:" + dbPassword + "@db.internal:6432/shop"
	cfg := config.Config{DatabaseURL: databaseURL, DatabaseDirectURL: "postgres://observebase:" + dbPassword + "@primary.internal:5432/shop"}
	var parseErr error
	if _, parseErr = pgconn.ParseConfig("postgres://observebase:" + dbPassword + "@db.internal:port/shop"); parseErr == nil {
		t.Fatal("the bad URL parsed")
	}
	invalidSource := &inboundmcp.InvalidError{Fields: []config.FieldError{{Field: "url", Message: "must be https"}}}
	misplaced := &placement.MisplacedError{Datasource: "audit", Census: placement.Census{Shared: 2, Personal: 1}}
	for _, tc := range []struct {
		name  string
		err   error
		want  map[string]any
		typed bool
	}{
		{"unreachable", databaseExit(cfg, fmt.Errorf("connect to database: %s: %w", databaseURL, errors.New("dial"))),
			map[string]any{"error_code": "database_unavailable", "db_host": "db.internal", "db_port": 6432.0}, true},
		{"direct unreachable", databaseExit(cfg, fmt.Errorf("%w: dial %s", db.ErrDirectURL, cfg.DatabaseDirectURL)),
			map[string]any{"error_code": "database_unavailable", "db_host": "primary.internal", "db_port": 5432.0, "connection": "direct"}, true},
		{"unparsable", databaseExit(cfg, fmt.Errorf("configure database pool: %w", parseErr)),
			map[string]any{"error_code": "invalid_database_url", "detail": "OBSERVEBASE_DATABASE_URL is not a valid PostgreSQL connection string"}, false},
		{"unparsable direct", databaseExit(cfg, fmt.Errorf("%w: %w", db.ErrDirectURL, parseErr)),
			map[string]any{"error_code": "invalid_database_direct_url", "detail": "OBSERVEBASE_DATABASE_DIRECT_URL is not a valid PostgreSQL connection string"}, false},
		{"mismatch", databaseExit(cfg, db.ErrDirectURLMismatch),
			map[string]any{"error_code": "database_direct_url_mismatch", "detail": "OBSERVEBASE_DATABASE_DIRECT_URL reaches a different database than OBSERVEBASE_DATABASE_URL"}, false},
		{"unparsable setting has no host", databaseExit(config.Config{DatabaseURL: "::"}, errors.New("dial")),
			map[string]any{"error_code": "database_unavailable"}, true},
		{"datasource build", datasourcesExit(&provision.BuildError{UID: "prom", Message: "prometheus.url must be http or https", Err: errors.New(databaseURL)}),
			map[string]any{"error_code": "datasources_failed", "detail": "prometheus.url must be http or https", "datasource_uid": "prom"}, false},
		{"datasource other", datasourcesExit(errors.New(databaseURL)), map[string]any{"error_code": "datasources_failed"}, true},
		{"migration", migrationExit(fmt.Errorf("migrate: %w", &goose.PartialError{Failed: &goose.MigrationResult{Source: &goose.Source{Version: 7}}, Err: errors.New(databaseURL)})),
			map[string]any{"error_code": "migration_failed", "migration_version": 7.0}, true},
		{"set migration", migrationExit(&db.SetMigrationError{Prefix: "ee_", Err: &goose.PartialError{Failed: &goose.MigrationResult{Source: &goose.Source{Version: 3}}, Err: errors.New(databaseURL)}}),
			map[string]any{"error_code": "migration_failed", "migration_version": 3.0, "migration_set": "ee_"}, true},
		{"set prefix in use", migrationExit(inUse), map[string]any{"error_code": "migration_failed", "detail": inUse.Error()}, false},
		{"database of a private version", migrationExit(db.ErrPrivateDatabase), map[string]any{"error_code": "migration_failed", "detail": db.ErrPrivateDatabase.Error()}, false},
		{"migration unknown", migrationExit(errors.New(databaseURL)), map[string]any{"error_code": "migration_failed"}, true},
		{"mcp source invalid", mcpSourcesExit(invalidSource), map[string]any{"error_code": "mcp_sources_failed", "detail": invalidSource.Error()}, false},
		{"mcp source taken", mcpSourcesExit(inboundmcp.ErrUIDTaken), map[string]any{"error_code": "mcp_sources_failed", "detail": inboundmcp.ErrUIDTaken.Error()}, false},
		{"mcp source driver", mcpSourcesExit(errors.New(databaseURL)), map[string]any{"error_code": "mcp_sources_failed"}, true},
		{"model provider invalid", modelProvidersExit("/etc/providers.yaml", &modelproviders.InvalidError{Fields: []config.FieldError{{Field: "kind", Message: "must be one of anthropic"}}}),
			map[string]any{"error_code": "model_providers_failed", "detail": "/etc/providers.yaml: kind: must be one of anthropic"}, false},
		{"model provider without a file", modelProvidersExit("", modelproviders.ErrTooMany), map[string]any{"error_code": "model_providers_failed", "detail": modelproviders.ErrTooMany.Error()}, false},
		{"model provider driver", modelProvidersExit("", errors.New(databaseURL)), map[string]any{"error_code": "model_providers_failed"}, true},
		{"service account refused", serviceAccountsExit(&auth.ProvisionRefusedError{Name: "ci", Reason: "a user created it"}),
			map[string]any{"error_code": "service_accounts_failed", "detail": `service account "ci": a user created it`}, false},
		{"service account driver", serviceAccountsExit(errors.New(databaseURL)), map[string]any{"error_code": "service_accounts_failed"}, true},
		{"misplaced", &exitError{code: "datasource_audience_refused", detail: misplaced.Error(), cause: misplaced, attrs: []any{slog.String("datasource_uid", "audit")}},
			map[string]any{"error_code": "datasource_audience_refused", "detail": misplaced.Error(), "datasource_uid": "audit"}, false},
		{"withheld", withheld("http_setup_failed", errors.New(databaseURL)), map[string]any{"error_code": "http_setup_failed"}, true},
		{"not an exit error", errors.New(databaseURL), map[string]any{"error_code": "internal"}, true},
	} {
		record, logs := exitRecord(t, tc.err)
		for key, want := range tc.want {
			if record[key] != want {
				t.Errorf("%s: %s = %v, want %v in %v", tc.name, key, record[key], want, record)
			}
		}
		if tc.typed {
			logs.AssertSafeFailure(t, record, tc.want["error_code"].(string), dbPassword, "db.internal:6432/shop")
			if _, ok := record["detail"]; ok {
				t.Errorf("%s: a withheld error kept a detail: %v", tc.name, record)
			}
		}
		logs.AssertAbsent(t, dbPassword)
		if code := tc.want["error_code"]; code != "internal" && tc.err.Error() != code {
			t.Errorf("%s: Error() = %q, want only the code", tc.name, tc.err.Error())
		}
	}
	if cause := errors.New("x"); !errors.Is(described("c", cause), cause) || !errors.Is(withheld("c", cause), cause) {
		t.Error("an exit error does not unwrap to its cause")
	}
}

func TestTheBootCheckRefusesAnAdminsOnlyFileDatasourceInASharedFolder(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	sources := []config.Datasource{{UID: "logs", Audience: datasource.AudienceAdmins}, {UID: "prom"}}
	ws, err := checkDatabase(t.Context(), d.Queries(), sources, logger)
	if err != nil || ws.ID.String() != workspace.DefaultID {
		t.Fatalf("an empty database = %v, %v", ws, err)
	}
	ready := logs.Find(t, "database ready")
	if id, _ := ready["instance_id"].(string); len(id) != 36 || ready["workspace_id"] != workspace.DefaultID {
		t.Errorf("database ready = %v", ready)
	}
	d.Exec(t, `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Errors', 'logs', '{app="shop"}', 'now-1h', 'now', general_folder_id(), 'user', gen_random_uuid(), 'Ada')`)
	_, err = checkDatabase(t.Context(), d.Queries(), sources, logger)
	record, _ := exitRecord(t, err)
	detail, _ := record["detail"].(string)
	if record["error_code"] != "datasource_audience_refused" || record["datasource_uid"] != "logs" || record["count"] != 1.0 ||
		!strings.Contains(detail, `the datasources file makes "logs" Admins only, but 1 dashboard, proposal, observation or saved search outside folders only Admins can read uses it`) {
		t.Errorf("refusal = %v", record)
	}
	if _, err := checkDatabase(t.Context(), d.Queries(), sources[1:], logger); err != nil {
		t.Errorf("an everyone datasource in a shared folder = %v", err)
	}
}

func TestTheRunAdaptersMapServiceErrorsOntoTheRunErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		got  error
		want error
	}{
		{"no finding", saveAnswerError(answers.ErrNotFound), revisions.ErrNoAnswer},
		{"not the requester", saveAnswerError(answers.ErrRequesterOnly), revisions.ErrNotRequester},
		{"no build", revisionsBuildError(dashboards.ErrNoBuild), revisions.ErrNoBuild},
		{"build gone", revisionsBuildError(dashboards.ErrBuildNotFound), revisions.ErrBuildNotFound},
		{"build empty", revisionsBuildError(dashboards.ErrBuildEmpty), revisions.ErrBuildEmpty},
		{"build not savable", revisionsBuildError(dashboards.ErrBuildNotSavable), revisions.ErrBuildNotSavable},
		{"dashboard gone", revisionsBuildError(dashboards.ErrNotFound), revisions.ErrDashboardNotFound},
		{"observation gone", openObservationError(observations.ErrNotFound), revisions.ErrObservationNotFound},
	} {
		if !errors.Is(tc.got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	var conflict *revisions.BuildConflictError
	if !errors.As(revisionsBuildError(&dashboards.ConflictError{Latest: 4}), &conflict) || conflict.Latest != 4 {
		t.Errorf("conflict = %v", conflict)
	}
	other := errors.New("disk full")
	for _, mapped := range []error{saveAnswerError(other), revisionsBuildError(other), openObservationError(other)} {
		if !errors.Is(mapped, other) {
			t.Errorf("an unknown error became %v", mapped)
		}
	}
	if openObservationError(nil) != nil {
		t.Error("a nil error was mapped")
	}
}

func TestTheBuiltInAgentListensOnlyOnLoopbackAndGetsItsSettingsFromConfig(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]string{":8080": "http://127.0.0.1:8080", "0.0.0.0:1": "http://127.0.0.1:1", "[::]:2": "http://127.0.0.1:2", "localhost:3": "http://localhost:3", "127.0.0.2:4": "http://127.0.0.2:4", "[::1]:5": "http://[::1]:5"} {
		if got, err := loopbackURL(addr); err != nil || got.String() != want {
			t.Errorf("loopbackURL(%q) = %v, %v", addr, got, err)
		}
	}
	for _, addr := range []string{"10.0.0.5:8080", "observebase.example.com:80"} {
		if _, err := loopbackURL(addr); !errors.Is(err, errSidecarAddr) {
			t.Errorf("loopbackURL(%q) = %v", addr, err)
		}
	}
	if _, err := loopbackURL("no-port"); err == nil {
		t.Error("an address without a port was accepted")
	}

	base, _ := url.Parse("https://llm.internal/v1")
	llm := config.LLM{Provider: config.LLMProviderAnthropic, Model: "claude-sonnet-5-5", APIKey: datasource.NewSecret("sk-key"), Effort: "low", QuestionEffort: "high", BaseURL: base}
	settings := modelSettingsOf(llm, 4096)
	plain, question := settings(false), settings(true)
	if plain.APIKey != "sk-key" || plain.BaseURL != "https://llm.internal/v1" || plain.Effort != "low" || question.Effort != "high" || plain.SessionRenewBytes != 4096 || plain == question {
		t.Errorf("model settings = %+v / %+v", plain, question)
	}
	haiku := modelSettingsOf(config.LLM{Provider: config.LLMProviderAnthropic, Model: "claude-haiku-4-5", QuestionEffort: "high"}, 0)
	if plain, question := haiku(false), haiku(true); plain.Effort != "" || question.Effort != "" {
		t.Errorf("a model that takes no effort is sent %q / %q", plain.Effort, question.Effort)
	}
	agent := agentSettingsOf(config.Agent{InvestigationCalls: 9, CodeMode: true})
	if agent.InvestigationCalls != 9 || !agent.CodeMode || agent.DefaultCalls != 30 || agent.ChatCalls != 12 || agent.TaskCalls["incident"] != 30 {
		t.Errorf("agent settings = %+v", agent)
	}

	var off *sidecarSetup
	if off.internalURL() != nil || off.draftQueue() != nil || off.draftModel() != nil || off.modelSettings(config.Config{}) != nil || off.agentSettings(config.Config{}) != nil {
		t.Error("an agent that is off exposes settings")
	}
	if off.supervisor(config.Config{}, nil, slog.New(slog.DiscardHandler)) != nil {
		t.Error("an agent that is off has a supervisor")
	}
	(&agentLoops{}).startHarness(t.Context())()
}

func TestTheAgentRuntimeIsOptionalOnlyWithoutAnEnvironmentProvider(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	missing := errors.New("no harness binary")
	if setup, err := runtimeMissing(config.Config{}, logger, missing); setup != nil || err != nil || !strings.Contains(logs.String(), "agents stay off") {
		t.Errorf("no environment provider = %v %v, log %s", setup, err, logs.String())
	}
	withProvider := config.Config{LLM: config.LLM{Provider: config.LLMProviderAnthropic}}
	if _, err := runtimeMissing(withProvider, logger, missing); !errors.Is(err, missing) {
		t.Errorf("an environment provider = %v", err)
	}
	if setup, err := prepareAgentRuntime(config.Config{}, false, nil, logger); setup != nil || err != nil {
		t.Errorf("a runtime nobody wants = %v %v", setup, err)
	}
}

func TestADraftTakesTheWorkspacesDefaultModelAndIsUnavailableWithoutOne(t *testing.T) {
	t.Parallel()
	base := &claims.ModelSettings{MaxTokens: 9}
	unbound := &sidecarSetup{}
	if got, err := unbound.draftSettings(t.Context(), base); got.Settings != base || got.Unpriced || err != nil {
		t.Errorf("unbound = %+v %v", got, err)
	}
	var bound sidecarSetup
	bound.resolveDraftModelWith(func(_ context.Context, base claims.ModelSettings) (claims.ModelSettings, bool, error) {
		base.Provider, base.Model = "openai", "qwen"
		return base, false, nil
	})
	if got, err := bound.draftSettings(t.Context(), base); err != nil || !reflect.DeepEqual(*got.Settings, claims.ModelSettings{Provider: "openai", Model: "qwen", MaxTokens: 9}) || !got.Unpriced || base.Provider != "" {
		t.Errorf("bound = %+v %v, base %+v", got, err, base)
	}
	unread := errors.New("unread")
	for name, tc := range map[string]struct{ from, want error }{
		"no provider connected": {&claims.UnavailableError{Reason: "none"}, tools.ErrDraftUnavailable},
		"a failed read":         {unread, unread},
	} {
		var s sidecarSetup
		s.resolveDraftModelWith(func(context.Context, claims.ModelSettings) (claims.ModelSettings, bool, error) {
			return claims.ModelSettings{}, false, tc.from
		})
		if _, err := s.draftSettings(t.Context(), base); !errors.Is(err, tc.want) {
			t.Errorf("%s = %v, want %v", name, err, tc.want)
		}
	}
	var off *sidecarSetup
	off.resolveDraftModelWith(nil)
}

func TestTheCatalogueListsTheConfiguredModelsWithTheProvidersEfforts(t *testing.T) {
	t.Parallel()
	anthropic := builtCatalogue(config.LLM{Provider: config.LLMProviderAnthropic, Model: "claude-sonnet-5-5", Models: []string{"claude-sonnet-5-5", "claude-haiku-5-5"}, QuestionEffort: "high", Prices: pricing.Default()})
	view := anthropic.View()
	if len(view.Models) != 2 || view.Models[0].ID != "anthropic/claude-sonnet-5-5" || !view.Models[0].Priced || view.Models[0].DefaultEffort == nil || *view.Models[0].DefaultEffort != "medium" || len(view.Models[0].Efforts) != 5 {
		t.Errorf("anthropic = %+v", view)
	}
	if got := anthropic.RunEffort("claude-sonnet-5-5", "", true); got != "high" {
		t.Errorf("a question's default effort = %q", got)
	}
	openai := builtCatalogue(config.LLM{Provider: config.LLMProviderOpenAI, Model: "local-model", Models: []string{"local-model"}, Prices: pricing.Default()}).View()
	if openai.Models[0].Priced || openai.Models[0].DefaultEffort != nil || len(openai.Models[0].Efforts) != 6 {
		t.Errorf("openai = %+v", openai)
	}
	replay := builtCatalogue(config.LLM{Provider: config.LLMProviderReplay, Prices: pricing.Default()}).View()
	if len(replay.Models) != 1 || replay.Models[0].ID != "replay/replay" || len(replay.Models[0].Efforts) != 5 {
		t.Errorf("replay = %+v", replay)
	}
	if !builtCatalogue(config.LLM{}).Empty() {
		t.Error("no provider lists models")
	}
}

func TestAServerServesEveryActiveWorkspaceItFinds(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `UPDATE workspaces SET created_at = now() - interval '3 hours'`)
	d.Exec(t, `INSERT INTO workspaces (id, slug, name, state, created_at) VALUES
		(gen_random_uuid(), 'zeta', 'Zeta', 'active', now() - interval '2 hours'),
		(gen_random_uuid(), 'alpha', 'Alpha', 'active', now() - interval '1 hour'),
		(gen_random_uuid(), 'paused', 'Paused', 'suspended', now() - interval '30 minutes'),
		(gen_random_uuid(), 'gone', 'Gone', 'deleting', now())`)
	slugsOf := func(set *workspace.Served) []string {
		var slugs []string
		for _, w := range set.All() {
			slugs = append(slugs, set.Slug(w))
		}
		return slugs
	}
	sets, err := servedAtBoot(t.Context(), d.Queries())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := slugsOf(sets.Served), []string{"default", "zeta", "alpha"}; !slices.Equal(got, want) {
		t.Errorf("serves %v, want %v in creation order", got, want)
	}
	if got, want := slugsOf(sets.Kept), []string{"default", "zeta", "alpha", "paused"}; !slices.Equal(got, want) {
		t.Errorf("prunes %v, want %v", got, want)
	}
	if got, want := slugsOf(sets.Known), []string{"default", "zeta", "alpha", "paused", "gone"}; !slices.Equal(got, want) {
		t.Errorf("knows %v, want %v", got, want)
	}
}

func TestWorkspacesGetTheirOwnBasesWhenTheEditionAllowsSeveralOrSeveralAreServed(t *testing.T) {
	t.Parallel()
	one := workspace.NewServed(workspace.Default())
	two := workspace.NewServed(workspace.Default(), workspace.Workspace{ID: uuid.New()})
	for _, tc := range []struct {
		name    string
		edition extension.Edition
		served  *workspace.Served
		want    bool
	}{
		{"open with one", extension.Edition{}, one, false},
		{"open with two", extension.Edition{}, two, true},
		{"several allowed with one", extension.Edition{MultiWorkspace: true}, one, true},
	} {
		if got := usesWorkspaceBases(tc.edition, tc.served); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGroupRolesMapOntoInstanceRoles(t *testing.T) {
	t.Parallel()
	policy, err := rolePolicyOf(config.Config{AdminEmails: []string{"a@x.test"}, OIDCGroupRoles: []config.GroupRoleSetting{{Group: "sre", Role: "editor"}}})
	if err != nil || !reflect.DeepEqual(policy, auth.RolePolicy{AdminEmails: []string{"a@x.test"}, GroupRoles: []auth.GroupRole{{Group: "sre", Role: auth.RoleEditor}}}) {
		t.Errorf("policy = %+v, %v", policy, err)
	}
	if _, err := rolePolicyOf(config.Config{OIDCGroupRoles: []config.GroupRoleSetting{{Group: "x", Role: "owner"}}}); err == nil || err.Error() != `OBSERVEBASE_OIDC_GROUP_ROLES: unknown role "owner"` {
		t.Errorf("unknown role = %v", err)
	}
}

func TestOnlySavedFindingsHaveAURLAndNamesComeFromReadableDatasources(t *testing.T) {
	t.Parallel()
	public, _ := url.Parse("https://observebase.test")
	payments := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed()
	served.Serve(payments, "payments")
	inPayments := workspace.With(t.Context(), payments)
	if got := savedFindingURL(links.NewBase(public, served, false))(inPayments, answers.Answer{ObservationID: "o1"}); got != "https://observebase.test/o/o1" {
		t.Errorf("saved in single mode = %q", got)
	}
	link := savedFindingURL(links.NewBase(public, served, true))
	if got := link(inPayments, answers.Answer{ObservationID: "o1"}); got != "https://observebase.test/w/payments/o/o1" {
		t.Errorf("saved in multi mode = %q", got)
	}
	if got := link(inPayments, answers.Answer{}); got != "" {
		t.Errorf("unsaved = %q", got)
	}
	reg, err := datasource.NewRegistry(slog.New(slog.DiscardHandler),
		datasource.Instance{UID: "prom", Name: "Prometheus", Datasource: provisionless{}},
		datasource.Instance{UID: "audit", Name: "Audit", Datasource: provisionless{}, Audience: datasource.AudienceAdmins})
	if err != nil {
		t.Fatal(err)
	}
	names := readableDatasourceNames(reg)
	if got := names(t.Context(), auth.Principal{Role: auth.RoleViewer}); !reflect.DeepEqual(got, map[string]string{"prom": "Prometheus"}) {
		t.Errorf("viewer names = %v", got)
	}
	if got := names(t.Context(), auth.Principal{Role: auth.RoleAdmin}); len(got) != 2 {
		t.Errorf("admin names = %v", got)
	}
	if got := maxConcurrentQueries([]config.Datasource{{UID: "a", MaxConcurrentQueries: 3}, {UID: "b"}}); !reflect.DeepEqual(got, map[string]int{"a": 3, "b": 0}) {
		t.Errorf("totals = %v", got)
	}
}

type provisionless struct{ datasource.Datasource }

func (provisionless) Type() string { return "prometheus" }
func (provisionless) Close() error { return nil }

func freeAddr(t *testing.T) string {
	t.Helper()
	for range 100 {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(20000+rand.IntN(10000))) //nolint:gosec // a port needs no secrecy
		if l, err := net.Listen("tcp", addr); err == nil {
			_ = l.Close()
			return addr
		}
	}
	t.Fatal("no free port below the ones that the system hands out")
	return ""
}

func writeFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

var settingNames = []string{
	"OBSERVEBASE_CONFIG_FILE",
	"OBSERVEBASE_DATABASE_URL", "OBSERVEBASE_DATABASE_DIRECT_URL", "OBSERVEBASE_PUBLIC_URL", "OBSERVEBASE_HTTP_ADDR", "OBSERVEBASE_LOG_LEVEL",
	"OBSERVEBASE_LLM_PROVIDER", "OBSERVEBASE_LLM_API_KEY", "OBSERVEBASE_LLM_MODEL", "OBSERVEBASE_AGENT_RUN_MAX_COST_USD", "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD",
	"OBSERVEBASE_SECRET_KEY", "OBSERVEBASE_DATA_DIR", "OBSERVEBASE_SERVICE_ACCOUNTS_FILE", "OBSERVEBASE_DATASOURCES_FILE", "OBSERVEBASE_METRICS", "OBSERVEBASE_METRICS_ADDR", "OBSERVEBASE_API_CONTRACT_CHECK",
	"OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS", "OBSERVEBASE_AGENT_WORKERS", "OBSERVEBASE_BUILTIN_AGENT", "OBSERVEBASE_MODEL_PROVIDERS_FILE",
	"OBSERVEBASE_OIDC_ISSUER_URL", "OBSERVEBASE_OIDC_CLIENT_ID", "OBSERVEBASE_OIDC_CLIENT_SECRET", "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS",
	"OBSERVEBASE_PUBLIC_LINKS", "OBSERVEBASE_MCP_SERVER", "OBSERVEBASE_WEBHOOKS", "OBSERVEBASE_MCP_SOURCES",
}

func setSettings(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range settingNames {
		t.Setenv(name, env[name])
	}
	t.Setenv("OBSERVEBASE_DATA_DIR", cmp.Or(env["OBSERVEBASE_DATA_DIR"], t.TempDir()))
	t.Setenv("OBSERVEBASE_LOG_LEVEL", cmp.Or(env["OBSERVEBASE_LOG_LEVEL"], "error"))
	t.Setenv("OBSERVEBASE_METRICS", cmp.Or(env["OBSERVEBASE_METRICS"], "false"))
}

func TestStartupRefusesBadSettingsWithoutEchoingThem(t *testing.T) {
	d := dbtest.New(t)
	other := dbtest.New(t)
	unreachable := "postgres://observebase:" + dbPassword + "@127.0.0.1:1/shop?connect_timeout=5"
	base := map[string]string{"OBSERVEBASE_PUBLIC_URL": "http://observebase.test", "OBSERVEBASE_DATABASE_URL": unreachable}
	with := func(extra map[string]string) map[string]string {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return env
	}
	for _, tc := range []struct {
		name   string
		env    map[string]string
		code   string
		detail string
		attrs  map[string]any
	}{
		{"no database", map[string]string{"OBSERVEBASE_PUBLIC_URL": "http://observebase.test"}, "invalid_config", "OBSERVEBASE_DATABASE_URL is required", nil},
		{"unpriced model with a spend limit", with(map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY": "sk-test", "OBSERVEBASE_LLM_MODEL": "claude-unpriced", "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "5"}),
			"invalid_config", `OBSERVEBASE_AGENT_DAILY_MAX_COST_USD is set but model "claude-unpriced" has no price for every token class; add it to OBSERVEBASE_LLM_PRICES_FILE`, nil},
		{"no harness binary", with(map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY": "sk-test", "OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "5", "OBSERVEBASE_LLM_LOG_PROVIDER_ERRORS": "true"}),
			"agent_runtime_unavailable", "", nil},
		{"model providers file with the agent off", with(map[string]string{"OBSERVEBASE_BUILTIN_AGENT": "off", "OBSERVEBASE_MODEL_PROVIDERS_FILE": writeFile(t, t.TempDir(), "providers.yaml", "modelProviders: []\n", 0o600)}),
			"invalid_config", "a model providers file needs OBSERVEBASE_BUILTIN_AGENT=on", nil},
		{"agent on a public address", with(map[string]string{"OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_API_KEY": "sk-test", "OBSERVEBASE_HTTP_ADDR": "10.1.2.3:8080", "PATH": fakeHarnessDir(t, "")}),
			"invalid_config", errSidecarAddr.Error(), nil},
		{"unparsable database URL", with(map[string]string{"OBSERVEBASE_DATABASE_URL": "postgres://observebase:" + dbPassword + "@db:port/shop"}),
			"invalid_database_url", "OBSERVEBASE_DATABASE_URL is not a valid PostgreSQL connection string", nil},
		{"unreachable database", base, "database_unavailable", "", map[string]any{"db_host": "127.0.0.1", "db_port": 1.0}},
		{"unparsable direct URL", with(map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_DATABASE_DIRECT_URL": "postgres://observebase:" + dbPassword + "@db:port/shop"}),
			"invalid_database_direct_url", "OBSERVEBASE_DATABASE_DIRECT_URL is not a valid PostgreSQL connection string", nil},
		{"direct URL to another database", with(map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_DATABASE_DIRECT_URL": other.URL()}),
			"database_direct_url_mismatch", "OBSERVEBASE_DATABASE_DIRECT_URL reaches a different database than OBSERVEBASE_DATABASE_URL", nil},
		{"unreachable direct URL", with(map[string]string{"OBSERVEBASE_DATABASE_URL": d.URL(), "OBSERVEBASE_DATABASE_DIRECT_URL": unreachable}),
			"database_unavailable", "", map[string]any{"db_host": "127.0.0.1", "db_port": 1.0, "connection": "direct"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if path, ok := tc.env["PATH"]; ok {
				t.Setenv("PATH", path)
			} else {
				t.Setenv("PATH", t.TempDir())
			}
			setSettings(t, tc.env)
			err := Run(t.Context(), extension.Set{})
			record, logs := exitRecord(t, err)
			if record["error_code"] != tc.code || (tc.detail != "" && !strings.Contains(fmt.Sprint(record["detail"]), tc.detail)) {
				t.Errorf("run = %v", record)
			}
			for key, want := range tc.attrs {
				if record[key] != want {
					t.Errorf("%s = %v, want %v in %v", key, record[key], want, record)
				}
			}
			logs.AssertAbsent(t, dbPassword, "sk-test")
		})
	}
}

func fakeHarnessDir(t *testing.T, tokenFile string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n"
	if tokenFile != "" {
		script += `curl -s -o /dev/null --max-time 60 "$HARNESS_SERVER_URL/healthz"; echo $? > ` + strconv.Quote(tokenFile+".reached") + "\n"
		script += `printf %s "$HARNESS_TOKEN" > ` + strconv.Quote(tokenFile+".tmp") + " && mv " + strconv.Quote(tokenFile+".tmp") + " " + strconv.Quote(tokenFile) + "\n"
	}
	writeFile(t, dir, "observebase-harness", script+"exec /bin/sleep 600\n", 0o755)
	return dir
}

func TestCustomAgentToolsListTheRegistrysAllowableToolsAndCheckNames(t *testing.T) {
	t.Parallel()
	adapter := &customAgentTools{registry: tools.New(tools.Deps{})}
	owner := auth.Principal{Kind: auth.KindUser, ID: "u1", Name: "Ed", Role: auth.RoleEditor}
	offered := adapter.Allowable(t.Context(), owner)
	if len(offered) == 0 {
		t.Fatal("an editor may allow no tool at all")
	}
	for _, tool := range offered {
		if tool.Name == "save_answer" || tool.Description == "" {
			t.Errorf("offered %+v: want a described tool other than the always-allowed ones", tool)
		}
	}
	if err := adapter.Check(t.Context(), owner, []string{offered[0].Name}); err != nil {
		t.Errorf("an offered tool: %v", err)
	}
	if err := adapter.Check(t.Context(), owner, []string{"no_such_tool"}); err == nil {
		t.Error("an unknown tool was allowed")
	}
}

func TestTheCustomAgentHooksPassTheCatalogueAnswersThroughAndItsErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("catalogue unavailable")
	choice := chosenModel(func(_ context.Context, model, _ *string) (catalogue.Choice, error) {
		if model == nil {
			return catalogue.Choice{}, boom
		}
		return catalogue.Choice{Model: *model}, nil
	})
	name := "prov-abcdefgh/m"
	if got, err := choice(context.Background(), &name, nil); err != nil || got != name {
		t.Errorf("choice = %q %v", got, err)
	}
	if _, err := choice(context.Background(), nil, nil); !errors.Is(err, boom) {
		t.Errorf("choice error = %v", err)
	}

	priced := pricedBy(builtCatalogue(config.LLM{Provider: config.LLMProviderAnthropic, Model: "claude-sonnet-5-5", Prices: pricing.Default()}))
	known, unknown := "claude-sonnet-5-5", "unpriced-model"
	if ok, err := priced(context.Background(), &known); err != nil || !ok {
		t.Errorf("a priced model = %v %v", ok, err)
	}
	if ok, err := priced(context.Background(), &unknown); err != nil || ok {
		t.Errorf("an unpriced model = %v %v", ok, err)
	}
}

func TestHostOfNamesTheHostWithoutThePortOrNothing(t *testing.T) {
	t.Parallel()
	if got := hostOf(nil); got != "" {
		t.Errorf("no address = %q", got)
	}
	u, _ := url.Parse("https://gateway.example.com:8443/v1")
	if got := hostOf(u); got != "gateway.example.com" {
		t.Errorf("host = %q", got)
	}
}

func builtCatalogue(llm config.LLM) catalogue.Catalogue { return catalogue.New(catalogueOf(llm)) }

func TestABootSeedsTheEnvironmentsSettingsIntoEveryKeptWorkspace(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO workspaces (id, slug, name, state) VALUES (gen_random_uuid(), 'paused', 'Paused', 'suspended')`)
	sets, err := servedAtBoot(t.Context(), d.Queries())
	if err != nil {
		t.Fatal(err)
	}
	logger, _ := logtest.New()
	if err := seedSettings(t.Context(), workspacesettings.New(d.DB, logger, map[string]string{"run_limit": "5"}), sets.Kept); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(w.slug || ':' || s.value || ':' || s.source, ' ' ORDER BY w.slug) FROM workspace_settings s JOIN workspaces w ON w.id = s.workspace_id WHERE s.key = 'run_limit'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "default:5:environment paused:5:environment" {
		t.Errorf("seeded %s", got)
	}
}
