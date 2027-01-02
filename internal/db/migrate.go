package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"strings"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

const migrationTable = "observebase_migrations"

const migrationLockID int64 = 4097083627

const (
	corePrefix         = "observebase_"
	maxMigrationPrefix = 32
	versionTableSuffix = "migrations"
)

const (
	firstFoldedVersion int64 = 2
	lastFoldedVersion  int64 = 47
)

var (
	ErrPrefixInUse     = errors.New("a migration set's table prefix is already used by tables that are not its own")
	ErrPrivateDatabase = errors.New("the database was written by a private version from before 0.1.0, which no release can upgrade; start the server on an empty database")

	migrationPrefixPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*_$`)
)

type MigrationSet struct {
	Prefix string
	Files  fs.FS
}

func (s MigrationSet) versionTable() string { return s.Prefix + versionTableSuffix }

type SetMigrationError struct {
	Prefix string
	Err    error
}

func (e *SetMigrationError) Error() string {
	return fmt.Sprintf("apply the migrations of the set %q: %v", e.Prefix, e.Err)
}

func (e *SetMigrationError) Unwrap() error { return e.Err }

func ValidateMigrationSets(sets []MigrationSet) error {
	var errs []error
	for i, s := range sets {
		switch {
		case s.Prefix == "":
			errs = append(errs, fmt.Errorf("migration set %d has no table prefix", i))
		case len(s.Prefix) > maxMigrationPrefix || !migrationPrefixPattern.MatchString(s.Prefix):
			errs = append(errs, fmt.Errorf("migration set prefix %q must be lower case letters, digits and underscores, start with a letter, end with an underscore and be at most %d characters", s.Prefix, maxMigrationPrefix))
		case strings.HasPrefix(s.Prefix, corePrefix):
			errs = append(errs, fmt.Errorf("migration set prefix %q is inside the core's %q", s.Prefix, corePrefix))
		}
		if err := checkFiles(s); err != nil {
			errs = append(errs, err)
		}
		for _, earlier := range sets[:i] {
			if s.Prefix != "" && earlier.Prefix != "" && (strings.HasPrefix(s.Prefix, earlier.Prefix) || strings.HasPrefix(earlier.Prefix, s.Prefix)) {
				errs = append(errs, fmt.Errorf("migration set prefix %q overlaps %q", s.Prefix, earlier.Prefix))
			}
		}
	}
	return errors.Join(errs...)
}

type unconnected struct{}

func (unconnected) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("validation never connects")
}

func (unconnected) Driver() driver.Driver { return nil }

func checkFiles(s MigrationSet) error {
	if s.Files == nil {
		return fmt.Errorf("migration set %q has no files", s.Prefix)
	}
	idle := sql.OpenDB(unconnected{})
	defer func() { _ = idle.Close() }()
	if _, err := newProvider(idle, s.Files, s.versionTable(), slog.New(slog.DiscardHandler)); err != nil {
		return fmt.Errorf("migration set %q: %w", s.Prefix, err)
	}
	return nil
}

func (d *DB) refuseTakenPrefix(ctx context.Context, s MigrationSet) error {
	started, err := d.historyStarted(ctx, s.versionTable())
	if err != nil || started {
		return err
	}
	var taken bool
	err = d.sqlDB.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM pg_class c
		WHERE c.relnamespace = (SELECT oid FROM pg_namespace WHERE nspname = current_schema())
		AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		AND left(c.relname, length($1::text)) = $1::text
		AND left(c.relname, length($2::text)) <> $2::text)`, s.Prefix, s.versionTable()).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: %q", ErrPrefixInUse, s.Prefix)
	}
	return nil
}

func (d *DB) refusePrivateDatabase(ctx context.Context) error {
	applied, err := d.appliedVersions(ctx, migrationTable)
	if err != nil {
		return fmt.Errorf("read the migration history: %w", err)
	}
	if applied[lastFoldedVersion] {
		return nil
	}
	for version := range applied {
		if version >= firstFoldedVersion && version < lastFoldedVersion {
			return ErrPrivateDatabase
		}
	}
	return nil
}

func (d *DB) historyStarted(ctx context.Context, table string) (bool, error) {
	exists, err := d.tableExists(ctx, table)
	if err != nil || !exists {
		return false, err
	}
	var started bool
	err = d.sqlDB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+table+" WHERE version_id > 0)").Scan(&started)
	return started, err
}

func (d *DB) withMigrationLock(ctx context.Context, fn func() error) error {
	conn, err := d.sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire the migration lock connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	unlock, err := pollLockWithoutSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func pollLockWithoutSnapshot(ctx context.Context, conn *sql.Conn) (unlock func(), err error) {
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID), lock.WithLockTimeout(2, 900))
	if err != nil {
		return nil, err
	}
	if err := locker.SessionLock(ctx, conn); err != nil {
		return nil, fmt.Errorf("take the migration lock: %w", err)
	}
	return func() { _ = locker.SessionUnlock(context.WithoutCancel(ctx), conn) }, nil
}

type MigrationState struct {
	Table   string
	Applied int64
	Latest  int64
	Pending int
}

func (d *DB) MigrationStates(ctx context.Context) ([]MigrationState, error) {
	states := make([]MigrationState, 0, 1+len(d.extras))
	state, err := d.migrationState(ctx, migrationTable, d.migrator.ListSources())
	if err != nil {
		return nil, err
	}
	states = append(states, state)
	for _, extra := range d.extras {
		state, err := d.migrationState(ctx, extra.set.versionTable(), extra.provider.ListSources())
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, nil
}

func (d *DB) migrationState(ctx context.Context, table string, sources []*goose.Source) (MigrationState, error) {
	state := MigrationState{Table: table}
	applied, err := d.appliedVersions(ctx, table)
	if err != nil {
		return state, fmt.Errorf("read the migration history: %w", err)
	}
	for version := range applied {
		state.Applied = max(state.Applied, version)
	}
	for _, source := range sources {
		state.Latest = max(state.Latest, source.Version)
		if !applied[source.Version] {
			state.Pending++
		}
	}
	return state, nil
}

func (d *DB) appliedVersions(ctx context.Context, table string) (map[int64]bool, error) {
	applied := map[int64]bool{}
	exists, err := d.tableExists(ctx, table)
	if err != nil || !exists {
		return applied, err
	}
	rows, err := d.sqlDB.QueryContext(ctx, "SELECT version_id FROM "+table+" WHERE is_applied") //nolint:gosec // the table is named by a migration set in the code, never by input
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var version int64
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		applied[version] = true
	}
	return applied, rows.Err()
}

func (d *DB) tableExists(ctx context.Context, name string) (bool, error) {
	var exists bool
	err := d.sqlDB.QueryRowContext(ctx, "SELECT to_regclass(quote_ident(current_schema()) || '.' || quote_ident($1)) IS NOT NULL", name).Scan(&exists)
	return exists, err
}
