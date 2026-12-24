package queryterms

import (
	"slices"
	"testing"
)

func TestScanMatchersReadsEveryMatcherOfAGroup(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"operators", `{a="1", b!="2", c=~"3", d!~"4"}`, []string{`a="1"`, `b!="2"`, `c=~"3"`, `d!~"4"`}},
		{"quote styles and escapes", "{a='x', b=`y\\n`, c=\"q\\\"r\"}", []string{`a="x"`, `b="y\n"`, `c="q"r"`}},
		{"a quoted name", `{"a.b"="1", 'c'="2"}`, []string{`a.b="1"`, `c="2"`}},
		{"a metric name alone is skipped", `{"metric", a="1"}`, []string{`a="1"`}},
		{"spaces and stray commas", "{ a = \"1\" ,, b\t=\"2\"\n}", []string{`a="1"`, `b="2"`}},
		{"the group stops at its brace", `{a="1"} {b="2"}`, []string{`a="1"`}},
		{"a bare name without an operator ends the scan", `{a b="1"}`, nil},
		{"an operator without a value", `{a=}`, nil},
		{"an unquoted value", `{a=b}`, nil},
		{"an unterminated value", `{a="1`, nil},
		{"an unterminated name", `{"a`, nil},
		{"an unterminated group", `{a="1",`, []string{`a="1"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, m := range scanMatchers(c.text, 0) {
				got = append(got, m.name+m.op+`"`+m.value+`"`)
				if !isQuote(c.text[m.valueStart]) || c.text[m.valueEnd-1] != c.text[m.valueStart] {
					t.Errorf("value span %d..%d of %s is not a quoted literal", m.valueStart, m.valueEnd, m.name)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("%s\n got %q\nwant %q", c.text, got, c.want)
			}
		})
	}
}

func TestBraceGroupsSkipBracesInStrings(t *testing.T) {
	text := `{a="}"} |= "{x}" | f("{")` + " `{y}` " + `{b='{'}`
	var got []string
	for _, g := range braceGroups(text) {
		got = append(got, text[g.start:g.end])
	}
	if want := []string{`{a="}"}`, `{b='{'}`}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := braceGroups(`{a="1"} "unterminated {b="2"}`); len(got) != 1 {
		t.Fatalf("a group after an unterminated string must not count: %v", got)
	}
}

func TestUnquoteFollowsTheQuoteStyle(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{`"a\tb"`, "a\tb", true},
		{`'it\'s "x"'`, `it's "x"`, true},
		{"`raw\\n`", `raw\n`, true},
		{`"bad\q"`, `bad\q`, false},
		{`"`, `"`, false},
	}
	for _, c := range cases {
		if got, ok := unquote(c.in); got != c.want || ok != c.ok {
			t.Errorf("unquote(%s) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSelectorTermsReadEqualityPairsAndServices(t *testing.T) {
	cases := []struct {
		name         string
		text         string
		pairs, names []string
	}{
		{"a braced selector", `{service_name="checkout", env="prod"}`, []string{"service_name=checkout", "env=prod"}, []string{"checkout"}},
		{"bare matchers", `app="cart", env="prod"`, []string{"app=cart", "env=prod"}, []string{"cart"}},
		{"only equality counts", `{job!="x", a=~"y", b=""}`, nil, nil},
		{"two groups", `{svc="a"} {svc="b"}`, []string{"svc=a", "svc=b"}, []string{"a", "b"}},
		{"nothing to read", `just words`, nil, nil},
	}
	for _, c := range cases {
		pairs, names := SelectorTerms(c.text)
		if !slices.Equal(pairs, c.pairs) || !slices.Equal(names, c.names) {
			t.Errorf("%s: pairs %q services %q, want %q %q", c.name, pairs, names, c.pairs, c.names)
		}
	}
}

func TestNormalizeMetricDropsOneHistogramSuffix(t *testing.T) {
	for name, want := range map[string]string{"x_bucket": "x", "x_sum": "x", "x_count": "x", "_count": "_count", "x_total": "x_total"} {
		if got := NormalizeMetric(name); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
}
