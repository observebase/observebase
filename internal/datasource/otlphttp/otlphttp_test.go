package otlphttp_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/otlphttp"
)

func TestNewRefusesEveryUnsafeSetting(t *testing.T) {
	t.Parallel()
	const good = "https://tempo.example/base/"
	secret := datasource.NewSecret("s")
	cases := []struct {
		opts otlphttp.Options
		want string
	}{
		{otlphttp.Options{URL: "::"}, "tempo: invalid url"},
		{otlphttp.Options{URL: "ftp://tempo.example"}, "tempo: url scheme must be http or https"},
		{otlphttp.Options{URL: "http://"}, "tempo: url requires a host"},
		{otlphttp.Options{URL: "http://user@tempo.example"}, "tempo: url must not contain user info"},
		{otlphttp.Options{URL: "http://tempo.example?x=1"}, "tempo: url must not contain a query or fragment"},
		{otlphttp.Options{URL: "http://tempo.example?"}, "tempo: url must not contain a query or fragment"},
		{otlphttp.Options{URL: "http://tempo.example#"}, "tempo: url must not contain a query or fragment"},
		{otlphttp.Options{URL: good, MaxResponseBytes: -1}, "tempo: max response bytes must not be negative"},
		{otlphttp.Options{URL: good, MaxResponseBytes: 1<<30 + 1}, "tempo: max response bytes must not exceed 1073741824"},
		{otlphttp.Options{URL: good, Limits: datasource.Limits{Timeout: -1}}, "tempo: limit timeout must be positive"},
		{otlphttp.Options{URL: good, BasicAuthPassword: secret}, "tempo: basic auth password requires a user"},
		{otlphttp.Options{URL: good, BasicAuthUser: "u", BearerToken: secret}, "tempo: basic auth and bearer token are mutually exclusive"},
		{otlphttp.Options{URL: good, Headers: map[string]string{"Bad Name": "v"}}, "tempo: invalid header"},
		{otlphttp.Options{URL: good, Headers: map[string]string{"X-A": "a\nb"}}, "tempo: invalid header"},
		{otlphttp.Options{URL: good, Headers: map[string]string{"authorization": "x"}}, "tempo: the Authorization header is set through basic auth or bearer token"},
		{otlphttp.Options{URL: good, Headers: map[string]string{"content-length": "1"}}, "tempo: the Content-Length header is managed by the datasource"},
		{otlphttp.Options{URL: good, Headers: map[string]string{"HOST": "x"}}, "tempo: the Host header is managed by the datasource"},
	}
	for _, tc := range cases {
		_, err := otlphttp.New("tempo", tc.opts)
		var configErr *datasource.ConfigError
		if err == nil || err.Error() != tc.want || (!errors.As(err, &configErr) && !strings.Contains(tc.want, "limit")) {
			t.Errorf("%+v: got %v, want %q", tc.opts, err, tc.want)
		}
	}
	c, err := otlphttp.New("tempo", otlphttp.Options{URL: good})
	if err != nil {
		t.Fatal(err)
	}
	got := c.Options()
	if got.MaxResponseBytes != 64<<20 || got.Limits != datasource.DefaultLimits {
		t.Fatalf("defaults: %+v", got)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func newClient(t *testing.T, opts otlphttp.Options, handler http.HandlerFunc) *otlphttp.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	opts.URL = srv.URL + "/tempo/"
	c, err := otlphttp.New("tempo", opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestFetchSendsTheConfiguredCredentialsAndHeaders(t *testing.T) {
	t.Parallel()
	cases := []struct {
		opts otlphttp.Options
		auth string
	}{
		{otlphttp.Options{Headers: map[string]string{"X-Scope-OrgID": "team"}}, ""},
		{otlphttp.Options{BasicAuthUser: "u", BasicAuthPassword: datasource.NewSecret("p")}, "Basic dTpw"},
		{otlphttp.Options{BearerToken: datasource.NewSecret("tok")}, "Bearer tok"},
	}
	for _, tc := range cases {
		var seen *http.Request
		c := newClient(t, tc.opts, func(w http.ResponseWriter, r *http.Request) {
			seen = r.Clone(r.Context())
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
		status, body, err := c.Fetch(t.Context(), "/api/search", url.Values{"q": {"a b"}, "limit": {"2"}})
		if err != nil || status != http.StatusTeapot || string(body) != `{"ok":true}` {
			t.Fatalf("got %d %s %v", status, body, err)
		}
		if seen.URL.Path != "/tempo/api/search" || seen.URL.RawQuery != "limit=2&q=a+b" || seen.Header.Get("Accept") != "application/json" || seen.Header.Get("Authorization") != tc.auth {
			t.Errorf("request %s %v", seen.URL, seen.Header)
		}
		if v, ok := tc.opts.Headers["X-Scope-OrgID"]; ok && seen.Header.Get("X-Scope-OrgID") != v {
			t.Errorf("header missing: %v", seen.Header)
		}
	}
}

func TestFetchWithoutParametersSendsNoQuery(t *testing.T) {
	t.Parallel()
	var raw string
	c := newClient(t, otlphttp.Options{}, func(w http.ResponseWriter, r *http.Request) { raw = r.URL.RequestURI() })
	if _, _, err := c.Fetch(t.Context(), "/ready", nil); err != nil || raw != "/tempo/ready" {
		t.Fatalf("got %q %v", raw, err)
	}
}

func TestFetchNeverFollowsARedirect(t *testing.T) {
	t.Parallel()
	supplied := &http.Client{}
	c := newClient(t, otlphttp.Options{HTTPClient: supplied}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	status, _, err := c.Fetch(t.Context(), "/api", nil)
	if err != nil || status != http.StatusFound || supplied.CheckRedirect != nil {
		t.Fatalf("got %d %v", status, err)
	}
}

func TestFetchRefusesAResponseOverTheLimit(t *testing.T) {
	t.Parallel()
	c := newClient(t, otlphttp.Options{MaxResponseBytes: 4}, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("12345")) })
	_, _, err := c.Fetch(t.Context(), "/api", nil)
	if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != "query limit exceeded: response larger than 4 bytes" {
		t.Fatalf("got %v", err)
	}
	c = newClient(t, otlphttp.Options{MaxResponseBytes: 4}, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("1234")) })
	if _, body, err := c.Fetch(t.Context(), "/api", nil); err != nil || string(body) != "1234" {
		t.Fatalf("got %s %v", body, err)
	}
}

func TestFetchFailuresAreFixedTextsWithoutTheAddress(t *testing.T) {
	t.Parallel()
	truncated := newClient(t, otlphttp.Options{}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("partial"))
	})
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	closed, err := otlphttp.New("tempo", otlphttp.Options{URL: gone.URL})
	if err != nil {
		t.Fatal(err)
	}
	for name, fetch := range map[string]func() error{
		"truncated body": func() error { _, _, err := truncated.Fetch(t.Context(), "/api", nil); return err },
		"refused":        func() error { _, _, err := closed.Fetch(t.Context(), "/api", nil); return err },
		"bad path":       func() error { _, _, err := closed.Fetch(t.Context(), "/\x00", nil); return err },
	} {
		err := fetch()
		if !errors.Is(err, datasource.ErrUnavailable) || err.Error() != "datasource unavailable: connection failed" {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

const batches = `[
 {"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},
  "scopeSpans":[{"spans":[
   {"traceId":"0102030405060708090A0B0C0D0E0F10","spanId":"AAECAwQFBgc=","parentSpanId":"","name":"late",
    "kind":"SPAN_KIND_SERVER","startTimeUnixNano":"2000000000","endTimeUnixNano":"1000000000",
    "status":{"code":"STATUS_CODE_ERROR","message":"boom"},
    "attributes":[{"key":"s","value":{"stringValue":"x"}},{"key":"b","value":{"boolValue":true}},
     {"key":"i","value":{"intValue":"42"}},{"key":"d","value":{"doubleValue":1.5}},{"key":"y","value":{"bytesValue":"AQI="}},
     {"key":"a","value":{"arrayValue":{"values":[{"intValue":1},{"stringValue":"z"}]}}},
     {"key":"k","value":{"kvlistValue":{"values":[{"key":"n","value":{}}]}}},
     {"key":"bad","value":{"intValue":"NaN"}}],
    "events":[{"timeUnixNano":"1500000000","name":"retry","attributes":[{"key":"n","value":{"intValue":2}}]}],
    "links":[{"traceId":"0102030405060708","spanId":"0000000000000002"}]},
   {"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"00000000000000ff","parentSpanId":"0001020304050607","name":"early",
    "kind":3,"startTimeUnixNano":1000000000,"endTimeUnixNano":1250000000,"status":{"code":1}}
  ]}]},
 {"resource":{"attributes":[]},"scopeSpans":[{"spans":[
   {"traceId":"","spanId":"00000000000000aa","name":"orphan","startTimeUnixNano":"1000000000","endTimeUnixNano":"1000000000"}]}]}
]`

func TestRowsFlattenSpansInStartOrderWithPlainAttributes(t *testing.T) {
	t.Parallel()
	var in []otlphttp.ResourceSpans
	if err := json.Unmarshal([]byte(batches), &in); err != nil {
		t.Fatal(err)
	}
	rows, err := otlphttp.Rows(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows", len(rows))
	}
	checkout := map[string]any{"service.name": "checkout"}
	at := func(s int64) time.Time { return time.Unix(s, 0).UTC() }
	want := []otlphttp.Row{
		{SpanID: "00000000000000aa", Name: "orphan", Start: at(1), Status: "Unset", Attributes: "{}", Resource: "{}", Kind: "Unspecified",
			Events: "[]", Links: "[]", Attrs: map[string]any{}, Res: map[string]any{}},
		{TraceID: "0102030405060708090a0b0c0d0e0f10", SpanID: "00000000000000ff", ParentID: "0001020304050607", Name: "early", Service: "checkout",
			Start: at(1), Duration: 250000000, Status: "Ok", Attributes: "{}", Resource: `{"service.name":"checkout"}`, Kind: "Client",
			Events: "[]", Links: "[]", Attrs: map[string]any{}, Res: checkout},
		{TraceID: "0102030405060708090a0b0c0d0e0f10", SpanID: "0001020304050607", Name: "late", Service: "checkout",
			Start: at(2), Status: "Error", StatusMessage: "boom", Kind: "Server",
			Attributes: `{"a":[1,"z"],"b":true,"bad":"NaN","d":1.5,"i":42,"k":{"n":null},"s":"x","y":"AQI="}`,
			Resource:   `{"service.name":"checkout"}`,
			Events:     `[{"time_ms":1500,"name":"retry","attributes":{"n":2}}]`,
			Links:      `[{"trace_id":"0102030405060708","span_id":"0000000000000002","attributes":{}}]`,
			Attrs: map[string]any{"s": "x", "b": true, "i": json.Number("42"), "d": json.Number("1.5"), "y": "AQI=",
				"a": []any{json.Number("1"), "z"}, "k": map[string]any{"n": nil}, "bad": "NaN"},
			Res: checkout},
	}
	for i := range want {
		if !reflect.DeepEqual(rows[i], want[i]) {
			t.Errorf("row %d:\n got %+v\nwant %+v", i, rows[i], want[i])
		}
	}

	frame := otlphttp.Frame(rows)
	names := make([]string, len(frame.Fields))
	for i, f := range frame.Fields {
		names[i] = f.Name
		if len(f.Values) != 3 {
			t.Errorf("%s has %d values", f.Name, len(f.Values))
		}
	}
	if strings.Join(names, ",") != "TraceId,SpanId,ParentSpanId,SpanName,ServiceName,StartTime,Duration,StatusCode,StatusMessage,SpanAttributes,ResourceAttributes,SpanKind,SpanEvents,SpanLinks" {
		t.Fatalf("columns %v", names)
	}
	if frame.Fields[5].Type != datasource.FieldTime || frame.Fields[6].Type != datasource.FieldNumber || frame.Fields[1].Values[2] != "0001020304050607" || frame.Fields[6].Values[1] != int64(250000000) {
		t.Fatalf("frame %+v", frame.Fields)
	}
	if got := otlphttp.Frame(nil); len(got.Fields) != 14 || len(got.Fields[0].Values) != 0 {
		t.Fatalf("empty frame %+v", got)
	}
}

func TestAnUnreadableSpanFailsTheWholeBatch(t *testing.T) {
	t.Parallel()
	for name, span := range map[string]string{
		"no span id":     `{"traceId":"0102030405060708"}`,
		"bad trace id":   `{"traceId":"!!","spanId":"0000000000000001"}`,
		"bad parent id":  `{"spanId":"0000000000000001","parentSpanId":"!!"}`,
		"bad link trace": `{"spanId":"0000000000000001","links":[{"traceId":"!!"}]}`,
		"bad link span":  `{"spanId":"0000000000000001","links":[{"spanId":"!!"}]}`,
	} {
		var in []otlphttp.ResourceSpans
		if err := json.Unmarshal([]byte(`[{"scopeSpans":[{"spans":[`+span+`]}]}]`), &in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := otlphttp.Rows(in); err == nil || err.Error() != "datasource unavailable: upstream returned an unreadable result" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	var n otlphttp.UnixNanos
	if err := json.Unmarshal([]byte(`"soon"`), &n); err == nil {
		t.Error("a non-numeric time was read")
	}
}

func TestTraceIDOfAcceptsAQuotedHexID(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		" 0102030405060708090A0B0C0D0E0F10 ": "0102030405060708090a0b0c0d0e0f10",
		`"0102030405060708"`:                 "0102030405060708",
		"`0102030405060708`":                 "0102030405060708",
		`"0102030405060708`:                  "",
		"service.name = x":                   "",
		`""`:                                 "",
	} {
		got, ok := otlphttp.TraceIDOf(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
}
