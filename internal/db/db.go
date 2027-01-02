package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const (
	minPoolConns    = 16
	poolMaxConnsKey = "pool_max_conns"
)

var (
	ErrMigrationsPending = errors.New("database migrations are pending")
	ErrDirectURL         = errors.New("direct database connection failed")
	ErrDirectURLMismatch = errors.New("the direct database URL reaches another database")
)

type Config struct {
	URL           string
	DirectURL     string
	MaxConnsFloor int
	MigrationSets []MigrationSet
	TestWorkspace workspace.Workspace
	Tracer        pgx.QueryTracer
}

type extraMigrator struct {
	set      MigrationSet
	provider *goose.Provider
}

type DB struct {
	pool     *pgxpool.Pool
	direct   *pgxpool.Pool
	sqlDB    *sql.DB
	migrator *goose.Provider
	extras   []extraMigrator
	queries  *dbsqlc.Queries
	logger   *slog.Logger

	testWorkspace workspace.Workspace

	migrationsApplied atomic.Bool
	appScope          atomic.Pointer[scopeSQL]
}

func Open(ctx context.Context, dbCfg Config, logger *slog.Logger) (*DB, error) {
	cfg, err := poolConfig(dbCfg.URL, dbCfg.MaxConnsFloor)
	if err != nil {
		return nil, fmt.Errorf("configure database pool: %w", err)
	}
	cfg.ConnConfig.Tracer = dbCfg.Tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("configure database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	direct, err := openDirect(ctx, pool, dbCfg.DirectURL)
	if err != nil {
		pool.Close()
		return nil, err
	}
	sqlDB := stdlib.OpenDBFromPool(direct)
	migrator, extras, err := newMigrators(sqlDB, dbCfg.MigrationSets, logger)
	if err != nil {
		_ = sqlDB.Close()
		closePools(pool, direct)
		return nil, err
	}
	d := &DB{pool: pool, direct: direct, sqlDB: sqlDB, migrator: migrator, extras: extras, logger: logger, testWorkspace: dbCfg.TestWorkspace}
	d.queries = dbsqlc.New(scopedPool{d: d})
	return d, nil
}

func poolConfig(databaseURL string, floor int) (*pgxpool.Config, error) {
	connCfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	if _, explicit := connCfg.RuntimeParams[poolMaxConnsKey]; !explicit {
		cfg.MaxConns = max(cfg.MaxConns, minPoolConns, int32(max(0, min(floor, math.MaxInt32))))
	}
	return cfg, nil
}

func newMigrators(sqlDB *sql.DB, sets []MigrationSet, logger *slog.Logger) (*goose.Provider, []extraMigrator, error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, nil, fmt.Errorf("load embedded migrations: %w", err)
	}
	core, err := newProvider(sqlDB, migrations, migrationTable, logger)
	if err != nil {
		return nil, nil, err
	}
	extras := make([]extraMigrator, len(sets))
	for i, s := range sets {
		provider, err := newProvider(sqlDB, s.Files, s.versionTable(), logger)
		if err != nil {
			return nil, nil, fmt.Errorf("migration set %q: %w", s.Prefix, err)
		}
		extras[i] = extraMigrator{set: s, provider: provider}
	}
	return core, extras, nil
}

func newProvider(sqlDB *sql.DB, files fs.FS, table string, logger *slog.Logger) (*goose.Provider, error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("create migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files,
		goose.WithTableName(table),
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
		goose.WithSlog(logger),
	)
	if err != nil {
		return nil, fmt.Errorf("create migration provider: %w", err)
	}
	return provider, nil
}

type AppliedMigration struct {
	Set      string
	Version  int64
	Duration time.Duration
}

func (d *DB) Migrate(ctx context.Context) ([]AppliedMigration, error) {
	var applied []AppliedMigration
	err := d.withMigrationLock(ctx, func() error {
		if err := d.refusePrivateDatabase(ctx); err != nil {
			return err
		}
		core, err := d.migrator.Up(ctx)
		applied = appliedOf("", resultsBefore(core, err))
		if err != nil {
			return fmt.Errorf("apply migrations: %w", err)
		}
		for _, extra := range d.extras {
			results, err := d.migrateSet(ctx, extra)
			applied = append(applied, appliedOf(extra.set.Prefix, resultsBefore(results, err))...)
			if err != nil {
				return &SetMigrationError{Prefix: extra.set.Prefix, Err: err}
			}
		}
		if err := d.continueRestoredLogs(ctx); err != nil {
			return fmt.Errorf("continue the logs of a restored database: %w", err)
		}
		d.ensureAppRoleOrWarn(ctx)
		return nil
	})
	d.logApplied(ctx, applied)
	if err != nil {
		return applied, err
	}
	d.migrationsApplied.Store(true)
	return applied, nil
}

func (d *DB) logApplied(ctx context.Context, applied []AppliedMigration) {
	for _, m := range applied {
		attrs := []any{slog.Int64("version", m.Version), slog.Duration("duration", m.Duration)}
		if m.Set != "" {
			attrs = append(attrs, slog.String("set", m.Set))
		}
		d.logger.InfoContext(ctx, "applied migration", attrs...)
	}
}

func (d *DB) migrateSet(ctx context.Context, extra extraMigrator) ([]*goose.MigrationResult, error) {
	if err := d.refuseTakenPrefix(ctx, extra.set); err != nil {
		return nil, err
	}
	return extra.provider.Up(ctx)
}

func resultsBefore(results []*goose.MigrationResult, err error) []*goose.MigrationResult {
	var partial *goose.PartialError
	if errors.As(err, &partial) {
		return partial.Applied
	}
	return results
}

func appliedOf(set string, results []*goose.MigrationResult) []AppliedMigration {
	applied := make([]AppliedMigration, len(results))
	for i, result := range results {
		applied[i] = AppliedMigration{Set: set, Version: result.Source.Version, Duration: result.Duration}
	}
	return applied
}

func FailedMigrationVersion(err error) (int64, bool) {
	var partial *goose.PartialError
	if errors.As(err, &partial) && partial.Failed != nil {
		return partial.Failed.Source.Version, true
	}
	return 0, false
}

func FailedMigrationSet(err error) (string, bool) {
	var failed *SetMigrationError
	if errors.As(err, &failed) {
		return failed.Prefix, true
	}
	return "", false
}

func (d *DB) Ping(ctx context.Context) error {
	return d.pool.Ping(ctx)
}

func (d *DB) CheckMigrations(ctx context.Context) error {
	if d.migrationsApplied.Load() {
		return nil
	}
	if err := d.refusePrivateDatabase(ctx); err != nil {
		return err
	}
	providers := []*goose.Provider{d.migrator}
	for _, extra := range d.extras {
		providers = append(providers, extra.provider)
	}
	for _, provider := range providers {
		pending, err := provider.HasPending(ctx)
		if err != nil {
			return fmt.Errorf("check migrations: %w", err)
		}
		if pending {
			return ErrMigrationsPending
		}
	}
	return nil
}

func (d *DB) Queries() *dbsqlc.Queries {
	return d.queries
}

func (d *DB) ExecOutsideTransaction(ctx context.Context, sql string) error {
	_, err := d.direct.Exec(ctx, sql)
	return err
}

func (d *DB) Stat() *pgxpool.Stat {
	return d.pool.Stat()
}

func (d *DB) Close() {
	if err := d.sqlDB.Close(); err != nil {
		d.logger.Warn("close database handle", logattrs.Failure("close_failed", err)...)
	}
	closePools(d.pool, d.direct)
}
