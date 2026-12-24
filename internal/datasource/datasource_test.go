package datasource_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/egress"
)

var t0 = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

func countNewConnections(t *testing.T, transport http.RoundTripper, concurrency, rounds int) int {
	t.Helper()
	var mu sync.Mutex
	opened := 0
	arrived := 0
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		arrived++
		if arrived == concurrency {
			close(release)
		}
		gate := release
		mu.Unlock()
		<-gate
		_, _ = io.WriteString(w, "ok")
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			mu.Lock()
			opened++
			mu.Unlock()
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: transport}
	for range rounds {
		mu.Lock()
		arrived, release = 0, make(chan struct{})
		mu.Unlock()
		var wg sync.WaitGroup
		for range concurrency {
			wg.Go(func() {
				resp, err := client.Get(srv.URL)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			})
		}
		wg.Wait()
	}
	mu.Lock()
	defer mu.Unlock()
	return opened
}

func TestNewHTTPTransportKeepsConnectionsOfConcurrentCalls(t *testing.T) {
	t.Parallel()
	const concurrency, rounds = 32, 3
	kept := datasource.NewHTTPTransport(nil)
	t.Cleanup(kept.CloseIdleConnections)
	if got := countNewConnections(t, kept, concurrency, rounds); got != concurrency {
		t.Fatalf("%d rounds of %d concurrent calls opened %d connections, want %d", rounds, concurrency, got, concurrency)
	}
	stock := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(stock.CloseIdleConnections)
	if got := countNewConnections(t, stock, concurrency, rounds); got <= concurrency {
		t.Fatalf("the stock transport opened only %d connections; the check no longer tells the transports apart", got)
	}
}

func TestTheDatasourceTransportIgnoresTheEnvironmentsProxy(t *testing.T) {
	t.Parallel()
	if transport := datasource.NewHTTPTransport(nil); transport.Proxy != nil {
		t.Fatal("a proxy from the environment would see the target before the server checks it")
	}
}

func TestAProxyFailureIsReadAsOneAndNotAsTheDatasources(t *testing.T) {
	t.Parallel()
	proxy, err := egress.ParseProxy("http://user:hunter2@127.0.0.1:1", "")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: datasource.NewHTTPTransport(egress.NewDialer(proxy, egress.PrivateTargets{}, slog.New(slog.DiscardHandler)))}
	resp, err := client.Get("http://203.0.113.10/")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a dead proxy answered")
	}
	message, detail, kind := datasource.Reason(datasource.TransportError(t.Context(), err))
	if message != "The server could not connect through its outbound proxy" || detail != "the outbound proxy did not answer" || kind != datasource.FailureConfiguration {
		t.Fatalf("got %q %q %q", message, detail, kind)
	}
}

func TestARefusedPrivateAddressTellsWhoCanAllowIt(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: datasource.NewHTTPTransport(egress.NewDialer(nil, egress.PrivateTargets{Limited: true}, slog.New(slog.DiscardHandler)))}
	resp, err := client.Get("http://10.0.0.1/")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a private address answered")
	}
	err = datasource.TransportError(t.Context(), err)
	message, _, kind := datasource.Reason(err)
	if !errors.Is(err, datasource.ErrPrivateAddress) || message != "The address is private, so a Superuser must save this datasource" || kind != datasource.FailureConfiguration {
		t.Fatalf("got %v, %q %q", err, message, kind)
	}
}

func TestNamesAddressFindsHostsAndIPs(t *testing.T) {
	t.Parallel()
	for msg, want := range map[string]bool{
		"dial tcp 10.0.0.1:9000: refused":   true,
		"lookup [fe80::1%eth0]:80":          true,
		"connect to fe80::1 failed":         true,
		"connect to ::1 failed":             true,
		"lookup [fe80::1%eth0] failed":      true,
		"dial [::1]:9200: refused":          true,
		"listening on :9000":                false,
		"clickhouse.internal:9000 is down":  true,
		"code: 516, message: bad password.": false,
		"took 1.5s at 12:30":                false,
		"version 2.4.1":                     false,
		"retrying ...":                      false,
	} {
		if got := datasource.NamesAddress(msg); got != want {
			t.Errorf("%q: got %v", msg, got)
		}
	}
}

func TestTimeRangeValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		r    datasource.TimeRange
		want string
	}{
		{datasource.TimeRange{From: t0, To: t0.Add(time.Second)}, ""},
		{datasource.TimeRange{To: t0}, "invalid query: time range requires from and to"},
		{datasource.TimeRange{From: time.Date(0, 12, 31, 0, 0, 0, 0, time.UTC), To: t0}, "invalid query: time range years must be between 1 and 9999"},
		{datasource.TimeRange{From: t0, To: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, "invalid query: time range years must be between 1 and 9999"},
		{datasource.TimeRange{From: t0, To: t0}, "invalid query: time range from must be before to"},
	} {
		err := tc.r.Validate()
		if (err == nil) != (tc.want == "") || (err != nil && (err.Error() != tc.want || !errors.Is(err, datasource.ErrInvalidQuery))) {
			t.Errorf("%v: got %v", tc.r, err)
		}
	}
}

func TestDiscoverLimitsAndFamilies(t *testing.T) {
	t.Parallel()
	for in, want := range map[int]int{-1: 200, 0: 200, 5: 5, 1000: 1000, 1001: 1000} {
		if got := (datasource.DiscoverRequest{Limit: in}).EffectiveLimit(); got != want {
			t.Errorf("%d: got %d", in, got)
		}
	}
	for name, want := range map[string]bool{"up": true, "go_gc": true, "process_cpu": true, "promhttp_x": true, "scrape_duration": true, "http_up": false} {
		if datasource.IsRuntimeFamily(name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
	for typ, want := range map[string][]string{
		"counter":        {"x", "x_total", "x_created"},
		"histogram":      {"x", "x_bucket", "x_sum", "x_count", "x_created"},
		"gaugehistogram": {"x", "x_bucket", "x_gsum", "x_gcount"},
		"summary":        {"x", "x_sum", "x_count", "x_created"},
		"gauge":          {"x"},
	} {
		if got := (datasource.Family{Name: "x", Type: typ}).SeriesNames(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v", typ, got)
		}
	}
	var seen string
	datasource.Query{}.Expanded("ignored")
	datasource.Query{OnExpanded: func(text string) { seen = text }}.Expanded("up")
	if seen != "up" {
		t.Fatalf("got %q", seen)
	}
}

func TestAPinnedClockOverridesNow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	if _, ok := datasource.PinnedNow(ctx); ok {
		t.Fatal("an unpinned context reads as pinned")
	}
	if _, ok := datasource.PinnedNow(datasource.WithNow(ctx, time.Time{})); ok {
		t.Fatal("a zero time reads as pinned")
	}
	if got := datasource.Now(datasource.WithNow(ctx, t0)); !got.Equal(t0) {
		t.Fatalf("got %v", got)
	}
	before := time.Now()
	if got := datasource.Now(ctx); got.Before(before) {
		t.Fatalf("got %v", got)
	}
}

func TestQuantilesReadTheExactPositionClickHouseReads(t *testing.T) {
	t.Parallel()
	sorted := []int64{10, 20, 30, 40}
	for q, want := range map[float64]int64{0: 10, 0.5: 30, 0.74: 30, 0.75: 40, 0.99: 40, 1: 40, -1: 10} {
		if got := datasource.ExactQuantile(sorted, q); got != want {
			t.Errorf("q=%v: got %d", q, got)
		}
	}
	if datasource.ExactQuantile(nil, 0.5) != 0 {
		t.Error("an empty list has a quantile")
	}
	ms := int64(time.Millisecond)
	spans := []datasource.SpanDuration{
		{Group: "b", Grouped: true, Nanos: 4 * ms, Error: true},
		{Group: "a", Grouped: true, Nanos: 2 * ms},
		{Group: "b", Grouped: true, Nanos: 2 * ms},
		{Group: "c", Grouped: true, Nanos: 8 * ms},
		{Nanos: 6 * ms, Error: true},
	}
	window, groups, truncated := datasource.FoldDurations(spans, true, 2)
	wantWindow := datasource.DurationQuantiles{Spans: 5, Errors: 2, P50: 4, P95: 8, P99: 8}
	wantGroups := []datasource.DurationQuantiles{
		{Value: "b", Spans: 2, Errors: 1, P50: 4, P95: 4, P99: 4},
		{Value: "a", Spans: 1, P50: 2, P95: 2, P99: 2},
	}
	if window != wantWindow || !reflect.DeepEqual(groups, wantGroups) || !truncated {
		t.Fatalf("got %+v %+v %v", window, groups, truncated)
	}
	if _, groups, truncated := datasource.FoldDurations(spans, false, 0); groups != nil || truncated {
		t.Fatalf("ungrouped: %+v %v", groups, truncated)
	}
	if _, groups, truncated := datasource.FoldDurations(spans, true, 0); len(groups) != 3 || truncated {
		t.Fatalf("no group cap: %+v %v", groups, truncated)
	}
	if window, _, _ := datasource.FoldDurations(nil, true, 1); window != (datasource.DurationQuantiles{}) {
		t.Fatalf("no spans: %+v", window)
	}
}

func TestErrorKindsAndTexts(t *testing.T) {
	t.Parallel()
	refined := map[error]error{
		datasource.ErrNotReadOnly: datasource.ErrForbiddenQuery, datasource.ErrAuthFailed: datasource.ErrUnavailable,
		datasource.ErrIsOpenSearch: datasource.ErrInvalidQuery, datasource.ErrRangeTooLong: datasource.ErrLimitExceeded,
	}
	for kind, parent := range refined {
		if !errors.Is(kind, parent) || kind.Error() != parent.Error() || errors.Is(parent, kind) {
			t.Errorf("%v does not refine %v", kind, parent)
		}
	}
	if !errors.Is(datasource.ErrIsOpenSearch, datasource.ErrWrongFlavor) {
		t.Error("a refinement of a refinement lost its parent")
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{datasource.Errorf(datasource.ErrTimeout, "after %ds", 3), "query timed out: after 3s"},
		{datasource.Errorf(datasource.ErrTimeout, "query timed out after 3s"), "query timed out after 3s"},
		{datasource.Errorf(nil, "x"), "datasource unavailable: x"},
		{datasource.ErrorfStatus(nil, 503, "busy"), "datasource unavailable: busy"},
		{&datasource.UpstreamError{Message: "bare"}, "bare"},
		{datasource.ConfigErrorf("bad %s", "url"), "bad url"},
	} {
		if tc.err.Error() != tc.want {
			t.Errorf("got %q, want %q", tc.err, tc.want)
		}
	}
	var ue *datasource.UpstreamError
	if err := datasource.ErrorfStatus(datasource.ErrAuthFailed, 401, "no"); !errors.As(err, &ue) || ue.Status != 401 || !errors.Is(err, datasource.ErrUnavailable) {
		t.Fatalf("got %#v", err)
	}
	for err, want := range map[error]bool{
		datasource.Unreadable(): true, datasource.Errorf(datasource.ErrTimeout, "x"): true, context.Canceled: true,
		datasource.Errorf(datasource.ErrInvalidQuery, "x"): false, errors.New("x"): false,
	} {
		if datasource.IsTransient(err) != want {
			t.Errorf("%v: want %v", err, want)
		}
	}
	if datasource.MessageOf(datasource.Errorf(datasource.ErrTimeout, "slow")) != "slow" || datasource.MessageOf(errors.New("plain")) != "plain" {
		t.Error("MessageOf")
	}
}

func TestContextErrorNamesTheTimeoutOrTheCancel(t *testing.T) {
	t.Parallel()
	expired, cancel := context.WithDeadline(t.Context(), t0)
	defer cancel()
	canceled, stop := context.WithCancel(t.Context())
	stop()
	for _, tc := range []struct {
		ctx     context.Context
		err     error
		timeout time.Duration
		want    error
	}{
		{expired, nil, 0, datasource.Errorf(datasource.ErrTimeout, "query timed out")},
		{expired, nil, 1234 * time.Millisecond, datasource.Errorf(datasource.ErrTimeout, "query timed out after 1.2s")},
		{expired, nil, 50 * time.Millisecond, datasource.Errorf(datasource.ErrTimeout, "query timed out after 50ms")},
		{t.Context(), context.DeadlineExceeded, 30 * time.Second, datasource.Errorf(datasource.ErrTimeout, "query timed out after 30s")},
		{canceled, nil, 0, context.Canceled},
		{t.Context(), fmt.Errorf("read: %w", context.Canceled), 0, context.Canceled},
		{t.Context(), errors.New("reset"), 0, nil},
	} {
		if got := datasource.ContextError(tc.ctx, tc.err, tc.timeout); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("got %v, want %v", got, tc.want)
		}
	}
}

func TestTransportErrorReportsTheBoundTimeoutOnlyWhenItIsTheLimit(t *testing.T) {
	t.Parallel()
	bounded, cancel := datasource.Bound(t.Context(), time.Hour)
	defer cancel()
	if err := datasource.TransportError(bounded, context.DeadlineExceeded); err.Error() != "query timed out after 1h0m0s" {
		t.Fatalf("got %v", err)
	}
	parent, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	tighter, cancel2 := datasource.Bound(parent, time.Hour)
	defer cancel2()
	if err := datasource.TransportError(tighter, context.DeadlineExceeded); err.Error() != "query timed out" {
		t.Fatalf("got %v", err)
	}
	if err := datasource.TransportError(t.Context(), errors.New("dial tcp 10.0.0.1:1: refused")); err.Error() != "datasource unavailable: connection failed" {
		t.Fatalf("got %v", err)
	}
}

func TestUpstreamTextKeepsOnlyABoundedMessage(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`{"message":"bad query"}`:       "bad query",
		`{"error":"parse error"}`:       "parse error",
		`{"message":"","error":"e"}`:    "e",
		"  plain text \n":               "plain text",
		strings.Repeat("a", 600):        strings.Repeat("a", 512),
		strings.Repeat("a", 511) + "é…": strings.Repeat("a", 511),
	} {
		if got := datasource.UpstreamText([]byte(raw)); got != want {
			t.Errorf("%.20q: got %.20q", raw, got)
		}
	}
	if datasource.Unreadable().Error() != "datasource unavailable: upstream returned an unreadable result" {
		t.Fatal("Unreadable text changed")
	}
}

func TestValuesAreFilteredSortedDedupedAndCut(t *testing.T) {
	t.Parallel()
	kept, cut := datasource.FilterSortLimit([]string{"Beta", "alpha", "beta", "Beta", "gamma"}, "BET", 5)
	if !reflect.DeepEqual(kept, []string{"Beta", "beta"}) || cut {
		t.Fatalf("got %v %v", kept, cut)
	}
	kept, cut = datasource.FilterSortLimit([]string{"c", "b", "a"}, "", 2)
	if !reflect.DeepEqual(kept, []string{"a", "b"}) || !cut {
		t.Fatalf("got %v %v", kept, cut)
	}
	for _, tc := range [][3]int{{-1, 5, 0}, {3, 5, 3}, {9, 5, 5}} {
		if got := datasource.Clamp(tc[0], tc[1]); got != tc[2] {
			t.Errorf("Clamp(%d, %d) = %d", tc[0], tc[1], got)
		}
	}
	r := datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
	for minimum, want := range map[time.Duration]time.Duration{0: 3 * time.Second, 10 * time.Second: 10 * time.Second} {
		if got := datasource.InstantInterval(r, minimum); got != want {
			t.Errorf("min %v: got %v", minimum, got)
		}
	}
	if got := datasource.InstantInterval(datasource.TimeRange{From: t0, To: t0.Add(time.Minute)}, 0); got != time.Second {
		t.Errorf("short range: got %v", got)
	}
}

func TestFacetsSortExactFieldsFirstAndTrim(t *testing.T) {
	t.Parallel()
	f := datasource.Facets{Fields: []datasource.FacetField{
		{Name: "z", Cardinality: 1, Values: []datasource.FacetValue{{Value: "b", Count: 1}, {Value: "a", Count: 1}, {Value: "c", Count: 5}}},
		{Name: "y", Exact: true, Cardinality: 9},
		{Name: "x", Cardinality: 1},
		{Name: "w", Exact: true, Cardinality: 2},
	}}
	datasource.SortFacets(&f)
	var names []string
	for _, field := range f.Fields {
		names = append(names, field.Name)
	}
	if strings.Join(names, ",") != "w,y,x,z" || !reflect.DeepEqual(f.Fields[3].Values, []datasource.FacetValue{{Value: "c", Count: 5}, {Value: "a", Count: 1}, {Value: "b", Count: 1}}) {
		t.Fatalf("got %v %v", names, f.Fields[3].Values)
	}
	if datasource.FacetValues(f) != 3 {
		t.Fatal("FacetValues")
	}
	datasource.TrimFacets(&f, 4, 2)
	if f.Truncated || !f.Fields[3].Truncated || len(f.Fields[3].Values) != 2 || f.Fields[0].Truncated {
		t.Fatalf("got %+v", f)
	}
	datasource.TrimFacets(&f, 1, 2)
	if !f.Truncated || len(f.Fields) != 1 {
		t.Fatalf("got %+v", f)
	}
}

func TestFrameMetaMarksAndMerges(t *testing.T) {
	t.Parallel()
	frames := datasource.MarkPartial(nil, "a", "", "a", "b")
	if len(frames) != 1 || frames[0].Fields == nil || !reflect.DeepEqual(*frames[0].Meta, datasource.FrameMeta{Partial: true, Warning: "a; b"}) {
		t.Fatalf("got %+v", frames)
	}
	frames = datasource.MarkPartial(frames, strings.Repeat("x", 1020))
	if frames[0].Meta.Warning != "a; b" {
		t.Fatalf("an over-long warning was kept: %q", frames[0].Meta.Warning)
	}
	if got := datasource.MarkUnapplied(frames, nil); &got[0] != &frames[0] || got[0].Meta.UnappliedFilters != nil {
		t.Fatal("no keys changed the frames")
	}
	frames = datasource.MarkUnapplied(frames, []string{"host", "pod"})
	frames = datasource.MarkUnapplied(frames, []string{"pod", "ns"})
	if !reflect.DeepEqual(frames[0].Meta.UnappliedFilters, []string{"host", "pod", "ns"}) || !frames[0].Meta.Partial {
		t.Fatalf("got %+v", frames[0].Meta)
	}
	if got := datasource.MarkUnapplied(nil, []string{"k"}); len(got) != 1 || !reflect.DeepEqual(got[0].Meta.UnappliedFilters, []string{"k"}) {
		t.Fatalf("got %+v", got)
	}
	merged := datasource.MergeMeta([]datasource.Frame{
		{},
		{Meta: &datasource.FrameMeta{Truncated: true, Warning: "w1", Hint: "h1", RowsTotal: 7, JobsDone: 1, JobsTotal: 2, InspectedBytes: 3, Bytes: 4, UnappliedFilters: []string{"a"}}},
		{Meta: &datasource.FrameMeta{Partial: true, Warning: "w2", Hint: "h2", RowsTotal: 9, JobsDone: 1, JobsTotal: 2, InspectedBytes: 3, Bytes: 4, UnappliedFilters: []string{"a", "b"}}},
	})
	want := datasource.FrameMeta{Truncated: true, Partial: true, Warning: "w1; w2", Hint: "h1", RowsTotal: 7, JobsDone: 2, JobsTotal: 4, InspectedBytes: 6, Bytes: 8, UnappliedFilters: []string{"a", "b"}}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("got %+v", merged)
	}
}

func TestNonFiniteNumbersEncodeAsNull(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal([]any{datasource.Number(1.5), datasource.Number(math.NaN()), datasource.Number(math.Inf(-1))})
	if err != nil || string(raw) != "[1.5,null,null]" {
		t.Fatalf("got %s %v", raw, err)
	}
	if v, ok := datasource.Float(datasource.Number(math.Inf(1))); !ok || !math.IsInf(v, 1) {
		t.Fatal("a non-finite number is not a float")
	}
	if v, ok := datasource.Float(2.0); !ok || v != 2 {
		t.Fatal("a float is not a float")
	}
	if _, ok := datasource.Float("2"); ok {
		t.Fatal("a string is a float")
	}
}

func TestFrameShape(t *testing.T) {
	t.Parallel()
	series := datasource.Frame{Fields: []datasource.Field{
		{Type: datasource.FieldTime, Values: []any{1, 2}},
		{Type: datasource.FieldNumber, Values: []any{1, 2}},
		{Type: datasource.FieldNumber, Values: []any{1, 2}},
	}}
	table := datasource.Frame{Fields: []datasource.Field{{Type: datasource.FieldString, Values: []any{"a", "b", "c"}}}}
	if !series.IsSeries() || table.IsSeries() || (datasource.Frame{Fields: series.Fields[:1]}).IsSeries() {
		t.Fatal("IsSeries")
	}
	if (datasource.Frame{Fields: []datasource.Field{series.Fields[0], table.Fields[0]}}).IsSeries() {
		t.Fatal("a time and string frame is a series")
	}
	if series.Rows() != 2 || (datasource.Frame{}).Rows() != 0 {
		t.Fatal("Rows")
	}
	if datasource.Points([]datasource.Frame{series, table}) != 7 || datasource.FrameRows([]datasource.Frame{series, table}) != 5 {
		t.Fatal("Points or FrameRows")
	}
}

func TestTimeNsRoundTrips(t *testing.T) {
	t.Parallel()
	at := time.Unix(1, 5)
	field := datasource.TimeNsField([]any{at, "not a time"})
	if !reflect.DeepEqual(field, datasource.Field{Name: datasource.TimeNsFieldName, Type: datasource.FieldString, Values: []any{"1000000005", nil}}) {
		t.Fatalf("got %+v", field)
	}
	f := datasource.Frame{Fields: []datasource.Field{{Name: "x"}, field}}
	if ns, ok := datasource.TimeNsOf(f, 0); !ok || ns != 1000000005 {
		t.Fatalf("got %d %v", ns, ok)
	}
	for _, row := range []int{-1, 1, 2} {
		if _, ok := datasource.TimeNsOf(f, row); ok {
			t.Errorf("row %d read", row)
		}
	}
	if _, ok := datasource.TimeNsOf(datasource.Frame{Fields: []datasource.Field{{Name: datasource.TimeNsFieldName, Values: []any{"x"}}}}, 0); ok {
		t.Error("a non-numeric value read")
	}
	if _, ok := datasource.TimeNsOf(datasource.Frame{}, 0); ok {
		t.Error("a frame without the field read")
	}
}

func TestQueriesAreNotedOnlyInAnAuditScope(t *testing.T) {
	t.Parallel()
	r := datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
	datasource.NoteQuery(t.Context(), "prom", "up", r, 3)
	ctx := audit.Open(t.Context(), audit.Scope{})
	datasource.NoteQuery(ctx, "prom", "up", r, 3)
	if got := audit.Noted(ctx); !reflect.DeepEqual(got, []audit.Query{{Datasource: "prom", Text: "up", From: r.From, To: r.To, Rows: 3}}) {
		t.Fatalf("got %+v", got)
	}
}

func TestTraceRequestsDescribeThemselvesAndValidate(t *testing.T) {
	t.Parallel()
	const id = "0123456789abcdef"
	if got := (datasource.TraceLogsRequest{TraceID: id, SpanID: "ab", Service: "api"}).Text(); got != "trace logs "+id+" span ab service api" {
		t.Fatalf("got %q", got)
	}
	if got := (datasource.TraceLogsRequest{TraceID: id}).Text(); got != "trace logs "+id {
		t.Fatalf("got %q", got)
	}
	if got := (datasource.TraceAttributesRequest{IDs: []string{"a", "b"}}).Text(); got != "trace attributes a,b" {
		t.Fatalf("got %q", got)
	}
	r := datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
	for _, tc := range []struct {
		req  datasource.TraceLogsRequest
		want string
	}{
		{datasource.TraceLogsRequest{TraceID: id, SpanID: id, Service: "s", Range: r, Limit: 1}, ""},
		{datasource.TraceLogsRequest{TraceID: "xyz", Range: r, Limit: 1}, "invalid query: trace_id must be 16 or 32 hex characters"},
		{datasource.TraceLogsRequest{TraceID: id, SpanID: id + id, Range: r, Limit: 1}, "invalid query: span_id must be 16 hex characters"},
		{datasource.TraceLogsRequest{TraceID: id, Service: strings.Repeat("s", 201), Range: r, Limit: 1}, "invalid query: service must be at most 200 bytes"},
		{datasource.TraceLogsRequest{TraceID: id, Range: r}, "invalid query: limit must be at least 1"},
		{datasource.TraceLogsRequest{TraceID: id, Limit: 1}, "invalid query: time range requires from and to"},
	} {
		err := tc.req.Validate()
		if (err == nil) != (tc.want == "") || (err != nil && err.Error() != tc.want) {
			t.Errorf("%+v: got %v", tc.req, err)
		}
	}
}

func TestCompareTraceIDsAreValidatedDedupedAndDisjoint(t *testing.T) {
	t.Parallel()
	const a, b = "0123456789ABCDEF", "fedcba9876543210"
	sel, base, err := datasource.CompareTraceIDs([]string{a, strings.ToLower(a)}, []string{b})
	if err != nil || !reflect.DeepEqual(sel, []string{strings.ToLower(a)}) || !reflect.DeepEqual(base, []string{b}) {
		t.Fatalf("got %v %v %v", sel, base, err)
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = a
	}
	for _, tc := range []struct {
		sel, base []string
		want      string
	}{
		{nil, []string{b}, "selected must hold from 1 to 50 trace ids"},
		{many, []string{b}, "selected must hold from 1 to 50 trace ids"},
		{[]string{"zz"}, []string{b}, "selected must hold trace ids of 16 or 32 hex characters"},
		{[]string{a}, nil, "baseline must hold from 1 to 150 trace ids"},
		{[]string{a}, []string{strings.ToLower(a)}, "a trace id cannot be in both selected and baseline"},
	} {
		if _, _, err := datasource.CompareTraceIDs(tc.sel, tc.base); err == nil || err.Error() != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestSpanNamesAndJSON(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{"1": "Internal", "SPAN_KIND_SERVER": "Server", "client": "Client", "4": "Producer", "CONSUMER": "Consumer", "": "Unspecified"} {
		if got := datasource.SpanKindName(raw); got != want {
			t.Errorf("kind %q: got %q", raw, got)
		}
	}
	for raw, want := range map[string]string{"1": "Ok", "STATUS_CODE_ERROR": "Error", "2": "Error", "0": "Unset"} {
		if got := datasource.SpanStatusName(raw); got != want {
			t.Errorf("status %q: got %q", raw, got)
		}
	}
	for code, want := range map[string]bool{"Error": true, "STATUS_CODE_ERROR": true, "2": true, "ok": false} {
		if datasource.IsErrorStatus(code) != want {
			t.Errorf("IsErrorStatus(%q)", code)
		}
	}
	events, err := datasource.SpanEventsJSON([]datasource.SpanEvent{{TimeMS: 1, Name: "e"}})
	if err != nil || events != `[{"time_ms":1,"name":"e","attributes":{}}]` {
		t.Fatalf("got %s %v", events, err)
	}
	links, err := datasource.SpanLinksJSON([]datasource.SpanLink{{TraceID: "t", SpanID: "s"}})
	if err != nil || links != `[{"trace_id":"t","span_id":"s","attributes":{}}]` {
		t.Fatalf("got %s %v", links, err)
	}
	if e, _ := datasource.SpanEventsJSON(nil); e != "[]" {
		t.Fatal("no events")
	}
	if l, _ := datasource.SpanLinksJSON(nil); l != "[]" {
		t.Fatal("no links")
	}
	if _, err := datasource.SpanEventsJSON([]datasource.SpanEvent{{Attributes: map[string]any{"f": func() {}}}}); err == nil {
		t.Fatal("an unencodable attribute was encoded")
	}
}

type signalled struct{ datasource.Datasource }

func (signalled) Signals() []string { return []string{"custom"} }

func TestADatasourcesSignalsAreItsOwnOrItsTypes(t *testing.T) {
	t.Parallel()
	plain := datasource.NewUnavailable("tempo", nil)
	if got := datasource.SignalsOf(plain); !reflect.DeepEqual(got, []string{"traces"}) {
		t.Fatalf("got %v", got)
	}
	if got := datasource.SignalsOf(signalled{plain}); !reflect.DeepEqual(got, []string{"custom"}) {
		t.Fatalf("got %v", got)
	}
	for _, tc := range []struct{ typ, requested, want, err string }{
		{"clickhouse", "", "logs", ""},
		{"clickhouse", "traces", "traces", ""},
		{"loki", "traces", "", "invalid query: loki datasources hold logs, not traces"},
		{"other", "", "", "invalid query: other datasources hold no services"},
	} {
		got, err := datasource.ResolveServiceSignal(tc.typ, tc.requested)
		if got != tc.want || (err == nil) != (tc.err == "") || (err != nil && err.Error() != tc.err) {
			t.Errorf("%+v: got %q %v", tc, got, err)
		}
	}
}

func TestAnUnavailableDatasourceAnswersEveryCallWithItsError(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	ds := datasource.NewUnavailable("loki", boom)
	ctx := t.Context()
	_, discoverErr := ds.Discover(ctx, datasource.DiscoverRequest{})
	_, lintErr := ds.Lint(ctx, "")
	_, valuesErr := ds.VariableValues(ctx, datasource.Query{}, datasource.TimeRange{})
	_, rangeErr := ds.QueryRange(ctx, datasource.Query{}, datasource.TimeRange{}, time.Second)
	_, instantErr := ds.QueryInstant(ctx, datasource.Query{}, datasource.TimeRange{})
	for _, err := range []error{ds.CheckHealth(ctx), discoverErr, lintErr, valuesErr, rangeErr, instantErr} {
		if !errors.Is(err, boom) {
			t.Errorf("got %v", err)
		}
	}
	if ds.Type() != "loki" || ds.Close() != nil {
		t.Fatal("Type or Close")
	}
}

func TestPagingCursorsRoundTripOnlyWithinTheirQuery(t *testing.T) {
	t.Parallel()
	scope := datasource.CursorScope("prom", "up")
	if len(scope) != 16 || scope == datasource.CursorScope("prom", "down") || scope != datasource.CursorScope("prom", "up") {
		t.Fatalf("scope %q", scope)
	}
	c := datasource.PageCursor{Scope: scope, Page: 2, FromNs: 1, ToNs: 2, EndNs: 3, Seen: []string{"a"}, Sort: "-Duration"}
	got, err := datasource.DecodeCursor(datasource.EncodeCursor(c), scope)
	if err != nil || !reflect.DeepEqual(*got, c) {
		t.Fatalf("got %+v %v", got, err)
	}
	enc := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	for raw, want := range map[string]string{
		strings.Repeat("a", 2049):              "invalid query: cursor is not readable",
		"!!":                                   "invalid query: cursor is not readable",
		enc("text"):                            "invalid query: cursor is not readable",
		enc(map[string]any{"v": 2, "page": 1}): "invalid query: cursor is not readable",
		enc(map[string]any{"v": 1, "page": 0}): "invalid query: cursor is not readable",
		enc(map[string]any{"v": 1, "page": 1}): "invalid query: cursor does not belong to this query",
		datasource.EncodeCursor(datasource.PageCursor{Scope: "other", Page: 1}): "invalid query: cursor does not belong to this query",
	} {
		if _, err := datasource.DecodeCursor(raw, scope); err == nil || err.Error() != want {
			t.Errorf("%.20q: got %v, want %q", raw, err, want)
		}
	}
	if datasource.RowFingerprint(map[string]string{"a": "1", "b": "2"}, "line") != datasource.RowFingerprint(map[string]string{"b": "2", "a": "1"}, "line") {
		t.Fatal("the fingerprint depends on label order")
	}
	for _, tc := range []struct {
		page, size, rows int
		next             bool
		total            int64
		rel              datasource.TotalRelation
	}{{1, 50, 10, false, 10, datasource.TotalExact}, {3, 50, 50, true, 150, datasource.TotalAtLeast}} {
		if total, rel := datasource.PageTotal(tc.page, tc.size, tc.rows, tc.next); total != tc.total || rel != tc.rel {
			t.Errorf("%+v: got %d %s", tc, total, rel)
		}
	}
	for text, want := range map[string]*datasource.PageSort{
		"Duration":  {Column: "Duration"},
		"-start_at": {Column: "start_at", Descending: true},
	} {
		if got, err := datasource.ParsePageSort(text); err != nil || *got != *want {
			t.Errorf("%q: got %+v %v", text, got, err)
		}
	}
	for _, bad := range []string{"", "-", "--x", "1x", "a b", strings.Repeat("a", 65)} {
		if _, err := datasource.ParsePageSort(bad); err == nil || err.Error() != "invalid query: "+datasource.SortRule {
			t.Errorf("%q: got %v", bad, err)
		}
	}
}

func TestVolumeRequestCountsItsOwnRangeUnlessNarrowed(t *testing.T) {
	t.Parallel()
	r := datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
	narrow := datasource.TimeRange{From: t0, To: t0.Add(time.Minute)}
	if (datasource.VolumeRequest{Range: r}).CountedRange() != r || (datasource.VolumeRequest{Range: r, Counted: narrow}).CountedRange() != narrow {
		t.Fatal("CountedRange")
	}
	if got := (datasource.VolumeRequest{Range: r, Step: time.Minute}).Buckets(); got != 60 {
		t.Fatalf("got %d", got)
	}
}

func TestAdminsOnlyDatasourcesAreReadOnlyByAdminsOutsideAnEveryoneRun(t *testing.T) {
	t.Parallel()
	admin := auth.Principal{Role: auth.RoleAdmin}
	viewer := auth.Principal{Role: auth.RoleViewer}
	for _, tc := range []struct {
		a       datasource.Access
		reads   bool
		refusal error
	}{
		{datasource.Access{System: true}, true, datasource.ErrNotVisible},
		{datasource.Access{By: admin}, true, datasource.ErrNotVisible},
		{datasource.Access{By: admin, Audience: datasource.AudienceAdmins}, true, datasource.ErrNotVisible},
		{datasource.Access{By: admin, Audience: datasource.AudienceEveryone}, false, datasource.ErrWithheld},
		{datasource.Access{By: viewer}, false, datasource.ErrNotVisible},
	} {
		if tc.a.Reads(datasource.AudienceAdmins) != tc.reads || !tc.a.Reads(datasource.AudienceEveryone) {
			t.Errorf("%+v: Reads", tc.a)
		}
		if err := tc.a.Refusal(datasource.AudienceAdmins); !errors.Is(err, tc.refusal) {
			t.Errorf("%+v: Refusal %v", tc.a, err)
		}
	}
	if !errors.Is(datasource.ErrWithheld, datasource.ErrNotVisible) || datasource.ErrWithheld.Error() != datasource.WithheldNote {
		t.Fatal("a withheld datasource does not read as not visible")
	}
	if !errors.Is(datasource.RequireAccess(t.Context()), datasource.ErrNoAccess) || datasource.ReadsRestricted(t.Context()) {
		t.Fatal("a context without access")
	}
	ctx := datasource.WithAccess(t.Context(), datasource.Access{By: admin})
	if datasource.RequireAccess(ctx) != nil || !datasource.ReadsRestricted(ctx) {
		t.Fatal("an admin context")
	}
	noted, read := datasource.NotingRestrictedReads(ctx)
	datasource.NoteRead(noted, datasource.AudienceEveryone)
	datasource.NoteRead(t.Context(), datasource.AudienceAdmins)
	if read() {
		t.Fatal("an everyone read was noted as restricted")
	}
	datasource.NoteRead(noted, datasource.AudienceAdmins)
	if !read() {
		t.Fatal("an admins-only read was not noted")
	}
	system, systemRead := datasource.NotingRestrictedReads(datasource.WithAccess(t.Context(), datasource.Access{System: true}))
	datasource.NoteRead(system, datasource.AudienceAdmins)
	if systemRead() {
		t.Fatal("a system read was noted")
	}
}

func TestASecretNeverPrintsItsValue(t *testing.T) {
	t.Parallel()
	s := datasource.NewSecret("hunter2")
	var buf strings.Builder
	slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "secret", s)
	raw, _ := json.Marshal(map[string]any{"s": s})
	text, _ := s.MarshalText()
	for _, out := range []string{fmt.Sprint(s), fmt.Sprintf("%#v %+v", s, s), buf.String(), string(raw), string(text)} {
		if strings.Contains(out, "hunter2") || !strings.Contains(out, "[redacted]") {
			t.Errorf("leaked or unmarked: %q", out)
		}
	}
	if s.Reveal() != "hunter2" || s.IsZero() || !s.Equal(datasource.NewSecret("hunter2")) || s.Equal(datasource.Secret{}) {
		t.Fatal("Reveal, IsZero or Equal")
	}
	if !(datasource.Secret{}).IsZero() || !datasource.NewSecret("").IsZero() || (datasource.Secret{}).Reveal() != "" {
		t.Fatal("an empty secret")
	}
}

func TestLimitsTightenDefaultAndValidate(t *testing.T) {
	t.Parallel()
	base := datasource.Limits{Timeout: time.Minute, MaxSeries: 10, MaxPoints: 100, MaxRows: 1000}
	got := base.Tighten(datasource.Limits{Timeout: time.Second, MaxSeries: 20, MaxPoints: -1})
	if got != (datasource.Limits{Timeout: time.Second, MaxSeries: 10, MaxPoints: 100, MaxRows: 1000}) {
		t.Fatalf("got %+v", got)
	}
	if got := (datasource.Limits{MaxRows: 5}).WithDefaults(datasource.DefaultLimits); got != (datasource.Limits{Timeout: 30 * time.Second, MaxSeries: 1000, MaxPoints: 1_000_000, MaxRows: 5}) {
		t.Fatalf("got %+v", got)
	}
	for l, want := range map[datasource.Limits]string{
		base:                                                  "",
		{MaxSeries: 1, MaxPoints: 1, MaxRows: 1}:              "limit timeout must be positive",
		{Timeout: 1, MaxPoints: 1, MaxRows: 1}:                "limit maxSeries must be positive",
		{Timeout: 1, MaxSeries: 1, MaxRows: 1}:                "limit maxPoints must be positive",
		{Timeout: 1, MaxSeries: 1, MaxPoints: 1}:              "limit maxRows must be positive",
		{Timeout: -1, MaxSeries: 1, MaxPoints: 1, MaxRows: 1}: "limit timeout must be positive",
	} {
		err := l.Validate()
		if (err == nil) != (want == "") || (err != nil && err.Error() != want) {
			t.Errorf("%+v: got %v", l, err)
		}
	}
}

func TestAdhocFiltersGroupByScopeAndOr(t *testing.T) {
	t.Parallel()
	f := func(key, condition string, scope int) datasource.AdhocFilter {
		return datasource.AdhocFilter{Key: key, Op: "=", Condition: condition, Scope: scope}
	}
	filters := []datasource.AdhocFilter{f("a", "", 0), f("b", "", 0), f("c", datasource.AdhocOr, 0), f("d", "", 1)}
	want := []datasource.AdhocGroups{{{filters[0], filters[1]}, {filters[2]}}, {{filters[3]}}}
	if got := datasource.AdhocScopes(filters); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if !datasource.AdhocUsesOr(filters) || datasource.AdhocUsesOr(filters[:2]) {
		t.Fatal("AdhocUsesOr")
	}
	plain := datasource.AndAdhoc([]datasource.AdhocFilter{f("x", "", 0)}, []datasource.AdhocFilter{f("y", "", 0)})
	if !reflect.DeepEqual(plain, []datasource.AdhocFilter{f("x", "", 0), f("y", "", 0)}) {
		t.Fatalf("got %+v", plain)
	}
	renumbered := datasource.AndAdhoc(filters, []datasource.AdhocFilter{f("e", "", 0)}, nil, []datasource.AdhocFilter{f("g", "", 0)})
	scopes := []int{}
	for _, r := range renumbered {
		scopes = append(scopes, r.Scope)
	}
	if !reflect.DeepEqual(scopes, []int{0, 0, 0, 1, 2, 3}) {
		t.Fatalf("got %v", scopes)
	}
	for text, want := range map[string]bool{"1": true, "-1.5e3": true, "1.": false, "0x1": false, "": false} {
		if datasource.IsAdhocNumber(text) != want {
			t.Errorf("IsAdhocNumber(%q)", text)
		}
	}
	if !datasource.IsAdhocOrdering("<") || datasource.IsAdhocOrdering("=") {
		t.Fatal("IsAdhocOrdering")
	}
}

func TestReasonGivesAFixedMessageForEveryKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err             error
		message, detail string
		kind            datasource.FailureKind
	}{
		{datasource.ErrorfStatus(datasource.ErrAuthFailed, 401, "user ada at 10.0.0.1"), "The datasource refused the credentials", "The datasource answered HTTP 401", datasource.FailureCredentials},
		{datasource.Errorf(datasource.ErrUnavailable, "connection failed"), "The datasource is not answering", "The server could not connect to the datasource's address", datasource.FailureTransient},
		{datasource.Errorf(datasource.ErrUnavailable, "other"), "The datasource is not answering", "", datasource.FailureTransient},
		{datasource.Errorf(datasource.ErrNotServed, "this server does not serve /api/v3/services"), "The datasource is not answering", "this server does not serve /api/v3/services", datasource.FailureTransient},
		{context.DeadlineExceeded, "Timed out waiting for the datasource", "", datasource.FailureTransient},
		{datasource.ErrUnsupportedVersion, "The datasource version is not supported: Elasticsearch 8.x or 9.x, OpenSearch 2.x or 3.x", "", datasource.FailureUnsupported},
		{datasource.ErrNotReadOnly, "The ClickHouse user must be readonly = 2", "", datasource.FailureConfiguration},
		{datasource.ErrInvalidQuery, "The datasource rejected the health check", "", datasource.FailureConfiguration},
		{errors.New("dial 10.0.0.1"), "The health check failed", "", datasource.FailureUnknown},
	} {
		message, detail, kind := datasource.Reason(tc.err)
		if message != tc.message || detail != tc.detail || kind != tc.kind {
			t.Errorf("%v: got %q %q %q", tc.err, message, detail, kind)
		}
	}
	if len(datasource.FailureKinds) != 5 || len(datasource.HealthStates.States) != 4 {
		t.Fatal("the health vocabulary changed")
	}
}
