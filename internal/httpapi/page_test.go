package httpapi_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/httpapi"
)

func TestPageParamsReadsLimitOffsetAndCursor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		query string
		want  httpapi.PageRequest
	}{
		{"", httpapi.PageRequest{Limit: 20}},
		{"limit=1", httpapi.PageRequest{Limit: 1}},
		{"limit=250", httpapi.PageRequest{Limit: 250}},
		{"limit=50&offset=100000", httpapi.PageRequest{Limit: 50, Offset: 100000}},
		{"offset=0", httpapi.PageRequest{Limit: 20}},
		{"cursor=abc", httpapi.PageRequest{Limit: 20, Cursor: "abc"}},
		{"limit=7&cursor=abc", httpapi.PageRequest{Limit: 7, Cursor: "abc"}},
	}
	for _, tc := range cases {
		c, rec := contextFor(http.MethodGet, "/?"+tc.query, "")
		got, ok := httpapi.PageParams(c, 20)
		if !ok || got != tc.want || rec.Body.Len() != 0 {
			t.Errorf("%q: got %+v %v %s", tc.query, got, ok, rec.Body)
		}
	}
}

func TestPageParamsRefusesWhatItCannotPage(t *testing.T) {
	t.Parallel()
	const limitMessage = "limit must be an integer from 1 to 250"
	const offsetMessage = "offset must be an integer from 0 to 100000"
	cases := []struct{ query, message string }{
		{"limit=0", limitMessage},
		{"limit=251", limitMessage},
		{"limit=05", limitMessage},
		{"limit=x", limitMessage},
		{"offset=-1", offsetMessage},
		{"offset=100001", offsetMessage},
		{"offset=+1", offsetMessage},
		{"offset=x", offsetMessage},
		{"cursor=abc&offset=0", "use cursor or offset, not both"},
		{"offset=5&cursor=", "use cursor or offset, not both"},
	}
	for _, tc := range cases {
		c, rec := contextFor(http.MethodGet, "/?"+tc.query, "")
		got, ok := httpapi.PageParams(c, 20)
		body := bodyOf(t, rec)
		if ok || got != (httpapi.PageRequest{}) || rec.Code != http.StatusBadRequest || body["code"] != "invalid_request" || body["error"] != tc.message {
			t.Errorf("%q: got %+v %v %d %s", tc.query, got, ok, rec.Code, rec.Body)
		}
	}
}

func TestPageParamsAppliesTheEndpointFallback(t *testing.T) {
	t.Parallel()
	for _, fallback := range []int{20, 50} {
		c, _ := contextFor(http.MethodGet, "/", "")
		got, ok := httpapi.PageParams(c, fallback)
		if !ok || got.Limit != fallback {
			t.Errorf("fallback %d: got %+v %v", fallback, got, ok)
		}
	}
}

func TestPageEmbedsNextCursorAndTotalCountInAResponse(t *testing.T) {
	t.Parallel()
	type list struct {
		Rows []string `json:"rows"`
		httpapi.Page
	}
	cases := []struct {
		next  string
		total int
		want  map[string]any
	}{
		{"c2", 7, map[string]any{"rows": []any{"a"}, "next_cursor": "c2", "total_count": float64(7)}},
		{"", 0, map[string]any{"rows": []any{"a"}, "next_cursor": nil, "total_count": float64(0)}},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(list{Rows: []string{"a"}, Page: httpapi.NewPage(tc.next, tc.total)})
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q %d: got %s", tc.next, tc.total, raw)
		}
	}
}

func TestPageParamsUpToRaisesTheLimitCeiling(t *testing.T) {
	t.Parallel()
	c, rec := contextFor(http.MethodGet, "/?limit=1000&offset=40", "")
	got, ok := httpapi.PageParamsUpTo(c, 100, 1000)
	if !ok || got != (httpapi.PageRequest{Limit: 1000, Offset: 40}) || rec.Body.Len() != 0 {
		t.Fatalf("got %+v %v %s", got, ok, rec.Body)
	}
	c, rec = contextFor(http.MethodGet, "/?limit=1001", "")
	if _, ok := httpapi.PageParamsUpTo(c, 100, 1000); ok || bodyOf(t, rec)["error"] != "limit must be an integer from 1 to 1000" {
		t.Fatalf("limit 1001: %v %s", ok, rec.Body)
	}
	c, rec = contextFor(http.MethodGet, "/?cursor=abc&offset=1", "")
	if _, ok := httpapi.PageParamsUpTo(c, 100, 1000); ok || rec.Code != http.StatusBadRequest {
		t.Fatalf("cursor with offset: %v %d", ok, rec.Code)
	}
}

func TestOffsetPageParamsReadsTheOffsetOrTheFollowOnCursor(t *testing.T) {
	t.Parallel()
	first, _ := contextFor(http.MethodGet, "/?limit=2", "")
	page, ok := httpapi.OffsetPageParams(first, 250)
	if !ok || page != (httpapi.OffsetPage{Start: 0, Limit: 2}) {
		t.Fatalf("first page = %+v %v", page, ok)
	}
	next := page.Page(5)
	if next.NextCursor == nil || next.TotalCount != 5 {
		t.Fatalf("next = %+v", next)
	}
	followed, _ := contextFor(http.MethodGet, "/?limit=2&cursor="+*next.NextCursor, "")
	page, ok = httpapi.OffsetPageParams(followed, 250)
	if !ok || page != (httpapi.OffsetPage{Start: 2, Limit: 2}) {
		t.Fatalf("followed = %+v %v", page, ok)
	}
	jumped, _ := contextFor(http.MethodGet, "/?limit=2&offset=4", "")
	page, _ = httpapi.OffsetPageParams(jumped, 250)
	if last := page.Page(5); page.Start != 4 || last.NextCursor != nil || last.TotalCount != 5 {
		t.Fatalf("last page = %+v %+v", page, last)
	}
}

func TestOffsetPageParamsRefusesACursorItDidNotIssue(t *testing.T) {
	t.Parallel()
	for _, cursor := range []string{"%25%25", "YWJj", "bzotMQ", "bzowMQ"} {
		c, rec := contextFor(http.MethodGet, "/?cursor="+cursor, "")
		if _, ok := httpapi.OffsetPageParams(c, 250); ok || rec.Code != http.StatusBadRequest || bodyOf(t, rec)["error"] != "cursor is not valid" {
			t.Errorf("%q: %v %d %s", cursor, ok, rec.Code, rec.Body)
		}
	}
	c, rec := contextFor(http.MethodGet, "/?cursor=bzoy&offset=2", "")
	if _, ok := httpapi.OffsetPageParams(c, 250); ok || rec.Code != http.StatusBadRequest {
		t.Errorf("both: %v %d", ok, rec.Code)
	}
}
