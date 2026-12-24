package sealed

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

func id(b byte) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{b}, Valid: true}
}

func TestASealedValueOpensOnlyWithTheSameKeyPurposeAndRow(t *testing.T) {
	t.Parallel()
	key := Key("0123456789abcdef0123456789abcdef")
	sealed, err := key.Seal(t.Context(), "datasource", id(1), []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2")) {
		t.Fatalf("sealed value holds the plaintext")
	}
	plain, err := key.Open(t.Context(), "datasource", id(1), sealed)
	if err != nil || string(plain) != "hunter2" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	again, err := key.Seal(t.Context(), "datasource", id(1), []byte("hunter2"))
	if err != nil || bytes.Equal(again, sealed) {
		t.Fatalf("two seals are equal: %v", err)
	}
	cases := []struct {
		name    string
		key     Key
		purpose string
		row     pgtype.UUID
		sealed  []byte
	}{
		{"another key", Key("another key entirely"), "datasource", id(1), sealed},
		{"another purpose", key, "webhook", id(1), sealed},
		{"another row", key, "datasource", id(2), sealed},
		{"tampered", key, "datasource", id(1), append(bytes.Clone(sealed[:len(sealed)-1]), sealed[len(sealed)-1]^1)},
		{"shorter than a nonce", key, "datasource", id(1), sealed[:4]},
	}
	for _, c := range cases {
		if _, err := c.key.Open(t.Context(), c.purpose, c.row, c.sealed); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err = %v, want ErrUnreadable", c.name, err)
		}
	}
}

func TestAnUnsetKeyNeitherSealsNorOpens(t *testing.T) {
	t.Parallel()
	var key Key
	if key.Set() || !Key("k").Set() {
		t.Fatalf("Set is wrong")
	}
	if _, err := key.Seal(t.Context(), "p", id(1), []byte("x")); !errors.Is(err, ErrNoKey) {
		t.Errorf("Seal err = %v", err)
	}
	if _, err := key.Open(t.Context(), "p", id(1), []byte("x")); !errors.Is(err, ErrNoKey) {
		t.Errorf("Open err = %v", err)
	}
}

func TestADataKeyOpensOnlyWhatItSealedForTheSameRowAndPurpose(t *testing.T) {
	t.Parallel()
	dk, err := NewDataKey(3)
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewDataKey(3)
	if err != nil {
		t.Fatal(err)
	}
	value, err := dk.Seal("datasource", id(1), []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	if version, ok := VersionOf(value); !ok || version != 3 {
		t.Fatalf("VersionOf = %d, %v", version, ok)
	}
	if bytes.Contains(value, []byte("hunter2")) {
		t.Fatalf("sealed value holds the plaintext")
	}
	if plain, err := dk.Open("datasource", id(1), value); err != nil || string(plain) != "hunter2" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	for name, open := range map[string]func() ([]byte, error){
		"another key":     func() ([]byte, error) { return other.Open("datasource", id(1), value) },
		"another purpose": func() ([]byte, error) { return dk.Open("webhook", id(1), value) },
		"another row":     func() ([]byte, error) { return dk.Open("datasource", id(2), value) },
		"no header":       func() ([]byte, error) { return dk.Open("datasource", id(1), value[headerLen:]) },
		"tampered": func() ([]byte, error) {
			return dk.Open("datasource", id(1), append(bytes.Clone(value[:len(value)-1]), value[len(value)-1]^1))
		},
	} {
		if _, err := open(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err = %v, want ErrUnreadable", name, err)
		}
	}
}

func TestAHeaderNamesAVersionOnlyWhenItIsWellFormed(t *testing.T) {
	t.Parallel()
	good := append(append([]byte{}, headerMagic[:]...), 0, 0, 0, 7)
	for name, c := range map[string]struct {
		in      []byte
		version uint32
		ok      bool
	}{
		"well formed":     {good, 7, true},
		"too short":       {good[:headerLen-1], 0, false},
		"another magic":   {append([]byte{0}, good[1:]...), 0, false},
		"version zero":    {append(append([]byte{}, headerMagic[:]...), 0, 0, 0, 0), 0, false},
		"version too big": {append(append([]byte{}, headerMagic[:]...), 0x80, 0, 0, 0), 0, false},
		"empty":           {nil, 0, false},
	} {
		if version, ok := VersionOf(c.in); version != c.version || ok != c.ok {
			t.Errorf("%s: VersionOf = %d, %v; want %d, %v", name, version, ok, c.version, c.ok)
		}
	}
	for _, version := range []uint32{0, 1 << 31} {
		if _, err := NewDataKey(version); err == nil {
			t.Errorf("NewDataKey(%d) accepted a version out of range", version)
		}
	}
}

func TestADataKeyIsWrappedForOneWorkspaceAndVersion(t *testing.T) {
	t.Parallel()
	install := Key("0123456789abcdef0123456789abcdef")
	workspace := uuid.New()
	dk, err := NewDataKey(2)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := install.WrapDataKey(workspace, dk)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := install.UnwrapDataKey(workspace, 2, wrapped)
	if err != nil || opened.Version() != 2 {
		t.Fatalf("UnwrapDataKey = %d, %v", opened.Version(), err)
	}
	value, err := dk.Seal("p", id(1), []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := opened.Open("p", id(1), value); err != nil || string(plain) != "x" {
		t.Errorf("an unwrapped key does not open what the original sealed: %q, %v", plain, err)
	}
	for name, unwrap := range map[string]func() (DataKey, error){
		"another workspace": func() (DataKey, error) { return install.UnwrapDataKey(uuid.New(), 2, wrapped) },
		"another version":   func() (DataKey, error) { return install.UnwrapDataKey(workspace, 3, wrapped) },
		"another install":   func() (DataKey, error) { return Key("another key entirely").UnwrapDataKey(workspace, 2, wrapped) },
	} {
		if _, err := unwrap(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: err = %v, want ErrUnreadable", name, err)
		}
	}
	if _, err := Key(nil).WrapDataKey(workspace, dk); !errors.Is(err, ErrNoKey) {
		t.Errorf("WrapDataKey without a key: err = %v", err)
	}
}

func TestADataKeyPrintsOnlyItsName(t *testing.T) {
	t.Parallel()
	dk, err := NewDataKey(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%v|%+v|%#v|%s", dk, dk, dk, dk); got != "[data key]|[data key]|[data key]|[data key]" {
		t.Errorf("printed %q", got)
	}
}

func TestAMissingSealerIsAnUnsetKey(t *testing.T) {
	t.Parallel()
	if OrUnset(nil).Set() {
		t.Errorf("a missing sealer is set")
	}
	if !OrUnset(Key("k")).Set() {
		t.Errorf("a key was replaced")
	}
}

func TestADatasourceIsSealedUnderThePurposeOfItsKind(t *testing.T) {
	t.Parallel()
	for kind, want := range map[string]string{
		"query":   PurposeDatasourceSecrets,
		"import":  PurposeGrafanaToken,
		"tools":   PurposeMCPSourceSecret,
		"unknown": PurposeDatasourceSecrets,
		"":        PurposeDatasourceSecrets,
	} {
		if got := DatasourcePurpose(kind); got != want {
			t.Errorf("DatasourcePurpose(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestEveryStoredSecretKindHasItsOwnPurpose(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range []string{PurposeDatasourceSecrets, PurposeGrafanaToken, PurposeMCPSourceSecret, PurposeWebhookSecret, PurposeModelProviderKey, PurposeA2AAgentSecret, purposeWorkspaceDataKey} {
		if seen[p] {
			t.Errorf("purpose %q is used by two kinds of secret", p)
		}
		seen[p] = true
	}
}

func TestThePurposeLabelsNeverChangeBecauseStoredSecretsAreSealedUnderThem(t *testing.T) {
	t.Parallel()
	for got, want := range map[string]string{
		PurposeDatasourceSecrets: "observebase datasource secrets v1",
		PurposeGrafanaToken:      "observebase grafana connection token v1",
		PurposeMCPSourceSecret:   "observebase context source secret v1",
		PurposeWebhookSecret:     "observebase webhook signing secret v1",
		PurposeModelProviderKey:  "observebase model provider key v1",
		PurposeA2AAgentSecret:    "observebase a2a agent secret v1",
		PurposeA2APushConfig:     "observebase a2a push config v1",
		purposeWorkspaceDataKey:  "observebase workspace data key v1",
	} {
		if got != want {
			t.Errorf("the label %q was %q: secrets sealed under the old one no longer open", got, want)
		}
	}
}
