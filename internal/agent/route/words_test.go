package route

import (
	"strings"
	"testing"
)

func TestWordListsThatDoNotParseStopTheServerAtItsStart(t *testing.T) {
	t.Parallel()
	defer func() {
		if got, _ := recover().(string); !strings.Contains(got, "word lists do not parse") {
			t.Errorf("panic = %q, want it to name the word lists", got)
		}
	}()
	mustReadWords([]byte(`{"write": 1}`))
}
