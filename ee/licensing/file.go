package licensing

import (
	"crypto/mldsa"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	MaxFileBytes = 16 << 10

	formatFamily = "observebase-license-"
	formatV1     = formatFamily + "v1"
	product      = "observebase"
	edition      = "enterprise"

	maxPayloadBytes  = 3 << 10
	maxCustomerRunes = 200
	maxAccounts      = 10_000_000
	maxFeatures      = 32
)

type Feature string

const (
	Workspaces       Feature = "workspaces"
	AuditRecord      Feature = "audit_record"
	SAML             Feature = "saml"
	DatasourceAccess Feature = "datasource_access"
	SCIM             Feature = "scim"
	ActionApprovals  Feature = "action_approvals"
)

const maxTrial = 30 * 24 * time.Hour

var (
	features      = []Feature{Workspaces, AuditRecord, SAML, DatasourceAccess, SCIM, ActionApprovals}
	trialFeatures = []Feature{Workspaces, AuditRecord, SAML, DatasourceAccess, SCIM, ActionApprovals}
)

var featureName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

type License struct {
	Product  string    `json:"product"`
	ID       string    `json:"license_id"`
	Customer string    `json:"customer"`
	Edition  string    `json:"edition"`
	Features []Feature `json:"features"`
	Accounts int       `json:"accounts"`
	IssuedAt time.Time `json:"issued_at"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`

	Trial bool `json:"-"`
}

type envelope struct {
	Format    string `json:"format"`
	KeyID     string `json:"key_id"`
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func signedMessage(keyID string, payload []byte) []byte {
	return slices.Concat([]byte(formatV1+"\n"+keyID+"\n"), payload)
}

func (t Trust) open(file []byte) (License, []byte, error) {
	sealed, err := parseEnvelope(file)
	if err != nil {
		return License{}, nil, err
	}
	key, err := t.key(sealed.KeyID)
	if err != nil {
		return License{}, nil, err
	}
	if !key.signed(sealed) {
		return License{}, nil, errBadSignature
	}
	l, err := parsePayload(sealed.Payload)
	if err != nil {
		return License{}, nil, err
	}
	l.Trial = key.Trial
	return l, sealed.Payload, l.checkTrial()
}

func parseEnvelope(file []byte) (envelope, error) {
	if len(file) > MaxFileBytes {
		return envelope{}, errTooLarge
	}
	var versioned struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(file, &versioned); err != nil {
		return envelope{}, malformed("it is not one JSON object with each field once")
	}
	if versioned.Format != formatV1 {
		if strings.HasPrefix(versioned.Format, formatFamily) {
			return envelope{}, errNewerFormat
		}
		return envelope{}, malformed("it does not name the license format")
	}
	var sealed envelope
	if err := json.Unmarshal(file, &sealed, json.RejectUnknownMembers(true)); err != nil {
		return envelope{}, malformed("a field is unknown or has the wrong type")
	}
	if len(sealed.Payload) > maxPayloadBytes {
		return envelope{}, malformed("its license is too long")
	}
	return sealed, nil
}

func (t Trust) key(id string) (Key, error) {
	if len(t.Keys) == 0 {
		return Key{}, errNoKeys
	}
	key, ok := t.Keys[id]
	if !ok {
		return Key{}, errUnknownKey
	}
	return key, nil
}

func (key Key) signed(sealed envelope) bool {
	return mldsa.Verify(key.Public, signedMessage(sealed.KeyID, sealed.Payload), sealed.Signature, nil) == nil
}

func (l License) checkTrial() error {
	if !l.Trial {
		return nil
	}
	if l.EndsAt.Sub(l.StartsAt) > maxTrial || slices.ContainsFunc(l.Features, func(f Feature) bool { return !slices.Contains(trialFeatures, f) }) {
		return errTrialLimits
	}
	return nil
}

func parsePayload(payload []byte) (License, error) {
	var named struct {
		Product string `json:"product"`
	}
	if err := json.Unmarshal(payload, &named); err != nil {
		return License{}, malformed("its license is not one JSON object with each field once")
	}
	if named.Product != product {
		return License{}, errWrongProduct
	}
	var l License
	if err := json.Unmarshal(payload, &l, json.RejectUnknownMembers(true)); err != nil {
		return License{}, malformed("a field of its license is unknown or has the wrong type")
	}
	return l, l.check()
}

func (l License) check() error {
	id, err := uuid.Parse(l.ID)
	switch {
	case err != nil || id == uuid.Nil || id.String() != l.ID:
		return invalidTerms("the license ID is not a UUID")
	case strings.TrimSpace(l.Customer) == "" || utf8.RuneCountInString(l.Customer) > maxCustomerRunes || strings.ContainsFunc(l.Customer, unicode.IsControl):
		return invalidTerms("the customer has no usable name")
	case l.Edition != edition:
		return invalidTerms("it is for another edition")
	case l.Accounts < 1 || l.Accounts > maxAccounts:
		return invalidTerms(fmt.Sprintf("the account limit is not between 1 and %d", maxAccounts))
	case l.IssuedAt.IsZero() || l.StartsAt.IsZero() || !l.EndsAt.After(l.StartsAt):
		return invalidTerms("it ends before it starts, or a date is missing")
	}
	return checkFeatures(l.Features)
}

func checkFeatures(features []Feature) error {
	if len(features) == 0 || len(features) > maxFeatures {
		return invalidTerms(fmt.Sprintf("it does not name 1 to %d features", maxFeatures))
	}
	for i, f := range features {
		if !featureName.MatchString(string(f)) || slices.Contains(features[:i], f) {
			return invalidTerms("a feature is repeated or has a malformed name")
		}
	}
	return nil
}
