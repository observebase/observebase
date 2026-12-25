package links

import (
	"net/url"
	"strings"
	"testing"
)

func TestSlugMatchesTheWebSlugOf(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"CPU Usage":                      "cpu-usage",
		"  --Hello, World!--  ":          "hello-world",
		"Checkout / p99 (ms)":            "checkout-p99-ms",
		"Café ☕ latency":                 "caf-latency",
		"":                               "",
		"!!!":                            "",
		"versions":                       "",
		"Versions":                       "",
		"versions history":               "versions-history",
		strings.Repeat("a", 70):          strings.Repeat("a", 60),
		strings.Repeat("a", 59) + " bcd": strings.Repeat("a", 59),
		strings.Repeat("ab ", 30):        strings.TrimSuffix(strings.Repeat("ab-", 20), "-"),
		"SLO 99.9%":                      "slo-99-9",
	}
	for title, want := range cases {
		if got := Slug(title); got != want {
			t.Errorf("Slug(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestLinksJoinTheBaseOrEscapeARelativePath(t *testing.T) {
	t.Parallel()
	base, err := url.Parse("https://observebase.example.com/base/")
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"q": {"a b"}, "from": {"now-1h"}}
	cases := []struct{ got, want string }{
		{Dashboard(base, "d1", "CPU Usage"), "https://observebase.example.com/base/d/d1/cpu-usage"},
		{Dashboard(base, "d1", "versions"), "https://observebase.example.com/base/d/d1"},
		{Dashboard(nil, "a/b", "!!"), "/d/a%2Fb"},
		{Dashboard(nil, "d1", "Errors"), "/d/d1/errors"},
		{Observation(base, "o1"), "https://observebase.example.com/base/o/o1"},
		{Proposal(nil, "p1"), "/proposals/p1"},
		{Chat(nil, "r 1"), "/c/r%201"},
		{Logs(nil, "loki", q), "/logs/loki?from=now-1h&q=a+b"},
		{Logs(nil, "loki", nil), "/logs/loki"},
		{Traces(base, "tempo", nil), "https://observebase.example.com/base/traces/tempo"},
		{Metrics(nil, "prom", url.Values{"metric": {"up"}}), "/explore/metrics/prom?metric=up"},
		{Public(nil, "tok"), "/p/tok"},
		{RCA(base, "tok"), "https://observebase.example.com/base/rca/tok"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestASegmentWithASlashStaysOneSegmentWithAndWithoutABase(t *testing.T) {
	t.Parallel()
	base, err := url.Parse("https://o.test/w/ops")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a/b", "../b", "a b"} {
		want := "/alerts/" + url.PathEscape(id)
		if got := Alert(nil, id); got != want {
			t.Errorf("without a base: %s, want %s", got, want)
		}
		if got := Alert(base, id); got != "https://o.test/w/ops"+want {
			t.Errorf("with a base: %s, want %s", got, "https://o.test/w/ops"+want)
		}
	}
}

func TestActionRequestsAndKnowledgeHaveTheirOwnPages(t *testing.T) {
	t.Parallel()
	if got := ActionRequest(nil, "1"); got != "/action-requests/1" {
		t.Errorf("ActionRequest = %s", got)
	}
	if got := Knowledge(nil, "1"); got != "/knowledge/1" {
		t.Errorf("Knowledge = %s", got)
	}
}
