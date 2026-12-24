package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/pkg/spec"
)

const uuid = "0193b2c4-5d6e-7f80-9a1b-2c3d4e5f6a7b"

func contextFor(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	return c, rec
}

func bodyOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return got
}

type failing struct{}

func (failing) UnmarshalJSON([]byte) error { return errors.New("nope") }

type payload struct {
	Count  int      `json:"count"`
	Ratio  float64  `json:"ratio"`
	Name   string   `json:"name"`
	On     bool     `json:"on"`
	Tags   []string `json:"tags"`
	Nested struct{} `json:"nested"`
	Odd    failing  `json:"odd"`
}

func TestDecodeBodyAcceptsOneKnownObjectAndExplainsEveryRefusal(t *testing.T) {
	t.Parallel()
	cases := []struct {
		body, code, message string
		status              int
	}{
		{`{"count":3}`, "", "", http.StatusOK},
		{`{"count":3} `, "", "", http.StatusOK},
		{``, "invalid_request", "request body is empty; send a JSON object", http.StatusBadRequest},
		{`{"count":1}{"count":2}`, "invalid_request", "request body must be a single JSON object", http.StatusBadRequest},
		{`{"count":1} x`, "invalid_request", "request body is not valid JSON; send one JSON object", http.StatusBadRequest},
		{`{"count":`, "invalid_request", "request body is not valid JSON; send one JSON object", http.StatusBadRequest},
		{`[1]`, "invalid_request", "request body is not valid JSON; send one JSON object", http.StatusBadRequest},
		{`{"count":"3"}`, "invalid_request", "count must be a whole number, not string", http.StatusBadRequest},
		{`{"ratio":"x"}`, "invalid_request", "ratio must be a number, not string", http.StatusBadRequest},
		{`{"name":1}`, "invalid_request", "name must be a string, not number", http.StatusBadRequest},
		{`{"on":1}`, "invalid_request", "on must be true or false, not number", http.StatusBadRequest},
		{`{"tags":1}`, "invalid_request", "tags must be a list, not number", http.StatusBadRequest},
		{`{"nested":1}`, "invalid_request", "nested must be an object, not number", http.StatusBadRequest},
		{`{"other":1}`, "invalid_request", `unknown field "other"; remove it or check the field names in the API reference`, http.StatusBadRequest},
		{`{"odd":1}`, "invalid_request", "request body must be valid JSON with known fields", http.StatusBadRequest},
		{`{"name":"` + strings.Repeat("a", 64) + `"}`, "too_large", "request body is too large", http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		c, rec := contextFor(http.MethodPost, "/", tc.body)
		var dst payload
		ok := httpapi.DecodeBody(c, &dst, 48)
		if ok != (tc.code == "") {
			t.Errorf("%q: ok = %v", tc.body, ok)
			continue
		}
		if ok {
			if dst.Count != 3 {
				t.Errorf("%q decoded %+v", tc.body, dst)
			}
			continue
		}
		got := bodyOf(t, rec)
		if rec.Code != tc.status || got["code"] != tc.code || got["error"] != tc.message {
			t.Errorf("%q answered %d %v, want %d %s %q", tc.body, rec.Code, got, tc.status, tc.code, tc.message)
		}
	}
}

func TestAbortTextAddsTheReasonOfAUserTextError(t *testing.T) {
	t.Parallel()
	c, rec := contextFor(http.MethodPost, "/", "")
	httpapi.AbortText(c, http.StatusUnprocessableEntity, "invalid_title", &usertext.Error{Field: "title", Reason: usertext.ReasonTooLong, Rule: usertext.Line(5)})
	want := map[string]any{"error": "title must be at most 5 characters; shorten it", "code": "invalid_title", "reason": "text_too_long"}
	if got := bodyOf(t, rec); rec.Code != http.StatusUnprocessableEntity || !equalJSON(got, want) || !c.IsAborted() {
		t.Fatalf("got %d %v", rec.Code, got)
	}

	c, rec = contextFor(http.MethodPost, "/", "")
	httpapi.AbortText(c, http.StatusConflict, "busy", errors.New("try later"))
	if got := bodyOf(t, rec); !equalJSON(got, map[string]any{"error": "try later", "code": "busy"}) {
		t.Fatalf("got %v", got)
	}
}

func TestAbortInvalidSpecListsTheIssues(t *testing.T) {
	t.Parallel()
	c, rec := contextFor(http.MethodPost, "/", "")
	httpapi.AbortInvalidSpec(c, "spec is invalid", []spec.Issue{{Path: "/panels/0", Code: "required", Message: "type is required"}})
	var got httpapi.InvalidSpecBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := httpapi.InvalidSpecBody{Error: "spec is invalid", Code: "invalid_spec", Issues: []spec.Issue{{Path: "/panels/0", Code: "required", Message: "type is required"}}}
	if rec.Code != http.StatusUnprocessableEntity || got.Error != want.Error || got.Code != want.Code || len(got.Issues) != 1 || got.Issues[0] != want.Issues[0] {
		t.Fatalf("got %d %+v", rec.Code, got)
	}
}

func equalJSON(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestQueryParametersAreBoundedAndExact(t *testing.T) {
	t.Parallel()
	cases := []struct {
		query   string
		limit   int
		offset  int
		message string
	}{
		{"", 20, 0, ""},
		{"limit=1&offset=0", 1, 0, ""},
		{"limit=100&offset=500", 100, 500, ""},
		{"limit=0", 0, 0, "limit must be an integer from 1 to 100"},
		{"limit=101", 0, 0, "limit must be an integer from 1 to 100"},
		{"limit=05", 0, 0, "limit must be an integer from 1 to 100"},
		{"limit=x", 0, 0, "limit must be an integer from 1 to 100"},
		{"offset=-1", 20, 0, "offset must be an integer from 0 to 500"},
		{"offset=501", 20, 0, "offset must be an integer from 0 to 500"},
		{"offset=+1", 20, 0, "offset must be an integer from 0 to 500"},
	}
	for _, tc := range cases {
		c, rec := contextFor(http.MethodGet, "/?"+tc.query, "")
		limit, ok := httpapi.LimitParam(c, 20, 100)
		var offset int
		if ok {
			offset, ok = httpapi.OffsetParam(c, 500)
		}
		if tc.message != "" {
			if ok || rec.Code != http.StatusBadRequest || bodyOf(t, rec)["error"] != tc.message {
				t.Errorf("%q: ok=%v %d %s", tc.query, ok, rec.Code, rec.Body)
			}
			continue
		}
		if !ok || limit != tc.limit || offset != tc.offset {
			t.Errorf("%q: got %d %d %v", tc.query, limit, offset, ok)
		}
	}
}

func TestNonEmptyQueryRefusesAPresentEmptyValue(t *testing.T) {
	t.Parallel()
	for query, want := range map[string]string{"": "", "?q=cpu": "cpu"} {
		c, _ := contextFor(http.MethodGet, "/"+query, "")
		if got, ok := httpapi.NonEmptyQuery(c, "q"); !ok || got != want {
			t.Errorf("%q: got %q %v", query, got, ok)
		}
	}
	c, rec := contextFor(http.MethodGet, "/?q=", "")
	if _, ok := httpapi.NonEmptyQuery(c, "q"); ok || bodyOf(t, rec)["error"] != "q must not be empty" {
		t.Fatalf("got %s", rec.Body)
	}
}

func TestUUIDParamRefusesANonCanonicalID(t *testing.T) {
	t.Parallel()
	c, _ := contextFor(http.MethodGet, "/", "")
	c.Params = gin.Params{{Key: "id", Value: uuid}}
	if id, ok := httpapi.UUIDParam(c, "id"); !ok || !id.Valid {
		t.Fatalf("got %v %v", id, ok)
	}
	c, rec := contextFor(http.MethodGet, "/", "")
	c.Params = gin.Params{{Key: "id", Value: "not-a-uuid"}}
	if _, ok := httpapi.UUIDParam(c, "id"); ok || rec.Code != http.StatusBadRequest || bodyOf(t, rec)["error"] != "id must be a UUID" {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestCallerReadsThePrincipalOrNone(t *testing.T) {
	t.Parallel()
	c, _ := contextFor(http.MethodGet, "/", "")
	if got := httpapi.Caller(c); !reflect.DeepEqual(got, auth.Principal{}) {
		t.Fatalf("got %+v", got)
	}
	p := auth.Principal{Kind: auth.KindUser, ID: "u1", Name: "Ada"}
	c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
	if got := httpapi.Caller(c); !reflect.DeepEqual(got, p) {
		t.Fatalf("got %+v", got)
	}
}

func TestInt32PanicsOutsideItsRange(t *testing.T) {
	t.Parallel()
	if httpapi.Int32(math.MaxInt32) != math.MaxInt32 || httpapi.Int32(math.MinInt32) != math.MinInt32 {
		t.Fatal("boundaries changed")
	}
	for _, n := range []int{math.MaxInt32 + 1, math.MinInt32 - 1} {
		func() {
			defer func() {
				if recover() != "httpapi: integer outside the int32 range" {
					t.Errorf("%d did not panic", n)
				}
			}()
			httpapi.Int32(n)
		}()
	}
}

func TestTimesAreRFC3339UTCAndEmptyValuesAreNull(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 2, 8, 4, 5, 6000, time.FixedZone("x", 3600))
	if got := httpapi.FormatTime(at); got != "2026-01-02T07:04:05.000006Z" {
		t.Fatalf("got %s", got)
	}
	if httpapi.FormatOptionalTime(nil) != nil || *httpapi.FormatOptionalTime(&at) != "2026-01-02T07:04:05.000006Z" {
		t.Fatal("optional time")
	}
	if httpapi.OptionalString("") != nil || *httpapi.OptionalString("a") != "a" {
		t.Fatal("optional string")
	}
}

func TestATimeCursorRoundTripsAndRefusesTampering(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 3, 4, 5, 6, 7, 8000, time.UTC)
	got, ok := httpapi.DecodeTimeCursor(httpapi.EncodeTimeCursor(at, uuid))
	if !ok || !got.Time.Equal(at) || got.Time.Location() != time.UTC || !got.ID.Valid {
		t.Fatalf("got %+v %v", got, ok)
	}
	if got, ok := httpapi.DecodeTimeCursor(""); got != nil || !ok {
		t.Fatalf("empty cursor: %+v %v", got, ok)
	}
	enc := base64URL
	for _, raw := range []string{
		"!!!",
		enc("no-colon"),
		enc("x:" + uuid),
		enc("-1:" + uuid),
		enc("01:" + uuid),
		enc("253402300800000000:" + uuid),
		enc("1:not-a-uuid"),
	} {
		if got, ok := httpapi.DecodeTimeCursor(raw); ok || got != nil {
			t.Errorf("%q decoded to %+v", raw, got)
		}
	}
	if _, ok := httpapi.DecodeTimeCursor(enc("253402300799999999:" + uuid)); !ok {
		t.Error("the largest cursor time was refused")
	}
}

func TestRevalidatedJSONAnswersNotModifiedForAMatchingTag(t *testing.T) {
	t.Parallel()
	c, rec := contextFor(http.MethodGet, "/", "")
	httpapi.RevalidatedJSON(c, map[string]int{"a": 1})
	tag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"a":1}` || !strings.HasPrefix(tag, `W/"`) || len(tag) != 36 ||
		rec.Header().Get("Cache-Control") != "private, no-cache" || rec.Header().Get("Vary") != "Authorization, Cookie" ||
		rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("got %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	for header, want := range map[string]int{
		tag:                           http.StatusNotModified,
		strings.TrimPrefix(tag, "W/"): http.StatusNotModified,
		`"other", ` + tag:             http.StatusNotModified,
		"*":                           http.StatusNotModified,
		`"other"`:                     http.StatusOK,
	} {
		c, rec := contextFor(http.MethodGet, "/", "")
		c.Request.Header.Set("If-None-Match", header)
		httpapi.RevalidatedJSON(c, map[string]int{"a": 1})
		if rec.Code != want || rec.Header().Get("ETag") != tag {
			t.Errorf("%q answered %d", header, rec.Code)
		}
		if want == http.StatusNotModified && rec.Body.Len() != 0 {
			t.Errorf("%q answered a body", header)
		}
	}
}

func TestRevalidatedJSONAnswers500ForABodyThatCannotBeEncoded(t *testing.T) {
	t.Parallel()
	c, rec := contextFor(http.MethodGet, "/", "")
	httpapi.RevalidatedJSON(c, func() {})
	if got := bodyOf(t, rec); rec.Code != http.StatusInternalServerError || !equalJSON(got, map[string]any{"error": "internal error", "code": "internal"}) || len(c.Errors) != 1 {
		t.Fatalf("got %d %v", rec.Code, got)
	}
}

func TestATagCanBeCheckedBeforeTheBodyIsBuilt(t *testing.T) {
	t.Parallel()
	tag, err := httpapi.TagOf("v1")
	if err != nil {
		t.Fatal(err)
	}
	if other, _ := httpapi.TagOf("v2"); other == tag {
		t.Error("two values share a tag")
	}
	if _, err := httpapi.TagOf(func() {}); err == nil {
		t.Error("a value that cannot be encoded has a tag")
	}
	for header, want := range map[string]bool{tag: true, `"other"`: false, "": false} {
		c, rec := contextFor(http.MethodGet, "/", "")
		c.Request.Header.Set("If-None-Match", header)
		if got := httpapi.NotModified(c, tag); got != want || (rec.Code == http.StatusNotModified) != want || (rec.Header().Get("ETag") == tag) != want {
			t.Errorf("%q: %v, answered %d %v", header, got, rec.Code, rec.Header())
		}
	}
	c, rec := contextFor(http.MethodGet, "/", "")
	httpapi.TaggedJSON(c, tag, map[string]int{"a": 1})
	if rec.Code != http.StatusOK || rec.Body.String() != `{"a":1}` || rec.Header().Get("ETag") != tag || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("got %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	c, rec = contextFor(http.MethodGet, "/", "")
	httpapi.TaggedJSON(c, tag, func() {})
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("ETag") != "" {
		t.Errorf("a body that cannot be encoded answers %d %v", rec.Code, rec.Header())
	}
}

func base64URL(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestDecodeOptionalBodyLetsAnEmptyBodyThroughAndDecodesTheRest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body  string
		ok    bool
		count int
	}{{"", true, 0}, {`{"count":3}`, true, 3}, {`{"count":`, false, 0}, {`{"other":1}`, false, 0}} {
		c, rec := contextFor(http.MethodPost, "/", tc.body)
		var dst payload
		if ok := httpapi.DecodeOptionalBody(c, &dst, 48); ok != tc.ok || dst.Count != tc.count || (!ok && rec.Code != http.StatusBadRequest) {
			t.Errorf("%q: ok = %v, count = %d, status = %d", tc.body, ok, dst.Count, rec.Code)
		}
	}
}
