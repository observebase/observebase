package dbtest

import (
	"database/sql"
	"errors"
	"maps"
	"slices"
	"testing"
)

type Tables struct {
	Shared         map[string]string
	NoWorkspaceKey map[string]string
	Seeds          []Seed
}

var coreNoWorkspaceKey = map[string]string{
	"audit_events": "The trail outlives the workspace it records, and a foreign key would scan the partitions when a workspace is removed; an install row has no workspace at all.",
}

var coreShared = map[string]string{
	"login_states":  "A sign-in handshake (OIDC, MCP OAuth, CLI, one-time link) starts before a workspace is chosen, and the callback finds it by a hash alone.",
	"presence":      "A heartbeat per server process and agent worker, which serve every workspace; the scheduler's leases and a claim depend on it being install-level.",
	"instance":      "The install's singleton: its id and creation time.",
	"jobs":          "Leases of process jobs; one job runs every workspace inside one lease, so per-workspace rows would split the leases.",
	"oauth_clients": "Dynamic client registration is per install; a grant, not a client, carries the workspace.",
	"sessions":      "A session is a signed-in user, before any workspace is chosen.",
	"users":         "A user signs in once per install and may belong to several workspaces.",
	"workspaces":    "The list of workspaces itself.",
}

const ListedButMissing = " is listed but no such table exists"

const (
	notConverted    = " needs a workspace_id uuid NOT NULL column with a foreign key to workspaces, row-level security and only policies comparing workspace_id with current_setting('observebase.workspace_id'), or a place on the Shared list with a reason"
	sharedButIn     = " is on the Shared list but has a workspace_id column or a policy; take it off the list or drop them"
	noKeyStale      = " is listed as having no foreign key to workspaces, but has one or no reason is given; take it off the list or give the reason"
	onBothLists     = " is on both the Shared list and the NoWorkspaceKey list; it cannot be both"
	sharedNoReason  = " is on the Shared list without a reason"
	appRoleBroad    = " is the app role and must not be a superuser, bypass row-level security or own a table"
	viewNotIsolated = " reads a table in a workspace, so it needs security_invoker or a workspace_id filter on every such table it reads"
	ownerRights     = " is SECURITY DEFINER, so it runs with its owner's rights and bypasses row-level security wherever it is called"
)

func IsolationProblems(t testing.TB, d *Database, extra ...Tables) []string {
	t.Helper()
	shared, noKey := maps.Clone(coreShared), maps.Clone(coreNoWorkspaceKey)
	for _, tables := range extra {
		maps.Copy(shared, tables.Shared)
		maps.Copy(noKey, tables.NoWorkspaceKey)
	}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(noKey)) {
		if _, both := shared[name]; both {
			problems = append(problems, name+onBothLists)
		}
	}
	found := map[string]bool{}
	converted := map[string]bool{}
	for _, table := range publicTables(t, d) {
		found[table.name] = true
		_, keyOptional := noKey[table.name]
		converted[table.name] = table.isolated(keyOptional)
		reason, isShared := shared[table.name]
		if problem := table.problem(isShared, reason, keyOptional); problem != "" {
			problems = append(problems, problem)
		}
		if keyOptional && (table.keyed || noKey[table.name] == "") {
			problems = append(problems, table.name+noKeyStale)
		}
	}
	for _, view := range publicViews(t, d) {
		if !view.isolated(converted) {
			problems = append(problems, view.name+viewNotIsolated)
		}
	}
	for _, function := range ownerRightsFunctions(t, d) {
		problems = append(problems, function+ownerRights)
	}
	var missing []string
	for _, name := range slices.Sorted(maps.Keys(maps.Collect(joined(shared, noKey)))) {
		if !found[name] {
			missing = append(missing, name+ListedButMissing)
		}
	}
	return slices.Concat(missing, problems, appRoleProblems(t, d))
}

type tableFacts struct {
	name         string
	versionTable bool
	hasColumn    bool
	hasPolicy    bool
	typed        bool
	notNull      bool
	keyed        bool
	policed      bool
	installRows  bool
}

func (f tableFacts) isolated(keyOptional bool) bool {
	return f.typed && (f.notNull || keyOptional) && f.policed && (f.keyed || keyOptional) && (!f.installRows || keyOptional)
}

func (f tableFacts) problem(shared bool, reason string, keyOptional bool) string {
	switch {
	case shared && reason == "":
		return f.name + sharedNoReason
	case shared && (f.hasColumn || f.hasPolicy):
		return f.name + sharedButIn
	case !shared && !f.isolated(keyOptional) && !f.versionTable:
		return f.name + notConverted
	}
	return ""
}

func appRoleProblems(t testing.TB, d *Database) []string {
	t.Helper()
	var broad bool
	err := d.SQLDB(t).QueryRowContext(t.Context(), `
		SELECT r.rolsuper OR r.rolbypassrls OR EXISTS (SELECT 1 FROM pg_class c WHERE c.relowner = r.oid)
		FROM pg_roles r WHERE r.rolname = $1`, d.AppRole()).Scan(&broad)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		t.Fatal(err)
	case broad:
		return []string{d.AppRole() + appRoleBroad}
	}
	return nil
}

func publicTables(t testing.TB, d *Database) []tableFacts {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT c.relname,
		       c.relname LIKE '%\_migrations'
		       AND (SELECT count(*) FROM pg_attribute a
		            WHERE a.attrelid = c.oid AND a.attname IN ('version_id', 'is_applied', 'tstamp') AND a.attnum > 0 AND NOT a.attisdropped) = 3,
		       EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped),
		       EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid),
		       EXISTS (SELECT 1 FROM pg_attribute a
		               WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped
		                 AND a.atttypid = 'uuid'::regtype),
		       EXISTS (SELECT 1 FROM pg_attribute a
		               WHERE a.attrelid = c.oid AND a.attname = 'workspace_id' AND a.attnum > 0 AND NOT a.attisdropped AND a.attnotnull),
		       EXISTS (SELECT 1 FROM pg_constraint k JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attname = 'workspace_id'
		               WHERE k.conrelid = c.oid AND k.contype = 'f' AND k.confrelid = 'public.workspaces'::regclass
		                 AND k.conkey = ARRAY[a.attnum]),
		       c.relrowsecurity
		       AND EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid AND NOT (`+installInsert+`))
		       AND NOT EXISTS (
		           SELECT 1 FROM pg_policy p
		           WHERE p.polrelid = c.oid AND NOT (`+installInsert+`)
		             AND (num_nulls(p.polqual, p.polwithcheck) = 2
		                  OR NOT coalesce(pg_get_expr(p.polqual, p.polrelid) ~ $1, true)
		                  OR NOT coalesce(pg_get_expr(p.polwithcheck, p.polrelid) ~ $1, true))),
		       EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid AND `+installInsert+`)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		ORDER BY c.relname`, workspacePolicy, installRowPolicy)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var tables []tableFacts
	for rows.Next() {
		var f tableFacts
		if err := rows.Scan(&f.name, &f.versionTable, &f.hasColumn, &f.hasPolicy, &f.typed, &f.notNull, &f.keyed, &f.policed, &f.installRows); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, f)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return tables
}

const workspacePolicy = `^\(workspace_id = \(current_setting\('observebase\.workspace_id'::text\)\)::uuid\)$`

const (
	installRowPolicy = `^\(\(scope = 'install'::text\) AND \(workspace_id IS NULL\)\)$`
	installInsert    = `p.polcmd = 'a' AND p.polpermissive AND p.polqual IS NULL AND coalesce(pg_get_expr(p.polwithcheck, p.polrelid) ~ $2, false)`
)

func joined(lists ...map[string]string) func(yield func(string, string) bool) {
	return func(yield func(string, string) bool) {
		for _, list := range lists {
			for name, reason := range list {
				if !yield(name, reason) {
					return
				}
			}
		}
	}
}
