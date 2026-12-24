package licensing

import (
	"crypto/mldsa"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"

	"github.com/google/uuid"
)

var (
	//go:embed keys.json
	shippedKeys []byte
	//go:embed refused.json
	shippedRefusals []byte

	keyID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

type Key struct {
	Trial  bool
	Public *mldsa.PublicKey
}

type KeyEntry struct {
	ID        string `json:"id"`
	Trial     bool   `json:"trial,omitzero"`
	PublicKey []byte `json:"public_key"`
}

type Trust struct {
	Keys    map[string]Key
	Refused map[string]bool
}

func Shipped() (Trust, error) {
	keys, keysErr := parseKeys(shippedKeys)
	refused, refusedErr := parseRefusals(shippedRefusals)
	return Trust{Keys: keys, Refused: refused}, errors.Join(keysErr, refusedErr)
}

func parseKeys(raw []byte) (map[string]Key, error) {
	var file struct {
		Keys []KeyEntry `json:"keys"`
	}
	if err := json.Unmarshal(raw, &file, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("read the license keys: %w", err)
	}
	keys := make(map[string]Key, len(file.Keys))
	for _, k := range file.Keys {
		public, err := mldsa.NewPublicKey(mldsa.MLDSA87(), k.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("license key %q: %w", k.ID, err)
		}
		if _, repeated := keys[k.ID]; repeated || !keyID.MatchString(k.ID) {
			return nil, fmt.Errorf("license key %q is repeated or has a malformed ID", k.ID)
		}
		keys[k.ID] = Key{Trial: k.Trial, Public: public}
	}
	return keys, nil
}

func parseRefusals(raw []byte) (map[string]bool, error) {
	var file struct {
		LicenseIDs []string `json:"license_ids"`
	}
	if err := json.Unmarshal(raw, &file, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("read the refused licenses: %w", err)
	}
	refused := make(map[string]bool, len(file.LicenseIDs))
	for _, id := range file.LicenseIDs {
		if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
			return nil, fmt.Errorf("refused license %q is not a UUID in its usual form", id)
		}
		refused[id] = true
	}
	return refused, nil
}
