package tracecompare

import (
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

func set(id string, kv ...string) datasource.TraceAttributeSet {
	s := datasource.TraceAttributeSet{ID: id}
	for i := 0; i+1 < len(kv); i += 2 {
		s.Attributes = append(s.Attributes, datasource.TraceAttribute{Key: kv[i], Value: kv[i+1]})
	}
	return s
}

func TestCompareRanksPairsByGapThenAttributeThenValue(t *testing.T) {
	t.Parallel()
	selected := []datasource.TraceAttributeSet{
		set("s1", "region", "eu", "status", "500", "status", "500"),
		set("s2", "region", "eu", "status", "200"),
		set("s3", "region", "us", "pod", "a"),
	}
	baseline := []datasource.TraceAttributeSet{
		set("b1", "region", "us", "status", "200"),
		set("b2", "region", "us", "status", "200", "pod", "a"),
	}
	got := Compare(selected, baseline, 10)
	want := Result{Attributes: 3, Differences: []Difference{
		{Attribute: "region", Value: "eu", SelectedShare: 0.6667, SelectedCount: 2},
		{Attribute: "region", Value: "us", SelectedShare: 0.3333, BaselineShare: 1, SelectedCount: 1, BaselineCount: 2},
		{Attribute: "status", Value: "200", SelectedShare: 0.3333, BaselineShare: 1, SelectedCount: 1, BaselineCount: 2},
		{Attribute: "status", Value: "500", SelectedShare: 0.3333, SelectedCount: 1},
		{Attribute: "pod", Value: "a", SelectedShare: 0.3333, BaselineShare: 0.5, SelectedCount: 1, BaselineCount: 1},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Compare =\n%+v\nwant\n%+v", got, want)
	}
}

func TestCompareDropsGapsUnderTheMinimumAndTruncatesAtTheLimit(t *testing.T) {
	t.Parallel()
	var selected, baseline []datasource.TraceAttributeSet
	for i := range 10 {
		selected = append(selected, set("s", "same", "x", "k", string(rune('a'+i))))
		baseline = append(baseline, set("b", "same", "x"))
	}
	selected[0].Attributes = append(selected[0].Attributes, datasource.TraceAttribute{Key: "rare", Value: "y"})
	baseline = append(baseline, set("b", "rare", "y"))
	got := Compare(selected, baseline, 2)
	if got.Attributes != 3 || !got.Truncated || len(got.Differences) != 2 ||
		got.Differences[0].Value != "a" || got.Differences[1].Value != "b" {
		t.Fatalf("Compare = %+v, want 3 attributes and the first two k values, truncated", got)
	}
}

func TestCompareWithNoTracesOnOneSideSharesZero(t *testing.T) {
	t.Parallel()
	got := Compare([]datasource.TraceAttributeSet{set("s", "k", "v")}, nil, 5)
	want := Result{Attributes: 1, Differences: []Difference{{Attribute: "k", Value: "v", SelectedShare: 1, SelectedCount: 1}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Compare = %+v, want %+v", got, want)
	}
}

func TestCompareCutsLongValuesToValidUTF8SoTheyMatch(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", MaxValueBytes-1) + "é" + "tail1"
	other := strings.Repeat("a", MaxValueBytes-1) + "é" + "tail2"
	got := Compare([]datasource.TraceAttributeSet{set("s", "k", long)}, []datasource.TraceAttributeSet{set("b", "k", other)}, 5)
	if got.Attributes != 1 || len(got.Differences) != 0 {
		t.Fatalf("Compare = %+v, want the cut values to match", got)
	}
	cutValue := Compare([]datasource.TraceAttributeSet{set("s", "k", long)}, nil, 5).Differences[0].Value
	if cutValue != strings.Repeat("a", MaxValueBytes-1) {
		t.Fatalf("cut value has %d bytes, want %d", len(cutValue), MaxValueBytes-1)
	}
}
