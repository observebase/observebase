package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAStartStopsOnADatasourceSecretItsKindsPurposeCannotOpen(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, _ := logtest.New()
	install := sealed.Key("0123456789abcdef0123456789abcdef")
	ring := secretkeys.New(d.DB, install, logger)
	ctx := workspace.With(t.Context(), workspace.Default())
	if err := ring.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	insert := func(uid, kind, typ, purpose string) {
		id := uuid.New()
		sealedValue, err := ring.Seal(ctx, purpose, pgtype.UUID{Bytes: id, Valid: true}, []byte(`{"password":"p"}`))
		if err != nil {
			t.Fatal(err)
		}
		d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, type, name, config, secrets, secret_names, kind) VALUES ($1, $2, $3, $4, $3, '{}'::jsonb, $5, ARRAY['password'], $6)`, id, workspace.DefaultID, uid, typ, sealedValue, kind)
	}
	insert("query-ok", "query", "prometheus", sealed.PurposeDatasourceSecrets)
	insert("import-ok", "import", "grafana", sealed.PurposeGrafanaToken)
	insert("tools-ok", "tools", "mcp", sealed.PurposeMCPSourceSecret)
	served := workspace.NewServed(workspace.Default())
	if err := verifyDatasourceSecrets(t.Context(), ring, served); err != nil {
		t.Fatalf("every secret sealed under its kind's purpose: %v", err)
	}

	insert("import-wrong", "import", "grafana", sealed.PurposeDatasourceSecrets)
	err := verifyDatasourceSecrets(t.Context(), ring, served)
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != "sealed_secrets_unreadable" || !strings.Contains(exit.detail, "import-wrong (import)") || strings.Contains(exit.detail, "query-ok") {
		t.Fatalf("a secret sealed under the wrong purpose = %v, want sealed_secrets_unreadable naming only that datasource", err)
	}

	wrongKey := secretkeys.New(d.DB, sealed.Key("fedcba9876543210fedcba9876543210"), logger)
	err = verifyDatasourceSecrets(t.Context(), wrongKey, served)
	if !errors.As(err, &exit) || !strings.Contains(exit.detail, "4 datasource secrets") {
		t.Errorf("starting with another install key = %v, want all 4 reported", err)
	}
}

func TestTheFirstStartMakesASecretKeyForEveryServedWorkspaceAndLeavesAnUnreadableSecretAsItIs(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	install := sealed.Key("0123456789abcdef0123456789abcdef")
	other := workspace.Workspace{ID: uuid.New()}
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'second', 'Second')`, other.ID)
	stored := map[uuid.UUID]uuid.UUID{}
	for _, w := range []workspace.Workspace{workspace.Default(), other} {
		id := uuid.New()
		headerless, err := install.Seal(t.Context(), sealed.PurposeDatasourceSecrets, pgtype.UUID{Bytes: id, Valid: true}, []byte(`{"password":"p"}`))
		if err != nil {
			t.Fatal(err)
		}
		d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, type, name, config, secrets, secret_names) VALUES ($1, $2, 'ds', 'prometheus', 'ds', '{}'::jsonb, $3, ARRAY['password'])`, id, w.ID, headerless)
		stored[w.ID] = id
	}
	ring := secretkeys.New(d.DB, install, logger)
	if err := resealStoredSecrets(t.Context(), ring, workspace.NewServed(workspace.Default(), other), logger); err != nil {
		t.Fatal(err)
	}
	for workspaceID, id := range stored {
		var raw []byte
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT secrets FROM datasources WHERE id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if version, headed := sealed.VersionOf(raw); headed {
			t.Errorf("workspace %s: an unreadable secret was changed to version %d", workspaceID, version)
		}
		var keys int
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM workspace_secret_keys WHERE workspace_id = $1 AND state = 'active'`, workspaceID).Scan(&keys); err != nil || keys != 1 {
			t.Errorf("workspace %s has %d active keys, %v", workspaceID, keys, err)
		}
	}
	logs.AssertAbsent(t, "password")
}
