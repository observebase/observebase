package dbtest

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	image        = "postgres:19.0-alpine3.24@sha256:aa5f1dbf672ed8bedc75f350272ce9614808adb0891aeed17ddcc7178b210cb4"
	adminDB      = "postgres"
	templateDB   = "observebase_template"
	setupTimeout = 2 * time.Minute
)

var withoutCrashSafety = []string{"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"}

var (
	postgres *tcpostgres.PostgresContainer
	baseURL  string
	skipped  bool
	counter  atomic.Int64

	onDemand     bool
	onDemandOnce sync.Once
	stopOnDemand func()
	onDemandErr  error
)

func Main(m *testing.M) int {
	flag.Parse()
	if testing.Short() {
		skipped = true
		return m.Run()
	}
	stop, err := startContainer()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer stop()
	return m.Run()
}

func MainOnDemand(m *testing.M) int {
	flag.Parse()
	if testing.Short() {
		skipped = true
		return m.Run()
	}
	onDemand = true
	defer func() {
		if stopOnDemand != nil {
			stopOnDemand()
		}
	}()
	return m.Run()
}

func ensureStarted(t testing.TB) {
	t.Helper()
	onDemandOnce.Do(func() { stopOnDemand, onDemandErr = startContainer() })
	if onDemandErr != nil {
		t.Fatal(onDemandErr)
	}
}

func startContainer() (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	container, err := runPostgres(ctx)
	stop := func() { _ = testcontainers.TerminateContainer(container) }
	if err != nil {
		stop()
		return nil, fmt.Errorf("start postgres: %w", err)
	}
	postgres = container
	if baseURL, err = container.ConnectionString(ctx, "sslmode=disable"); err != nil {
		stop()
		return nil, fmt.Errorf("postgres connection string: %w", err)
	}
	if err = migrateTemplate(ctx); err != nil {
		stop()
		return nil, fmt.Errorf("migrate the template database: %w", err)
	}
	return stop, nil
}

func runPostgres(ctx context.Context) (*tcpostgres.PostgresContainer, error) {
	return tctest.Retry(ctx, func() (*tcpostgres.PostgresContainer, error) {
		return tcpostgres.Run(ctx, image,
			tcpostgres.WithDatabase(adminDB),
			tcpostgres.WithUsername("observebase"),
			tcpostgres.WithPassword("observebase"),
			tcpostgres.BasicWaitStrategies(),
			testcontainers.WithCmdArgs("-c", "max_connections=400"),
			testcontainers.WithCmdArgs(withoutCrashSafety...),
		)
	})
}

func migrateTemplate(ctx context.Context) error {
	if err := adminExec(ctx, "CREATE DATABASE "+templateDB); err != nil {
		return err
	}
	d, err := db.Open(ctx, db.Config{URL: urlFor(templateDB)}, quietLogger())
	if err != nil {
		return err
	}
	defer d.Close()
	_, err = d.Migrate(ctx)
	return err
}

type Database struct {
	*db.DB
	name       string
	login      string
	statements *statements
}

func New(t testing.TB) *Database {
	t.Helper()
	return NewWithLogger(t, quietLogger())
}

func NewWithLogger(t testing.TB, logger *slog.Logger) *Database {
	t.Helper()
	return create(t, logger, " TEMPLATE "+templateDB)
}

func (d *Database) UngrantedRelations(t testing.TB) []string {
	t.Helper()
	names, err := d.DB.UngrantedRelations(t.Context(), d.AppRole())
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func NewUnmigrated(t testing.TB) *Database {
	t.Helper()
	return create(t, quietLogger(), "")
}

func create(t testing.TB, logger *slog.Logger, options string) *Database {
	t.Helper()
	d := createAs(t, logger, "", options)
	if options != "" {
		if err := d.EnsureAppRole(t.Context()); err != nil {
			t.Fatalf("ensure the app role: %v", err)
		}
	}
	return d
}

func createAs(t testing.TB, logger *slog.Logger, login, options string) *Database {
	t.Helper()
	if skipped {
		t.Skip("Postgres tests are skipped with -short")
	}
	if onDemand {
		ensureStarted(t)
	}
	ctx := context.Background()
	name := fmt.Sprintf("test_%d", counter.Add(1))
	if err := adminExec(ctx, "CREATE DATABASE "+name+options); err != nil {
		t.Fatalf("create database: %v", err)
	}
	database := &Database{name: name, login: login, statements: &statements{}}
	d, err := db.Open(ctx, db.Config{URL: database.URL(), TestWorkspace: workspace.Default(), Tracer: database.statements}, logger)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		d.Close()
		if err := adminExec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
		if err := adminExec(ctx, "DROP ROLE IF EXISTS "+database.AppRole()); err != nil {
			t.Errorf("drop app role: %v", err)
		}
	})
	database.DB = d
	return database
}

func (d *Database) AppRole() string {
	return db.AppRole(d.name)
}

type LoginRights int

const (
	AdminGrantsTheAppRole LoginRights = iota
	LoginCreatesRoles
	NoAppRole
)

var (
	loginsMu sync.Mutex
	logins   = map[string]bool{}
)

func NewOwnedByLogin(t testing.TB, logger *slog.Logger, login string, rights LoginRights) *Database {
	t.Helper()
	if skipped {
		t.Skip("Postgres tests are skipped with -short")
	}
	if onDemand {
		ensureStarted(t)
	}
	if err := createLogin(t.Context(), login, rights == LoginCreatesRoles); err != nil {
		t.Fatalf("create login %s: %v", login, err)
	}
	d := createAs(t, logger, login, " OWNER "+pgx.Identifier{login}.Sanitize())
	if rights == AdminGrantsTheAppRole {
		if err := adminExec(t.Context(), "CREATE ROLE "+d.AppRole()+" NOLOGIN"); err != nil {
			t.Fatalf("create the app role: %v", err)
		}
		if err := adminExec(t.Context(), "GRANT "+d.AppRole()+" TO "+pgx.Identifier{login}.Sanitize()); err != nil {
			t.Fatalf("grant the app role: %v", err)
		}
	}
	if _, err := d.Migrate(t.Context()); err != nil {
		t.Fatalf("migrate as %s: %v", login, err)
	}
	return d
}

func createLogin(ctx context.Context, login string, createsRoles bool) error {
	loginsMu.Lock()
	defer loginsMu.Unlock()
	if was, ok := logins[login]; ok {
		if was != createsRoles {
			return fmt.Errorf("login %s was created with createsRoles=%v", login, was)
		}
		return nil
	}
	attributes := " NOCREATEROLE"
	if createsRoles {
		attributes = " CREATEROLE"
	}
	if err := adminExec(ctx, "CREATE ROLE "+pgx.Identifier{login}.Sanitize()+" LOGIN NOSUPERUSER"+attributes+" PASSWORD '"+login+"'"); err != nil {
		return err
	}
	logins[login] = createsRoles
	return nil
}

func (d *Database) URL() string {
	u, err := url.Parse(urlFor(d.name))
	if err != nil {
		panic(err)
	}
	if d.login != "" {
		u.User = url.UserPassword(d.login, d.login)
	}
	return u.String()
}

func (d *Database) Exec(t testing.TB, sql string, args ...any) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), urlFor(d.name))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func (d *Database) SQLDB(t testing.TB) *sql.DB {
	t.Helper()
	cfg, err := pgx.ParseConfig(urlFor(d.name))
	if err != nil {
		t.Fatalf("parse database url: %v", err)
	}
	sqlDB := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB
}

func adminExec(ctx context.Context, sql string) error {
	conn, err := pgx.Connect(ctx, urlFor(adminDB))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, sql)
	return err
}

func urlFor(database string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + database
	return u.String()
}

func quietLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

type AuditEvent struct {
	Action     string
	Outcome    string
	Reason     string
	ActorKind  string
	ActorID    string
	Initiator  string
	Origin     string
	TargetKind string
	TargetID   string
	Data       map[string]any
}

func (d *Database) AuditEvents(t testing.TB, action string) []AuditEvent {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(context.Background(), `
		SELECT action, outcome, coalesce(reason, ''), actor_kind, coalesce(actor_id::text, ''), initiator, origin,
		       coalesce(target_kind, ''), coalesce(target_id, ''),
		       data::text
		FROM audit_events WHERE action = $1 ORDER BY occurred_at, seq`, action)
	if err != nil {
		t.Fatalf("read audit events: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AuditEvent
	for rows.Next() {
		var e AuditEvent
		var data string
		if err := rows.Scan(&e.Action, &e.Outcome, &e.Reason, &e.ActorKind, &e.ActorID, &e.Initiator, &e.Origin, &e.TargetKind, &e.TargetID, &data); err != nil {
			t.Fatalf("scan audit event: %v", err)
		}
		if err := json.Unmarshal([]byte(data), &e.Data); err != nil {
			t.Fatalf("decode audit event data: %v", err)
		}
		if len(e.Data) == 0 {
			e.Data = nil
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read audit events: %v", err)
	}
	return out
}
