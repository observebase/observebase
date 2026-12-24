package paging_test

import (
	"net/url"
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/paging"
)

func TestParseReadsLimitOffsetAndCursor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		query string
		want  paging.Request
	}{
		{"", paging.Request{Limit: 20}},
		{"limit=250&offset=100000", paging.Request{Limit: 250, Offset: 100000}},
		{"limit=7&cursor=abc", paging.Request{Limit: 7, Cursor: "abc"}},
	}
	for _, tc := range cases {
		query, _ := url.ParseQuery(tc.query)
		got, err := paging.Parse(query, 20, paging.MaxLimit)
		if err != nil || got != tc.want {
			t.Errorf("%q: got %+v %v", tc.query, got, err)
		}
	}
}

func TestParseNamesWhatItRefuses(t *testing.T) {
	t.Parallel()
	cases := []struct{ query, message string }{
		{"limit=0", "limit must be an integer from 1 to 250"},
		{"limit=251", "limit must be an integer from 1 to 250"},
		{"offset=-1", "offset must be an integer from 0 to 100000"},
		{"cursor=a&offset=0", "use cursor or offset, not both"},
	}
	for _, tc := range cases {
		query, _ := url.ParseQuery(tc.query)
		if _, err := paging.Parse(query, 20, paging.MaxLimit); err == nil || err.Error() != tc.message {
			t.Errorf("%q: got %v", tc.query, err)
		}
	}
}

func TestWindowFollowsAnOffsetCursorAndStopsAtTheTotal(t *testing.T) {
	t.Parallel()
	first, err := paging.WindowOf(paging.Request{Limit: 2})
	if err != nil || first != (paging.Window{Start: 0, Limit: 2}) {
		t.Fatalf("first = %+v %v", first, err)
	}
	page := first.Page(5)
	if page.NextCursor == nil || page.TotalCount != 5 {
		t.Fatalf("page = %+v", page)
	}
	second, err := paging.WindowOf(paging.Request{Limit: 2, Cursor: *page.NextCursor})
	if err != nil || second != (paging.Window{Start: 2, Limit: 2}) {
		t.Fatalf("second = %+v %v", second, err)
	}
	if last := (paging.Window{Start: 4, Limit: 2}).Page(5); last.NextCursor != nil || last.TotalCount != 5 {
		t.Errorf("last = %+v", last)
	}
	if exact := (paging.Window{Start: 3, Limit: 2}).Page(5); exact.NextCursor != nil {
		t.Errorf("a page that ends on the total has no next: %+v", exact)
	}
}

func TestWindowIssuesNoCursorThePagerWouldRefuse(t *testing.T) {
	t.Parallel()
	last := paging.Window{Start: paging.MaxOffset - 2, Limit: 2}.Page(paging.MaxOffset + 50)
	if last.NextCursor == nil {
		t.Fatal("a window ending exactly at MaxOffset still has a usable cursor")
	}
	beyond := paging.Window{Start: paging.MaxOffset - 1, Limit: 2}.Page(paging.MaxOffset + 50)
	if beyond.NextCursor != nil || beyond.TotalCount != paging.MaxOffset+50 {
		t.Fatalf("beyond = %+v, want no cursor past MaxOffset", beyond)
	}
	if _, err := paging.WindowOf(paging.Request{Limit: 2, Cursor: *last.NextCursor}); err != nil {
		t.Fatalf("the cursor it issued is refused: %v", err)
	}
}

func TestWindowRefusesACursorItDidNotIssue(t *testing.T) {
	t.Parallel()
	for _, cursor := range []string{"%%", "YWJj", "bzotMQ", "bzowMQ", "bzoxMDAwMDE"} {
		if _, err := paging.WindowOf(paging.Request{Limit: 2, Cursor: cursor}); err == nil || err.Error() != "cursor is not valid" {
			t.Errorf("%q: %v", cursor, err)
		}
	}
}

func TestSliceCutsOnePageOfAnInMemoryList(t *testing.T) {
	t.Parallel()
	rows := []string{"a", "b", "c", "d", "e"}
	cases := []struct {
		window paging.Window
		want   []string
	}{
		{paging.Window{Start: 0, Limit: 2}, []string{"a", "b"}},
		{paging.Window{Start: 4, Limit: 2}, []string{"e"}},
		{paging.Window{Start: 5, Limit: 2}, []string{}},
		{paging.Window{Start: 99, Limit: 2}, []string{}},
	}
	for _, tc := range cases {
		if got := paging.Slice(rows, tc.window); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v: got %v", tc.window, got)
		}
	}
}
