package listing

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestEachFailureHasItsOwnFixedText(t *testing.T) {
	t.Parallel()
	seen := map[string]string{}
	for _, code := range Failures {
		text := (&Failure{Code: code}).Error()
		if text == "" {
			t.Errorf("%s text = %q", code, text)
		}
		if other, dup := seen[text]; dup {
			t.Errorf("%s and %s share the text %q", code, other, text)
		}
		seen[text] = code
	}
	if got := (&Failure{Code: "made_up"}).Error(); got != (&Failure{Code: FailureError}).Error() {
		t.Errorf("an unknown code reads %q", got)
	}
	var failure *Failure
	if !errors.As(error(&Failure{Code: FailureUnauthorized}), &failure) || failure.Code != FailureUnauthorized {
		t.Error("a failure is not found by errors.As")
	}
}

func TestCleanKeepsUsableModelsOnceEachWithALabel(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", MaxModelRune+1)
	got := Clean([]Model{
		{ID: " claude-a ", Label: " Claude A "},
		{ID: "claude-a", Label: "again"},
		{ID: "no-label"},
		{ID: "has space", Label: "x"},
		{ID: "", Label: "x"},
		{ID: long, Label: "x"},
		{ID: "tab\tid", Label: "x"},
		{ID: "bad-label", Label: "line\nbreak"},
		{ID: "long-label", Label: strings.Repeat("y", MaxLabelRune+1)},
	})
	want := []Model{{"claude-a", "Claude A"}, {"no-label", "no-label"}, {"bad-label", "bad-label"}, {"long-label", "long-label"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestCleanCapsTheList(t *testing.T) {
	t.Parallel()
	var in []Model
	for i := range MaxModels + 20 {
		in = append(in, Model{ID: "model-" + strconv.Itoa(i)})
	}
	if got := Clean(in); len(got) != MaxModels {
		t.Errorf("len = %d, want %d", len(got), MaxModels)
	}
}
