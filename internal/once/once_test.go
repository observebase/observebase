package once

import (
	"errors"
	"testing"
)

func TestEachKeyIsReadOnceAndKeepsItsAnswer(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	reads := map[string]int{}
	length := PerKey(func(key string) (int, error) {
		reads[key]++
		if key == "" {
			return 0, refused
		}
		return len(key), nil
	})
	for range 3 {
		if got, err := length("four"); got != 4 || err != nil {
			t.Errorf("four = %d, %v", got, err)
		}
		if _, err := length(""); !errors.Is(err, refused) {
			t.Errorf("a refused key = %v, want its first error again", err)
		}
	}
	if reads["four"] != 1 || reads[""] != 1 {
		t.Errorf("reads = %v, want one for each key", reads)
	}
}
