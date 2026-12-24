package logvolume

import (
	"reflect"
	"testing"
	"time"
)

func TestKindOfReadsEveryAliasAndDefaultsToOther(t *testing.T) {
	t.Parallel()
	for _, k := range Kinds[:3] {
		for _, w := range Aliases(k) {
			if got := KindOf(" " + w + " "); got != k {
				t.Errorf("KindOf(%q) = %q, want %q", w, got, k)
			}
		}
	}
	cases := map[string]Kind{"ERROR": Error, "Warn": Warning, "NOTICE": Info, "debug": Other, "": Other}
	for word, want := range cases {
		if got := KindOf(word); got != want {
			t.Errorf("KindOf(%q) = %q, want %q", word, got, want)
		}
	}
	if Aliases(Other) != nil {
		t.Errorf("Aliases(Other) = %v, want nil", Aliases(Other))
	}
}

func TestAliasesReturnsACopy(t *testing.T) {
	t.Parallel()
	a := Aliases(Warning)
	a[0] = "changed"
	if got := Aliases(Warning); got[0] != "warn" {
		t.Fatalf("Aliases(Warning)[0] = %q after editing a copy", got[0])
	}
}

func TestHistogramCountsEachKindIntoItsBucketAndDropsOutsideTheWindow(t *testing.T) {
	t.Parallel()
	from := time.Unix(1000, 0).UTC()
	h := New(from, time.Minute, 2)
	h.Add(from, Error, 2)
	h.Add(from.Add(59*time.Second), Warning, 3)
	h.Add(from.Add(time.Minute), Info, 4)
	h.Add(from.Add(90*time.Second), Other, 5)
	h.Add(from.Add(-time.Second), Error, 100)
	h.Add(from.Add(2*time.Minute), Error, 100)
	got := h.Volume()
	want := Volume{
		StepMS: 60000,
		Total:  14,
		Buckets: []Bucket{
			{Start: from, Error: 2, Warning: 3},
			{Start: from.Add(time.Minute), Info: 4, Other: 5},
		},
	}
	if !reflect.DeepEqual(got, want) || got.Partial() {
		t.Fatalf("Volume = %+v (partial %v), want %+v", got, got.Partial(), want)
	}
}

func TestAVolumeCountedOnlyFromALaterTimeIsPartial(t *testing.T) {
	t.Parallel()
	from := time.Unix(0, 0).UTC()
	h := New(from, time.Second, -1)
	h.CountedOnlyFrom(from.Add(time.Hour))
	got := h.Volume()
	if len(got.Buckets) != 0 || !got.Partial() || !got.CountedFrom.Equal(from.Add(time.Hour)) {
		t.Fatalf("Volume = %+v, want no buckets, partial from one hour in", got)
	}
}
