package db_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func migrationVersions(t *testing.T) []int64 {
	t.Helper()
	entries, err := fs.Glob(os.DirFS("migrations"), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var versions []int64
	for _, name := range entries {
		v, err := strconv.ParseInt(strings.SplitN(name, "_", 2)[0], 10, 64)
		if err != nil {
			t.Fatalf("migration %s has no numeric prefix", name)
		}
		versions = append(versions, v)
	}
	return versions
}

func open(t *testing.T, cfg db.Config) *db.DB {
	t.Helper()
	d, err := db.Open(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(d.Close)
	return d
}

func TestMigrationsApplyFromAnEmptyDatabaseInOrderAndOnlyOnce(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	logger, logs := logtest.New()
	d, err := db.Open(t.Context(), db.Config{URL: empty.URL()}, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.CheckMigrations(t.Context()); !errors.Is(err, db.ErrMigrationsPending) {
		t.Fatalf("CheckMigrations on an empty database = %v, want ErrMigrationsPending", err)
	}

	var wg sync.WaitGroup
	applied := make([][]db.AppliedMigration, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			other, err := db.Open(t.Context(), db.Config{URL: empty.URL()}, logger)
			if err != nil {
				errs[i] = err
				return
			}
			defer other.Close()
			applied[i], errs[i] = other.Migrate(t.Context())
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var versions []int64
	for _, a := range slices.Concat(applied...) {
		versions = append(versions, a.Version)
	}
	if want := migrationVersions(t); !slices.Equal(versions, want) {
		t.Fatalf("two concurrent migrators applied %v, want each of %v once in order", versions, want)
	}
	if got := len(logs.Records(t)); got != len(versions) {
		t.Errorf("logged %d records, want one per applied migration (%d)", got, len(versions))
	}

	again, err := d.Migrate(t.Context())
	if err != nil || len(again) != 0 {
		t.Fatalf("a second Migrate applied %v, %v; want nothing", again, err)
	}
	if err := d.CheckMigrations(t.Context()); err != nil {
		t.Fatalf("CheckMigrations after Migrate = %v", err)
	}
	fresh := open(t, db.Config{URL: empty.URL()})
	if err := fresh.CheckMigrations(t.Context()); err != nil {
		t.Fatalf("CheckMigrations of a migrated database from a new handle = %v", err)
	}
}

func TestADatabaseOfAPrivateVersionIsRefused(t *testing.T) {
	t.Parallel()
	for _, version := range []int64{2, 16, 46} {
		private := dbtest.NewUnmigrated(t)
		d := open(t, db.Config{URL: private.URL()})
		if _, err := d.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		private.Exec(t, `INSERT INTO observebase_migrations (version_id, is_applied) VALUES ($1, true)`, version)
		applied, err := open(t, db.Config{URL: private.URL()}).Migrate(t.Context())
		if !errors.Is(err, db.ErrPrivateDatabase) || len(applied) != 0 {
			t.Errorf("Migrate of a database at version %d = %v, %v; want ErrPrivateDatabase", version, applied, err)
		}
		if err := open(t, db.Config{URL: private.URL()}).CheckMigrations(t.Context()); !errors.Is(err, db.ErrPrivateDatabase) {
			t.Errorf("CheckMigrations of a database at version %d = %v; want ErrPrivateDatabase", version, err)
		}
	}
}

func TestADatabaseThatAppliedEveryFoldedMigrationIsKept(t *testing.T) {
	t.Parallel()
	finished := dbtest.NewUnmigrated(t)
	if _, err := open(t, db.Config{URL: finished.URL()}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	finished.Exec(t, `INSERT INTO observebase_migrations (version_id, is_applied) SELECT v, true FROM generate_series(17, $1::int) v`, db.LastFoldedVersion)
	d := open(t, db.Config{URL: finished.URL()})
	if applied, err := d.Migrate(t.Context()); err != nil || len(applied) != len(migrationVersions(t))-1 {
		t.Errorf("Migrate of a database that applied every folded migration = %v, %v; want only the migrations after them", applied, err)
	}
	if err := d.CheckMigrations(t.Context()); err != nil {
		t.Errorf("CheckMigrations = %v", err)
	}
}

func TestNoMigrationTakesANumberOfAFoldedOne(t *testing.T) {
	t.Parallel()
	for _, version := range migrationVersions(t) {
		if version >= db.FirstFoldedVersion && version <= db.LastFoldedVersion {
			t.Errorf("migration %d has the number of a migration that the baseline holds, so a database that applied that one skips it; the first free number is %d", version, db.LastFoldedVersion+1)
		}
	}
}

func TestTheMigrationStateIsReadWithoutCreatingTheHistory(t *testing.T) {
	t.Parallel()
	d := dbtest.NewUnmigrated(t)
	files := fstest.MapFS{"00001_notes.sql": {Data: []byte("-- +goose Up\nCREATE TABLE ee_notes (id int);\n")}}
	opened := open(t, db.Config{URL: d.URL(), MigrationSets: []db.MigrationSet{{Prefix: "ee_", Files: files}}})
	versions := migrationVersions(t)
	latest := versions[len(versions)-1]
	states := func() []db.MigrationState {
		t.Helper()
		got, err := opened.MigrationStates(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got, want := states(), []db.MigrationState{{Table: "observebase_migrations", Latest: latest, Pending: len(versions)}, {Table: "ee_migrations", Latest: 1, Pending: 1}}; !slices.Equal(got, want) {
		t.Errorf("an empty database = %+v, want %+v", got, want)
	}
	var tables int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("reading the state created %d tables, %v", tables, err)
	}
	if _, err := opened.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, want := states(), []db.MigrationState{{Table: "observebase_migrations", Applied: latest, Latest: latest}, {Table: "ee_migrations", Applied: 1, Latest: 1}}; !slices.Equal(got, want) {
		t.Errorf("a migrated database = %+v, want %+v", got, want)
	}
}

func TestAFailedMigrationNamesItsVersion(t *testing.T) {
	t.Parallel()
	broken := dbtest.NewUnmigrated(t)
	broken.Exec(t, `CREATE TABLE users (id int)`)
	_, err := open(t, db.Config{URL: broken.URL()}).Migrate(t.Context())
	if v, ok := db.FailedMigrationVersion(err); !ok || v != 1 {
		t.Fatalf("FailedMigrationVersion(%v) = %d, %v; want 1", err, v, ok)
	}
	if _, ok := db.FailedMigrationVersion(errors.New("other")); ok {
		t.Fatal("an unrelated error names a migration")
	}
}

func TestTheGeneratedQueriesMatchTheMigrationsAndQueries(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sqlc")
	}
	t.Parallel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "-modfile=tools/sqlc/go.mod", "sqlc", "diff")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("internal/db/dbsqlc differs from what make generate writes: %v\n%s", err, out)
	}
}

func TestOpenRefusesBadURLs(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	other := dbtest.New(t)
	cases := []struct {
		name string
		cfg  db.Config
		want error
	}{
		{"unparsable", db.Config{URL: "postgres://%zz"}, nil},
		{"unreachable", db.Config{URL: "postgres://nobody@127.0.0.1:1/x?connect_timeout=1"}, nil},
		{"unparsable direct", db.Config{URL: d.URL(), DirectURL: "postgres://%zz"}, db.ErrDirectURL},
		{"unreachable direct", db.Config{URL: d.URL(), DirectURL: "postgres://nobody@127.0.0.1:1/x?connect_timeout=1"}, db.ErrDirectURL},
		{"direct to another database", db.Config{URL: d.URL(), DirectURL: other.URL()}, db.ErrDirectURLMismatch},
	}
	for _, c := range cases {
		got, err := db.Open(t.Context(), c.cfg, slog.New(slog.DiscardHandler))
		if err == nil {
			got.Close()
			t.Errorf("%s: Open succeeded", c.name)
			continue
		}
		if c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: Open = %v, want %v", c.name, err, c.want)
		}
	}

	same := open(t, db.Config{URL: d.URL(), DirectURL: d.URL()})
	if err := same.Ping(t.Context()); err != nil {
		t.Fatalf("a direct URL to the same database: %v", err)
	}
}

func TestThePoolHasAFloorThatAnExplicitMaximumOverrides(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	cases := []struct {
		url   string
		floor int
		want  int32
	}{
		{d.URL(), 0, 16},
		{d.URL(), 40, 40},
		{d.URL(), -5, 16},
		{d.URL() + "&pool_max_conns=3", 40, 3},
	}
	for _, c := range cases {
		if got := open(t, db.Config{URL: c.url, MaxConnsFloor: c.floor}).Stat().MaxConns(); got != c.want {
			t.Errorf("%s floor %d: MaxConns = %d, want %d", c.url, c.floor, got, c.want)
		}
	}
}

func countFolders(t *testing.T, d *dbtest.Database) int {
	t.Helper()
	var n int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM folders WHERE title LIKE 'tx-%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insertSetting(ctx context.Context, q *dbsqlc.Queries, name string) error {
	_, err := q.CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: name})
	return err
}

func TestInTxCommitsOnSuccessAndRollsBackOnErrorOrPanic(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx := t.Context()
	if err := d.InTx(ctx, func(q *dbsqlc.Queries) error { return insertSetting(ctx, q, "tx-1") }); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := d.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := insertSetting(ctx, q, "tx-2"); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("InTx = %v, want boom", err)
	}
	func() {
		defer func() {
			if recover() != "panic" {
				t.Error("InTx swallowed the panic")
			}
		}()
		_ = d.InTx(ctx, func(q *dbsqlc.Queries) error {
			_ = insertSetting(ctx, q, "tx-3")
			panic("panic")
		})
	}()
	if n := countFolders(t, d); n != 1 {
		t.Fatalf("%d rows survived, want only the committed one", n)
	}
}

func TestAFailedSavepointRollsBackAloneAndLeavesTheTransactionUsable(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx := t.Context()
	err := d.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if err := savepoint(func(sq *dbsqlc.Queries) error { return insertSetting(ctx, sq, "tx-kept") }); err != nil {
			return err
		}
		if err := savepoint(func(sq *dbsqlc.Queries) error {
			if err := insertSetting(ctx, sq, "tx-dropped"); err != nil {
				return err
			}
			return insertSetting(ctx, sq, "tx-kept")
		}); db.ViolatedUnique(err) == "" {
			return fmt.Errorf("savepoint = %w, want a unique violation", err)
		}
		func() {
			defer func() { _ = recover() }()
			_ = savepoint(func(sq *dbsqlc.Queries) error {
				_ = insertSetting(ctx, sq, "tx-panicked")
				panic("savepoint panic")
			})
		}()
		return insertSetting(ctx, q, "tx-after")
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := countFolders(t, d); n != 2 {
		t.Fatalf("%d rows committed, want the kept one and the one after the failed savepoint", n)
	}
}

func TestReadWithinIsReadOnlyAndTimeBounded(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	err := d.ReadWithin(t.Context(), time.Minute, func(r db.Rows) error {
		rows, err := r.Query(t.Context(), `INSERT INTO teams (name, created_by_name) VALUES ('read', 'Ada')`)
		if err == nil {
			rows.Close()
			err = rows.Err()
		}
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("a write inside ReadWithin = %v, want read_only_sql_transaction", err)
	}
	err = d.ReadWithin(t.Context(), 50*time.Millisecond, func(r db.Rows) error {
		rows, err := r.Query(t.Context(), `SELECT pg_sleep(5)`)
		if err == nil {
			rows.Close()
			err = rows.Err()
		}
		return err
	})
	if !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("a slow read = %v, want query_canceled", err)
	}
}

func TestReadAcrossWithinNeedsNoWorkspaceAndIsReadOnlyAndTimeBounded(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	d := open(t, db.Config{URL: raw.URL()})
	run := func(timeout time.Duration, sql string) error {
		return d.ReadAcrossWithin(t.Context(), timeout, func(r db.Rows) error {
			rows, err := r.Query(t.Context(), sql)
			if err == nil {
				rows.Close()
				err = rows.Err()
			}
			return err
		})
	}
	if err := run(time.Minute, `SELECT count(*) FROM workspaces`); err != nil {
		t.Fatalf("a read without a workspace = %v", err)
	}
	var pgErr *pgconn.PgError
	if err := run(time.Minute, `INSERT INTO teams (name, created_by_name) VALUES ('read', 'Ada')`); !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("a write inside ReadAcrossWithin = %v, want read_only_sql_transaction", err)
	}
	if err := run(50*time.Millisecond, `SELECT pg_sleep(5)`); !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("a slow read = %v, want query_canceled", err)
	}
}

func TestListenDeliversNotificationsUntilTheContextEnds(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	listening := make(chan struct{})
	payloads := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- d.Listen(ctx, "test channel", func() { close(listening) }, func(p string) { payloads <- p })
	}()
	<-listening
	for _, p := range []string{"one", "two"} {
		d.Exec(t, `SELECT pg_notify('test channel', $1)`, p)
	}
	for _, want := range []string{"one", "two"} {
		if got := <-payloads; got != want {
			t.Fatalf("payload %q, want %q", got, want)
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Listen = %v, want context.Canceled", err)
	}
}

func TestSessionLocksSerializeHoldersOfTheSameName(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- d.WithSessionLock(t.Context(), "boot", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	if err := d.WithSessionLock(t.Context(), "other", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("a different name waited: %v", err)
	}
	short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	ran := false
	if err := d.WithSessionLock(short, "boot", func(context.Context) error { ran = true; return nil }); !errors.Is(err, context.DeadlineExceeded) || ran {
		t.Fatalf("a second holder ran=%v err=%v while the first held the lock", ran, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := d.WithSessionLock(t.Context(), "boot", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("the lock was not released with its connection: %v", err)
	}
}

func TestSessionLocksOfTwoWorkspacesNeverShareAKey(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	mine := workspace.With(t.Context(), workspace.Default())
	theirs := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- d.WithSessionLock(mine, "boot", func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ran := false
	if err := d.WithSessionLock(theirs, "boot", func(context.Context) error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("another workspace's holder ran=%v err=%v while this one held the name", ran, err)
	}
	short, cancel := context.WithTimeout(mine, 200*time.Millisecond)
	defer cancel()
	if err := d.WithSessionLock(short, "boot", func(context.Context) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second holder in the same workspace = %v, want to wait", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestTransactionLockKeysOfTwoWorkspacesNeverShareAKey(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	mine := workspace.With(t.Context(), workspace.Default())
	theirs := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- d.InTx(mine, func(q *dbsqlc.Queries) error {
			if err := q.LockDatasourceUID(mine, workspace.LockKey(mine, "prom")); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	if err := d.InTx(theirs, func(q *dbsqlc.Queries) error { return q.LockDatasourceUID(theirs, workspace.LockKey(theirs, "prom")) }); err != nil {
		t.Errorf("the same uid in another workspace waited: %v", err)
	}
	short, cancel := context.WithTimeout(mine, 200*time.Millisecond)
	defer cancel()
	err := d.InTx(short, func(q *dbsqlc.Queries) error { return q.LockDatasourceUID(short, workspace.LockKey(short, "prom")) })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the same uid in the same workspace = %v, want to wait", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestExecOutsideTransactionRunsStatementsATransactionRefuses(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	if err := d.ExecOutsideTransaction(t.Context(), `CREATE INDEX CONCURRENTLY teams_created_by ON teams (created_by_name)`); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresErrorsAreClassifiedByCode(t *testing.T) {
	t.Parallel()
	fk := fmt.Errorf("wrap: %w", &pgconn.PgError{Code: "23503", ConstraintName: "fk"})
	unique := &pgconn.PgError{Code: "23505", ConstraintName: "uq"}
	if !db.IsForeignKeyViolation(fk) || db.ViolatedForeignKey(fk) != "fk" || db.ViolatedUnique(fk) != "" {
		t.Error("a wrapped foreign key violation is misread")
	}
	if db.IsForeignKeyViolation(unique) || db.ViolatedForeignKey(unique) != "" || db.ViolatedUnique(unique) != "uq" {
		t.Error("a unique violation is misread")
	}
	if db.IsForeignKeyViolation(pgx.ErrNoRows) || db.ViolatedUnique(pgx.ErrNoRows) != "" {
		t.Error("a non-Postgres error is read as a violation")
	}
}

func TestParseUUIDAcceptsOnlyTheCanonicalForm(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"0190a0a0-0000-7000-8000-00000000000A": true,
		"0190a0a0-0000-7000-8000-00000000000a": true,
		"0190a0a000007000800000000000000a":     false,
		"0190a0a0x0000-7000-8000-00000000000a": false,
		"0190a0a0-0000-7000-8000-00000000000g": false,
		"0190a0a0-0000-7000-8000-00000000000":  false,
		"{190a0a0-0000-7000-8000-00000000000a": false,
	}
	for s, ok := range cases {
		id, err := db.ParseUUID(s)
		if (err == nil) != ok || ok && !id.Valid {
			t.Errorf("ParseUUID(%q) = %v, %v; want ok=%v", s, id, err, ok)
		}
	}
}

func setFiles(statements ...string) fstest.MapFS {
	files := fstest.MapFS{}
	for i, statement := range statements {
		files[fmt.Sprintf("%05d_things.sql", i+1)] = &fstest.MapFile{Data: []byte("-- +goose Up\n" + statement + "\n")}
	}
	return files
}

func openWithSets(t *testing.T, d *dbtest.Database, logger *slog.Logger, sets ...db.MigrationSet) *db.DB {
	t.Helper()
	opened, err := db.Open(t.Context(), db.Config{URL: d.URL(), MigrationSets: sets}, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	return opened
}

func TestMigrationSetPrefixesThatCouldCollideAreRefusedByName(t *testing.T) {
	t.Parallel()
	files := setFiles("CREATE TABLE ee_things (id int);")
	set := func(prefix string) db.MigrationSet { return db.MigrationSet{Prefix: prefix, Files: files} }
	for _, tc := range []struct {
		name string
		sets []db.MigrationSet
		want string
	}{
		{"none", nil, ""},
		{"one well formed", []db.MigrationSet{set("ee_")}, ""},
		{"two apart", []db.MigrationSet{set("ee_"), set("other_")}, ""},
		{"no prefix", []db.MigrationSet{set("")}, "has no table prefix"},
		{"no trailing underscore", []db.MigrationSet{set("ee")}, "must be lower case"},
		{"upper case", []db.MigrationSet{set("EE_")}, "must be lower case"},
		{"a leading digit", []db.MigrationSet{set("1ee_")}, "must be lower case"},
		{"too long", []db.MigrationSet{set(strings.Repeat("a", 40) + "_")}, "must be lower case"},
		{"core's own", []db.MigrationSet{set("observebase_")}, `inside the core's "observebase_"`},
		{"inside core's", []db.MigrationSet{set("observebase_ee_")}, "inside the core's"},
		{"the same twice", []db.MigrationSet{set("ee_"), set("ee_")}, `"ee_" overlaps "ee_"`},
		{"nested", []db.MigrationSet{set("ee_"), set("ee_audit_")}, `"ee_audit_" overlaps "ee_"`},
		{"nested the other way", []db.MigrationSet{set("ee_audit_"), set("ee_")}, `"ee_" overlaps "ee_audit_"`},
		{"no files", []db.MigrationSet{{Prefix: "ee_"}}, `"ee_" has no files`},
		{"an empty file system", []db.MigrationSet{{Prefix: "ee_", Files: fstest.MapFS{}}}, "no migrations found"},
		{"a file name without a version", []db.MigrationSet{{Prefix: "ee_", Files: fstest.MapFS{"things.sql": files["00001_things.sql"]}}}, `migration set "ee_"`},
		{"two files with one version", []db.MigrationSet{{Prefix: "ee_", Files: fstest.MapFS{"00001_a.sql": files["00001_things.sql"], "00001_b.sql": files["00001_things.sql"]}}}, "duplicate migration version"},
	} {
		err := db.ValidateMigrationSets(tc.sets)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestASetWhosePrefixCoreTablesAlreadyUseIsRefusedBeforeItRuns(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	files := fstest.MapFS{"00001_notes.sql": {Data: []byte("-- +goose Up\nCREATE TABLE agent_notes (id int);\n")}}
	d := open(t, db.Config{URL: empty.URL(), MigrationSets: []db.MigrationSet{{Prefix: "agent_", Files: files}}})
	_, err := d.Migrate(t.Context())
	if !errors.Is(err, db.ErrPrefixInUse) {
		t.Fatalf("Migrate = %v, want ErrPrefixInUse", err)
	}
	if set, ok := db.FailedMigrationSet(err); !ok || set != "agent_" {
		t.Errorf("FailedMigrationSet = %q, %v", set, ok)
	}
	var tables int
	if err := empty.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM pg_tables WHERE tablename IN ('agent_notes', 'agent_migrations')`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("the refused set left %d tables, %v", tables, err)
	}
}

func TestAFailedSetStillReportsAndLogsWhatAppliedBeforeIt(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	logger, logs := logtest.New()
	d := openWithSets(t, empty, logger,
		db.MigrationSet{Prefix: "ee_", Files: setFiles("CREATE TABLE ee_first (id int);", "SELECT * FROM a_table_that_is_not_there;")})
	applied, err := d.Migrate(t.Context())
	if v, ok := db.FailedMigrationVersion(err); !ok || v != 2 {
		t.Fatalf("Migrate = %v, want a failure of the set's version 2", err)
	}
	var core, extra []int64
	for _, a := range applied {
		if a.Set == "" {
			core = append(core, a.Version)
		} else {
			extra = append(extra, a.Version)
		}
	}
	if want := migrationVersions(t); !slices.Equal(core, want) {
		t.Errorf("core versions reported = %v, want %v", core, want)
	}
	if !slices.Equal(extra, []int64{1}) {
		t.Errorf("the set's versions reported = %v, want [1]", extra)
	}
	if got := len(logs.Records(t)); got != len(applied) {
		t.Errorf("logged %d applied migrations, want %d", got, len(applied))
	}
	if err := d.CheckMigrations(t.Context()); !errors.Is(err, db.ErrMigrationsPending) {
		t.Errorf("CheckMigrations after a failed set = %v, want ErrMigrationsPending", err)
	}
}

func TestAPrefixCoreTablesUseIsStillRefusedWhenOnlyTheSetsVersionTableExists(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	core := open(t, db.Config{URL: empty.URL()})
	if _, err := core.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	empty.Exec(t, `CREATE TABLE agent_migrations (id serial PRIMARY KEY, version_id bigint NOT NULL, is_applied boolean NOT NULL, tstamp timestamp DEFAULT now())`)
	empty.Exec(t, `INSERT INTO agent_migrations (version_id, is_applied) VALUES (0, true)`)
	d := openWithSets(t, empty, slog.New(slog.DiscardHandler), db.MigrationSet{Prefix: "agent_", Files: setFiles("CREATE TABLE agent_notes (id int);")})
	if _, err := d.Migrate(t.Context()); !errors.Is(err, db.ErrPrefixInUse) {
		t.Fatalf("Migrate = %v, want ErrPrefixInUse", err)
	}
	var notes int
	if err := empty.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM pg_tables WHERE tablename = 'agent_notes'`).Scan(&notes); err != nil || notes != 0 {
		t.Fatalf("the refused set made %d tables, %v", notes, err)
	}
}

func TestASetsOwnVersionTableAndSequenceDoNotCountAsAPrefixInUse(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	d := openWithSets(t, empty, slog.New(slog.DiscardHandler), db.MigrationSet{Prefix: "ee_", Files: setFiles("CREATE TABLE ee_notes (id int);")})
	if err := d.CheckMigrations(t.Context()); !errors.Is(err, db.ErrMigrationsPending) {
		t.Fatalf("CheckMigrations = %v", err)
	}
	if applied, err := d.Migrate(t.Context()); err != nil || len(applied) == 0 {
		t.Fatalf("Migrate = %v, %v", applied, err)
	}
}

func TestAPrefixAViewOrASequenceUsesIsRefusedToo(t *testing.T) {
	t.Parallel()
	for _, statement := range []string{"CREATE VIEW zz_view AS SELECT 1 AS one", "CREATE SEQUENCE zz_counter"} {
		empty := dbtest.NewUnmigrated(t)
		opened := openWithSets(t, empty, slog.New(slog.DiscardHandler), db.MigrationSet{Prefix: "zz_", Files: setFiles("SELECT 1;")})
		core := open(t, db.Config{URL: empty.URL()})
		if _, err := core.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		empty.Exec(t, statement)
		if _, err := opened.Migrate(t.Context()); !errors.Is(err, db.ErrPrefixInUse) {
			t.Errorf("%s: Migrate = %v, want ErrPrefixInUse", statement, err)
		}
	}
}

func TestOnlyTablesInTheCurrentSchemaCountAsAPrefixInUse(t *testing.T) {
	t.Parallel()
	empty := dbtest.NewUnmigrated(t)
	empty.Exec(t, `CREATE SCHEMA mine`)
	empty.Exec(t, `CREATE TABLE public.ee_elsewhere (id int)`)
	d := open(t, db.Config{URL: empty.URL() + "&search_path=mine", MigrationSets: []db.MigrationSet{{Prefix: "ee_", Files: setFiles("CREATE TABLE ee_notes (id int);")}}})
	if _, err := d.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate with the set's prefix used only in another schema = %v", err)
	}
}
