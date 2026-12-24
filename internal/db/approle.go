package db

import (
	"context"
	"crypto/md5" //nolint:gosec // names a role, protects nothing
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/logattrs"
)

const (
	appRolePrefix   = "observebase_app_"
	maxRoleNameSize = 63
)

var plainDatabaseName = regexp.MustCompile(`^[a-z0-9_]+$`)

func AppRole(database string) string {
	if plainDatabaseName.MatchString(database) && len(appRolePrefix)+len(database) <= maxRoleNameSize {
		return appRolePrefix + database
	}
	sum := md5.Sum([]byte(database)) //nolint:gosec // md5 so an admin can compute the name with a Postgres built-in
	return appRolePrefix + hex.EncodeToString(sum[:])[:16]
}

const enforcementProbeTable = "saved_prompts"

type scopeSQL struct {
	statement string
	read      string
}

var asLogin = scopeSQL{
	statement: "SELECT set_config('observebase.workspace_id', $1, true)",
	read:      "SELECT set_config('observebase.workspace_id', $1, true), set_config('statement_timeout', $2, true)",
}

func asApp(role string) scopeSQL {
	return scopeSQL{
		statement: "SELECT set_config('role', '" + role + "', true), set_config('observebase.workspace_id', $1, true)",
		read:      "SELECT set_config('role', '" + role + "', true), set_config('observebase.workspace_id', $1, true), set_config('statement_timeout', $2, true)",
	}
}

func (d *DB) scope() scopeSQL {
	if app := d.appScope.Load(); app != nil {
		return *app
	}
	return asLogin
}

type AppRoleError struct {
	Step string
	Err  error
}

func (e *AppRoleError) Error() string { return fmt.Sprintf("%s: %v", e.Step, e.Err) }

func (e *AppRoleError) Unwrap() error { return e.Err }

func step(name string, err error) error {
	if err == nil {
		return nil
	}
	return &AppRoleError{Step: name, Err: err}
}

func (d *DB) EnsureAppRole(ctx context.Context) error {
	return d.withMigrationLock(ctx, func() error {
		_, err := d.ensureAppRole(ctx)
		return err
	})
}

func (d *DB) ensureAppRoleOrWarn(ctx context.Context) {
	role, err := d.ensureAppRole(ctx)
	var failed *AppRoleError
	if errors.As(err, &failed) {
		d.logger.WarnContext(ctx, "row security is not enforced: the app role is unavailable",
			logattrs.Failure("app_role_unavailable", err, slog.String("role", role), slog.String("step", failed.Step))...)
	}
}

func (d *DB) ensureAppRole(ctx context.Context) (string, error) {
	d.appScope.Store(nil)
	var database string
	if err := d.direct.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil {
		return "", step("name_database", err)
	}
	role := AppRole(database)
	if err := d.grantAppRole(ctx, role); err != nil {
		return role, err
	}
	app := asApp(role)
	d.appScope.Store(&app)
	return role, nil
}

func (d *DB) grantAppRole(ctx context.Context, role string) error {
	var exists bool
	if err := d.direct.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)", role).Scan(&exists); err != nil {
		return step("look_up", err)
	}
	if !exists {
		if _, err := d.direct.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN"); err != nil {
			return step("create", err)
		}
	}
	if err := d.letPoolAssume(ctx, role); err != nil {
		return err
	}
	return d.grantAppPrivileges(ctx, role)
}

func (d *DB) letPoolAssume(ctx context.Context, role string) error {
	if d.poolAssumes(ctx, role) == nil {
		return nil
	}
	var login string
	if err := d.pool.QueryRow(ctx, "SELECT current_user").Scan(&login); err != nil {
		return step("name_login", err)
	}
	if _, err := d.direct.Exec(ctx, "GRANT "+role+" TO "+pgx.Identifier{login}.Sanitize()); err != nil {
		return step("grant_membership", err)
	}
	return step("assume", d.poolAssumes(ctx, role))
}

func (d *DB) poolAssumes(ctx context.Context, role string) error {
	_, err := d.pool.Exec(ctx, "SELECT set_config('role', $1, true)", role)
	return err
}

const ungrantedRelations = `
SELECT c.oid::regclass::text, c.relkind = 'S',
       pg_has_role(c.relowner, 'USAGE')
       OR CASE WHEN c.relkind = 'S'
            THEN has_sequence_privilege(c.oid, 'USAGE WITH GRANT OPTION') AND has_sequence_privilege(c.oid, 'SELECT WITH GRANT OPTION')
                 AND has_sequence_privilege(c.oid, 'UPDATE WITH GRANT OPTION')
            ELSE has_table_privilege(c.oid, 'SELECT WITH GRANT OPTION') AND has_table_privilege(c.oid, 'INSERT WITH GRANT OPTION')
                 AND has_table_privilege(c.oid, 'UPDATE WITH GRANT OPTION') AND has_table_privilege(c.oid, 'DELETE WITH GRANT OPTION')
          END
FROM pg_class c
WHERE c.relnamespace = current_schema()::regnamespace
  AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
  AND NOT c.relispartition
  AND CASE WHEN c.relkind = 'S'
        THEN NOT (has_sequence_privilege($1::name, c.oid, 'USAGE') AND has_sequence_privilege($1::name, c.oid, 'SELECT') AND has_sequence_privilege($1::name, c.oid, 'UPDATE'))
        ELSE NOT (has_table_privilege($1::name, c.oid, 'SELECT') AND has_table_privilege($1::name, c.oid, 'INSERT')
                  AND has_table_privilege($1::name, c.oid, 'UPDATE') AND has_table_privilege($1::name, c.oid, 'DELETE'))
      END
ORDER BY 1`

type relation struct {
	name      string
	sequence  bool
	grantable bool
}

func (d *DB) grantAppPrivileges(ctx context.Context, role string) error {
	var schema string
	var usable bool
	if err := d.direct.QueryRow(ctx, "SELECT current_schema(), has_schema_privilege($1::name, current_schema(), 'USAGE')", role).Scan(&schema, &usable); err != nil {
		return step("check_schema", err)
	}
	if !usable {
		if _, err := d.direct.Exec(ctx, "GRANT USAGE ON SCHEMA "+pgx.Identifier{schema}.Sanitize()+" TO "+role); err != nil {
			return step("grant_schema", err)
		}
	}
	missing, err := d.ungranted(ctx, role)
	if err != nil {
		return step("list_relations", err)
	}
	for _, r := range missing {
		if !r.grantable {
			continue
		}
		grant := "GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE " + r.name + " TO " + role
		if r.sequence {
			grant = "GRANT USAGE, SELECT, UPDATE ON SEQUENCE " + r.name + " TO " + role
		}
		if _, err := d.direct.Exec(ctx, grant); err != nil {
			return step("grant_privileges", err)
		}
	}
	return nil
}

func (d *DB) ungranted(ctx context.Context, role string) ([]relation, error) {
	rows, err := d.direct.Query(ctx, ungrantedRelations, role)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (relation, error) {
		var r relation
		return r, row.Scan(&r.name, &r.sequence, &r.grantable)
	})
}

func (d *DB) UngrantedRelations(ctx context.Context, role string) ([]string, error) {
	missing, err := d.ungranted(ctx, role)
	names := make([]string, len(missing))
	for i, r := range missing {
		names[i] = r.name
	}
	return names, err
}

func (d *DB) RowSecurityEnforced(ctx context.Context) (bool, error) {
	var active bool
	err := scopedPool{d: d}.QueryRow(ctx, "SELECT row_security_active($1::text)", enforcementProbeTable).Scan(&active)
	return active, err
}
