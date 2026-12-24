package news

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func FuzzNewsParse(f *testing.F) {
	for _, seed := range []struct{ body, charset string }{
		{rssFixture, ""},
		{atomFixture, "utf-8"},
		{rdfFixture, "ISO-8859-1"},
		{windows1252Fixture, ""},
		{`<rss><channel><item><title>x</title><date>9999-12-31T23:59:59-01:00</date></item></channel></rss>`, ""},
		{`<rss><channel><title>x</title><item>`, ""},
		{`<html><body>hi</body></html>`, ""},
	} {
		f.Add([]byte(seed.body), seed.charset)
	}
	base := &url.URL{Scheme: "https", Host: "status.example.com", Path: "/feed.xml"}
	f.Fuzz(func(t *testing.T, body []byte, charset string) {
		feed, err := Parse(body, charset, base)
		if err != nil {
			if !reflect.DeepEqual(feed, Feed{}) {
				t.Fatalf("a refused feed returned %s", show(feed))
			}
			return
		}
		checkText(t, "feed title", feed.Title, maxFeedTitle)
		if feed.Items == nil || len(feed.Items) > maxItems {
			t.Fatalf("%d items, nil %t", len(feed.Items), feed.Items == nil)
		}
		for _, item := range feed.Items {
			checkText(t, "title", item.Title, maxItemTitle)
			checkText(t, "summary", item.Summary, maxSummary)
			if item.Title == "" {
				t.Fatal("an item has no title")
			}
			if item.Link != nil {
				checkLink(t, *item.Link)
			}
			if item.Published != nil {
				checkDate(t, *item.Published)
			}
		}
	})
}

func checkText(t *testing.T, what, text string, limit int) {
	t.Helper()
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit || text != strings.Join(strings.Fields(text), " ") {
		t.Fatalf("the %s %q is not plain text of at most %d characters", what, text, limit)
	}
}

func checkLink(t *testing.T, link string) {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || len(link) > maxLinkBytes {
		t.Fatalf("the link %q is not safe to follow: %v", link, err)
	}
}

func checkDate(t *testing.T, published time.Time) {
	t.Helper()
	text := published.Format(time.RFC3339Nano)
	again, err := time.Parse(time.RFC3339Nano, text)
	if err != nil || !again.Equal(published) || published.Location() != time.UTC {
		t.Fatalf("the date %s does not survive the API's format: %v", text, err)
	}
}
