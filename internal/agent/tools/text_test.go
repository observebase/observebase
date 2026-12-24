package tools

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/pkg/spec"
)

func TestADraftWarnsAboutQueriesThatReadEverything(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		typ   spec.DatasourceType
		query string
		want  []string
	}{
		{spec.Loki, `{app=~".*"}`, []string{warnEveryStream}},
		{spec.Loki, `{app=~".+", env!="", x!~""} |= "error"`, []string{warnEveryStream}},
		{spec.Loki, `{app="cart", env=~".*"}`, nil},
		{spec.Loki, "{app=~`.*`}", []string{warnEveryStream}},
		{spec.Loki, `{app="a,b}c", env!=""}`, nil},
		{spec.Loki, `{app}`, nil},
		{spec.Loki, `{app="open`, nil},
		{spec.Loki, `{app=~".*"`, nil},
		{spec.Loki, `rate(x[5m])`, nil},
		{spec.Tempo, ` { } `, []string{warnEveryTrace}},
		{spec.Tempo, `{true}`, []string{warnEveryTrace}},
		{spec.Tempo, `{status=error}`, nil},
		{spec.ClickHouse, `SELECT * FROM logs`, []string{warnNoTimeFilter, warnNoLimit}},
		{spec.ClickHouse, `SELECT * FROM logs WHERE $__timeFilter(ts) LIMIT 10`, nil},
		{spec.ClickHouse, `SELECT * FROM (SELECT * FROM logs LIMIT 5) WHERE $__timeFilter(ts)`, []string{warnNoLimit}},
		{spec.ClickHouse, `SELECT 'unterminated`, nil},
		{spec.Elasticsearch, `*`, []string{warnEveryDocument}},
		{spec.OpenSearch, ``, []string{warnEveryDocument}},
		{spec.Elasticsearch, `level:error`, nil},
		{spec.Elasticsearch, `{"query":{"match_all":{}}}`, nil},
		{spec.Elasticsearch, `lucene: level:error`, []string{warnLucene}},
		{spec.OpenSearch, `LUCENE:*`, []string{warnEveryDocument, warnLucene}},
		{spec.Prometheus, `up`, nil},
	} {
		if got := draftWarnings(tc.typ, tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("%s %q: %q, want %q", tc.typ, tc.query, got, tc.want)
		}
	}
}

func TestAReadTimeRangeIsBoundedAndOrdered(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	rng, _, ok := resolveRange("", "", "", now)
	if !ok || !rng.From.Equal(now.Add(-time.Hour)) || !rng.To.Equal(now) {
		t.Errorf("default range = %+v", rng)
	}
	for _, tc := range []struct{ from, to, want string }{
		{strings.Repeat("n", 65), "now", "from must be at most 64 bytes"},
		{"yesterday-ish", "now", "from: "},
		{"now-1h", "soon", "to: "},
		{"now", "now-1h", "from must be before to"},
		{"now-40d", "now", "the time range must be at most 31 days"},
	} {
		_, res, ok := resolveRange("", tc.from, tc.to, now)
		if ok || !strings.HasPrefix(errorOf(t, res).Message, tc.want) {
			t.Errorf("%s..%s: %+v", tc.from, tc.to, res)
		}
	}
}

func TestAFindingDropsItsTrailingSuggestedChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"Cause found.\n\n**Suggested change:** raise the pool\nto 50.", "Cause found."},
		{"Cause found.\nSuggested changes: none", "Cause found."},
		{"Cause found.\n```\nsuggested change: in code\n```\nDone.", "Cause found.\n```\nsuggested change: in code\n```\nDone."},
		{"Suggested change: only this", "Suggested change: only this"},
		{"No change here.", "No change here."},
	} {
		if got := withoutSuggestedChange(tc.in); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, got, tc.want)
		}
	}
	if markdownWithoutSuggestedChange("a\nSuggested change: x", "") != "a\nSuggested change: x" ||
		markdownWithoutSuggestedChange("a\nSuggested change: x", "x") != "a" {
		t.Error("markdownWithoutSuggestedChange")
	}
}
