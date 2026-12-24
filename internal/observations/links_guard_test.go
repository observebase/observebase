package observations

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestALinkOrPinNeedsItsKeysAndAKnownCreator(t *testing.T) {
	t.Parallel()
	id := func() pgtype.UUID { return pgtype.UUID{Bytes: uuid.New(), Valid: true} }
	full := outputKey{Observation: id(), Kind: "user", Principal: id()}
	cases := map[string]error{
		"a pin without an annotation":       insertPin(t.Context(), nil, id(), id(), pgtype.UUID{}),
		"a pin without a dashboard":         insertPin(t.Context(), nil, id(), pgtype.UUID{}, id()),
		"a pin without an observation":      insertPin(t.Context(), nil, pgtype.UUID{}, id(), id()),
		"a link without a dashboard":        insertLink(t.Context(), nil, full, pgtype.UUID{}),
		"a link without an observation":     insertLink(t.Context(), nil, outputKey{Kind: "user", Principal: id()}, id()),
		"a link without a creator":          insertLink(t.Context(), nil, outputKey{Observation: id(), Kind: "user"}, id()),
		"a link by an unknown creator kind": insertLink(t.Context(), nil, outputKey{Observation: id(), Kind: "agent", Principal: id()}, id()),
	}
	for name, err := range cases {
		if !errors.Is(err, errIncompleteLink) {
			t.Errorf("%s = %v, want errIncompleteLink", name, err)
		}
	}
}
