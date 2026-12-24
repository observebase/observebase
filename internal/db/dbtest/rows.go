package dbtest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	insufficientPrivilege = "42501"
	addASeed              = "add a seed for %s"
	seedWithoutTable      = " has a seed but no such table exists; fix the Table of the seed"
)

func IsolationRowProblems(t testing.TB, d *Database, extra ...Tables) []string {
	t.Helper()
	ctx := t.Context()
	if err := d.EnsureAppRole(ctx); err != nil {
		t.Fatal(err)
	}
	shared := maps.Clone(coreShared)
	seeds := slices.Clone(coreSeeds)
	for _, tables := range extra {
		maps.Copy(shared, tables.Shared)
		seeds = append(seeds, tables.Seeds...)
	}
	tables := publicTables(t, d)
	exists := map[string]bool{}
	for _, table := range tables {
		exists[table.name] = true
	}
	var problems []string
	seeded := map[string]bool{}
	var runnable []Seed
	for _, seed := range seeds {
		if !exists[seed.Table] {
			problems = append(problems, seed.Table+seedWithoutTable)
			continue
		}
		seeded[seed.Table] = true
		runnable = append(runnable, seed)
	}
	own, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{own, other} {
		seedWorkspace(t, d, id, runnable)
	}
	db := d.SQLDB(t)
	for _, table := range tables {
		if _, isShared := shared[table.name]; isShared || table.versionTable || !table.hasColumn {
			continue
		}
		if !seeded[table.name] {
			problems = append(problems, table.name+": "+fmt.Sprintf(addASeed, table.name))
			continue
		}
		c := rowCheck{ctx: ctx, db: db, role: d.AppRole(), table: table.name, quote: pgx.Identifier{table.name}.Sanitize()}
		problems = append(problems, tableRowProblems(t, c, own, other)...)
	}
	return problems
}

func SeedWorkspace(t testing.TB, d *Database) uuid.UUID {
	t.Helper()
	id := uuid.New()
	seedWorkspace(t, d, id, seedsForTablesThatExist(t, d))
	return id
}

func AddWorkspace(t testing.TB, d *Database, slug string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $2)`, id, slug)
	d.Exec(t, `INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, id)
	d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, builtin, kind) VALUES ($1, 'Observer', 'user', 1, true, 'builtin')`, id)
	return id
}

func seedsForTablesThatExist(t testing.TB, d *Database) []Seed {
	t.Helper()
	exists := map[string]bool{}
	for _, table := range publicTables(t, d) {
		exists[table.name] = true
	}
	return slices.DeleteFunc(slices.Clone(coreSeeds), func(seed Seed) bool {
		return !exists[seed.Table]
	})
}

func seedWorkspace(t testing.TB, d *Database, id uuid.UUID, seeds []Seed) {
	t.Helper()
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, $2)`, id, "isolation-"+id.String())
	for _, seed := range seeds {
		d.Exec(t, seed.SQL, id)
	}
}

type rowCheck struct {
	ctx   context.Context
	db    *sql.DB
	role  string
	table string
	quote string
	owned map[uuid.UUID]int
}

func (c rowCheck) problem(format string, args ...any) string {
	return c.table + ": " + fmt.Sprintf(format, args...)
}

func tableRowProblems(t testing.TB, c rowCheck, own, other uuid.UUID) []string {
	t.Helper()
	c.owned = map[uuid.UUID]int{}
	for _, id := range []uuid.UUID{own, other} {
		n := new(int)
		if err := c.db.QueryRowContext(c.ctx, `SELECT count(*) FROM `+c.quote+` WHERE workspace_id = $1`, id).Scan(n); err != nil {
			t.Fatal(err)
		}
		if *n == 0 {
			return []string{c.problem(addASeed, c.table)}
		}
		c.owned[id] = *n
	}
	var problems []string
	for _, pair := range [][2]uuid.UUID{{own, other}, {other, own}} {
		problems = append(problems, c.readsAndWrites(t, pair[0], pair[1])...)
	}
	return append(problems, c.withoutAWorkspace()...)
}

func (c rowCheck) readsAndWrites(t testing.TB, mine, theirs uuid.UUID) []string {
	t.Helper()
	var problems []string
	var ownSeen, foreignSeen int
	err := inWorkspace(c.ctx, c.db, c.role, &mine, func(tx *sql.Tx) error {
		return tx.QueryRowContext(c.ctx, `SELECT count(*) FILTER (WHERE workspace_id = $1), count(*) FILTER (WHERE workspace_id <> $1) FROM `+c.quote, mine).Scan(&ownSeen, &foreignSeen)
	})
	switch {
	case err != nil:
		problems = append(problems, c.problem("a read as workspace %s failed: %v", mine, err))
	case foreignSeen != 0 || ownSeen != c.owned[mine]:
		problems = append(problems, c.problem("a read as workspace %s sees %d of its %d rows and %d rows of another workspace", mine, ownSeen, c.owned[mine], foreignSeen))
	}
	for verb, statement := range map[string]string{
		"an update": `UPDATE ` + c.quote + ` SET workspace_id = workspace_id WHERE workspace_id = $1`,
		"a delete":  `DELETE FROM ` + c.quote + ` WHERE workspace_id = $1`,
	} {
		var affected int64
		err := inWorkspace(c.ctx, c.db, c.role, &mine, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(c.ctx, statement, theirs)
			if err == nil {
				affected, err = result.RowsAffected()
			}
			return err
		})
		if err != nil || affected != 0 {
			problems = append(problems, c.problem("%s of another workspace's row as workspace %s affected %d rows, error %v, want none", verb, mine, affected, err))
		}
	}
	return append(problems, c.insertNamingAnother(t, mine, theirs)...)
}

func (c rowCheck) insertNamingAnother(t testing.TB, mine, theirs uuid.UUID) []string {
	t.Helper()
	var columns string
	if err := c.db.QueryRowContext(c.ctx, `
		SELECT string_agg(quote_ident(attname), ', ' ORDER BY attnum) FROM pg_attribute
		WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped AND attgenerated = '' AND attidentity = ''`, c.quote).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	copyOfOwnRow := "INSERT INTO " + c.quote + " (" + columns + ") SELECT " + columns + " FROM (" + //nolint:gosec // the table and column names come from the catalog and are quoted
		"SELECT (jsonb_populate_record(NULL::" + c.quote + ", to_jsonb(r) || jsonb_build_object('workspace_id', $2::uuid))).* " +
		"FROM " + c.quote + " r WHERE r.workspace_id = $1 LIMIT 1) src"
	err := inWorkspace(c.ctx, c.db, c.role, &mine, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(c.ctx, copyOfOwnRow, mine, theirs)
		return err
	})
	if sqlState(err) != insufficientPrivilege {
		return []string{c.problem("an insert naming workspace %s as workspace %s was not refused by the policy, error %v", theirs, mine, err)}
	}
	return nil
}

func (c rowCheck) withoutAWorkspace() []string {
	err := inWorkspace(c.ctx, c.db, c.role, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(c.ctx, `SELECT count(*) FROM `+c.quote) //nolint:gosec // the table name comes from the catalog and is quoted
		return err
	})
	if err == nil {
		return []string{c.problem("a read with no workspace set did not fail")}
	}
	return nil
}

func inWorkspace(ctx context.Context, db *sql.DB, role string, workspace *uuid.UUID, run func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('role', $1, true)`, role); err != nil {
		return err
	}
	if workspace != nil {
		if _, err := tx.ExecContext(ctx, `SELECT set_config('observebase.workspace_id', $1, true)`, workspace.String()); err != nil {
			return err
		}
	}
	return run(tx)
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
