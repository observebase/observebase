package healthrule

import (
	"testing"
	"time"
)

func TestOnlyKnownKindsAndAnyAreValidFilters(t *testing.T) {
	t.Parallel()
	for _, k := range Kinds {
		if got, ok := ValidKind(string(k)); !ok || got != k {
			t.Errorf("ValidKind(%q) = %q, %v", k, got, ok)
		}
		if got, ok := ValidFilter(string(k)); !ok || got != string(k) {
			t.Errorf("ValidFilter(%q) = %q, %v", k, got, ok)
		}
	}
	if _, ok := ValidKind(AnyProblem); ok {
		t.Errorf("any is not a kind")
	}
	if got, ok := ValidFilter(AnyProblem); !ok || got != AnyProblem {
		t.Errorf("ValidFilter(any) = %q, %v", got, ok)
	}
	if _, ok := ValidFilter("broken"); ok {
		t.Errorf("an unknown filter was accepted")
	}
}

func TestWindowsStartOnUTCDays(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 3, 31, 1, 30, 0, 0, time.FixedZone("x", 3*3600))
	if got, want := UnopenedBefore(now), now.Add(-90*24*time.Hour); !got.Equal(want) {
		t.Errorf("UnopenedBefore = %v, want %v", got, want)
	}
	if got, want := ViewsSince(now), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("ViewsSince = %v, want %v", got, want)
	}
	if got, want := ViewsKeptSince(now), time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("ViewsKeptSince = %v, want %v", got, want)
	}
}
