package secretkeys

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const installSecret = "0123456789abcdef0123456789abcdef"

var installKey = sealed.Key(installSecret)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func defaultCtx(t *testing.T) context.Context {
	t.Helper()
	return workspace.With(t.Context(), workspace.Default())
}

func otherCtx(t *testing.T, d *dbtest.Database) (context.Context, uuid.UUID) {
	t.Helper()
	w := workspace.Workspace{ID: uuid.New()}
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, w.ID, "b-"+w.ID.String()[:8])
	return workspace.With(t.Context(), w), w.ID
}

func uuidOf(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

type secret struct {
	table   string
	kind    string
	column  string
	purpose string
	id      uuid.UUID
	plain   string
}

func insertSecrets(t *testing.T, d *dbtest.Database, workspaceID uuid.UUID, tag string, seal func(purpose string, id uuid.UUID, plain string) []byte) []secret {
	t.Helper()
	all := []secret{
		{table: "datasources", kind: "query", column: "secrets", purpose: sealed.PurposeDatasourceSecrets, plain: `{"password":"` + tag + `-ds"}`},
		{table: "datasources", kind: "tools", column: "secrets", purpose: sealed.PurposeMCPSourceSecret, plain: tag + "-mcp"},
		{table: "datasources", kind: "import", column: "secrets", purpose: sealed.PurposeGrafanaToken, plain: tag + "-grafana"},
		{table: "webhooks", column: "secret_ciphertext", purpose: sealed.PurposeWebhookSecret, plain: "whsec_" + tag},
		{table: "model_providers", column: "key_ciphertext", purpose: sealed.PurposeModelProviderKey, plain: "sk-" + tag},
		{table: "mail_servers", column: "password_ciphertext", purpose: sealed.PurposeMailPassword, plain: tag + "-mail"},
		{table: "agents", column: "secret", purpose: sealed.PurposeA2AAgentSecret, plain: `{"secret":"` + tag + `-a2a"}`},
		{table: "runs", column: "push_config", purpose: sealed.PurposeA2APushConfig, plain: `{"url":"https://hooks.example.com/` + tag + `"}`},
	}
	for i := range all {
		s := &all[i]
		s.id = uuid.New()
		sealedValue := seal(s.purpose, s.id, s.plain)
		switch s.table {
		case "datasources":
			d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, kind, type, name, config, secrets, secret_names) VALUES ($1, $2, $3, $4, $5, 'ds', '{}'::jsonb, $6, ARRAY['password'])`, s.id, workspaceID, s.kind+"-"+tag, s.kind, map[string]string{"query": "prometheus", "tools": "mcp", "import": "grafana"}[s.kind], sealedValue)
		case "model_providers":
			d.Exec(t, `INSERT INTO model_providers (id, workspace_id, uid, kind, label, models, key_ciphertext) VALUES ($1, $2, $3, 'openai', $4, ARRAY['gpt-5'], $5)`, s.id, workspaceID, "prov-"+strings.ToLower(base32.StdEncoding.EncodeToString(s.id[:5])), "p-"+tag, sealedValue)
		case "agents":
			d.Exec(t, `INSERT INTO agents (id, workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, secret, kind) VALUES ($1, $2, $3, 'user', gen_random_uuid(), 1, 'a2a', 'https://agent.example.com', 'https://agent.example.com/a2a', $4, 'a2a')`, s.id, workspaceID, "a2a-"+tag, sealedValue)
		case "runs":
			d.Exec(t, `INSERT INTO runs (id, workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, push_config) VALUES ($1, $2, 'ask', 'ask', '{}'::jsonb, 'service_account', gen_random_uuid(), 'bot', 'a2a', $3)`, s.id, workspaceID, sealedValue)
		case "mail_servers":
			d.Exec(t, `INSERT INTO mail_servers (id, workspace_id, host, port, security, username, password_ciphertext, from_address, updated_by_name) VALUES ($1, $2, 'mail.example.com', 587, 'starttls', 'ops', $3, 'ops@example.com', 'Ada')`, s.id, workspaceID, sealedValue)
		case "webhooks":
			d.Exec(t, `INSERT INTO webhooks (id, workspace_id, name, url, secret_ciphertext, event_types, owner_kind, owner_id, cursor_xid, cursor_seq) VALUES ($1, $2, $3, 'https://hooks.example.com/x', $4, ARRAY['run.failed'], 'user', gen_random_uuid(), '0'::xid8, 0)`, s.id, workspaceID, "w-"+tag, sealedValue)
		}
	}
	return all
}

func ringSeal(ctx context.Context, t *testing.T, k *Keyring) func(string, uuid.UUID, string) []byte {
	return func(purpose string, id uuid.UUID, plain string) []byte {
		out, err := k.Seal(ctx, purpose, uuidOf(id), []byte(plain))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
}

func readStored(t *testing.T, d *dbtest.Database, s secret) []byte {
	t.Helper()
	var raw []byte
	if err := d.SQLDB(t).QueryRowContext(t.Context(), fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1`, s.column, s.table), s.id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func versionsOf(t *testing.T, d *dbtest.Database, all []secret) []uint32 {
	t.Helper()
	out := make([]uint32, len(all))
	for i, s := range all {
		out[i], _ = sealed.VersionOf(readStored(t, d, s))
	}
	return out
}

func assertOpens(ctx context.Context, t *testing.T, k *Keyring, d *dbtest.Database, all []secret) {
	t.Helper()
	for _, s := range all {
		plain, err := k.Open(ctx, s.purpose, uuidOf(s.id), readStored(t, d, s))
		if err != nil || string(plain) != s.plain {
			t.Errorf("%s: Open = %q, %v; want %q", s.table, plain, err, s.plain)
		}
	}
}

func keyRows(t *testing.T, d *dbtest.Database, workspaceID uuid.UUID) (active, retired int) {
	t.Helper()
	err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE state = 'active'), count(*) FILTER (WHERE state = 'retired') FROM workspace_secret_keys WHERE workspace_id = $1`, workspaceID).Scan(&active, &retired)
	if err != nil {
		t.Fatal(err)
	}
	return active, retired
}

func TestASecretSealedInOneWorkspaceCannotBeOpenedInAnother(t *testing.T) {
	d := dbtest.New(t)
	k := newRing(d.DB, installKey)
	other, otherID := otherCtx(t, d)
	ensured(t, k, defaultCtx(t), other)
	id := uuidOf(uuid.New())
	sealedInDefault, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("whsec_a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Seal(other, sealed.PurposeWebhookSecret, id, []byte("whsec_b")); err != nil {
		t.Fatal(err)
	}
	if plain, err := k.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, sealedInDefault); err != nil || string(plain) != "whsec_a" {
		t.Fatalf("Open in its own workspace = %q, %v", plain, err)
	}
	if _, err := k.Open(other, sealed.PurposeWebhookSecret, id, sealedInDefault); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("Open in another workspace: err = %v, want ErrUnreadable", err)
	}
	fresh := newRing(d.DB, installKey)
	if _, err := fresh.Open(other, sealed.PurposeWebhookSecret, id, sealedInDefault); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("Open in another workspace on a server with a cold cache: err = %v, want ErrUnreadable", err)
	}
	a := wrappedKey(t, d, uuid.MustParse(workspace.DefaultID), 1)
	b := wrappedKey(t, d, otherID, 1)
	if len(a) == 0 || bytes.Equal(a, b) {
		t.Errorf("the two workspaces share a sealed data key")
	}
}

func TestASecretSealedForOneRowDoesNotOpenForAnother(t *testing.T) {
	d := dbtest.New(t)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	one, two := uuidOf(uuid.New()), uuidOf(uuid.New())
	sealedValue, err := k.Seal(defaultCtx(t), sealed.PurposeDatasourceSecrets, one, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(defaultCtx(t), sealed.PurposeDatasourceSecrets, two, sealedValue); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("another row: err = %v", err)
	}
	if _, err := k.Open(defaultCtx(t), sealed.PurposeWebhookSecret, one, sealedValue); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("another purpose: err = %v", err)
	}
}

func TestMergedDatasourcesAreResealedUnderTheirKindsPurpose(t *testing.T) {
	d := dbtest.New(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	seal := ringSeal(defaultCtx(t), t, k)
	all := insertSecrets(t, d, wsID, "kinds", seal)
	for _, c := range []struct{ kind, typ, purpose string }{
		{"import", "grafana", sealed.PurposeGrafanaToken},
		{"tools", "mcp", sealed.PurposeMCPSourceSecret},
	} {
		s := secret{table: "datasources", kind: c.kind, column: "secrets", purpose: c.purpose, id: uuid.New(), plain: "merged-" + c.kind}
		d.Exec(t, `INSERT INTO datasources (id, workspace_id, uid, kind, type, name, config, secrets, secret_names) VALUES ($1, $2, $3, $4, $5, 'merged', '{}'::jsonb, $6, ARRAY['token'])`,
			s.id, wsID, "merged-"+c.kind, c.kind, c.typ, seal(c.purpose, s.id, s.plain))
		all = append(all, s)
	}

	rotation, err := k.Rotate(defaultCtx(t))
	if err != nil || rotation.Resealed != (Resealed{Datasources: 1, MCPSources: 2, GrafanaConnections: 2, Webhooks: 1, ModelProviders: 1, A2AAgents: 1, A2APushConfigs: 1, MailServers: 1}) {
		t.Fatalf("rotation = %+v, %v; want every merged row counted and none unreadable", rotation, err)
	}
	for i, v := range versionsOf(t, d, all) {
		if v != 2 {
			t.Errorf("%s %s has version %d after the rotation", all[i].table, all[i].plain, v)
		}
	}
	assertOpens(defaultCtx(t), t, newRing(d.DB, installKey), d, all)
}

func TestRotatingOneWorkspaceLeavesAnotherWorkspaceAlone(t *testing.T) {
	d := dbtest.New(t)
	other, otherID := otherCtx(t, d)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t), other)
	theirs := insertSecrets(t, d, otherID, "theirs", ringSeal(other, t, k))
	if _, err := k.Rotate(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	for i, v := range versionsOf(t, d, theirs) {
		if v != 1 {
			t.Errorf("%s of another workspace has version %d after this workspace rotated", theirs[i].table, v)
		}
	}
	if active, retired := keyRows(t, d, otherID); active != 1 || retired != 0 {
		t.Errorf("the other workspace's keys = %d active, %d retired", active, retired)
	}
}

func TestRotatingWithAnUnreadableValueLeavesItAndSealsTheRest(t *testing.T) {
	d := dbtest.New(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	all := insertSecrets(t, d, wsID, "mixed", ringSeal(defaultCtx(t), t, k))
	d.Exec(t, `UPDATE webhooks SET secret_ciphertext = '\x0102030405060708090a0b0c0d0e0f1011121314'::bytea WHERE id = $1`, all[3].id)
	rotation, err := k.Rotate(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if done := rotation.Resealed; done.Unreadable != 1 || done.Datasources != 1 || done.Webhooks != 0 {
		t.Errorf("resealed = %+v", done)
	}
	if v, _ := sealed.VersionOf(readStored(t, d, all[3])); v != 0 {
		t.Errorf("the unreadable value was changed")
	}
}

func TestAServerThatStillHoldsTheRetiredKeyNeverSealsValuesBackUnderIt(t *testing.T) {
	d := dbtest.New(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	starting := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	all := insertSecrets(t, d, wsID, "stale", ringSeal(defaultCtx(t), t, starting))
	if _, err := newRing(d.DB, installKey).Rotate(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := newRing(d.DB, installKey).Rotate(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	done, err := starting.Reseal(defaultCtx(t))
	if err != nil || done != (Resealed{}) {
		t.Errorf("a start after two rotations resealed %+v, %v", done, err)
	}
	for i, v := range versionsOf(t, d, all) {
		if v != 3 {
			t.Errorf("%s was left at version %d, not the active 3", all[i].table, v)
		}
	}
	assertOpens(defaultCtx(t), t, starting, d, all)
}

func TestKeysMadeByServersStartingTogetherAreOne(t *testing.T) {
	d := dbtest.New(t)
	rings := []*Keyring{newRing(d.DB, installKey), newRing(d.DB, installKey), newRing(d.DB, installKey)}
	var wg sync.WaitGroup
	errs := make([]error, len(rings))
	for i, ring := range rings {
		wg.Go(func() { errs[i] = ring.Ensure(defaultCtx(t)) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if active, retired := keyRows(t, d, uuid.MustParse(workspace.DefaultID)); active != 1 || retired != 0 {
		t.Errorf("keys = %d active, %d retired", active, retired)
	}
	id := uuidOf(uuid.New())
	sealedValue, err := rings[0].Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := rings[2].Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, sealedValue); err != nil || string(plain) != "x" {
		t.Errorf("another server opened it as %q, %v", plain, err)
	}
}

func TestARotationSealsEverythingWithTheNewKeyAndKeepsTheOldOnesOpenable(t *testing.T) {
	d := dbtest.New(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	all := insertSecrets(t, d, wsID, "rot", ringSeal(defaultCtx(t), t, k))
	beforeRotation := make([][]byte, len(all))
	for i, s := range all {
		beforeRotation[i] = readStored(t, d, s)
	}

	rotation, err := k.Rotate(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if rotation.Version != 2 || rotation.Resealed != (Resealed{Datasources: 1, MCPSources: 1, GrafanaConnections: 1, Webhooks: 1, ModelProviders: 1, A2AAgents: 1, A2APushConfigs: 1, MailServers: 1}) {
		t.Errorf("rotation = %+v", rotation)
	}
	for i, v := range versionsOf(t, d, all) {
		if v != 2 {
			t.Errorf("%s has version %d after the rotation", all[i].table, v)
		}
	}
	if active, retired := keyRows(t, d, wsID); active != 1 || retired != 1 {
		t.Errorf("keys = %d active, %d retired", active, retired)
	}
	assertOpens(defaultCtx(t), t, newRing(d.DB, installKey), d, all)
	for i, s := range all {
		if plain, err := newRing(d.DB, installKey).Open(defaultCtx(t), s.purpose, uuidOf(s.id), beforeRotation[i]); err != nil || string(plain) != s.plain {
			t.Errorf("%s sealed before the rotation: Open = %q, %v", s.table, plain, err)
		}
	}
}

func TestInTheMiddleOfARotationOldAndNewValuesBothOpen(t *testing.T) {
	d := dbtest.New(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	k := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	all := insertSecrets(t, d, wsID, "mid", ringSeal(defaultCtx(t), t, k))
	key, err := k.switchActive(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if key.Version() != 2 {
		t.Fatalf("new version = %d", key.Version())
	}
	id := uuidOf(uuid.New())
	fresh, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("whsec_new"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := sealed.VersionOf(fresh); v != 2 {
		t.Errorf("a value sealed mid-rotation has version %d", v)
	}
	for _, ring := range []*Keyring{k, newRing(d.DB, installKey)} {
		assertOpens(defaultCtx(t), t, ring, d, all)
		if plain, err := ring.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, fresh); err != nil || string(plain) != "whsec_new" {
			t.Errorf("new value: Open = %q, %v", plain, err)
		}
	}
	done, err := k.Reseal(defaultCtx(t))
	if err != nil || done.Datasources+done.MCPSources+done.GrafanaConnections+done.Webhooks != 4 {
		t.Fatalf("finishing the rotation = %+v, %v", done, err)
	}
	assertOpens(defaultCtx(t), t, newRing(d.DB, installKey), d, all)
}

func TestARotationNeedsAKeyAndTouchesNothingWithoutOne(t *testing.T) {
	d := dbtest.New(t)
	k := newRing(d.DB, sealed.Key(nil))
	all := insertSecrets(t, d, uuid.MustParse(workspace.DefaultID), "none", func(string, uuid.UUID, string) []byte { return []byte("opaque") })
	before := readStored(t, d, all[0])
	if k.Set() {
		t.Errorf("Set is true without a key")
	}
	if _, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, uuidOf(uuid.New()), []byte("x")); !errors.Is(err, sealed.ErrNoKey) {
		t.Errorf("Seal err = %v", err)
	}
	if _, err := k.Open(defaultCtx(t), sealed.PurposeWebhookSecret, uuidOf(all[3].id), readStored(t, d, all[3])); !errors.Is(err, sealed.ErrNoKey) {
		t.Errorf("Open err = %v", err)
	}
	if _, err := k.Rotate(defaultCtx(t)); !errors.Is(err, sealed.ErrNoKey) {
		t.Errorf("Rotate err = %v", err)
	}
	if done, err := k.Reseal(defaultCtx(t)); err != nil || done != (Resealed{}) {
		t.Errorf("Reseal = %+v, %v", done, err)
	}
	if !bytes.Equal(readStored(t, d, all[0]), before) {
		t.Errorf("a stored value changed without a key")
	}
	if active, retired := keyRows(t, d, uuid.MustParse(workspace.DefaultID)); active+retired != 0 {
		t.Errorf("a key was made without OBSERVEBASE_SECRET_KEY")
	}
}

func TestAChangedInstallKeyLeavesTheOldValuesUnreadableAndNewOnesSealable(t *testing.T) {
	d := dbtest.New(t)
	id := uuidOf(uuid.New())
	original := ensured(t, newRing(d.DB, installKey), defaultCtx(t))
	oldValue, err := original.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	wrong := newRing(d.DB, sealed.Key("another key entirely, long enough"))
	if _, err := wrong.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, oldValue); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("Open err = %v", err)
	}
	ensured(t, wrong, defaultCtx(t))
	if active, retired := keyRows(t, d, uuid.MustParse(workspace.DefaultID)); active != 1 || retired != 1 {
		t.Errorf("keys = %d active, %d retired; want 1 and 1", active, retired)
	}
	fresh, err := wrong.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("y"))
	if err != nil {
		t.Fatalf("a new value cannot be sealed after the install key changed: %v", err)
	}
	if plain, err := wrong.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, fresh); err != nil || string(plain) != "y" {
		t.Errorf("Open of a new value = %q, %v", plain, err)
	}
	if _, err := wrong.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, oldValue); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("an old value opened with the wrong key: %v", err)
	}
	done, err := wrong.Reseal(defaultCtx(t))
	if err != nil || done.Unreadable != 0 {
		t.Errorf("Reseal = %+v, %v", done, err)
	}
	if plain, err := newRing(d.DB, installKey).Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, oldValue); err != nil || string(plain) != "x" {
		t.Errorf("setting the install key back did not open the old value: %q, %v", plain, err)
	}
}

func TestDestroyingTheKeysMakesTheWorkspaceSecretsUnreadable(t *testing.T) {
	d := dbtest.New(t)
	k := newRing(d.DB, installKey)
	other, otherID := otherCtx(t, d)
	ensured(t, k, defaultCtx(t), other)
	id := uuidOf(uuid.New())
	inDefault, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	inOther, err := k.Seal(other, sealed.PurposeWebhookSecret, id, []byte("b"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Rotate(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	if err := k.Destroy(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	if active, retired := keyRows(t, d, uuid.MustParse(workspace.DefaultID)); active+retired != 0 {
		t.Errorf("keys left = %d", active+retired)
	}
	for _, ring := range []*Keyring{k, newRing(d.DB, installKey)} {
		if _, err := ring.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, inDefault); !errors.Is(err, sealed.ErrUnreadable) {
			t.Errorf("Open after destroy: err = %v", err)
		}
	}
	if plain, err := k.Open(other, sealed.PurposeWebhookSecret, id, inOther); err != nil || string(plain) != "b" {
		t.Errorf("another workspace after destroy: Open = %q, %v", plain, err)
	}
	if active, _ := keyRows(t, d, otherID); active != 1 {
		t.Errorf("destroying one workspace removed another's key")
	}
	if _, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("c")); !errors.Is(err, sealed.ErrKeyLookup) {
		t.Errorf("Seal after destroy made a key by itself: %v", err)
	}
	ensured(t, k, defaultCtx(t))
	again, err := k.Seal(defaultCtx(t), sealed.PurposeWebhookSecret, id, []byte("c"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, inDefault); !errors.Is(err, sealed.ErrUnreadable) {
		t.Errorf("a new key opened a value of the destroyed one: err = %v", err)
	}
	if plain, err := k.Open(defaultCtx(t), sealed.PurposeWebhookSecret, id, again); err != nil || string(plain) != "c" {
		t.Errorf("Open after a new key = %q, %v", plain, err)
	}
}

func dataKeyMaterial(t *testing.T, workspaceID uuid.UUID, version uint32, wrapped []byte) []byte {
	t.Helper()
	derived, err := hkdf.Key(sha256.New, installKey, nil, "observebase workspace data key v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	aad := binary.BigEndian.AppendUint32(append([]byte{}, workspaceID[:]...), version)
	material, err := aead.Open(nil, wrapped[:aead.NonceSize()], wrapped[aead.NonceSize():], aad)
	if err != nil {
		t.Fatal(err)
	}
	return material
}

func wrappedKey(t *testing.T, d *dbtest.Database, workspaceID uuid.UUID, version int) []byte {
	t.Helper()
	var wrapped []byte
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT sealed_key FROM workspace_secret_keys WHERE workspace_id = $1 AND version = $2`, workspaceID, version).Scan(&wrapped); err != nil {
		t.Fatal(err)
	}
	return wrapped
}

func TestKeyMaterialNeverReachesAResponseALogOrTheAuditTrail(t *testing.T) {
	e := newHTTPEnv(t)
	wsID := uuid.MustParse(workspace.DefaultID)
	ensured(t, e.ring, defaultCtx(t))
	all := insertSecrets(t, e.d, wsID, "leak", ringSeal(defaultCtx(t), t, e.ring))
	rotated := e.rotate()
	if rotated.Code != 200 {
		t.Fatalf("rotate = %d %s", rotated.Code, rotated.Body)
	}
	e.flushAudit()

	forbidden := [][]byte{[]byte(installSecret)}
	for version := 1; version <= 2; version++ {
		wrapped := wrappedKey(t, e.d, wsID, version)
		forbidden = append(forbidden, wrapped, dataKeyMaterial(t, wsID, uint32(version), wrapped))
	}
	haystacks := map[string]string{
		"response": rotated.Body.String(),
		"logs":     e.logs.String(),
		"audit":    e.text(`SELECT coalesce(string_agg(row_to_json(a)::text, ' '), '') FROM audit_events a`),
		"activity": e.text(`SELECT coalesce(string_agg(row_to_json(a)::text, ' '), '') FROM activity a`),
	}
	for where, text := range haystacks {
		for _, secret := range forbidden {
			for _, form := range [][]byte{secret, []byte(hex.EncodeToString(secret)), []byte(base64.StdEncoding.EncodeToString(secret)), []byte(base64.RawURLEncoding.EncodeToString(secret))} {
				if strings.Contains(text, string(form)) {
					t.Errorf("%s holds key material", where)
				}
			}
		}
		for _, s := range all {
			if strings.Contains(text, s.plain) {
				t.Errorf("%s holds a stored secret", where)
			}
		}
	}
	if events := e.d.AuditEvents(t, "workspace.secret_key_rotate"); len(events) != 1 || events[0].Outcome != "success" || events[0].TargetKind != "workspace" {
		t.Errorf("audit = %+v", events)
	}
	if fmt.Sprintf("%v %+v %#v %s", sealedKeyOf(t, e.ring), sealedKeyOf(t, e.ring), sealedKeyOf(t, e.ring), sealedKeyOf(t, e.ring)) != strings.Repeat("[data key] ", 3)+"[data key]" {
		t.Errorf("a data key prints more than its name")
	}
}

func sealedKeyOf(t *testing.T, k *Keyring) sealed.DataKey {
	t.Helper()
	ctx := defaultCtx(t)
	ensured(t, k, ctx)
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.active[workspaceOf(ctx)]
}

func newRing(database *db.DB, key sealed.Key) *Keyring {
	return New(database, key, slog.New(slog.DiscardHandler))
}

func ensured(t *testing.T, k *Keyring, ctxs ...context.Context) *Keyring {
	t.Helper()
	for _, ctx := range ctxs {
		if err := k.Ensure(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return k
}
