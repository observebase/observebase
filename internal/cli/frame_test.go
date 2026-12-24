package cli

import (
	"encoding/json"
	"math"
	"testing"
)

func TestFrameCellsReadNonFiniteEntitiesAndMissingValues(t *testing.T) {
	t.Parallel()
	var f frame
	if err := json.Unmarshal([]byte(`{"fields":[{"name":"v","type":"number","values":[null,null,null],"entities":{"nan":[0],"neg_inf":[1]}},{"name":"s","type":"string","values":[]}]}`), &f); err != nil {
		t.Fatal(err)
	}
	if n, ok := f.numberAt(0, 1); !ok || !math.IsInf(n, -1) {
		t.Errorf("numberAt(0, 1) = %v, %v; want -Inf", n, ok)
	}
	if n, ok := f.numberAt(0, 2); ok {
		t.Errorf("numberAt(0, 2) = %v; want no number for a null outside the entities", n)
	}
	if n, ok := f.numberAt(1, 0); ok {
		t.Errorf("numberAt(1, 0) = %v; want no number for a missing value", n)
	}
	for _, c := range []struct {
		field, row int
		want       string
	}{{0, 0, "NaN"}, {0, 1, "-Inf"}, {0, 2, ""}, {1, 0, ""}} {
		if got := f.stringAt(c.field, c.row); got != c.want {
			t.Errorf("stringAt(%d, %d) = %q, want %q", c.field, c.row, got, c.want)
		}
	}
}
