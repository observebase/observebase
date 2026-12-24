package public_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/pkg/spec"
)

var selectable = &spec.Dashboard{Variables: []spec.Variable{
	{Name: "env", Type: spec.CustomVariable, IncludeAll: true},
	{Name: "pod", Type: spec.QueryVariable},
	{Name: "step", Type: spec.IntervalVariable},
	{Name: "search", Type: spec.TextboxVariable},
	{Name: "ds", Type: spec.DatasourceVariable},
	{Name: "fixed", Type: spec.ConstantVariable},
}}

func optionsOf(seen *[]string) public.OptionsFunc {
	return func(name string, earlier map[string][]string) ([]string, error) {
		keys := slices.Sorted(maps.Keys(earlier))
		*seen = append(*seen, name+"<"+strings.Join(keys, ","))
		if name == "pod" {
			return []string{"a", "b"}, nil
		}
		return []string{"prod", "staging", "1m", "5m", "prom"}, nil
	}
}

func TestAFrozenLinkShowsOnlyItsStoredSelections(t *testing.T) {
	t.Parallel()
	var seen []string
	got, err := public.EffectiveSelections(public.ModeFrozen, selectable,
		map[string][]string{"env": {"prod"}, "gone": {"x"}}, map[string][]string{"env": {"staging"}}, optionsOf(&seen))
	if err != nil || fmt.Sprint(got) != "map[env:[prod]]" || len(seen) != 0 {
		t.Errorf("got %v %v, options read %v", got, err, seen)
	}
}

func TestAFreeLinkLetsTheViewerChooseOnlyListedOptionsOfChoosableVariables(t *testing.T) {
	t.Parallel()
	var seen []string
	got, err := public.EffectiveSelections(public.ModeFree, selectable,
		map[string][]string{"env": {"prod"}, "search": {"stored"}},
		map[string][]string{"env": {"$__all"}, "pod": {"b"}, "step": {"5m"}, "search": {"typed"}, "ds": {"prom"}, "fixed": {"x"}},
		optionsOf(&seen))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "map[env:[$__all] pod:[b] search:[stored] step:[5m]]" {
		t.Errorf("selections = %v", got)
	}
	if strings.Join(seen, " ") != "pod<env step<env,pod" {
		t.Errorf("options read = %v, want each variable read with the choices above it", seen)
	}

	for _, tc := range []struct {
		name      string
		requested map[string][]string
	}{
		{"an unlisted value", map[string][]string{"pod": {"c"}}},
		{"no value", map[string][]string{"pod": {}}},
		{"all on a variable without all", map[string][]string{"pod": {"$__all"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := public.EffectiveSelections(public.ModeFree, selectable, nil, tc.requested, optionsOf(&[]string{}))
			if !errors.Is(err, public.ErrSelectionNotAllowed) {
				t.Errorf("err = %v, want ErrSelectionNotAllowed", err)
			}
		})
	}
	broken := errors.New("upstream down")
	_, err = public.EffectiveSelections(public.ModeFree, selectable, nil, map[string][]string{"pod": {"a"}}, func(string, map[string][]string) ([]string, error) { return nil, broken })
	if !errors.Is(err, broken) {
		t.Errorf("err = %v, want the options error", err)
	}
}

func TestStoredSelectionsAreCheckedAgainstOptionsIncludingDatasources(t *testing.T) {
	t.Parallel()
	var seen []string
	if err := public.CheckStored(selectable, map[string][]string{"ds": {"prom"}, "search": {"anything"}, "env": {"prod"}}, optionsOf(&seen)); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, " ") != "env< ds<env,search" {
		t.Errorf("options read = %v", seen)
	}
	if err := public.CheckStored(selectable, map[string][]string{"ds": {"loki"}}, optionsOf(&seen)); !errors.Is(err, public.ErrSelectionNotAllowed) {
		t.Errorf("err = %v, want ErrSelectionNotAllowed", err)
	}
}
