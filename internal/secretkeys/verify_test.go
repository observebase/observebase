package secretkeys

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func insertDatasource(t *testing.T, d *dbtest.Database, uid, kind string, sealedValue []byte, id uuid.UUID) {
	t.Helper()
	d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, kind, type, name, config, secrets, secret_names) VALUES ($1, $2, $3, $4, 'prometheus', $3, '{}'::jsonb, $5, ARRAY['password'])`, id, workspace.DefaultID, uid, kind, sealedValue)
}

func TestOnlyTheDatasourceSecretsTheKeyCannotOpenAreNamed(t *testing.T) {
	d := dbtest.New(t)
	ring := ensured(t, newRing(d.DB, installKey), defaultCtx(t))

	seal := func(purpose string, id uuid.UUID) []byte {
		sealedValue, err := ring.Seal(defaultCtx(t), purpose, uuidOf(id), []byte("{}"))
		if err != nil {
			t.Fatal(err)
		}
		return sealedValue
	}
	good, wrongPurpose, grafana := uuid.New(), uuid.New(), uuid.New()
	insertDatasource(t, d, "good", "query", seal(sealed.DatasourcePurpose("query"), good), good)
	insertDatasource(t, d, "wrong-purpose", "tools", seal(sealed.DatasourcePurpose("query"), wrongPurpose), wrongPurpose)
	insertDatasource(t, d, "grafana", "import", seal(sealed.DatasourcePurpose("import"), grafana), grafana)
	d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, kind, type, name, config) VALUES (gen_random_uuid(), $1, 'no-secret', 'query', 'prometheus', 'no-secret', '{}'::jsonb)`, workspace.DefaultID)

	got, err := ring.UnreadableDatasourceSecrets(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (Unreadable{UID: "wrong-purpose", Kind: "tools"}) || got[0].String() != "wrong-purpose (tools)" {
		t.Errorf("unreadable = %+v, want only the secret sealed under another purpose", got)
	}

	other := newRing(d.DB, sealed.Key("another key entirely, long enough"))
	if got, err := other.UnreadableDatasourceSecrets(defaultCtx(t)); err != nil || len(got) != 3 {
		t.Errorf("another install key reads %+v, %v, want all three named", got, err)
	}
}

func TestAKeyLookupFailureIsAnErrorAndNotAnUnreadableSecret(t *testing.T) {
	d := dbtest.New(t)
	ring := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	id := uuid.New()
	sealedValue, err := ring.Seal(defaultCtx(t), sealed.DatasourcePurpose("query"), uuidOf(id), []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	insertDatasource(t, d, "lookup", "query", sealedValue, id)
	d.Exec(t, `DROP TABLE workspace_secret_keys CASCADE`)

	if got, err := newRing(d.DB, installKey).UnreadableDatasourceSecrets(defaultCtx(t)); !errors.Is(err, sealed.ErrKeyLookup) || got != nil {
		t.Errorf("a key table that cannot be read gives %+v, %v, want ErrKeyLookup", got, err)
	}
}

func TestAFailedListOfDatasourceSecretsIsAnError(t *testing.T) {
	d := dbtest.New(t)
	ctx, cancel := context.WithCancel(defaultCtx(t))
	cancel()
	if _, err := newRing(d.DB, installKey).UnreadableDatasourceSecrets(ctx); err == nil {
		t.Error("a cancelled context lists the secrets")
	}
}
