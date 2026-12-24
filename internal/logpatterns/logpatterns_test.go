package logpatterns

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTokenizeMasksVariableTokens(t *testing.T) {
	t.Parallel()
	quoted := `"` + strings.Repeat("q", maxPlainQuoteSize) + `"`
	plain := `"` + strings.Repeat("q", maxPlainQuoteSize-2) + `"`
	line := "GET\t/api 200 -1.5e3 .5 0xDEADBEEF deadbeef01 123e4567-e89b-12d3-a456-426614174000 " +
		"2024-01-02 10:11:12.345 10.0.0.1 ::1 2024-01-02T10:11:12Z user=42 key= =7 path=/x " + quoted + ` "short" ` + plain
	got := Tokenize(line)
	want := []string{"GET", "/api", Wildcard, Wildcard, Wildcard, Wildcard, Wildcard, Wildcard,
		Wildcard, Wildcard, Wildcard, Wildcard, Wildcard, "user=" + Wildcard, "key=", "=7", "path=/x", Wildcard, `"short"`, plain}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tokenize =\n%q\nwant\n%q", got, want)
	}
}

func TestPatternLevelReadsTheFirstLevelWord(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"[ERROR] disk full":        "error",
		"level=warn msg=<*>":       "warning",
		`"notice": started (info)`: "info",
		"GET /api <*>":             "",
		"":                         "",
	}
	for pattern, want := range cases {
		if got := PatternLevel(pattern); got != want {
			t.Errorf("PatternLevel(%q) = %q, want %q", pattern, got, want)
		}
	}
}

func TestTrendBucketsCountInsideTheWindowOnly(t *testing.T) {
	t.Parallel()
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.FixedZone("x", 3600))
	to := from.Add(30 * time.Minute)
	tr := NewTrend(from, to)
	tr.Add(from, 2)
	tr.Add(from.Add(29*time.Minute+59*time.Second), 3)
	tr.Add(from.Add(-time.Second), 100)
	tr.Add(to, 100)
	tr.Add(time.Time{}, 100)
	b := tr.Buckets()
	if len(b) != TrendBuckets || b[0] != (TrendBucket{Start: from.UTC(), Count: 2}) ||
		b[29] != (TrendBucket{Start: from.Add(29 * time.Minute).UTC(), Count: 3}) {
		t.Fatalf("Buckets = %+v", b)
	}
	for _, window := range []time.Duration{0, TrendBuckets - 1} {
		empty := NewTrend(from, from.Add(window))
		empty.Add(from, 1)
		for _, bucket := range empty.Buckets() {
			if bucket.Count != 0 {
				t.Fatalf("a window of %v counted %+v", window, bucket)
			}
		}
	}
	ragged := NewTrend(from, from.Add(2*TrendBuckets-1))
	ragged.Add(from.Add(2*TrendBuckets-2), 4)
	if got := ragged.Buckets()[TrendBuckets-1].Count; got != 4 {
		t.Fatalf("the last nanosecond of a ragged window counted %d in the last bucket, want 4", got)
	}
}

func TestClusterJoinsSimilarLinesAndRanksByCount(t *testing.T) {
	t.Parallel()
	from := time.Unix(0, 0).UTC()
	to := from.Add(30 * time.Second)
	at := func(s int) time.Time { return from.Add(time.Duration(s) * time.Second) }
	lines := []Line{
		{Time: at(5), Text: "user alice logged in from web", Level: "info"},
		{Time: at(1), Text: "user bob logged in from web", Level: "INFO"},
		{Time: at(9), Text: "user carol logged in from web", Level: "warn"},
		{Time: at(3), Text: "user dave logged in from web"},
		{Time: at(2), Text: "disk full on /dev/sda1", Level: " "},
		{Time: at(3), Text: "   "},
		{Time: at(4), Text: "cache miss 12 ms"},
		{Time: at(6), Text: "12 34"},
	}
	got, truncated := Cluster(lines, 2, from, to)
	if !truncated || len(got) != 2 {
		t.Fatalf("Cluster = %d patterns, truncated %v; want 2, truncated", len(got), truncated)
	}
	first := got[0]
	if first.Pattern != "user <*> logged in from web" || first.Count != 4 || first.Sample != lines[2].Text ||
		!first.First.Equal(at(1)) || !first.Last.Equal(at(9)) || first.Level != "info" {
		t.Errorf("first = %+v", first)
	}
	if first.Trend[1].Count != 1 || first.Trend[3].Count != 1 || first.Trend[5].Count != 1 || first.Trend[9].Count != 1 {
		t.Errorf("trend = %+v", first.Trend)
	}
	if got[1].Pattern != "<*> <*>" || got[1].Level != "" {
		t.Errorf("second = %+v, want the alphabetically first single", got[1])
	}
}

func TestClusterCapsLinesAndClustersAndFoldsOverflowIntoTheNearest(t *testing.T) {
	t.Parallel()
	from := time.Unix(0, 0).UTC()
	var lines []Line
	for i := range MaxClusters {
		lines = append(lines, Line{Text: fmt.Sprintf("op%d a b c", i)})
	}
	lines = append(lines, Line{Text: "op7 a b d"}, Line{Text: "zz y x w v"})
	for len(lines) <= MaxLines {
		lines = append(lines, Line{Text: "op0 a b c"})
	}
	lines = append(lines, Line{Text: "never read"})
	got, truncated := Cluster(lines, MaxClusters+1, from, from.Add(time.Minute))
	if !truncated || len(got) != MaxClusters {
		t.Fatalf("Cluster = %d patterns, truncated %v; want %d, truncated", len(got), truncated, MaxClusters)
	}
	var total int64
	for _, p := range got {
		total += p.Count
		if p.Pattern == "never read" {
			t.Fatal("a line past MaxLines was clustered")
		}
	}
	if total != MaxLines || got[0].Pattern != "<*> a b c" || got[0].Count != MaxLines-MaxClusters-2+1 {
		t.Fatalf("total %d, first %q x %d", total, got[0].Pattern, got[0].Count)
	}
	if got[1].Pattern != "<*> <*> <*> <*>" || got[2].Pattern != "op7 a b <*>" || got[1].Count != 2 || got[2].Count != 2 {
		t.Fatalf("second %q x %d, third %q x %d", got[1].Pattern, got[1].Count, got[2].Pattern, got[2].Count)
	}
}

func TestClusterJoinsALineSharingThreeOfFiveTokens(t *testing.T) {
	t.Parallel()
	lines := []Line{{Text: "a b c d e"}, {Text: "a b c x y"}, {Text: "a q r s t"}}
	got, truncated := Cluster(lines, 2, time.Time{}, time.Time{})
	if truncated || len(got) != 2 || got[0].Pattern != "a b c <*> <*>" || got[0].Count != 2 ||
		got[1].Pattern != "a q r s t" || got[1].Count != 1 {
		t.Fatalf("Cluster = %+v, truncated %v", got, truncated)
	}
}

func TestClusterReadsExactlyMaxLinesWithoutTruncating(t *testing.T) {
	t.Parallel()
	lines := make([]Line, MaxLines)
	for i := range lines {
		lines[i] = Line{Text: "same line"}
	}
	got, truncated := Cluster(lines, 1, time.Time{}, time.Time{})
	if truncated || len(got) != 1 || got[0].Count != MaxLines {
		t.Fatalf("Cluster = %+v, truncated %v", got, truncated)
	}
}

func TestClusterWithNoLinesIsEmpty(t *testing.T) {
	t.Parallel()
	got, truncated := Cluster(nil, 10, time.Time{}, time.Time{})
	if len(got) != 0 || truncated {
		t.Fatalf("Cluster(nil) = %+v, %v", got, truncated)
	}
}
