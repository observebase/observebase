package licensetest

import (
	"context"
	"crypto"
	"crypto/mldsa"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/ee/licensing"
)

const KeyID = "test"

type Issuer struct {
	Trust licensing.Trust
	Key   *mldsa.PrivateKey
}

func NewIssuer(t testing.TB) Issuer {
	t.Helper()
	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]licensing.Key{KeyID: {Public: key.PublicKey()}}
	return Issuer{Trust: licensing.Trust{Keys: keys, Refused: map[string]bool{}}, Key: key}
}

func (i Issuer) Sign(_ context.Context, message []byte) ([]byte, error) {
	return i.Key.Sign(nil, message, crypto.Hash(0))
}

func (i Issuer) ForTrials() Issuer {
	key := i.Trust.Keys[KeyID]
	key.Trial = true
	i.Trust = licensing.Trust{Keys: map[string]licensing.Key{KeyID: key}, Refused: i.Trust.Refused}
	return i
}

func Terms(from time.Time, runs time.Duration) licensing.License {
	from = from.UTC().Truncate(time.Second)
	return licensing.License{
		Product: "observebase", ID: uuid.NewString(), Customer: "Acme", Edition: "enterprise",
		Features: []licensing.Feature{licensing.Workspaces, licensing.AuditRecord, licensing.SAML, licensing.DatasourceAccess, licensing.SCIM, licensing.ActionApprovals}, Accounts: 10,
		IssuedAt: from, StartsAt: from, EndsAt: from.Add(runs),
	}
}

func (i Issuer) File(t testing.TB, l licensing.License) []byte {
	t.Helper()
	payload, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return i.Seal(t, payload, nil)
}

func (i Issuer) Seal(t testing.TB, payload []byte, change func(fields map[string]any)) []byte {
	t.Helper()
	message := append([]byte("observebase-license-v1\n"+KeyID+"\n"), payload...)
	signature, err := i.Key.Sign(nil, message, crypto.Hash(0))
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{
		"format": "observebase-license-v1", "key_id": KeyID, "payload": payload, "signature": signature,
	}
	if change != nil {
		change(fields)
	}
	file, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return file
}
