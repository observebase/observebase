package licensing

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

type Signer interface {
	Sign(ctx context.Context, message []byte) ([]byte, error)
}

type Order struct {
	Customer string
	Features []Feature
	Accounts int
	StartsAt time.Time
	EndsAt   time.Time
}

func (t Trust) Issue(ctx context.Context, keyID string, signer Signer, order Order, at time.Time) (License, []byte, error) {
	l := License{
		Product: product, ID: uuid.NewString(), Customer: order.Customer, Edition: edition,
		Features: order.Features, Accounts: order.Accounts,
		IssuedAt: at.UTC().Truncate(time.Second), StartsAt: order.StartsAt.UTC(), EndsAt: order.EndsAt.UTC(),
	}
	key, err := t.key(keyID)
	if err != nil {
		return License{}, nil, err
	}
	l.Trial = key.Trial
	if err := errors.Join(l.check(), l.checkTrial(), l.checkKnown()); err != nil {
		return License{}, nil, err
	}
	payload, err := json.Marshal(l)
	if err != nil {
		return License{}, nil, err
	}
	signature, err := signer.Sign(ctx, signedMessage(keyID, payload))
	if err != nil {
		return License{}, nil, fmt.Errorf("sign the license: %w", err)
	}
	file, err := json.Marshal(envelope{Format: formatV1, KeyID: keyID, Payload: payload, Signature: signature}, jsontext.WithIndent("  "))
	if err != nil {
		return License{}, nil, err
	}
	file = append(file, '\n')
	opened, err := t.Open(file)
	if err != nil {
		return License{}, nil, fmt.Errorf("the signed license does not open: %w", err)
	}
	return opened, file, nil
}

func (l License) checkKnown() error {
	for _, f := range l.Features {
		if !slices.Contains(features, f) {
			return fmt.Errorf("feature %q does not exist in this version", f)
		}
	}
	return nil
}

func (t Trust) Open(file []byte) (License, error) {
	l, _, err := t.open(file)
	return l, err
}
