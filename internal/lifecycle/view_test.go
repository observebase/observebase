package lifecycle_test

import (
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/lifecycle"
)

func TestAViewNamesTheStateAndTheActionsAsStrings(t *testing.T) {
	t.Parallel()
	got := lifecycle.ViewOf(state("open"), door().Allowed("open", everyone))
	if want := (lifecycle.View{State: "open", Actions: []string{"close", "knock", "remove"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("view = %+v, want %+v", got, want)
	}
	if got := lifecycle.ViewOf[state, action]("saved", nil); got.State != "saved" || got.Actions == nil || len(got.Actions) != 0 {
		t.Errorf("a state with no actions = %+v, want an empty list", got)
	}
}
