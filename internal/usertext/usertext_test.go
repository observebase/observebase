package usertext

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCheckRefusesTextThatHidesOrMisleads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		rule Rule
		want Reason
	}{
		{"Latency", Line(10), ""},
		{"two\nlines\tand tab", Text(40), ""},
		{"flag \U0001F3F4\U000E0067\U000E0062\U000E007F ok", Line(40), ""},
		{"soft\u00adhyphen in text", Text(40), ""},
		{"", Line(10), ReasonEmpty},
		{" \t ", Line(10), ReasonEmpty},
		{"\u200b\u2800", Line(10), ReasonInvisibleOnly},
		{"a\u200bb", Line(10), ReasonInvisible},
		{"word\u2060joiner", Line(20), ReasonInvisible},
		{"a\u206fb", Line(10), ReasonInvisible},
		{"a\U000E0041b", Text(10), ReasonInvisible},
		{"a\U000E0000b", Line(10), ReasonInvisible},
		{"a\U000E007Fb", Line(10), ReasonInvisible},
		{"two\nlines", Line(20), ReasonControl},
		{"bell\a", Text(20), ReasonControl},
		{"evil\u202eexe", Text(20), ReasonBidi},
		{"evil\u202aexe", Text(20), ReasonBidi},
		{"evil\u2066exe", Text(20), ReasonBidi},
		{"evil\u2069exe", Text(20), ReasonBidi},
		{"abcde", Line(5), ""},
		{"abcdef", Line(5), ReasonTooLong},
		{"bad\xffbyte", Line(20), ReasonNotUTF8},
	}
	for _, c := range cases {
		got, _ := ReasonOf(Check("title", c.raw, c.rule))
		if got != c.want {
			t.Errorf("Check(%q) reason = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestCleanTrimsInvisibleEdgesAndKeepsTheField(t *testing.T) {
	t.Parallel()
	got, err := Clean("title", "\u200b  Error rate \ufeff\n", Line(20))
	if err != nil || got != "Error rate" {
		t.Fatalf("Clean = %q, %v", got, err)
	}
	_, err = Clean("title", " \n ", Line(20))
	var e *Error
	if !errors.As(err, &e) || *e != (Error{Field: "title", Reason: ReasonEmpty, Rule: Line(20)}) {
		t.Errorf("Clean(blank) err = %#v", err)
	}
	if _, err := Clean("title", "\u2800\u2800", Line(20)); err == nil || err.Error() != "title has no visible character; enter 1 to 20 characters of visible text" {
		t.Errorf("Clean(filler) err = %v", err)
	}
	if _, err := Clean("title", " a\u202eb ", Line(20)); !strings.Contains(fmt.Sprint(err), "bidirectional") {
		t.Errorf("Clean(bidi) err = %v", err)
	}
	if _, ok := ReasonOf(errors.New("x")); ok {
		t.Errorf("ReasonOf found a reason in a plain error")
	}
}

func TestEveryReasonHasItsMessage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		reason Reason
		rule   Rule
		want   string
	}{
		{ReasonEmpty, Line(5), "name must not be empty; enter 1 to 5 characters"},
		{ReasonInvisibleOnly, Line(5), "name has no visible character; enter 1 to 5 characters of visible text"},
		{ReasonInvisible, Line(5), "name must not contain zero-width or hidden characters; remove them"},
		{ReasonControl, Text(5), "name must not contain control characters other than line breaks and tabs; remove them"},
		{ReasonControl, Line(5), "name must be one line without control characters; remove line breaks, tabs and other control characters"},
		{ReasonBidi, Line(5), "name must not contain bidirectional override characters (U+202A to U+202E, U+2066 to U+2069); remove them"},
		{ReasonTooLong, Line(5), "name must be at most 5 characters; shorten it"},
		{ReasonNotUTF8, Line(5), "name must be valid UTF-8"},
	}
	for _, c := range cases {
		if got := (&Error{Field: "name", Reason: c.reason, Rule: c.rule}).Error(); got != c.want {
			t.Errorf("%s: %q, want %q", c.reason, got, c.want)
		}
	}
}

func TestAShortTitleIsTheFirstLineWithoutTheMentionCutAtAWord(t *testing.T) {
	t.Parallel()
	long := "Why did checkout latency jump for the payments service after the deploy on Tuesday"
	cases := map[string]string{
		"\n\n@observer: why   is p99 up?\nmore":                 "why is p99 up?",
		"@Observer":                                             "",
		"@observer, why is p99 up?":                             "why is p99 up?",
		"@observers are here":                                   "@observers are here",
		"ok":                                                    "",
		"**No queries.** What is `<service>`?":                  "No queries. What is <service>?",
		"## Why is *cart* slow":                                 "Why is cart slow",
		"- [ ] check ~~cart~~ checkout":                         "check cart checkout",
		"```sql\nselect 1 from spans\n```":                      "select 1 from spans",
		"see [the run](https://x.dev/r) again":                  "see the run again",
		"sum of a*b*c by http_status_code":                      "sum of a*b*c by http_status_code",
		"service-*-prod and *-canary":                           "service-*-prod and *-canary",
		"Delete `*.log,*.txt` files":                            "Delete *.log,*.txt files",
		"use *.go and x/*.ts":                                   "use *.go and x/*.ts",
		"**kwargs and **args":                                   "**kwargs and **args",
		"**Is `cart`** *really* slow":                           "**Is cart** really slow",
		"email@observer.com is fine":                            "email@observer.com is fine",
		long:                                                    "Why did checkout latency jump for the payments service after...",
		strings.Repeat("x", 70):                                 strings.Repeat("x", 60) + "...",
		strings.Repeat("a", 59) + " b" + strings.Repeat("c", 9): strings.Repeat("a", 59) + "...",
		strings.Repeat("a", 58) + " bb c":                       strings.Repeat("a", 58) + "...",
		strings.Repeat("a", 50) + " " + strings.Repeat("b", 20): strings.Repeat("a", 50) + "...",
		strings.Repeat("a", 30) + " " + strings.Repeat("b", 40): strings.Repeat("a", 30) + " " + strings.Repeat("b", 29) + "...",
	}
	for in, want := range cases {
		if got := ShortTitle(in); got != want {
			t.Errorf("ShortTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
