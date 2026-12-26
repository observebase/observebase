package extension_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type noRoutes struct{}

func (noRoutes) Register(extension.Routes) {}

func okJob(name string, every time.Duration) extension.Job {
	return extension.Job{Name: name, Every: every, Run: func(context.Context) error { return nil }}
}

func okCheck(name string) extension.Check {
	return extension.Check{Name: name, Run: func(context.Context) error { return nil }}
}

func TestAnEmptyOrWellFormedSetOfPartsIsValid(t *testing.T) {
	t.Parallel()
	if err := (extension.Parts{}).Validate(); err != nil {
		t.Errorf("empty parts: %v", err)
	}
	parts := extension.Parts{
		API:       []extension.Registrar{noRoutes{}},
		Mounts:    []extension.Mount{{Path: "/ee", Handler: http.NotFoundHandler()}, {Path: "/apifoo", Handler: http.NotFoundHandler()}, {Path: "/files/*rest", Handler: http.NotFoundHandler()}},
		Jobs:      []extension.Job{okJob("a", time.Second), okJob("b", time.Hour)},
		Loops:     []extension.Loop{{Name: "loop", Run: func(context.Context) {}}},
		Readiness: []extension.Check{okCheck("a"), okCheck("b")},
	}
	if err := parts.Validate(); err != nil {
		t.Errorf("valid parts: %v", err)
	}
}

func TestPartsThatCouldBreakTheServerAreRefusedByName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		parts extension.Parts
		want  []string
	}{
		{"a nil registrar", extension.Parts{API: []extension.Registrar{nil}}, []string{"API registrar 0 is nil"}},
		{"a mount without a slash", extension.Parts{Mounts: []extension.Mount{{Path: "ee", Handler: http.NotFoundHandler()}}}, []string{`mount path "ee" must start with /`}},
		{"a mount at the API root", extension.Parts{Mounts: []extension.Mount{{Path: "/api", Handler: http.NotFoundHandler()}}}, []string{`"/api" is under /api`}},
		{"a mount under the API", extension.Parts{Mounts: []extension.Mount{{Path: "/api/v1/public/x", Handler: http.NotFoundHandler()}}}, []string{`"/api/v1/public/x" is under /api`}},
		{"a mount with a parameter", extension.Parts{Mounts: []extension.Mount{{Path: "/ee/:id", Handler: http.NotFoundHandler()}}}, []string{`"/ee/:id" has a wildcard segment`}},
		{"a mount with a catch-all of another name", extension.Parts{Mounts: []extension.Mount{{Path: "/ee/*all", Handler: http.NotFoundHandler()}}}, []string{`"/ee/*all" has a wildcard segment`}},
		{"a catch-all mount of the whole server", extension.Parts{Mounts: []extension.Mount{{Path: "/*rest", Handler: http.NotFoundHandler()}}}, []string{`"/*rest" has a wildcard segment`}},
		{"a catch-all mount of the API", extension.Parts{Mounts: []extension.Mount{{Path: "/api/*rest", Handler: http.NotFoundHandler()}}}, []string{`"/api/*rest" is under /api`}},
		{"a repeated mount", extension.Parts{Mounts: []extension.Mount{{Path: "/ee", Handler: http.NotFoundHandler()}, {Path: "/ee", Handler: http.NotFoundHandler()}}}, []string{`mount path "/ee" is listed twice`}},
		{"a mount without a handler", extension.Parts{Mounts: []extension.Mount{{Path: "/ee"}}}, []string{`mount "/ee" has no handler`}},
		{"a nameless job", extension.Parts{Jobs: []extension.Job{okJob("", time.Hour)}}, []string{"a job has no name"}},
		{"a repeated job", extension.Parts{Jobs: []extension.Job{okJob("a", time.Hour), okJob("a", time.Hour)}}, []string{`job "a" is listed twice`}},
		{"a job under a second", extension.Parts{Jobs: []extension.Job{okJob("a", time.Millisecond)}}, []string{`job "a" must run every whole number of seconds`}},
		{"a job on a fractional second", extension.Parts{Jobs: []extension.Job{okJob("a", 1500*time.Millisecond)}}, []string{`job "a" must run every whole number of seconds`}},
		{"a job without a function", extension.Parts{Jobs: []extension.Job{{Name: "a", Every: time.Hour}}}, []string{`job "a" has no function`}},
		{"a nameless loop", extension.Parts{Loops: []extension.Loop{{Run: func(context.Context) {}}}}, []string{"a background loop has no name"}},
		{"a loop without a function", extension.Parts{Loops: []extension.Loop{{Name: "l"}}}, []string{`background loop "l" has no function`}},
		{"a nameless check", extension.Parts{Readiness: []extension.Check{okCheck("")}}, []string{"a readiness check has no name"}},
		{"a repeated check", extension.Parts{Readiness: []extension.Check{okCheck("a"), okCheck("a")}}, []string{`readiness check "a" is listed twice`}},
		{"a check without a function", extension.Parts{Readiness: []extension.Check{{Name: "a"}}}, []string{`readiness check "a" has no function`}},
		{"several at once", extension.Parts{API: []extension.Registrar{nil}, Jobs: []extension.Job{okJob("", time.Hour)}}, []string{"API registrar 0 is nil", "a job has no name"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.parts.Validate()
			if err == nil {
				t.Fatal("accepted")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not mention %q", err, want)
				}
			}
		})
	}
}

func oneMigration() fstest.MapFS {
	return fstest.MapFS{"00001_create_things.sql": {Data: []byte("-- +goose Up\nCREATE TABLE ee_things (id int);\n")}}
}

func TestAnExtensionThatDoesSomethingNeedsAName(t *testing.T) {
	t.Parallel()
	configure := func(context.Context, extension.ConfigureEnv) (extension.Edition, error) {
		return extension.Edition{}, nil
	}
	start := func(context.Context, extension.Env) (extension.Parts, error) { return extension.Parts{}, nil }
	for _, tc := range []struct {
		name string
		set  extension.Set
		ok   bool
	}{
		{"the zero set", extension.Set{}, true},
		{"a name alone", extension.Set{Name: "ee"}, true},
		{"a named set", extension.Set{Name: "ee", Configure: configure, Start: start}, true},
		{"settings without a name", extension.Set{Configure: configure}, false},
		{"parts without a name", extension.Set{Start: start}, false},
		{"migrations without a name", extension.Set{Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: oneMigration()}}}, false},
		{"a named set with migrations", extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: oneMigration()}}}, true},
		{"migrations with no files", extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Prefix: "ee_", Files: fstest.MapFS{}}}}, false},
		{"migrations with no prefix", extension.Set{Name: "ee", Migrations: []extension.MigrationSet{{Files: oneMigration()}}}, false},
	} {
		if err := tc.set.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestThePrincipalIsNotInAContextThatNoAuthWrapperTouched(t *testing.T) {
	t.Parallel()
	if _, ok := extension.PrincipalFrom(t.Context()); ok {
		t.Error("a bare context carries a principal")
	}
}

func TestAnOpenedAuditTrailServesTheCommittedEventsOfTheDatabase(t *testing.T) {
	d := extensiontest.NewDatabase(t)
	id := extensiontest.InsertAuditEvents(t, d, extensiontest.AuditEvent{At: time.Now(), TargetName: "Payments"})[0]
	database, opened, err := extension.OpenAuditTrail(t.Context(), d.URL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)

	event := onlyEvent(t, opened)
	if event.ID.String() != id || !strings.Contains(string(event.Canonical), `"Payments"`) {
		t.Errorf("the opened trail has %s %s, want %s", event.ID, event.Canonical, id)
	}
	served := extensiontest.AuditTrail(d, 48*time.Hour)
	if got := onlyEvent(t, served); got.ID != event.ID || got.At != event.At || string(got.Canonical) != string(event.Canonical) {
		t.Errorf("the test trail has %+v, want %+v", got, event)
	}
	if opened.Retention() != 0 || served.Retention() != 48*time.Hour {
		t.Errorf("retention = %s and %s, want none and 48h", opened.Retention(), served.Retention())
	}
}

func onlyEvent(t *testing.T, trail extension.AuditTrail) extension.AuditEvent {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		events, err := trail.Since(t.Context(), extension.AuditPosition{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) == 1 {
			return events[0]
		}
		if len(events) > 1 || time.Now().After(deadline) {
			t.Fatalf("read %d events, want 1", len(events))
		}
		<-time.After(20 * time.Millisecond)
	}
}

func TestAnAuditTrailIsNotOpenedFromABadURL(t *testing.T) {
	t.Parallel()
	for _, url := range []string{"not a url", "postgres://observebase@127.0.0.1:1/observebase?connect_timeout=1"} {
		if database, _, err := extension.OpenAuditTrail(t.Context(), url); err == nil {
			database.Close()
			t.Errorf("%q was opened", url)
		}
	}
}

func TestACommandReadsItsSettingsFromAVariableOrTheFile(t *testing.T) {
	t.Parallel()
	const databaseURL, keyFile, configFile = "OBSERVEBASE_DATABASE_URL", "OBSERVEBASE_EE_AUDIT_KEY_FILE", "OBSERVEBASE_CONFIG_FILE"
	path := filepath.Join(t.TempDir(), "observebase.yaml")
	if err := os.WriteFile(path, []byte("database:\n  url: postgres://file/observebase\neeAuditKeyFile: /file/key.pem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		vars          map[string]string
		database, key string
	}{
		{"variables", map[string]string{databaseURL: "postgres://env/observebase", keyFile: "/env/key.pem"}, "postgres://env/observebase", "/env/key.pem"},
		{"the file", map[string]string{configFile: path}, "postgres://file/observebase", "/file/key.pem"},
		{"a variable over the file", map[string]string{configFile: path, databaseURL: "postgres://env/observebase"}, "postgres://env/observebase", "/file/key.pem"},
	} {
		database, lookup, err := extension.CommandSettings(func(name string) (string, bool) { v, ok := tc.vars[name]; return v, ok })
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if key, _ := lookup(keyFile); database != tc.database || key != tc.key {
			t.Errorf("%s: got %q and %q, want %q and %q", tc.name, database, key, tc.database, tc.key)
		}
	}
	if _, _, err := extension.CommandSettings(func(name string) (string, bool) { return path + ".gone", name == configFile }); err == nil {
		t.Error("a settings file that does not exist was accepted")
	}
}

func TestAChangeAndItsAuditEventAreKeptOrDroppedTogether(t *testing.T) {
	t.Parallel()
	d := extensiontest.NewDatabase(t)
	database := extensiontest.OpenMigrated(t, d.URL())
	ctx := workspaces.In(t.Context(), workspaces.First)
	refused := errors.New("refused")
	for name, want := range map[string]error{"kept": nil, "dropped": refused} {
		if err := database.InSQL(ctx, func(tx extension.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO teams (name) VALUES ($1)`, name); err != nil {
				return err
			}
			change := extension.AuditChange{Action: "team.create", TargetKind: "team", TargetID: uuid.NewString(), TargetName: name}
			return errors.Join(extension.RecordChange(ctx, tx, change), want)
		}); !errors.Is(err, want) {
			t.Fatalf("%s = %v, want %v", name, err, want)
		}
	}
	for what, query := range map[string]string{
		"user groups":  `SELECT string_agg(name, ' ') FROM teams`,
		"audit events": `SELECT string_agg(target_name, ' ') FROM audit_events WHERE action = 'team.create'`,
	} {
		var got string
		if err := database.ReadWithin(ctx, time.Minute, func(q workspaces.Rows) error {
			rows, err := q.Query(ctx, query)
			if err != nil {
				return err
			}
			got, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
			return err
		}); err != nil || got != "kept" {
			t.Errorf("%s = %q, %v, want only the kept one", what, got, err)
		}
	}
}

func TestRequireUserRefusesAKey(t *testing.T) {
	for kind, want := range map[auth.PrincipalKind]int{auth.KindUser: http.StatusNoContent, auth.KindServiceAccount: http.StatusForbidden} {
		w := httptest.NewRecorder()
		router := gin.New()
		router.PUT("/", extension.RequireUser, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), extension.Principal{Kind: kind}), http.MethodPut, "/", http.NoBody)
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("a %s got %d, want %d", kind, w.Code, want)
		}
	}
}
