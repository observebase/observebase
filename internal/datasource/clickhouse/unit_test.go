package clickhouse

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
)

func TestNewRefusesAnIncompleteConfiguration(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		opts Options
		want string
	}{
		"address":  {Options{Username: "u"}, "clickhouse address is required"},
		"username": {Options{Addr: "ch:9000"}, "clickhouse username is required"},
		"limits":   {Options{Addr: "ch:9000", Username: "u", Limits: datasource.Limits{MaxRows: -1}}, ""},
	} {
		_, err := New(tc.opts)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	d, err := New(Options{Addr: "ch:9440", Username: "u", Password: datasource.NewSecret("pw-XQZ"), TLS: true, MaxOpenConns: 2})
	if err != nil || d.database != defaultDatabase || !d.PagesByOffset() || !d.SortsPages() {
		t.Fatalf("tls = %v", err)
	}
	_ = d.Close()
}

func TestClickHouseExceptionsMapToErrorKinds(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		code    int32
		message string
		kind    error
		text    string
	}{
		"timeout":     {159, "Timeout exceeded: elapsed 31 seconds", datasource.ErrTimeout, "query timed out: Timeout exceeded: elapsed 31 seconds"},
		"rows":        {158, "Limit for rows exceeded, max rows: 10", datasource.ErrLimitExceeded, "query limit exceeded: Limit for rows exceeded, max rows: 10"},
		"memory":      {241, "Memory limit exceeded on 10.0.0.4:9000", datasource.ErrLimitExceeded, "query limit exceeded"},
		"constraint":  {452, "Setting max_result_rows shouldn't be greater than 1000", datasource.ErrLimitExceeded, "query limit exceeded: a configured limit violates a ClickHouse profile constraint: Setting max_result_rows shouldn't be greater than 1000"},
		"readonly":    {164, "Cannot execute query in readonly mode", datasource.ErrForbiddenQuery, "query not allowed: not allowed for the read-only user"},
		"auth":        {516, "reader: Authentication failed: password is incorrect", datasource.ErrAuthFailed, "datasource unavailable: authentication failed"},
		"host":        {195, "Connections from 10.0.0.9 are not allowed", datasource.ErrHostNotAllowed, ""},
		"shard":       {279, "All connection tries failed. 127.0.0.1:1", datasource.ErrUnavailable, "datasource unavailable: connection to a ClickHouse shard failed"},
		"unknown col": {47, "Missing columns: 'nope' while processing query: 'SELECT nope', required columns: 'nope'", datasource.ErrInvalidQuery, "invalid query: Missing columns: 'nope' while processing query: 'SELECT nope', required columns: 'nope'"},
		"address":     {60, "Table otel.x does not exist on 10.1.2.3:9000", datasource.ErrInvalidQuery, "invalid query: query failed (ClickHouse error 60)"},
		"other":       {999, "secret internals at /var/lib", datasource.ErrInvalidQuery, "invalid query: query failed (ClickHouse error 999)"},
		"echoed":      {62, "Syntax error: failed at position 8 (FROM) (line 1, col 8): FROM x WHERE secret = 1. Expected one of: list", datasource.ErrInvalidQuery, "invalid query: Syntax error: failed to parse the query. Expected one of: list"},
		"scope":       {47, "Unknown identifier `x` in scope SELECT x FROM t", datasource.ErrInvalidQuery, "invalid query: Unknown identifier `x`"},
		"volume":      {47, "Unknown identifier `SeverityText` in scope SELECT toStartOfInterval(Timestamp, INTERVAL 60 SECOND)", datasource.ErrInvalidQuery, "invalid query: the volume needs the query to select SeverityText"},
	} {
		err := mapError(t.Context(), fmt.Errorf("wrapped: %w", &ch.Exception{Code: tc.code, Message: tc.message}), time.Second)
		if !errors.Is(err, tc.kind) || (tc.text != "" && err.Error() != tc.text) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	long := strings.Repeat("é", maxExceptionMessage)
	err := mapException(&ch.Exception{Code: 47, Message: long})
	if text := strings.TrimPrefix(err.Error(), "invalid query: "); len(text) > maxExceptionMessage || !strings.HasSuffix(text, ellipsis) || !strings.HasPrefix(long, strings.TrimSuffix(text, ellipsis)) {
		t.Errorf("long = %d bytes", len(text))
	}
}

func TestLongExceptionMessageEndsOnAWordWithAnEllipsis(t *testing.T) {
	t.Parallel()
	message := "Syntax error: failed at position 8. Expected one of: " + strings.Repeat("ParallelWithClause, ", 40)
	text := truncate(message)
	if len(text) > maxExceptionMessage {
		t.Fatalf("len = %d", len(text))
	}
	if !strings.HasSuffix(text, "ParallelWithClause"+ellipsis) {
		t.Errorf("tail = %q", text[len(text)-30:])
	}
	if got := truncate("short, message"); got != "short, message" {
		t.Errorf("short = %q", got)
	}
}

func TestLongExceptionMessageWithoutANearSeparatorIsCutHard(t *testing.T) {
	t.Parallel()
	text := truncate("Unknown identifier: " + strings.Repeat("x", 600))
	if len(text) != maxExceptionMessage || !strings.HasSuffix(text, "xxx"+ellipsis) {
		t.Errorf("len = %d, text = %q", len(text), text)
	}
	wide := truncate("Unknown identifier: " + strings.Repeat("é", 600))
	if len(wide) > maxExceptionMessage || !utf8.ValidString(wide) || !strings.HasSuffix(wide, "é"+ellipsis) {
		t.Errorf("wide = %d bytes, %q", len(wide), wide)
	}
}

func TestOtherErrorsMapByTheirCause(t *testing.T) {
	t.Parallel()
	deadline, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	upstream := datasource.Errorf(datasource.ErrNotFound, "kept")
	for name, tc := range map[string]struct {
		ctx  context.Context
		err  error
		kind error
	}{
		"upstream":   {t.Context(), upstream, datasource.ErrNotFound},
		"deadline":   {t.Context(), context.DeadlineExceeded, datasource.ErrTimeout},
		"cancelled":  {cancelled, context.Canceled, context.Canceled},
		"net":        {t.Context(), &net.OpError{Op: "dial", Err: errors.New("refused")}, datasource.ErrUnavailable},
		"net late":   {deadline, &net.OpError{Op: "read", Err: errors.New("i/o timeout")}, datasource.ErrTimeout},
		"tls record": {t.Context(), tls.RecordHeaderError{Msg: "bad"}, datasource.ErrUnavailable},
		"eof":        {t.Context(), io.ErrUnexpectedEOF, datasource.ErrUnavailable},
		"reset":      {t.Context(), fmt.Errorf("write: %w", syscall.ECONNRESET), datasource.ErrUnavailable},
		"pool":       {t.Context(), ch.ErrAcquireConnTimeout, datasource.ErrUnavailable},
		"unreadable": {t.Context(), errors.New("converting UInt8 to *string is unsupported"), datasource.ErrInvalidQuery},
	} {
		if err := mapError(tc.ctx, tc.err, time.Second); !errors.Is(err, tc.kind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if mapError(t.Context(), nil, time.Second) != nil || exceptionCode(errors.New("x")) != 0 {
		t.Error("nil is not nil")
	}
	sent := &sentError{err: io.EOF, statement: "SELECT 1"}
	if sent.Error() != "EOF" || !errors.Is(sent, io.EOF) {
		t.Errorf("sent = %v", sent)
	}
}

func TestTheGuardAdmitsOnlyOneSelectWithoutReachingOutside(t *testing.T) {
	t.Parallel()
	for query, want := range map[string]string{
		"SELECT 1": "",
		"  with x AS (SELECT 1) SELECT * FROM x ;  ":         "",
		"SELECT `format`('{}', 1)":                           "",
		"SELECT t.url FROM t":                                "",
		"SELECT * FROM numbers(3) AS n JOIN zeros(2) z ON 1": "",
		"SELECT * FROM (SELECT format('{}', 'x')) AS f":      "",
		"SELECT 'settings', `into` FROM t":                   "",
		"":                                                   "query not allowed: empty query",
		"-- only a comment":                                  "query not allowed: empty query",
		"SELEC 1":                                            `invalid query: the query must start with SELECT or WITH, not "SELEC" (check the first word)`,
		"wihth x AS (SELECT 1) SELECT 2":                     `invalid query: the query must start with SELECT or WITH, not "wihth" (check the first word)`,
		"DROP TABLE t":                                       "query not allowed: only a single SELECT statement is allowed",
		"(SELECT 1)":                                         "query not allowed: only a single SELECT statement is allowed",
		"SELECT 1; DROP TABLE t":                             "query not allowed: multiple statements are not allowed",
		"SELECT $$abc":                                       "invalid query: unterminated literal",
		"SELECT 1 FORMAT JSON":                               "query not allowed: FORMAT clauses are not allowed",
		"SELECT * FROM remote('h', db.t)":                    "query not allowed: function remote() is not allowed",
		"SELECT * FROM `s3`('x')":                            "query not allowed: function s3() is not allowed",
		"SELECT * FROM icebergS3('x')":                       "query not allowed: function iceberg",
		"SELECT * FROM format(CSV, 'a')":                     "query not allowed: function format() is not allowed",
		"SELECT * FROM t JOIN fuzzQuery('x') f ON 1":         "query not allowed: function fuzzquery() is not allowed",
		"SELECT * FROM `a\\x`(1)":                            "query not allowed: quoted function names with unsupported escapes are not allowed",
		"SELECT 'unterminated":                               "invalid query: ",
	} {
		_, err := guardWith(query, nil)
		if want == "" && err != nil || want != "" && (err == nil || !strings.HasPrefix(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", query, err, want)
		}
	}
	if text, err := guardWith("SELECT 1;", nil); err != nil || text != "SELECT 1" {
		t.Errorf("trailing semicolon = %q, %v", text, err)
	}
	if editDistance("SELECT", "SELECT") != 0 || editDistance("", "WITH") != 4 {
		t.Error("edit distance")
	}
}

func TestIdentifiersAndStringsAreEscaped(t *testing.T) {
	t.Parallel()
	if got := quoteIdent("a`b\\c"); got != "`a\\`b\\\\c`" {
		t.Errorf("ident = %s", got)
	}
	if got := quoteString(`it's \ x`); got != `'it\'s \\ x'` {
		t.Errorf("string = %s", got)
	}
	if got := settingLiteral(`a'b\`); got != `'a\'b\\'` {
		t.Errorf("setting = %s", got)
	}
	if got := arrayLiteral([]string{"a", "b'"}); got != `['a','b\'']` {
		t.Errorf("array = %s", got)
	}
}

type marshalsItself struct{ v string }

func (m marshalsItself) MarshalText() ([]byte, error) { return []byte("text-" + m.v), nil }

type pointerMarshaler struct{ v int }

func (p *pointerMarshaler) MarshalJSON() ([]byte, error) { return []byte(fmt.Sprint(p.v * 10)), nil }

type unmarshalable struct{ C chan int }

type fakeDecimal string

func (d fakeDecimal) String() string { return string(d) }

func (d fakeDecimal) InexactFloat64() float64 {
	f, _ := strconv.ParseFloat(string(d), 64)
	return f
}

func TestValuesConvertToTheirFieldType(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	huge, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	seven := int64(7)
	var nilPointer *int
	for name, tc := range map[string]struct {
		v    any
		typ  datasource.FieldType
		want any
	}{
		"nil":            {nil, datasource.FieldString, nil},
		"time":           {at, datasource.FieldTime, at.UTC()},
		"time not time":  {"x", datasource.FieldTime, `"x"`},
		"int":            {int32(-3), datasource.FieldNumber, -3.0},
		"uint":           {uint16(3), datasource.FieldNumber, 3.0},
		"float":          {float32(1.5), datasource.FieldNumber, 1.5},
		"nan":            {math.NaN(), datasource.FieldNumber, datasource.NonFinite(math.NaN())},
		"big pointer":    {huge, datasource.FieldNumber, 1.2345678901234568e29},
		"big":            {*big.NewInt(4), datasource.FieldNumber, 4.0},
		"decimal":        {fakeDecimal("2.25"), datasource.FieldNumber, 2.25},
		"not a number":   {"x", datasource.FieldNumber, nil},
		"bool":           {true, datasource.FieldBool, true},
		"bool not bool":  {uint8(1), datasource.FieldBool, "1"},
		"string":         {"s", datasource.FieldString, "s"},
		"bytes":          {[]byte("b"), datasource.FieldString, "b"},
		"stringer":       {uuid.MustParse("00000000-0000-0000-0000-000000000002"), datasource.FieldString, "00000000-0000-0000-0000-000000000002"},
		"sprint":         {12, datasource.FieldString, "12"},
		"bytes as list":  {[]uint8{1, 2}, datasource.FieldOther, "[1,2]"},
		"map":            {map[uint8][]string{1: {"a"}}, datasource.FieldOther, `{"1":["a"]}`},
		"ip":             {netip.MustParseAddr("10.0.0.1"), datasource.FieldOther, `"10.0.0.1"`},
		"text marshaler": {[]marshalsItself{{"a"}}, datasource.FieldOther, `["text-a"]`},
		"addressable":    {[]pointerMarshaler{{2}}, datasource.FieldOther, `[20]`},
		"pointer":        {&seven, datasource.FieldOther, `7`},
		"nil pointer":    {[]*int{nilPointer}, datasource.FieldOther, `[null]`},
		"interface":      {[]any{nil, "a"}, datasource.FieldOther, `[null,"a"]`},
		"unmarshalable":  {unmarshalable{}, datasource.FieldOther, "{<nil>}"},
	} {
		if got := convert(tc.v, tc.typ); !reflect.DeepEqual(got, tc.want) {
			if f, ok := tc.want.(datasource.NonFinite); ok {
				if g, ok := got.(datasource.NonFinite); ok && math.IsNaN(float64(g)) && math.IsNaN(float64(f)) {
					continue
				}
			}
			t.Errorf("%s: %#v, want %#v", name, got, tc.want)
		}
	}
	if _, ok := toFloat(struct{}{}); ok {
		t.Error("a struct is a number")
	}
	if orEmpty(nil) != "" || orEmpty(1) != 1 {
		t.Error("orEmpty")
	}
}

func TestOnlyIntegersBeyondTwoToThe53AreFlaggedAsRounded(t *testing.T) {
	t.Parallel()
	beyond, _ := new(big.Int).SetString("9007199254740993", 10)
	for name, tc := range map[string]struct {
		v    any
		want bool
	}{
		"nil":             {nil, false},
		"big pointer":     {beyond, true},
		"nil big pointer": {(*big.Int)(nil), false},
		"big":             {*beyond, true},
		"small big":       {*big.NewInt(1), false},
		"decimal":         {fakeDecimal("9007199254740993.5"), true},
		"small decimal":   {fakeDecimal("12.5"), false},
		"int":             {int64(1<<53 + 1), true},
		"negative":        {int64(-(1<<53 + 1)), true},
		"uint":            {uint64(1<<53 + 1), true},
		"exact":           {uint64(1 << 53), false},
		"float":           {1e300, false},
	} {
		if got := beyondFloat(tc.v); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	rs := &resultSet{columns: []column{{name: "s", typ: datasource.FieldString}}, rows: [][]any{{"x"}}}
	if rs.roundsInColumn(0) {
		t.Error("a string column was flagged")
	}
}

func TestTypesMapToFieldTypes(t *testing.T) {
	t.Parallel()
	for dbType, want := range map[string]datasource.FieldType{
		"Nullable(DateTime64(9, 'UTC'))":   datasource.FieldTime,
		"LowCardinality(Nullable(String))": datasource.FieldString,
		"Decimal(10, 2)":                   datasource.FieldNumber,
		"UInt256":                          datasource.FieldNumber,
		"Bool":                             datasource.FieldBool,
		"Enum8('a' = 1)":                   datasource.FieldString,
		"Array(String)":                    datasource.FieldOther,
		"Map(String, UInt64)":              datasource.FieldOther,
	} {
		if got := fieldType(dbType); got != want {
			t.Errorf("%s: %v", dbType, got)
		}
	}
	for typ, want := range map[string]bool{
		"Map(LowCardinality(String), String)": true,
		"Map(String, Map(String, String))":    true,
		"Map(UInt8, String)":                  false,
		"Map(String)":                         false,
		"Array(String)":                       false,
		"Map(Tuple(String, String), String)":  false,
	} {
		if got := isMapWithStringKey(typ); got != want {
			t.Errorf("%s: %v", typ, got)
		}
	}
	if got := timeColumn("table", []datasource.Column{{Name: "a", Type: "String"}, {Name: "at", Type: "DateTime"}}); got != "at" {
		t.Errorf("time column = %q", got)
	}
	if got := timeColumn("logs", []datasource.Column{{Name: "a", Type: "String"}}); got != "" || recentPredicate("") != "" {
		t.Errorf("no time column = %q", got)
	}
}

func TestSeriesFramesSortTimesAndKeepUnreadableTimesInPlace(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	rs := &resultSet{
		columns: []column{{name: "t", typ: datasource.FieldTime}, {name: "pod", typ: datasource.FieldString}, {name: "v", typ: datasource.FieldNumber}},
		rows:    [][]any{{t0.Add(time.Minute), nil, 2}, {t0, nil, 1}, {"bad", "a", 3}},
	}
	frames := rs.seriesFrames()
	if len(frames) != 2 || frames[0].Labels["pod"] != "" || !reflect.DeepEqual(frames[0].Fields[1].Values, []any{1.0, 2.0}) || frames[1].Fields[0].Values[0] != `"bad"` {
		t.Errorf("frames = %+v", frames)
	}
	table := (&resultSet{columns: []column{{name: "v", typ: datasource.FieldNumber}}, rows: [][]any{{1}}}).seriesFrames()
	if len(table) != 1 || table[0].Fields[0].Name != "v" {
		t.Errorf("no time column = %+v", table)
	}
}

func TestVolumeQueryFoldsSeverityIntoLevels(t *testing.T) {
	t.Parallel()
	got, err := VolumeQuery("SELECT Timestamp, SeverityText FROM otel_logs WHERE x = 1 ORDER BY Timestamp LIMIT 10;", 90*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "SELECT toStartOfInterval(`Timestamp`, INTERVAL 90 SECOND) AS Time, multiIf(lower(trimBoth(toString(`SeverityText`))) IN ('err', ") ||
		!strings.Contains(got, "'warn', 'warning'), 'warning', ") || !strings.Contains(got, "'other') AS Level, count() AS Count\nFROM (\nSELECT Timestamp, SeverityText FROM otel_logs WHERE x = 1 \n)\nWHERE $__timeFilter(Timestamp)\n") {
		t.Errorf("query = %s", got)
	}
	if got, _ := VolumeQuery("SELECT 1", time.Millisecond); !strings.Contains(got, "INTERVAL 1 SECOND") {
		t.Errorf("short step = %s", got)
	}
	for _, query := range []string{"SELECT 1 UNION ALL SELECT 2", "SELECT a FROM t LIMIT 1 BY a", "SELECT 'x"} {
		if _, err := VolumeQuery(query, time.Minute); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%q: err = %v", query, err)
		}
	}
	inner, ordered, tail, err := splitOrdering("SELECT a FROM (SELECT a FROM t ORDER BY a LIMIT 1) ORDER BY t.order")
	if err != nil || !ordered || tail != "" || inner != "SELECT a FROM (SELECT a FROM t ORDER BY a LIMIT 1) " {
		t.Errorf("nested = %q, %v, %q, %v", inner, ordered, tail, err)
	}
	if plainSource(" SELECT 1 ; ", false) != "SELECT * FROM (\nSELECT 1\n)\nORDER BY ALL" || plainSource("SELECT 1 ORDER BY 1", true) != "SELECT 1 ORDER BY 1" {
		t.Error("plain source")
	}
}

func TestATimeSortIsLeftOutOfARowTableWithoutTime(t *testing.T) {
	t.Parallel()
	oldest := &datasource.PageSort{Column: "Timestamp"}
	if pageSort(datasource.PageRequest{Sort: oldest}, false) != nil {
		t.Error("a plain table kept a Timestamp sort")
	}
	if pageSort(datasource.PageRequest{Sort: oldest}, true) != oldest || pageSort(datasource.PageRequest{Sort: oldest, AsWritten: true}, false) != oldest {
		t.Error("lines or rows as written lost their Timestamp sort")
	}
	other := &datasource.PageSort{Column: "n"}
	if pageSort(datasource.PageRequest{Sort: other}, false) != other {
		t.Error("a plain table lost its own column sort")
	}
}

func TestALimitInTheQueryCapsTheLinesItReads(t *testing.T) {
	t.Parallel()
	inner, ordered, tail, err := splitOrdering("SELECT Timestamp, Body FROM otel_logs ORDER BY Timestamp ASC LIMIT 5 OFFSET 2;")
	if err != nil || !ordered || inner != "SELECT Timestamp, Body FROM otel_logs " || tail != "ORDER BY Timestamp ASC LIMIT 5 OFFSET 2" {
		t.Fatalf("split = %q, %v, %q, %v", inner, ordered, tail, err)
	}
	if got := limitedSource(inner, tail, ordered); got != "SELECT * FROM (\nSELECT Timestamp, Body FROM otel_logs \n)\n"+rangeFilter()+"ORDER BY Timestamp ASC LIMIT 5 OFFSET 2" {
		t.Errorf("ordered = %q", got)
	}
	inner, ordered, tail, err = splitOrdering("SELECT Timestamp, Body FROM otel_logs LIMIT 5")
	if err != nil || ordered || tail != "LIMIT 5" {
		t.Fatalf("unordered split = %q, %v, %q, %v", inner, ordered, tail, err)
	}
	if got := limitedSource(inner, tail, ordered); !strings.HasSuffix(got, rangeFilter()+"ORDER BY `Timestamp` DESC\nLIMIT 5") {
		t.Errorf("unordered = %q", got)
	}
	if _, _, tail, _ := splitOrdering("SELECT Timestamp FROM otel_logs ORDER BY Timestamp"); tail != "" {
		t.Errorf("an order without a limit = %q", tail)
	}
}

func TestALimitWhoseOrderNeedsTheSourceColumnsRunsInTheUsersOwnQuery(t *testing.T) {
	t.Parallel()
	for err, needs := range map[error]bool{
		&sentError{err: exception(47, "Unknown expression identifier `l.SeverityNumber`"), statement: "x"}: true,
		exception(215, "Column 'Timestamp' is not under aggregate function"):                               true,
		exception(184, "Aggregate function count() is found in WHERE"):                                     true,
		exception(62, "Syntax error"): false,
		nil:                           false,
	} {
		if tailNeedsTheSource(err) != needs {
			t.Errorf("%v: needs the source = %v", err, !needs)
		}
	}
	ranged := "SELECT Timestamp, count() FROM otel_logs WHERE Timestamp >= 1 GROUP BY Timestamp ORDER BY count() DESC LIMIT 10;"
	if got := unlimitedSource("SELECT Timestamp, count() FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY Timestamp ORDER BY count() DESC LIMIT 10", ranged, "inner"); got != strings.TrimSuffix(ranged, ";") {
		t.Errorf("a query reading the range = %q", got)
	}
	if got := unlimitedSource("SELECT Timestamp FROM otel_logs l ORDER BY l.SeverityNumber DESC LIMIT 100", "whole", "SELECT Timestamp FROM otel_logs l "); got != "SELECT Timestamp FROM otel_logs l " {
		t.Errorf("a query without the range = %q", got)
	}
}

func TestGeneratedTraceSQLIsTrimmedFromErrors(t *testing.T) {
	t.Parallel()
	stats := TraceStatsQuery("Nope = 1", time.Minute)
	durations := DurationQuantilesQuery("Nope = 1", "ServiceName")
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"stats":      {datasource.Errorf(datasource.ErrInvalidQuery, "Unknown identifier `Nope` in %s", stats), "invalid query: Unknown identifier `Nope` in the query; the query is a condition over otel_traces, such as ServiceName = 'checkout' AND Duration > 1000000"},
		"located":    {datasource.Errorf(datasource.ErrInvalidQuery, "Syntax error (line 2, col 9): FROM otel_traces GROUP BY Le ORDER BY Le"), "invalid query: Syntax error (line 2, col 9): ...; the query is a condition over otel_traces, such as ServiceName = 'checkout' AND Duration > 1000000"},
		"durations":  {datasource.Errorf(datasource.ErrInvalidQuery, "bad %s", durations), "invalid query: bad the query AS Q\n" + traceStatsFrom + " AND (Nope = 1)\nthe query; the query is a condition over otel_traces, such as ServiceName = 'checkout' AND Duration > 1000000"},
		"other kind": {datasource.Errorf(datasource.ErrTimeout, "slow"), "query timed out: slow"},
		"plain":      {io.EOF, "EOF"},
	} {
		if got := trimGeneratedSQL(tc.err); got.Error() != tc.want {
			t.Errorf("%s: %q", name, got.Error())
		}
	}
}

func TestTraceStatsFoldIntoStepBuckets(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 11, 6, 11, 0, 0, 0, time.UTC)
	r := datasource.TimeRange{From: t0, To: t0.Add(150 * time.Second)}
	grouped := &resultSet{
		columns: []column{{name: "Time"}, {name: "Spans"}, {name: "Errors"}, {name: "Q"}},
		rows: [][]any{
			{t0, uint64(4), uint64(1), []float64{1e6, 2e6, math.NaN()}},
			{t0.Add(-time.Minute), uint64(9), uint64(9), nil},
			{t0.Add(time.Hour), uint64(9), uint64(9), nil},
			{"not a time", uint64(9), uint64(9), nil},
			{t0.Add(2 * time.Minute), uint64(0), uint64(0), []float64{1, 2, 3}},
		},
	}
	histogram := &resultSet{rows: [][]any{{2e6, uint64(3)}, {4e6, uint64(0)}, {"x"}, {"le", uint64(1)}}}
	stats := foldTraceStats(r, time.Minute, grouped, histogram)
	if len(stats.Buckets) != 3 || stats.Spans != 4 || stats.Errors != 1 || *stats.Buckets[0].P50 != 1 || stats.Buckets[0].P99 != nil || stats.Buckets[2].P50 != nil {
		t.Errorf("stats = %+v", stats)
	}
	if !reflect.DeepEqual(stats.Histogram, []datasource.DurationBucket{{LeMS: 2, Count: 3}}) {
		t.Errorf("histogram = %+v", stats.Histogram)
	}
	if cellInt("x") != 0 || quantileMillis(math.Inf(1)) != nil || quantileMillis("x") != nil {
		t.Error("cells")
	}
	if _, ok := countOf(&resultSet{}); ok {
		t.Error("an empty count read as a number")
	}
	rows := durationRows(&resultSet{columns: []column{{name: "Value"}, {name: "Spans"}, {name: "Errors"}, {name: "Q"}}, rows: [][]any{{"a", uint64(2), uint64(0), []float64{1e6, math.NaN(), 3e6}}}})
	if len(rows) != 1 || rows[0].P50 != 1 || rows[0].P95 != 0 || rows[0].P99 != 3 {
		t.Errorf("durations = %+v", rows)
	}
}

func TestGroupByNamesAColumnOrAnAttribute(t *testing.T) {
	t.Parallel()
	for attribute, want := range map[string]string{
		"resource.service.name": "ServiceName",
		"kind":                  "SpanKind",
		"resource.k8s.pod":      "ResourceAttributes['k8s.pod']",
		"span.http.route":       "SpanAttributes['http.route']",
		".http.route":           "SpanAttributes['http.route']",
	} {
		if got, ok := GroupColumn(attribute); !ok || got != want {
			t.Errorf("%s: %q", attribute, got)
		}
	}
	for _, attribute := range []string{"", "span.", "x'y", "resource.a b"} {
		if _, ok := GroupColumn(attribute); ok {
			t.Errorf("%q was accepted", attribute)
		}
	}
}

func TestTraceListQueryAddsAConditionPerFilter(t *testing.T) {
	t.Parallel()
	text, params := ListQuery(datasource.TraceListRequest{})
	if strings.Contains(text, "HAVING") || params["n"] != "2000" {
		t.Errorf("unfiltered = %s, %v", text, params)
	}
	text, params = ListQuery(datasource.TraceListRequest{Errors: true, Filter: datasource.TraceFilter{Service: "a", Operation: "b", Route: "c"}, MinDuration: time.Millisecond, Limit: 5})
	if !strings.HasSuffix(text, " HAVING countIf("+errorStatus+") > 0 AND countIf(ServiceName = {service:String}) > 0 AND countIf(SpanName = {operation:String}) > 0 AND Route = {route:String} AND TraceDuration >= {min:UInt64}\nORDER BY Start DESC, TraceId LIMIT {n:UInt64}") ||
		params["min"] != "1000000" || params["n"] != "5" || params["route"] != "c" {
		t.Errorf("filtered = %s, %v", text, params)
	}
	list := traceList(&resultSet{columns: []column{{name: "TraceId"}}, rows: [][]any{{"ABC"}}}, 1)
	if list.Complete || list.Traces[0].ID != "abc" {
		t.Errorf("list = %+v", list)
	}
}

func TestSpanCellsFoldEventsLinksAndPairs(t *testing.T) {
	t.Parallel()
	if _, err := foldEvents([]any{"not a time"}, nil, nil); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("events = %v", err)
	}
	events, err := foldEvents([]time.Time{time.UnixMilli(5)}, nil, nil)
	if err != nil || len(events) != 1 || events[0].TimeMS != 5 || events[0].Name != "" {
		t.Errorf("bare events = %+v, %v", events, err)
	}
	links := foldLinks([]string{"AB"}, nil, []string{"not a map"})
	if len(links) != 1 || links[0].TraceID != "ab" || len(links[0].Attributes) != 0 {
		t.Errorf("links = %+v", links)
	}
	if elements(5) != nil || elements(nil) != nil {
		t.Error("elements of a scalar")
	}
	_, err = spanFrame(&resultSet{columns: []column{{name: "EventTimes"}}, rows: [][]any{{[]any{"x"}}}})
	if !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("a bad event = %v", err)
	}
	pairs := pairsFrom([]any{[]any{"kind", "2"}, []any{"status", "STATUS_CODE_ERROR"}, []any{"name", "a"}, []any{"name", "a"}, []any{"x"}, "y"})
	if !reflect.DeepEqual(pairs, []datasource.TraceAttribute{{Key: "kind", Value: "Server"}, {Key: "name", Value: "a"}, {Key: "status", Value: "Error"}}) {
		t.Errorf("pairs = %+v", pairs)
	}
}

func TestSyntaxErrorsAreLocatedInTheUsersText(t *testing.T) {
	t.Parallel()
	original := "SELECT a\nFROM t WHERE $__timeFilter(Timestamp) AND"
	exp, err := macros.Expand(macros.ClickHouse, original, macros.Env{Range: datasource.TimeRange{From: time.Unix(0, 0), To: time.Unix(60, 0)}, Interval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	statement := "SELECT * FROM (\n" + exp.Text + "\n) LIMIT 0"
	for name, tc := range map[string]struct {
		message string
		want    string
	}{
		"no position": {"Syntax error somewhere", "Syntax error somewhere"},
		"huge":        {"Syntax error: failed at position 99999999999999999999 (x) (line 1, col 1): x. Expected one of: a", "Syntax error: failed to parse the query. Expected one of: a"},
		"inside":      {"Syntax error: failed at position 17 (a) (line 2, col 1): a FROM. Expected x", `Syntax error: failed at line 1, column 1 of the query, near "SELECT". Expected x`},
		"end":         {fmt.Sprintf("Syntax error: failed at position %d (end of query) (line 9, col 1): .", len(statement)), "Syntax error: failed at the end of the query (line 2, column 42)"},
	} {
		if got := locateSyntax(tc.message, statement, original, exp); got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := locateSyntax("failed at position 3", "SELECT 9", "SELECT 1", macros.Expansion{Text: "SELECT 1"}); got != "failed at position 3" {
		t.Errorf("another statement = %q", got)
	}
	if got := near("  " + strings.Repeat("ab", 20) + " x"); got != strings.Repeat("ab", 15) {
		t.Errorf("near = %q", got)
	}
	plain := &ch.Exception{Code: 62, Message: "Syntax error"}
	if err := inUsersText(io.EOF, original, exp); !errors.Is(err, io.EOF) {
		t.Errorf("not a syntax error = %v", err)
	}
	if err := inUsersText(&sentError{err: plain, statement: statement}, original, exp); err.Error() != plain.Error() {
		t.Errorf("no position = %v", err)
	}
}

func TestSyntaxDiagnosticsFallBackToTheWholeQuery(t *testing.T) {
	t.Parallel()
	exp := macros.Expansion{Text: "SELECT 1"}
	for name, err := range map[string]error{
		"not syntax":  io.EOF,
		"no position": &sentError{err: &ch.Exception{Code: 62, Message: "Syntax error"}, statement: "x"},
		"overflow":    &sentError{err: &ch.Exception{Code: 62, Message: "position 99999999999999999999"}, statement: "x"},
	} {
		if diag := syntaxDiagnostic(t.Context(), err, "SELECT 1", exp, 8, time.Second); diag.Start != 0 || diag.End != 0 || diag.Severity != datasource.SeverityError {
			t.Errorf("%s: %+v", name, diag)
		}
	}
	if diags, err := lintFailure(t.Context(), nil, &ch.Exception{Code: 209, Message: "socket"}, time.Second); err == nil || diags != nil {
		t.Errorf("transient = %v, %v", diags, err)
	}
}

func TestAdhocFiltersBecomeAdditionalTableFilters(t *testing.T) {
	t.Parallel()
	tables := []tableColumns{{tableName{"otel", "logs"}, []string{"a", "b"}}, {tableName{"otel", "other"}, []string{"c"}}}
	settings, unapplied, err := tableFilterSettings(tables, []datasource.AdhocFilter{{Key: "logs.a", Op: "=", Value: "it's"}, {Key: "z", Op: "=", Value: "1"}, {Key: "z", Op: "!=", Value: "2"}})
	if err != nil || !reflect.DeepEqual(unapplied, []string{"z"}) || !strings.HasPrefix(settings["additional_table_filters"].(string), `{'otel.logs': '`) {
		t.Errorf("settings = %v, %v, %v", settings, unapplied, err)
	}
	settings, unapplied, err = tableFilterSettings(tables, []datasource.AdhocFilter{{Key: "z", Op: "=", Value: "1"}})
	if err != nil || settings != nil || !reflect.DeepEqual(unapplied, []string{"z"}) {
		t.Errorf("nothing applies = %v, %v, %v", settings, unapplied, err)
	}
	if _, _, err := tableFilterSettings(tables, []datasource.AdhocFilter{{Key: "a", Op: "<>", Value: "1"}}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("a bad operator = %v", err)
	}
	if got := wholeMilliseconds(datasource.TimeRange{From: time.Unix(0, 1_500_000), To: time.Unix(0, 2_000_001)}); got.From != time.Unix(0, 1_000_000) || got.To != time.Unix(0, 3_000_000) {
		t.Errorf("whole = %+v", got)
	}
	if needsRange("SELECT 1") != "add $__timeFilter(column) to the WHERE clause, naming the table's time column, so the query reads only the selected time range" || readsRange("SELECT ${") {
		t.Error("ranges")
	}
}
