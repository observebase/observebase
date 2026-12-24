package activity

import (
	"errors"
	"testing"
)

func TestAPositionRoundTripsThroughItsCursor(t *testing.T) {
	at := At(42, 7)
	if got, err := ParseCursor(at.Cursor()); err != nil || got != at {
		t.Errorf("round trip = %+v, %v", got, err)
	}
	if _, err := ParseCursor("nope"); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a bad cursor = %v", err)
	}
}
