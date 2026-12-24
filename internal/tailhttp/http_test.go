package tailhttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/queryproxy"
)

func TestATailSendsEachNewLokiLineOnceAndIsRecordedWhenItEnds(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ada := e.user("Ada", "viewer")
	push(t, "once", time.Now().Add(-20*time.Second), "one", "two", "three")

	s := e.open(ada, "loki", params("query", `{test="once"}`, "from", "now-1m"))
	for name, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-store", "X-Accel-Buffering": "no"} {
		if got := s.header.Get(name); got != want {
			t.Errorf("%s = %q", name, got)
		}
	}
	if ev, _ := s.next(); ev != (event{name: "retry", data: "3000"}) {
		t.Errorf("first event = %+v", ev)
	}
	var ready readyData
	if ev, _ := s.next(); ev.name != "ready" || json.Unmarshal([]byte(ev.data), &ready) != nil || ready.DatasourceUID != "loki" {
		t.Fatalf("ready = %+v", ev)
	}
	if from, err := time.Parse(time.RFC3339Nano, ready.From); err != nil || time.Since(from) < time.Minute || time.Since(from) > time.Minute+10*time.Second {
		t.Errorf("ready from = %q", ready.From)
	}
	if got := s.bodiesUntil(3); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Errorf("seeded lines = %q", got)
	}

	push(t, "once", time.Now(), "four", "five")
	var got []string
	var last linesJSON
	for len(got) < 2 {
		var bodies []string
		last, bodies = decodeLines(t, s.nextNamed("lines", "error"))
		got = append(got, bodies...)
	}
	if !slices.Equal(got, []string{"four", "five"}) || last.Truncated || last.Partial {
		t.Errorf("new lines = %q %+v", got, last)
	}
	newest, err := time.Parse(time.RFC3339Nano, last.Newest)
	if err != nil {
		t.Fatal(err)
	}
	push(t, "once", newest.Add(-2*time.Second), "late")
	if got := s.bodiesUntil(1); !slices.Equal(got, []string{"late"}) {
		t.Errorf("a line that arrived late within the lag = %q", got)
	}
	s.quietFor(2)
	s.cancel()
	s.ended()
	eventually(t, "the stream to be released", func() bool { return e.openStreams() == 0 })

	e.flush()
	runs := e.d.AuditEvents(t, "query.run")
	if len(runs) != 1 || runs[0].Outcome != "success" || runs[0].TargetKind != "datasource" || runs[0].TargetID != "loki" || runs[0].ActorID != ada.id || runs[0].Data["stream"] != true {
		t.Fatalf("query.run = %+v", runs)
	}
	if !strings.Contains(string(mustJSON(t, runs[0].Data)), `{test=\"once\"}`) {
		t.Errorf("the recorded tail lacks its query: %v", runs[0].Data)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAPollThatHitsTheLimitIsFollowedAtOnceUntilItCatchesUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	key := e.key("tailer", "viewer")
	push(t, "burst", time.Now().Add(-10*time.Second), "a", "b", "c", "d", "e")
	s := e.open(key, "loki", params("query", `{test="burst"}`, "from", "now-1m", "limit", "2"))
	var got []string
	var truncated []bool
	for len(got) < 5 {
		lines, bodies := decodeLines(t, s.nextNamed("lines", "error"))
		got, truncated = append(got, bodies...), append(truncated, lines.Truncated)
	}
	if !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) || !slices.Equal(truncated, []bool{true, true, false}) {
		t.Errorf("lines %q truncated %v", got, truncated)
	}
}

func TestATailIsRefusedBeforeAnyStreamByteWithTheExploreStatus(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ada := e.user("Ada", "viewer")
	e.script.plan("down", step{err: datasource.Errorf(datasource.ErrUnavailable, "connection refused")})
	e.script.plan("slow", step{err: datasource.Errorf(datasource.ErrTimeout, "no answer")})
	e.script.plan("guarded", step{err: datasource.Errorf(datasource.ErrForbiddenQuery, "index is off limits")})
	e.script.plan("huge", step{err: datasource.Errorf(datasource.ErrLimitExceeded, "too many rows")})
	e.script.plan("broken", step{err: errors.New("driver panic near db.internal")})
	long := strings.Repeat("x", maxQueryBytes+1)
	for _, tc := range []struct {
		name   string
		who    caller
		uid    string
		query  []string
		status int
		code   string
		error  string
	}{
		{"no query", ada, "script", nil, 400, "invalid_request", "query must be from 1 byte to 64 KiB"},
		{"repeated query", ada, "script", []string{"query", "a", "query", "b"}, 400, "invalid_request", "query must be given once"},
		{"unknown parameter", ada, "script", []string{"query", "a", "step", "1s"}, 400, "invalid_request", "unknown query parameter"},
		{"query too long", ada, "script", []string{"query", long}, 400, "query_too_long", "query must be at most 64 KiB"},
		{"limit zero", ada, "script", []string{"query", "a", "limit", "0"}, 400, "invalid_request", "limit must be an integer from 1 to 1000"},
		{"limit too high", ada, "script", []string{"query", "a", "limit", "1001"}, 400, "invalid_request", "limit must be an integer from 1 to 1000"},
		{"limit padded", ada, "script", []string{"query", "a", "limit", "01"}, 400, "invalid_request", "limit must be an integer from 1 to 1000"},
		{"from in the future", ada, "script", []string{"query", "a", "from", "now+1m"}, 400, "invalid_request", "from must be before now"},
		{"from not a time", ada, "script", []string{"query", "a", "from", "yesterday-ish"}, 400, "invalid_request", "from is not a valid time"},
		{"from too long", ada, "script", []string{"query", "a", "from", strings.Repeat("1", 129)}, 400, "invalid_request", "from must be a time expression of 1 to 128 bytes"},
		{"unknown zone", ada, "script", []string{"query", "a", "timezone", "Mars/Olympus"}, 400, "invalid_request", "timezone is not a known time zone"},
		{"unknown datasource", ada, "nope", []string{"query", "a"}, 404, "not_found", "datasource not found"},
		{"Admins-only datasource for a viewer", ada, "vault", []string{"query", "a"}, 404, "not_found", "datasource not found"},
		{"metrics datasource", ada, "metrics", []string{"query", "up"}, 400, "invalid_request", notLineSource},
		{"Loki metric query", ada, "loki", []string{"query", `sum(count_over_time({test="x"}[1m]))`}, 422, "query_invalid", "invalid query: " + "lines need a log query that starts with a stream selector, such as {service_name=\"checkout\"}"},
		{"datasource down", ada, "script", []string{"query", "down"}, 502, "datasource_unavailable", "datasource unavailable: connection refused"},
		{"datasource slow", ada, "script", []string{"query", "slow"}, 504, "query_timeout", "query timed out: no answer"},
		{"forbidden query", ada, "script", []string{"query", "guarded"}, 422, "query_forbidden", "query not allowed: index is off limits"},
		{"limit exceeded", ada, "script", []string{"query", "huge"}, 422, "limit_exceeded", "query limit exceeded: too many rows"},
		{"unclassified failure", ada, "script", []string{"query", "broken"}, 500, "internal", "internal error"},
		{"no credential", caller{}, "script", []string{"query", "a"}, 401, "unauthenticated", "authentication required"},
		{"unknown key", caller{bearer: "obk_" + strings.Repeat("a", 43)}, "script", []string{"query", "a"}, 401, "unauthenticated", "invalid credentials"},
	} {
		status, body := e.refused(tc.who, tc.uid, params(tc.query...))
		if status != tc.status || body["code"] != tc.code || body["error"] != tc.error {
			t.Errorf("%s = %d %v, want %d %s %q", tc.name, status, body, tc.status, tc.code, tc.error)
		}
	}
	if codes := failureCodes(t, e, "tail poll failed"); !slices.Equal(codes, []string{"datasource_unavailable", "query_timeout", "internal"}) {
		t.Errorf("logged failures = %v", codes)
	}
	if e.openStreams() != 0 {
		t.Errorf("refused tails hold %d streams", e.openStreams())
	}
}

func TestFromResolvesInTheCallersZoneAndDefaultsToTenSecondsAgo(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(paris)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, paris)
	for _, tc := range []struct {
		query []string
		want  time.Time
		slack time.Duration
	}{
		{[]string{"query", "zone", "from", "now/d", "timezone", "Europe/Paris"}, midnight, 0},
		{[]string{"query", "default"}, time.Now().Add(-defaultLookback), 5 * time.Second},
		{[]string{"query", "epoch", "from", "1700000000000"}, time.UnixMilli(1700000000000), 0},
	} {
		s := e.open(ada, "script", params(tc.query...))
		var ready readyData
		if err := json.Unmarshal([]byte(s.nextNamed("ready").data), &ready); err != nil {
			t.Fatal(err)
		}
		from, err := time.Parse(time.RFC3339Nano, ready.From)
		if err != nil || from.Sub(tc.want).Abs() > tc.slack || ready.From != httpapi.FormatTime(from) {
			t.Errorf("%v: from = %q, want %v", tc.query, ready.From, tc.want.UTC())
		}
		s.cancel()
	}
}

func TestAStreamEndsAtThePingAfterTheCallerLosesAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	for _, tc := range []struct {
		name   string
		who    func() caller
		uid    string
		revoke string
	}{
		{"demoted Admin on an Admins-only datasource", func() caller { return e.user("Root", "admin") }, "vault", `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1`},
		{"signed out", func() caller { return e.user("Ada", "viewer") }, "script", `DELETE FROM sessions WHERE user_id = $1`},
		{"deactivated", func() caller { return e.user("Bea", "editor") }, "script", `UPDATE users SET deactivated_at = now() WHERE id = $1`},
		{"key revoked", func() caller { return e.key("bot", "viewer") }, "script", `UPDATE service_account_keys SET revoked_at = now() WHERE service_account_id = $1`},
		{"demoted key on an Admins-only datasource", func() caller { return e.key("admin-bot", "admin") }, "vault", `UPDATE service_accounts SET role = 'editor' WHERE id = $1`},
	} {
		who := tc.who()
		s := e.open(who, tc.uid, params("query", tc.name))
		s.nextNamed("ping")
		e.d.Exec(t, tc.revoke, who.id)
		for _, ev := range s.ended() {
			if ev.name != "ping" {
				t.Errorf("%s: %s %s after access was lost", tc.name, ev.name, ev.data)
			}
		}
	}
	keep := e.user("Cy", "admin")
	s := e.open(keep, "script", params("query", "kept"))
	s.nextNamed("ping")
	e.d.Exec(t, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1`, keep.id)
	s.quietFor(2)
}

func TestOneFailedCredentialCheckIsToleratedAndTwoInARowEndTheStream(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	s := e.open(ada, "script", params("query", "flaky"))
	s.nextNamed("ping")
	e.sessions.fails.Store(1)
	s.quietFor(2)
	e.sessions.fails.Store(2)
	s.ended()
	if codes := failureCodes(t, e, "re-check tail credentials"); !slices.Equal(codes, []string{"tail_auth_check_failed", "tail_auth_check_failed", "tail_auth_check_failed"}) {
		t.Errorf("logged failures = %v", codes)
	}
}

func failureCodes(t *testing.T, e *env, msg string) []string {
	t.Helper()
	var codes []string
	for _, record := range e.logs.Records(t) {
		if record["msg"] == msg {
			e.logs.AssertSafeFailure(t, record, record["error_code"].(string), "db.internal")
			codes = append(codes, record["error_code"].(string))
		}
	}
	return codes
}

func TestACallerHoldsFiveTailsAndTheProcessTwoHundred(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada, bob := e.user("Ada", "viewer"), e.user("Bob", "viewer")
	var mine []*stream
	for _, q := range []string{"q1", "q2", "q3", "q4", "q5"} {
		mine = append(mine, e.open(ada, "script", params("query", q, "limit", "1")))
	}
	if status, body := e.refused(ada, "script", params("query", "q6")); status != http.StatusTooManyRequests || body["code"] != "too_many_streams" || body["error"] != "too many open tail streams" {
		t.Errorf("a sixth tail = %d %v", status, body)
	}
	other := e.open(bob, "script", params("query", "bob"))
	mine[0].cancel()
	mine[0].ended()
	eventually(t, "Ada's first tail to be released", func() bool { return e.openStreams() == 5 })
	again := e.open(ada, "script", params("query", "q7"))

	e.h.mu.Lock()
	held := e.h.total
	e.h.total = maxTailsPerProc
	e.h.mu.Unlock()
	status, body := e.refused(e.user("Cy", "viewer"), "script", params("query", "cy"))
	e.h.mu.Lock()
	e.h.total = held
	e.h.mu.Unlock()
	if status != http.StatusServiceUnavailable || body["code"] != "too_many_streams" {
		t.Errorf("a tail past the process limit = %d %v", status, body)
	}

	for _, s := range append(mine[1:], other, again) {
		s.nextNamed("ping")
	}
	e.script.mu.Lock()
	for q, most := range e.script.most {
		if most != 1 {
			t.Errorf("%s ran %d polls at once", q, most)
		}
	}
	e.script.mu.Unlock()
}

func TestATailWaitsForAnUpstreamSlotOnlyWhilePolling(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	release, err := e.runner.AcquireUpstream(t.Context(), "script")
	if err != nil {
		t.Fatal(err)
	}
	status, body := e.refused(ada, "script", params("query", "busy"))
	release()
	if status != http.StatusTooManyRequests || body["code"] != "too_many_requests" {
		t.Errorf("a first poll with every upstream slot busy = %d %v", status, body)
	}
	s := e.open(ada, "script", params("query", "idle"))
	s.nextNamed("ping")
	eventually(t, "a slot between polls", func() bool {
		release, err := e.runner.AcquireUpstreamBounded(t.Context(), "script")
		if err == nil {
			release()
		}
		return err == nil
	})
}

func TestAFailingPollIsRetriedFourTimesThenReportedOnTheStream(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	down := step{err: datasource.Errorf(datasource.ErrUnavailable, "connection refused at db.internal")}
	at := time.Now().Add(-time.Second).UTC()
	e.script.plan("outage", step{}, down, down, down, down, step{frames: []datasource.Frame{linesAt(at, "back")}}, down, down, down, down, down)
	e.script.plan("invalid", step{}, step{err: datasource.Errorf(datasource.ErrInvalidQuery, "unknown field")})
	e.script.plan("crash", step{}, step{err: errors.New("driver failed at db.internal")})
	e.script.plan("unencodable", step{frames: []datasource.Frame{{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: []any{"noon"}}}}}})
	for _, tc := range []struct {
		query  string
		bodies []string
		final  errorData
	}{
		{"outage", []string{"back"}, errorData{Code: "datasource_unavailable", Error: "datasource unavailable: connection refused at db.internal"}},
		{"invalid", nil, errorData{Code: "query_invalid", Error: "invalid query: unknown field"}},
		{"crash", nil, errorData{Code: "internal", Error: "internal error"}},
		{"unencodable", nil, errorData{Code: "internal", Error: "internal error"}},
	} {
		s := e.open(ada, "script", params("query", tc.query, "from", "now-1m"))
		var bodies []string
		var final errorData
		for _, ev := range s.ended() {
			switch ev.name {
			case "lines":
				_, got := decodeLines(t, ev)
				bodies = append(bodies, got...)
			case "error":
				if err := json.Unmarshal([]byte(ev.data), &final); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !slices.Equal(bodies, tc.bodies) || final != tc.final {
			t.Errorf("%s: lines %q, final error %+v", tc.query, bodies, final)
		}
	}
	if got := len(e.script.seen("outage")); got != 11 {
		t.Errorf("the outage stream polled %d times", got)
	}
	if codes := failureCodes(t, e, "tail poll failed"); !slices.Equal(codes, []string{"datasource_unavailable", "internal"}) {
		t.Errorf("logged failures = %v", codes)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "convert tail frames"), "internal")
}

func TestAPartialPollHoldsTheCursorForUpToThreePollsAndSendsNoLineTwice(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	at := time.Now().Add(-30 * time.Second).UTC()
	partial := func(f datasource.Frame) datasource.Frame {
		f.Meta = &datasource.FrameMeta{Partial: true, Warning: "1 of 3 shards failed"}
		return f
	}
	first := linesAt(at, "a")
	both := linesAt(at, "a", "b")
	e.script.plan("partial",
		step{frames: []datasource.Frame{partial(first)}},
		step{frames: []datasource.Frame{partial(both)}},
		step{frames: []datasource.Frame{partial(both)}},
		step{frames: []datasource.Frame{partial(both)}},
		step{frames: []datasource.Frame{both}},
	)
	s := e.open(ada, "script", params("query", "partial", "from", "now-1m"))
	var got []string
	var partials []bool
	for len(partials) < 4 {
		lines, bodies := decodeLines(t, s.nextNamed("lines"))
		got, partials = append(got, bodies...), append(partials, lines.Partial)
		if lines.Partial && lines.Warning != "1 of 3 shards failed" {
			t.Errorf("warning = %q", lines.Warning)
		}
	}
	s.quietFor(1)
	if !slices.Equal(got, []string{"a", "b"}) || !slices.Equal(partials, []bool{true, true, true, true}) {
		t.Errorf("lines %q partial %v", got, partials)
	}
	ranges := e.script.seen("partial")
	if len(ranges) < 6 {
		t.Fatalf("%d polls", len(ranges))
	}
	for i := 1; i < 4; i++ {
		if !ranges[i].From.Equal(ranges[0].From) {
			t.Errorf("poll %d started at %v, want the held %v", i+1, ranges[i].From, ranges[0].From)
		}
	}
	if want := at.Add(time.Millisecond + time.Nanosecond - datasource.DefaultTailLag); !ranges[4].From.Equal(want) {
		t.Errorf("the poll after three holds started at %v, want %v", ranges[4].From, want)
	}
}

func TestSearchHitsAreSentOncePerIndexAndIDAndPlainTimesOrderTheCursor(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	at := time.Now().Add(-20 * time.Second).UTC()
	hits := func(ids []string, bodies ...string) datasource.Frame {
		times := make([]any, len(ids))
		idValues, indexes, bodyValues := make([]any, len(ids)), make([]any, len(ids)), make([]any, len(ids))
		for i := range ids {
			times[i], idValues[i], indexes[i], bodyValues[i] = at.Add(time.Duration(i)*time.Second), ids[i], "logs-1", bodies[i]
		}
		return datasource.Frame{Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: times},
			{Name: idFieldName, Type: datasource.FieldString, Values: idValues},
			{Name: indexFieldName, Type: datasource.FieldString, Values: indexes},
			{Name: "Body", Type: datasource.FieldString, Values: bodyValues},
		}}
	}
	e.script.plan("hits",
		step{frames: []datasource.Frame{hits([]string{"a", "b"}, "first a", "first b")}},
		step{frames: []datasource.Frame{hits([]string{"a", "b", "c"}, "a rescored", "b rescored", "c")}},
		step{frames: []datasource.Frame{hits([]string{"a", "b", "c"}, "a", "b", "c")}},
	)
	s := e.open(ada, "script", params("query", "hits", "from", "now-1m"))
	first, got := decodeLines(t, s.nextNamed("lines"))
	more := s.bodiesUntil(1)
	s.quietFor(1)
	if !slices.Equal(append(got, more...), []string{"first a", "first b", "c"}) || first.Newest != httpapi.FormatTime(at.Add(time.Second)) {
		t.Errorf("lines %q %q newest %s", got, more, first.Newest)
	}
	ranges := e.script.seen("hits")
	if want := at.Add(time.Second + time.Nanosecond - datasource.DefaultTailLag); !ranges[1].From.Equal(want) {
		t.Errorf("second poll from %v, want %v", ranges[1].From, want)
	}
}

func TestATailSearchesElasticsearchWithTheClauseTheExplorePageSends(t *testing.T) {
	t.Parallel()
	caps, err := os.ReadFile("../datasource/elasticsearch/testdata/field_caps.json")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339Nano)
	var mu sync.Mutex
	var clauses []any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_field_caps"):
			_, _ = w.Write(caps)
		case strings.HasSuffix(r.URL.Path, "/_settings"):
			_, _ = io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/_search"):
			var body struct {
				Query struct {
					Bool struct {
						Filter []any `json:"filter"`
					} `json:"bool"`
				} `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Query.Bool.Filter) != 2 {
				t.Errorf("search filter = %v, %v", body.Query.Bool.Filter, err)
				return
			}
			mu.Lock()
			clauses = append(clauses, body.Query.Bool.Filter[1])
			mu.Unlock()
			_, _ = io.WriteString(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_index":"logs-shop","_id":"1","_source":{"@timestamp":"`+at+`","message":"boom"}}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	es, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: upstream.URL, Index: "logs-*"})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, false, datasource.Instance{UID: "es", Datasource: es})
	ada := e.user("Ada", "viewer")
	lastClause := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(clauses) == 0 {
			t.Fatal("no search was sent")
		}
		return string(mustJSON(t, clauses[len(clauses)-1]))
	}
	for _, query := range []string{"message: boom", "lucene:message:boom", `{"query":{"term":{"message":"boom"}}}`} {
		if _, _, err := es.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: query, Limits: queryproxy.DraftLimits}, Range: datasource.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now()}, Page: 1, PageSize: 100}); err != nil {
			t.Fatal(err)
		}
		explored := lastClause()
		s := e.open(ada, "es", params("query", query))
		_, bodies := decodeLines(t, s.nextNamed("lines", "error"))
		if tailed := lastClause(); tailed != explored || !strings.Contains(tailed, "boom") || !slices.Equal(bodies, []string{"boom"}) {
			t.Errorf("%s: tail searched %s and sent %q, explore searched %s", query, tailed, bodies, explored)
		}
		s.cancel()
		s.ended()
		eventually(t, "the stream to be released", func() bool { return e.openStreams() == 0 })
	}
}

func TestSeenRowsForgetKeysOutsideTheWindowAndBeyondTheCap(t *testing.T) {
	t.Parallel()
	at := time.Unix(1700000000, 0).UTC()
	seen := newSeenRows(time.Minute, 2)
	frame := func(offsets ...time.Duration) datasource.Frame {
		times := make([]any, len(offsets))
		for i, o := range offsets {
			times[i] = at.Add(o)
		}
		return datasource.Frame{Labels: map[string]string{"app": "shop"}, Fields: []datasource.Field{datasource.TimeNsField(times)}}
	}
	count := datasource.FrameRows
	if n := count(seen.fresh([]datasource.Frame{frame(0, time.Second, 2*time.Second)})); n != 3 {
		t.Errorf("first rows = %d", n)
	}
	if len(seen.keys) != 2 || len(seen.order) != 2 {
		t.Errorf("cap kept %d keys", len(seen.keys))
	}
	if n := count(seen.fresh([]datasource.Frame{frame(0, 2*time.Second)})); n != 1 {
		t.Errorf("a row forgotten by the cap came back %d times", n)
	}
	if n := count(seen.fresh([]datasource.Frame{frame(3 * time.Minute)})); n != 1 || len(seen.keys) != 1 {
		t.Errorf("after a jump %d rows, %d keys", n, len(seen.keys))
	}
}
