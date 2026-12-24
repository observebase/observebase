package news

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

const rssFixture = `<?xml version="1.0"?>
<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel>
<title>Status &amp; &lt;b&gt;News&lt;/b&gt;</title>
<item><title>Outage</title><link>/incidents/1</link><pubDate>Tue, 10 Mar 2026 14:30:00 EST</pubDate><description>&lt;p&gt;Checkout&lt;/p&gt;&lt;script&gt;alert(1)&lt;/script&gt;&lt;p&gt;is down&lt;/p&gt;</description></item>
<item><title>GUID link</title><guid>https://status.example.com/2</guid><dc:date>2026-03-11T08:00:00+02:00</dc:date><content:encoded>Full &lt;br/&gt;text</content:encoded></item>
<item><title>Not a permalink</title><guid isPermaLink="false">https://status.example.com/3</guid><pubDate>11 Mar 26 09:15 GMT</pubDate></item>
<item><title>Plain http</title><link>http://status.example.com/4</link></item>
<item><title>Script link</title><link>javascript:alert(1)</link><link>ignored</link></item>
<item><title></title><description>Only a summary</description><link>https://someone@status.example.com/</link></item>
<item><title></title><description></description></item>
<item><title>Bad date</title><pubDate>yesterday</pubDate><link>  </link><link>mailto:x@example.com</link></item>
</channel></rss>`

const atomFixture = `<feed xmlns="http://www.w3.org/2005/Atom"><title type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">Release <em>notes</em></div></title>
<entry><title>v2</title><link rel="self" href="https://x.example/self"/><link href=" https://x.example/v2 "/><published>2026-01-02T03:04:05Z</published><updated>2026-02-01T00:00:00Z</updated><summary type="html">&lt;b&gt;Big&lt;/b&gt; release</summary></entry>
<entry><title>v1</title><link rel="alternate" href="v1"/><updated>2026-01-01T00:00:00-01:00</updated><content>Content only</content></entry>
</feed>`

const (
	rdfFixture         = `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><channel><title>Caf` + "\xe9" + `</title></channel><item><title>One</title><link>https://r.example/1</link></item></rdf:RDF>`
	windows1252Fixture = `<?xml version="1.0" encoding="windows-1252"?><rss><channel><title>` + "\x93q\x94" + `</title></channel></rss>`
)

func str(s string) *string { return &s }

func at(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestAnRSSFeedIsReadIntoPlainItemsWithSafeLinks(t *testing.T) {
	t.Parallel()
	feed, err := Parse([]byte(rssFixture), "", &url.URL{Scheme: "https", Host: "status.example.com", Path: "/feed.xml"})
	if err != nil {
		t.Fatal(err)
	}
	want := Feed{Title: "Status & News", Items: []Item{
		{Title: "Outage", Link: str("https://status.example.com/incidents/1"), Published: at("2026-03-10T19:30:00Z"), Summary: "Checkout is down"},
		{Title: "GUID link", Link: str("https://status.example.com/2"), Published: at("2026-03-11T06:00:00Z"), Summary: "Full text"},
		{Title: "Not a permalink", Published: at("2026-03-11T09:15:00Z")},
		{Title: "Plain http", Link: str("http://status.example.com/4")},
		{Title: "Script link"},
		{Title: "Untitled", Summary: "Only a summary"},
		{Title: "Bad date"},
	}}
	if !reflect.DeepEqual(feed, want) {
		t.Errorf("feed =\n%s\nwant\n%s", show(feed), show(want))
	}
}

func TestAnAtomFeedPrefersTheAlternateLinkAndPublishedDate(t *testing.T) {
	t.Parallel()
	feed, err := Parse([]byte(atomFixture), "utf-8", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Feed{Title: "Release notes", Items: []Item{
		{Title: "v2", Link: str("https://x.example/v2"), Published: at("2026-01-02T03:04:05Z"), Summary: "Big release"},
		{Title: "v1", Published: at("2026-01-01T01:00:00Z"), Summary: "Content only"},
	}}
	if !reflect.DeepEqual(feed, want) {
		t.Errorf("feed =\n%s\nwant\n%s", show(feed), show(want))
	}
}

func TestAnRDFFeedAndAHeaderCharsetAreRead(t *testing.T) {
	t.Parallel()
	feed, err := Parse([]byte(rdfFixture), "ISO-8859-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Feed{Title: "Café", Items: []Item{{Title: "One", Link: str("https://r.example/1")}}}
	if !reflect.DeepEqual(feed, want) {
		t.Errorf("feed = %s", show(feed))
	}
	if feed, err := Parse([]byte(windows1252Fixture), "", nil); err != nil || feed.Title != "“q”" {
		t.Errorf("declared charset: %q, %v", feed.Title, err)
	}
	both := `<?xml version="1.0" encoding="windows-1251"?><rss><channel><title>Caf` + "\xe9" + `</title></channel></rss>`
	if feed, err := Parse([]byte(both), "ISO-8859-1", nil); err != nil || feed.Title != "Café" {
		t.Errorf("header charset over a declared one: %q, %v", feed.Title, err)
	}
}

func TestAFeedIsCappedAtFiftyItemsAndLongTextIsTruncated(t *testing.T) {
	t.Parallel()
	var rss, atom strings.Builder
	for i := range 60 {
		fmt.Fprintf(&rss, "<item><title>%d</title></item>", i)
		fmt.Fprintf(&atom, "<entry><title>%d</title></entry>", i)
	}
	long := strings.Repeat("word ", 200)
	for _, body := range []string{
		"<rss><channel><title>" + long + "</title>" + rss.String() + "</channel></rss>",
		"<feed><title>" + long + "</title>" + atom.String() + "</feed>",
	} {
		feed, err := Parse([]byte(body), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(feed.Items) != 50 || feed.Items[49].Title != "49" {
			t.Errorf("items = %d", len(feed.Items))
		}
		if n := len([]rune(feed.Title)); n != 200 || !strings.HasSuffix(feed.Title, "word…") {
			t.Errorf("title has %d runes: %q", n, feed.Title[len(feed.Title)-10:])
		}
	}
	longest := "https://x.example/" + strings.Repeat("a", 2000-len("https://x.example/"))
	for _, c := range []struct {
		raw  string
		kept bool
	}{
		{longest, true},
		{longest + "a", false},
		{"http://[::1", false},
	} {
		if got := safeLink(c.raw, nil); (got != nil) != c.kept || got != nil && *got != c.raw {
			t.Errorf("safeLink(%d bytes) kept %t, want %t", len(c.raw), got != nil, c.kept)
		}
	}
}

func TestPlainTextBreaksWordsOnlyAtBlockTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in    string
		limit int
		want  string
	}{
		{"a<br>b", 10, "a b"},
		{"a<br/>b", 10, "a b"},
		{"a<p>b</p>c", 10, "a b c"},
		{"a<li>b</li>c", 10, "a b c"},
		{"a<div>b</div>c", 10, "a b c"},
		{"Re<b>lea</b><i>se</i>", 10, "Release"},
		{"</script>shown", 10, "shown"},
		{"<style>p{}</style>shown", 10, "shown"},
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
		{"abc defg", 5, "abc…"},
	}
	for _, c := range cases {
		if got := plainText(c.in, c.limit); got != c.want {
			t.Errorf("plainText(%q, %d) = %q, want %q", c.in, c.limit, got, c.want)
		}
	}
}

func TestAnythingButAFeedIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		body string
		want string
	}{
		{`<html><body>hi</body></html>`, ErrNotAFeed.Error()},
		{``, ErrNotAFeed.Error()},
		{`<?xml version="1.0" encoding="no-such-charset"?><rss/>`, "read feed: "},
		{`<rss><channel><title>x</title><item>`, "decode rss: "},
		{`<rdf:RDF xmlns:rdf="r"><channel>`, "decode rdf: "},
		{`<feed><entry>`, "decode atom: "},
	}
	for _, c := range cases {
		_, err := Parse([]byte(c.body), "", nil)
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("Parse(%q) err = %v, want prefix %q", c.body, err, c.want)
		}
	}
	if _, err := Parse([]byte("<p>"), "", nil); !errors.Is(err, ErrNotAFeed) {
		t.Errorf("err = %v", err)
	}
}

func TestRSSDatesAcceptCommonVariants(t *testing.T) {
	t.Parallel()
	cases := map[string]*time.Time{
		"Mon, 02 Jan 2006 15:04:05 +0100": at("2006-01-02T14:04:05Z"),
		"2 Jan 06 15:04 PDT":              at("2006-01-02T22:04:00Z"),
		"Mon, 2 Jan 2006 15:04 z":         at("2006-01-02T15:04:00Z"),
		"":                                nil,
		"2006-01-02":                      nil,
		"31 Dec 9999 23:30 -0100":         nil,
		"1 Jan 0000 00:30 +0100":          nil,
	}
	for in, want := range cases {
		got := parseRSSDate(in)
		if (got == nil) != (want == nil) || got != nil && !got.Equal(*want) {
			t.Errorf("parseRSSDate(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestADateOutsideTheYearsOfRFC3339InUTCIsLeftOut(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]*time.Time{
		"9999-12-31T23:59:59Z":      at("9999-12-31T23:59:59Z"),
		"9999-12-31T23:59:59-01:00": nil,
		"0000-01-01T00:00:00Z":      at("0000-01-01T00:00:00Z"),
		"0000-01-01T00:00:00+01:00": nil,
	} {
		if got := parseRFC3339(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseRFC3339(%q) = %v, want %v", in, got, want)
		}
	}
}

func show(f Feed) string {
	var b strings.Builder
	fmt.Fprintf(&b, "title %q\n", f.Title)
	for _, it := range f.Items {
		link, published := "<nil>", "<nil>"
		if it.Link != nil {
			link = *it.Link
		}
		if it.Published != nil {
			published = it.Published.Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "  %q %s %s %q\n", it.Title, link, published, it.Summary)
	}
	return b.String()
}
