package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

const (
	testEditionGreeting = "OBSERVEBASE_EE_TEST_GREETING"
	testEditionLicense  = "licence-key-that-must-not-be-logged"
)

type testEdition struct {
	greeting    string
	env         extension.Env
	publicHost  string
	jobRuns     atomic.Int32
	loopRunning atomic.Bool
	loopStopped atomic.Bool
	unready     atomic.Bool
	workspaces  sync.Map
}

func (e *testEdition) noteWorkspace(ctx context.Context, where string) {
	if w, ok := workspace.From(ctx); ok {
		e.workspaces.Store(where, w.ID.String())
	}
}

func (e *testEdition) workspaceOf(where string) string {
	id, _ := e.workspaces.Load(where)
	s, _ := id.(string)
	return s
}

func TestAnEditionReadsTheLicenseFileThatOnlyTheSettingsFileNames(t *testing.T) {
	file := filepath.Join(t.TempDir(), "observebase.yaml")
	if err := os.WriteFile(file, []byte("licenseFile: /etc/observebase/license.json\ndatabase:\n  url: postgres://db/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setSettings(t, map[string]string{"OBSERVEBASE_CONFIG_FILE": file})
	t.Setenv("OBSERVEBASE_LICENSE_FILE", "")
	var license, database string
	set := extension.Set{Name: "ee", Start: (&testEdition{}).start, Configure: func(_ context.Context, env extension.ConfigureEnv) (extension.Edition, error) {
		license, _ = env.Lookup("OBSERVEBASE_LICENSE_FILE")
		database, _ = env.Lookup("OBSERVEBASE_DATABASE_URL")
		return extension.Edition{}, nil
	}}
	cfg, err := loadSettings(set)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := configureEdition(t.Context(), set, cfg, nil, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if license != "/etc/observebase/license.json" || database != "" {
		t.Errorf("the edition reads the license file %q and the database %q", license, database)
	}
}

type offeredSignIn struct{ extension.SignInProvider }

func TestEmailDomainsAreRefusedOnlyWhenNothingOffersASignIn(t *testing.T) {
	setSettings(t, map[string]string{"OBSERVEBASE_PUBLIC_URL": "http://observebase.test", "OBSERVEBASE_DATABASE_URL": "postgres://db/shop", "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": "example.com"})
	refused := func(err error) bool {
		record, _ := exitRecord(t, err)
		return record["error_code"] == "invalid_config" && strings.HasPrefix(record["detail"].(string), "OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS: only browser sign-in reads them")
	}
	if _, err := loadSettings(extension.Set{}); err == nil || !refused(err) {
		t.Errorf("the open edition = %v", err)
	}
	cfg, err := loadSettings((&testEdition{}).set())
	if err != nil || !slices.Equal(cfg.AllowedEmailDomains, []string{"example.com"}) {
		t.Fatalf("an edition that may offer a sign-in = %v, %v", cfg.AllowedEmailDomains, err)
	}
	if err := refuseUnreadSignIn(cfg, extension.Parts{SignIn: offeredSignIn{}}); err != nil {
		t.Errorf("an edition that offers one = %v", err)
	}
	if err := refuseUnreadSignIn(cfg, extension.Parts{}); err == nil || !refused(err) {
		t.Errorf("an edition that offers none = %v", err)
	}
}

func (e *testEdition) set() extension.Set {
	return extension.Set{Name: "test-edition", Configure: e.configure, Migrations: testEditionMigrations(), Start: e.start}
}

func oneMigration() fstest.MapFS {
	return fstest.MapFS{"00001_create_things.sql": {Data: []byte("-- +goose Up\nCREATE TABLE ee_things (id int);\n")}}
}

func failingMigrations() []extension.MigrationSet {
	files := fstest.MapFS{"00001_fails.sql": {Data: []byte("-- +goose Up\nSELECT * FROM a_table_that_is_not_there;\n")}}
	return []extension.MigrationSet{{Prefix: "ee_", Files: files}}
}

func testEditionMigrations() []extension.MigrationSet {
	notes := "-- +goose Up\nCREATE TABLE te_notes (id bigserial PRIMARY KEY, author uuid NOT NULL REFERENCES users (id));\n" +
		"-- +goose Down\nDROP TABLE te_notes;\n"
	return []extension.MigrationSet{{Prefix: "te_", Files: fstest.MapFS{"00001_create_notes.sql": {Data: []byte(notes)}}}}
}

func (e *testEdition) configure(ctx context.Context, env extension.ConfigureEnv) (extension.Edition, error) {
	greeting, ok := env.Lookup(testEditionGreeting)
	if !ok || greeting == "" {
		return extension.Edition{}, errors.New(testEditionGreeting + " is required")
	}
	e.greeting = greeting
	return extension.Edition{}, env.DB.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1 FROM te_notes`)
		return err
	})
}

func (e *testEdition) start(_ context.Context, env extension.Env) (extension.Parts, error) {
	e.env = env
	e.publicHost = env.PublicURL.Host
	env.PublicURL.Host = "mutated.invalid"
	return extension.Parts{
		API: []extension.Registrar{testEditionRoutes{e}},
		Mounts: []extension.Mount{{Path: "/test-edition/mount", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			e.noteWorkspace(r.Context(), "mount")
			_, _ = w.Write([]byte("mounted"))
		})}},
		Jobs: []extension.Job{{Name: "test_edition_job", Every: time.Second, Run: func(ctx context.Context) error {
			e.noteWorkspace(ctx, "job")
			e.jobRuns.Add(1)
			return nil
		}}},
		Loops: []extension.Loop{{Name: "loop", Run: func(ctx context.Context) {
			e.noteWorkspace(ctx, "loop")
			e.loopRunning.Store(true)
			<-ctx.Done()
			e.loopStopped.Store(true)
		}}},
		Readiness: []extension.Check{{Name: "test-edition", Run: func(context.Context) error {
			if e.unready.Load() {
				return errors.New("not ready")
			}
			return nil
		}}},
	}, nil
}

type testEditionRoutes struct{ edition *testEdition }

func (r testEditionRoutes) Register(api extension.Routes) {
	api.GET("/test-edition/greeting", extension.RoleAdmin, extension.Read, func(c *gin.Context) {
		r.edition.noteWorkspace(c.Request.Context(), "route")
		who, _ := extension.PrincipalFrom(c.Request.Context())
		c.JSON(http.StatusOK, gin.H{"greeting": r.edition.greeting, "name": who.Name})
	})
}

func editionSettings(t *testing.T, d *dbtest.Database, extra map[string]string) string {
	t.Helper()
	addr := apptest.FreeAddr(t)
	env := map[string]string{
		"OBSERVEBASE_DATABASE_URL": d.URL(),
		"OBSERVEBASE_PUBLIC_URL":   "http://" + addr,
		"OBSERVEBASE_HTTP_ADDR":    addr,
		"OBSERVEBASE_SECRET_KEY":   strings.Repeat("ab", 32),
	}
	for k, v := range extra {
		env[k] = v
	}
	setSettings(t, env)
	return addr
}

func TestAnEditionAddsARouteAJobALoopAndAReadinessCheckThroughRun(t *testing.T) {
	d := dbtest.NewUnmigrated(t)
	dir := t.TempDir()
	adminKey, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	editorKey, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	adminFile := writeFile(t, dir, "admin.key", adminKey, 0o600)
	editorFile := writeFile(t, dir, "editor.key", editorKey, 0o600)
	accounts := writeFile(t, dir, "accounts.yaml", "serviceAccounts:\n  - name: admin-bot\n    role: admin\n    keyFile: "+adminFile+"\n  - name: editor-bot\n    role: editor\n    keyFile: "+editorFile+"\n", 0o600)
	addr := editionSettings(t, d, map[string]string{"OBSERVEBASE_SERVICE_ACCOUNTS_FILE": accounts})
	t.Setenv(testEditionGreeting, "hello from the edition")

	edition := &testEdition{}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, edition.set()) }()
	b := booted{t: t, base: "http://" + addr}
	eventually(t, "readiness", done, func() bool {
		resp, err := http.Get(b.base + "/readyz") //nolint:noctx // a probe loop
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	if edition.env.Logger == nil || edition.env.DB == nil || edition.env.ServerID == "" || edition.env.PublicURL == nil || edition.publicHost != addr {
		t.Errorf("the edition got an incomplete environment: %+v", edition.env)
	}

	if n := countRows(t, d, "te_migrations", "version_id = 1"); n != 1 {
		t.Errorf("the edition's version table has %d rows for its migration, want 1", n)
	}

	const greeting = "/api/v1/test-edition/greeting"
	if status, body := b.do(http.MethodGet, greeting, "", ""); status != http.StatusUnauthorized || body["code"] != "unauthenticated" {
		t.Errorf("anonymous = %d %v", status, body)
	}
	if status, body := b.do(http.MethodGet, greeting, editorKey, ""); status != http.StatusForbidden || body["code"] != "forbidden_role" {
		t.Errorf("an editor on an admin route = %d %v", status, body)
	}
	if status, body := b.do(http.MethodGet, greeting, adminKey, ""); status != http.StatusOK || body["greeting"] != "hello from the edition" || body["name"] != "admin-bot" {
		t.Errorf("an admin = %d %v", status, body)
	}
	if status, me := b.do(http.MethodGet, "/api/v1/me", adminKey, ""); status != http.StatusOK || me["name"] != "admin-bot" {
		t.Errorf("a core route next to the edition's = %d %v", status, me)
	}
	if status := mcpInitializeWithOrigin(t, b.base+"/mcp", adminKey, "http://"+addr); status != http.StatusOK {
		t.Errorf("/mcp with the public origin = %d, so the edition changed the server's own public URL", status)
	}
	if status, body := b.do(http.MethodGet, "/test-edition/mount", "", ""); status != http.StatusOK || body["raw"] != "mounted" {
		t.Errorf("mount = %d %v", status, body)
	}

	status, ready := b.do(http.MethodGet, "/readyz", "", "")
	checks, _ := ready["checks"].(map[string]any)
	details, _ := ready["details"].(map[string]any)
	if status != http.StatusOK || checks["test-edition"] != "ok" || checks["database"] != "ok" || details["row_security"] != "enforced" {
		t.Errorf("readyz = %d %v", status, ready)
	}
	edition.unready.Store(true)
	status, ready = b.do(http.MethodGet, "/readyz", "", "")
	checks, _ = ready["checks"].(map[string]any)
	if status != http.StatusServiceUnavailable || checks["test-edition"] != "error" || checks["database"] != "ok" {
		t.Errorf("readyz with the edition not ready = %d %v", status, ready)
	}

	eventually(t, "the edition's job", done, func() bool { return edition.jobRuns.Load() > 0 })
	if !edition.loopRunning.Load() {
		t.Error("the edition's loop never started")
	}
	for _, where := range []string{"route", "mount", "job", "loop"} {
		if got := edition.workspaceOf(where); got != workspace.DefaultID {
			t.Errorf("the edition's %s ran in workspace %q, want %s", where, got, workspace.DefaultID)
		}
	}

	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("the server did not stop")
	}
	if !edition.loopStopped.Load() {
		t.Error("the edition's loop was still running after the server stopped")
	}
}

type routeFunc func(extension.Routes)

func (f routeFunc) Register(api extension.Routes) { f(api) }

func startingWith(parts extension.Parts) func() extension.Set {
	return func() extension.Set {
		return extension.Set{Name: "ee", Start: func(context.Context, extension.Env) (extension.Parts, error) { return parts, nil }}
	}
}

func TestAnEditionThatCannotConfigureOrStartStopsTheServerWithoutEchoingItsFailure(t *testing.T) {
	d := dbtest.New(t)
	noop := func(context.Context) error { return nil }
	mount := func(path string) extension.Parts {
		return extension.Parts{Mounts: []extension.Mount{{Path: path, Handler: http.NotFoundHandler()}}}
	}
	for _, tc := range []struct {
		name   string
		set    func() extension.Set
		code   string
		detail string
	}{
		{"a setting that is not valid", func() extension.Set {
			return extension.Set{Name: "ee", Configure: func(context.Context, extension.ConfigureEnv) (extension.Edition, error) {
				return extension.Edition{}, errors.New("rejected " + testEditionLicense)
			}}
		}, "extension_configure_failed", ""},
		{"a set with parts and no name", func() extension.Set {
			return extension.Set{Start: func(context.Context, extension.Env) (extension.Parts, error) { return extension.Parts{}, nil }}
		}, "extension_invalid", "needs a name"},
		{"a migration set with no prefix", func() extension.Set {
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Files: oneMigration()}}}
		}, "extension_invalid", "has no table prefix"},
		{"a migration set inside the core's prefix", func() extension.Set {
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "observebase_", Files: oneMigration()}}}
		}, "extension_invalid", "inside the core's"},
		{"two migration sets with one prefix", func() extension.Set {
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: oneMigration()}, {Prefix: "ee_", Files: oneMigration()}}}
		}, "extension_invalid", "overlaps"},
		{"a migration set with no files", func() extension.Set {
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: fstest.MapFS{}}}}
		}, "extension_invalid", "no migrations found"},
		{"a migration file with a malformed name", func() extension.Set {
			files := fstest.MapFS{"create_things.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}}
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: files}}}
		}, "extension_invalid", "migration set"},
		{"two migration files with one version", func() extension.Set {
			files := fstest.MapFS{"00001_a.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}, "00001_b.sql": {Data: []byte("-- +goose Up\nSELECT 1;\n")}}
			return extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: files}}}
		}, "extension_invalid", "duplicate migration version"},
		{"a start that fails", func() extension.Set {
			return extension.Set{Name: "ee", Start: func(context.Context, extension.Env) (extension.Parts, error) {
				return extension.Parts{}, errors.New("rejected " + testEditionLicense)
			}}
		}, "extension_start_failed", ""},
		{"parts the server refuses", startingWith(extension.Parts{Jobs: []extension.Job{{Name: "fast", Every: time.Millisecond, Run: noop}}}),
			"extension_invalid", `job "fast" must run every whole number of seconds`},
		{"a job named like a job of the server", startingWith(extension.Parts{Jobs: []extension.Job{{Name: "oauth_prune", Every: time.Hour, Run: noop}}}),
			"extension_invalid", `job "oauth_prune" is already a job of the server`},
		{"a mount on the MCP path", startingWith(mount("/mcp")), "extension_invalid", `mount path "/mcp" is already served`},
		{"a mount on an OAuth path", startingWith(mount("/oauth/token")), "extension_invalid", `mount path "/oauth/token" is already served`},
		{"a mount on the liveness path", startingWith(mount("/healthz")), "extension_invalid", `mount path "/healthz" is already served`},
		{"a mount on the readiness path", startingWith(mount("/readyz")), "extension_invalid", `mount path "/readyz" is already served`},
		{"a mount on the web root", startingWith(mount("/")), "extension_invalid", `mount path "/" is already served`},
		{"a mount with a wildcard", startingWith(mount("/ee/*all")), "extension_invalid", "has a wildcard segment"},
		{"a readiness check named database", startingWith(extension.Parts{Readiness: []extension.Check{{Name: "database", Run: noop}}}),
			"extension_invalid", `readiness check "database" is already a check`},
		{"a readiness check named migrations", startingWith(extension.Parts{Readiness: []extension.Check{{Name: "migrations", Run: noop}}}),
			"extension_invalid", `readiness check "migrations" is already a check`},
		{"a route the server already serves", startingWith(extension.Parts{API: []extension.Registrar{routeFunc(func(api extension.Routes) {
			api.GET("/me", extension.RoleViewer, extension.Read, func(*gin.Context) {})
		})}}), "extension_invalid", "could not be registered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editionSettings(t, d, nil)
			err := Run(t.Context(), tc.set())
			record, logs := exitRecord(t, err)
			if record["error_code"] != tc.code {
				t.Fatalf("run = %v", record)
			}
			if detail, _ := record["detail"].(string); tc.detail == "" && detail != "" || !strings.Contains(detail, tc.detail) {
				t.Errorf("detail = %q, want %q in %v", detail, tc.detail, record)
			}
			logs.AssertAbsent(t, testEditionLicense)
		})
	}
}

func TestEditionLoopsAreAllCancelledBeforeAnyIsWaitedFor(t *testing.T) {
	t.Parallel()
	seen := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	var stuck atomic.Int32
	loop := func(me int) extension.Loop {
		return extension.Loop{Name: "loop", Run: func(ctx context.Context) {
			<-ctx.Done()
			close(seen[me])
			select {
			case <-seen[1-me]:
			case <-time.After(5 * time.Second):
				stuck.Add(1)
			}
		}}
	}
	stop := startLoops(t.Context(), "ee", []extension.Loop{loop(0), loop(1)}, slog.New(slog.DiscardHandler))
	stop()
	if stuck.Load() != 0 {
		t.Error("a loop was still waiting for the other one's cancellation, so the loops were stopped one after the other")
	}
}

func TestTheEditionGetsItsOwnCopyOfThePublicURL(t *testing.T) {
	t.Parallel()
	core, err := url.Parse("https://observebase.example.com")
	if err != nil {
		t.Fatal(err)
	}
	env := editionEnv(nil, nil, &auth.Service{}, config.Config{PublicURL: core}, "id", nil)
	env.PublicURL.Host = "mutated.invalid"
	if core.Host != "observebase.example.com" {
		t.Errorf("the server's own public URL became %s", core)
	}
	if editionEnv(nil, nil, &auth.Service{}, config.Config{}, "id", nil).PublicURL != nil {
		t.Error("a missing public URL appeared")
	}
}

func mcpInitializeWithOrigin(t *testing.T, target, bearer, origin string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestTheZeroSetAddsNothing(t *testing.T) {
	t.Parallel()
	parts, err := startExtension(t.Context(), config.Config{}, extension.Set{}, extension.Env{})
	if err != nil || len(parts.API)+len(parts.Mounts)+len(parts.Jobs)+len(parts.Loops)+len(parts.Readiness) != 0 {
		t.Errorf("the zero set started %+v, %v", parts, err)
	}
}

func countRows(t *testing.T, d *dbtest.Database, table, where string) int {
	t.Helper()
	var n int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), "SELECT count(*) FROM "+table+" WHERE "+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnEditionMigrationRunsAfterCoreIsRecordedInItsOwnTableAndRunsOnceAcrossTwoServers(t *testing.T) {
	t.Parallel()
	d := dbtest.NewUnmigrated(t)
	var wg sync.WaitGroup
	applied := make([][]db.AppliedMigration, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			server, err := db.Open(t.Context(), db.Config{URL: d.URL(), MigrationSets: testEditionMigrations()}, slog.New(slog.DiscardHandler))
			if err != nil {
				errs[i] = err
				return
			}
			defer server.Close()
			applied[i], errs[i] = server.Migrate(t.Context())
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}

	all := slices.Concat(applied...)
	var coreApplied int
	for i, m := range all {
		if m.Set == "" {
			coreApplied++
			if i >= coreApplied {
				t.Fatalf("a core migration came after another set's: %+v", all)
			}
		}
	}
	if edition := all[coreApplied:]; len(edition) != 1 || edition[0].Set != "te_" || edition[0].Version != 1 {
		t.Fatalf("the edition's migrations were %+v, want its version 1 once after core's", edition)
	}
	if n := countRows(t, d, "observebase_migrations", "version_id > 0"); n != coreApplied {
		t.Errorf("core's version table has %d rows, want its %d migrations only", n, coreApplied)
	}
	if n := countRows(t, d, "te_migrations", "version_id > 0"); n != 1 {
		t.Errorf("the edition's version table has %d rows, want 1", n)
	}
	if n := countRows(t, d, "pg_tables", "tablename = 'te_notes'"); n != 1 {
		t.Errorf("te_notes tables = %d, want 1", n)
	}
}

func TestReadinessWaitsForAnEditionMigrationAsItDoesForCores(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	server, err := db.Open(t.Context(), db.Config{URL: d.URL(), MigrationSets: testEditionMigrations()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.CheckMigrations(t.Context()); !errors.Is(err, db.ErrMigrationsPending) {
		t.Fatalf("CheckMigrations with the edition's migration pending = %v, want ErrMigrationsPending", err)
	}
}

func TestMigrationsThatAppliedBeforeAnEditionSetFailedAreStillAudited(t *testing.T) {
	d := dbtest.NewUnmigrated(t)
	editionSettings(t, d, nil)
	err := Run(t.Context(), extension.Set{Name: "ee", Migrations: failingMigrations()})
	record, _ := exitRecord(t, err)
	if record["error_code"] != "migration_failed" || record["migration_set"] != "ee_" || record["migration_version"] != 1.0 {
		t.Fatalf("run = %v", record)
	}
	core, globErr := filepath.Glob("../../internal/db/migrations/*.sql")
	if globErr != nil || len(core) == 0 {
		t.Fatal(core, globErr)
	}
	if got := d.AuditEvents(t, "migration.apply"); len(got) != len(core) {
		t.Errorf("%d core migrations applied and %d were audited", len(core), len(got))
	}
}
