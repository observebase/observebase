package licensing_test

import (
	"crypto/mldsa"
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
)

func TestTheShippedKeysAndRefusalsCanBeRead(t *testing.T) {
	t.Parallel()
	if _, err := licensing.Shipped(); err != nil {
		t.Error(err)
	}
}

func TestAMalformedKeyOrRefusalListIsRefused(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	entry := func(id string, public []byte) string {
		return fmt.Sprintf(`{"id":%q,"public_key":%q}`, id, base64.StdEncoding.EncodeToString(public))
	}
	public := issuer.Key.PublicKey().Bytes()
	good := entry("2027-a", public)
	keys, err := licensing.ParseKeys([]byte(`{"keys":[` + good + `]}`))
	if err != nil || len(keys) != 1 || !keys["2027-a"].Public.Equal(issuer.Key.PublicKey()) {
		t.Fatalf("read %v, %v", keys, err)
	}
	weaker, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string]string{
		"not JSON":         "keys",
		"an unknown field": `{"keys":[],"alg":"x"}`,
		"a repeated ID":    `{"keys":[` + good + "," + good + `]}`,
		"a malformed ID":   `{"keys":[` + entry("A B", public) + `]}`,
		"a missing key":    `{"keys":[{"id":"a"}]}`,
		"a short key":      `{"keys":[` + entry("a", public[1:]) + `]}`,
		"an ML-DSA-65 key": `{"keys":[` + entry("a", weaker.PublicKey().Bytes()) + `]}`,
	} {
		if _, err := licensing.ParseKeys([]byte(list)); err == nil {
			t.Errorf("%s was accepted as a key list", name)
		}
	}
	const id = "0a1b2c3d-0000-4000-8000-0000000000a1"
	if refused, err := licensing.ParseRefusals([]byte(`{"license_ids":["` + id + `"]}`)); err != nil || !refused[id] {
		t.Errorf("read %v, %v", refused, err)
	}
	for _, list := range []string{`[]`, `{"license_ids":["0A1B2C3D-0000-4000-8000-0000000000A1"]}`, `{"license_ids":["x"]}`} {
		if _, err := licensing.ParseRefusals([]byte(list)); err == nil {
			t.Errorf("%s was accepted as a refusal list", list)
		}
	}
}
