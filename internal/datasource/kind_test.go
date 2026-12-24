package datasource

import (
	"errors"
	"testing"
)

func TestACheckKeepsAFailureKindOnlyWhenItFailedWithAKnownKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		ok   bool
		kind string
		want error
	}{
		{"a pass with no kind", true, "", nil},
		{"a failure with no kind", false, "", nil},
		{"a failure with a known kind", false, "credentials", nil},
		{"a pass with a kind", true, "credentials", ErrBadCheck},
		{"a failure with an unknown kind", false, "broken", ErrBadCheck},
	} {
		if err := ValidCheck(tc.ok, tc.kind); !errors.Is(err, tc.want) {
			t.Errorf("%s: ValidCheck(%v, %q) = %v, want %v", tc.name, tc.ok, tc.kind, err, tc.want)
		}
	}
	for _, kind := range FailureKinds {
		if err := ValidCheck(false, string(kind)); err != nil {
			t.Errorf("the known kind %q is refused: %v", kind, err)
		}
	}
}
