package clickhouse_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/testcontainers/testcontainers-go"
	tcclickhouse "github.com/testcontainers/testcontainers-go/modules/clickhouse"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/clickhouse"
	"github.com/observebase/observebase/internal/tctest"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	clickhouseImage = "clickhouse/clickhouse-server:26.8.15.10-distroless@sha256:4c918ac7ccad3c9f4b0d53e9abc939ff5f4cc101cb5a53f1832a6bcb884961b4"
	adminUser       = "otel"
	readerUser      = "observebase_ro"
	readerPassword  = "observebase"
	rootTrace       = "5b8efff798038103d269b633813fc60c"
	otherTrace      = "6c9f0008a9149214e37ac744924ad71d"
	rootSpan        = "1111111111111111"
	childSpan       = "2222222222222222"
)

const fullLogsTable = `CREATE TABLE otel.otel_logs (
    Timestamp DateTime64(9), TraceId String, SpanId String,
    SeverityText LowCardinality(String), ServiceName LowCardinality(String), Body String,
    ResourceAttributes Map(LowCardinality(String), String), LogAttributes Map(LowCardinality(String), String)
) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`

const fullTracesTable = `CREATE TABLE otel.otel_traces (
    Timestamp DateTime64(9), TraceId String, SpanId String, ParentSpanId String,
    SpanName LowCardinality(String), SpanKind LowCardinality(String), ServiceName LowCardinality(String),
    ResourceAttributes Map(LowCardinality(String), String), SpanAttributes Map(LowCardinality(String), String),
    Duration UInt64, StatusCode LowCardinality(String), StatusMessage String,
    Events Nested (Timestamp DateTime64(9), Name LowCardinality(String), Attributes Map(LowCardinality(String), String)),
    Links Nested (TraceId String, SpanId String, TraceState String, Attributes Map(LowCardinality(String), String))
) ENGINE = MergeTree ORDER BY (ServiceName, SpanName, Timestamp)`

type store struct {
	addr string
	base time.Time
}

func startClickHouse(t *testing.T) store {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (*tcclickhouse.ClickHouseContainer, error) {
		return tcclickhouse.Run(ctx, clickhouseImage,
			tcclickhouse.WithUsername(adminUser),
			tcclickhouse.WithPassword(adminUser),
			tcclickhouse.WithDatabase("otel"),
			tcclickhouse.WithInitScripts("testdata/readonly_user.sql"),
			testcontainers.WithEnv(map[string]string{"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT": "1"}),
			testcontainers.WithFiles(testcontainers.ContainerFile{HostFilePath: "testdata/dead_cluster.xml", ContainerFilePath: "/etc/clickhouse-server/config.d/dead_cluster.xml", FileMode: 0o644}),
		)
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	addr, err := c.ConnectionHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := store{addr: addr, base: time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute)}
	s.seed(t)
	return s
}

func (s store) seed(t *testing.T) {
	t.Helper()
	conn, err := ch.Open(&ch.Options{Addr: []string{s.addr}, Auth: ch.Auth{Database: "otel", Username: adminUser, Password: adminUser}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	schema, err := fs.ReadFile(os.DirFS("testdata"), "otel_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{fullLogsTable, fullTracesTable}
	for statement := range strings.SplitSeq(string(schema), ";") {
		if strings.TrimSpace(statement) != "" {
			statements = append(statements, statement)
		}
	}
	at := func(seconds int) string {
		return "toDateTime64('" + s.base.Add(time.Duration(seconds)*time.Second).Format("2006-01-02 15:04:05") + "', 9, 'UTC')"
	}
	statements = append(statements,
		"INSERT INTO otel.otel_logs VALUES "+
			"("+at(1)+", '"+rootTrace+"', '"+rootSpan+"', 'ERROR', 'checkout', 'payment declined', map('host','a'), map('user','u1','region','eu')),"+
			"("+at(2)+", '"+rootTrace+"', '"+childSpan+"', 'ERROR', 'checkout', 'payment declined', map('host','a'), map('region','eu')),"+
			"("+at(3)+", '', '', 'INFO', 'cart', 'item added', map('host','b'), map('region','us')),"+
			"("+at(64)+", '', '', 'INFO', 'cart', 'item added', map('host','b'), map('region','us')),"+
			"("+at(65)+", '', '', 'info', 'cart', 'item removed', map('host','b'), map()),"+
			"("+at(66)+", '', '', 'WARN', 'frontend', 'slow render', map('host','c'), map('it''s','quoted'))",
		"INSERT INTO otel.otel_traces VALUES "+
			"("+at(1)+", '"+rootTrace+"', '"+rootSpan+"', '', 'POST /checkout', 'SPAN_KIND_SERVER', 'checkout', map('host','a'), map('http.method','POST'), 80000000, 'Ok', '', [], [], [], [], [], [], []),"+
			"("+at(1)+", '"+rootTrace+"', '"+childSpan+"', '"+rootSpan+"', 'charge', 'SPAN_KIND_CLIENT', 'payments', map('host','p'), map('http.method','POST','card','visa'), 30000000, 'Error', 'declined', ["+at(2)+"], ['retry'], [map('attempt','2')], ['"+strings.ToUpper(otherTrace)+"'], ['3333333333333333'], [''], [map('why','follow')]),"+
			"("+at(70)+", '"+otherTrace+"', '3333333333333333', '', 'GET /', 'SPAN_KIND_SERVER', 'frontend', map(), map(), 5000000, 'Unset', '', [], [], [], [], [], [], [])",
		"INSERT INTO otel.otel_metrics_gauge VALUES "+
			"(map('host','a'), 'checkout', 'cpu_usage', 'CPU in use', '1', map('core','0'), "+at(1)+", 0.5),"+
			"(map('host','a'), 'checkout', 'cpu_usage', 'CPU in use', '1', map('core','1'), "+at(61)+", 0.7)",
		"INSERT INTO otel.otel_metrics_sum VALUES (map('host','a'), 'checkout', 'requests_total', 'Requests', '{request}', map('route','/'), "+at(1)+", 12, true)",
		"CREATE TABLE otel.dead_logs AS otel.otel_logs ENGINE = Distributed(dead_cluster, otel, otel_logs)",
		"CREATE TABLE otel.big_numbers (Timestamp DateTime64(9), Huge UInt64, Label String) ENGINE = MergeTree ORDER BY Timestamp",
		"INSERT INTO otel.big_numbers VALUES ("+at(1)+", 18446744073709551615, 'x'), ("+at(2)+", 7, 'x')",
		"CREATE USER writer IDENTIFIED WITH sha256_password BY 'writer'",
		"GRANT SELECT ON otel.* TO writer",
		"CREATE SETTINGS PROFILE ro1_profile SETTINGS readonly = 1",
		"CREATE USER ro1 IDENTIFIED WITH sha256_password BY 'ro1' SETTINGS PROFILE 'ro1_profile'",
		"GRANT SELECT ON otel.* TO ro1",
		"CREATE USER fetcher IDENTIFIED WITH sha256_password BY 'fetcher' SETTINGS PROFILE 'observebase_ro_profile'",
		"GRANT SELECT ON otel.* TO fetcher",
		"GRANT READ ON URL TO fetcher",
	)
	for _, statement := range statements {
		if err := conn.Exec(t.Context(), statement); err != nil {
			t.Fatalf("%s: %v", strings.SplitN(strings.TrimSpace(statement), "\n", 2)[0], err)
		}
	}
}

func (s store) open(t *testing.T, user, password string, mutate ...func(*clickhouse.Options)) *clickhouse.Datasource {
	t.Helper()
	opts := clickhouse.Options{Addr: s.addr, Username: user, Password: datasource.NewSecret(password)}
	for _, m := range mutate {
		m(&opts)
	}
	d, err := clickhouse.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func (s store) window() datasource.TimeRange {
	return datasource.TimeRange{From: s.base, To: s.base.Add(5 * time.Minute)}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func column(t *testing.T, f datasource.Frame, name string) []any {
	t.Helper()
	for _, field := range f.Fields {
		if field.Name == name {
			return field.Values
		}
	}
	t.Fatalf("no %s field in %+v", name, f.Fields)
	return nil
}

func names(f datasource.Frame) []string {
	out := make([]string, len(f.Fields))
	for i, field := range f.Fields {
		out[i] = field.Name
	}
	return out
}

func TestTheAdapterReadsSeededRowsFromARealClickHouse(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a ClickHouse container")
	}
	s := startClickHouse(t)
	d := s.open(t, readerUser, readerPassword)
	w := s.window()

	t.Run("a read-only user passes the health check", func(t *testing.T) {
		if err := d.CheckHealth(t.Context()); err != nil || d.Type() != "clickhouse" {
			t.Fatalf("health = %v", err)
		}
	})

	t.Run("an unsafe or wrong user is refused", func(t *testing.T) {
		for name, tc := range map[string]struct {
			user, password string
			kind           error
			text           string
		}{
			"writer":   {"writer", "writer", datasource.ErrNotReadOnly, "datasource user is not read-only"},
			"readonly": {"ro1", "ro1", datasource.ErrNotReadOnly, "read-only user must use readonly=2 so per-query limits can be set"},
			"url":      {"fetcher", "fetcher", datasource.ErrUnsafeGrant, "datasource user holds the READ ON URL grant"},
			"password": {readerUser, "wrong-XQZ", datasource.ErrAuthFailed, "authentication failed"},
		} {
			other := s.open(t, tc.user, tc.password)
			err := other.CheckHealth(t.Context())
			if !errors.Is(err, tc.kind) || !strings.Contains(errText(err), tc.text) || strings.Contains(errText(err), "XQZ") {
				t.Errorf("%s: health = %v", name, err)
			}
			if _, err := other.QueryInstant(t.Context(), datasource.Query{Text: "SELECT 1"}, w); !errors.Is(err, tc.kind) {
				t.Errorf("%s: query = %v", name, err)
			}
		}
	})

	t.Run("a closed port reads as unavailable", func(t *testing.T) {
		other := s.open(t, readerUser, readerPassword, func(o *clickhouse.Options) { o.Addr = "127.0.0.1:1" })
		if err := other.CheckHealth(t.Context()); !errors.Is(err, datasource.ErrUnavailable) || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("health = %v", err)
		}
	})

	t.Run("a range query groups rows into one series per label", func(t *testing.T) {
		frames, err := d.QueryRange(t.Context(), datasource.Query{Text: "SELECT $__timeInterval(Timestamp) AS t, ServiceName, count() AS n FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY t, ServiceName ORDER BY t DESC"}, w, time.Minute)
		if err != nil || len(frames) != 3 {
			t.Fatalf("frames = %+v, %v", frames, err)
		}
		byService := map[string][]any{}
		for _, f := range frames {
			byService[f.Labels["ServiceName"]] = column(t, f, "n")
			if times := column(t, f, "Time"); len(times) > 1 && !times[0].(time.Time).Before(times[1].(time.Time)) {
				t.Errorf("times are not ascending: %v", times)
			}
		}
		if !slices.Equal(byService["cart"], []any{1.0, 2.0}) || !slices.Equal(byService["checkout"], []any{2.0}) {
			t.Errorf("counts = %v", byService)
		}
		if _, err := d.QueryRange(t.Context(), datasource.Query{Text: "SELECT 1"}, w, time.Millisecond); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("a short step = %v", err)
		}
		table, err := d.QueryRange(t.Context(), datasource.Query{Text: "SELECT ServiceName, Body FROM otel_logs WHERE $__timeFilter(Timestamp) ORDER BY Timestamp", Format: "table"}, w, time.Minute)
		if err != nil || len(table) != 1 || len(column(t, table[0], "Body")) != 6 {
			t.Errorf("table = %+v, %v", table, err)
		}
		none, err := d.QueryRange(t.Context(), datasource.Query{Text: "SELECT Timestamp, Body FROM otel_logs WHERE Timestamp < now() - INTERVAL 10 YEAR"}, w, time.Minute)
		if err != nil || len(none) != 1 || none[0].Labels != nil || len(none[0].Fields) != 1 {
			t.Errorf("no rows = %+v, %v", none, err)
		}
	})

	t.Run("limits on series, points and rows are enforced", func(t *testing.T) {
		series := "SELECT $__timeInterval(Timestamp) AS t, ServiceName, count() AS n FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY t, ServiceName"
		for name, tc := range map[string]struct {
			q    datasource.Query
			want string
		}{
			"series":       {datasource.Query{Text: series, Limits: datasource.Limits{MaxSeries: 2}}, "query limit exceeded: result exceeds 2 series"},
			"points":       {datasource.Query{Text: series, Limits: datasource.Limits{MaxPoints: 3}}, "query limit exceeded: result exceeds 3 points"},
			"table points": {datasource.Query{Text: series, Format: "table", Limits: datasource.Limits{MaxPoints: 3}}, "query limit exceeded: result exceeds 3 points"},
			"rows":         {datasource.Query{Text: "SELECT * FROM otel_logs WHERE $__timeFilter(Timestamp)", Limits: datasource.Limits{MaxRows: 4}}, "query limit exceeded: "},
		} {
			if _, err := d.QueryRange(t.Context(), tc.q, w, time.Minute); !errors.Is(err, datasource.ErrLimitExceeded) || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT number FROM numbers(10)", Limits: datasource.Limits{MaxPoints: 5}}, w); !errors.Is(err, datasource.ErrLimitExceeded) {
			t.Errorf("instant points = %v", err)
		}
	})

	t.Run("log lines over the row limit are cut to the newest", func(t *testing.T) {
		lines := datasource.Query{Text: "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp)", Format: "logs", Limits: datasource.Limits{MaxRows: 2}}
		instant, err := d.QueryInstant(t.Context(), lines, w)
		if err != nil || len(instant) != 1 || !slices.Equal(column(t, instant[0], "Body"), []any{"slow render", "item removed"}) || instant[0].Meta == nil || !instant[0].Meta.Truncated {
			t.Errorf("instant = %+v, %v", instant, err)
		}
		ranged, err := d.QueryRange(t.Context(), lines, w, time.Minute)
		if err != nil || len(ranged) != 1 || len(column(t, ranged[0], "Body")) != 2 || ranged[0].Meta == nil || !ranged[0].Meta.Truncated {
			t.Errorf("range = %+v, %v", ranged, err)
		}
		untimed := lines
		untimed.Text = "SELECT Body FROM otel_logs WHERE $__timeFilter(Timestamp)"
		if _, err := d.QueryInstant(t.Context(), untimed, w); !errors.Is(err, datasource.ErrLimitExceeded) {
			t.Errorf("lines without a time = %v", err)
		}
	})

	t.Run("an instant query returns one table frame with typed columns", func(t *testing.T) {
		var expanded string
		frames, err := d.QueryInstant(t.Context(), datasource.Query{
			Text: "SELECT Timestamp, ServiceName, LogAttributes, toDecimal64(1.5, 2) AS dec, true AS flag, toUUID('00000000-0000-0000-0000-000000000001') AS id, " +
				"toIPv4('10.0.0.1') AS ip, toDate('2026-01-02') AS day, [1, 2] AS nums, CAST(NULL, 'Nullable(String)') AS nothing, ('a', 1) AS pair, toInt128(5) AS wide " +
				"FROM otel_logs WHERE $__timeFilter(Timestamp) AND ServiceName = '${service}' ORDER BY Timestamp LIMIT 1;",
			Variables:  []datasource.Variable{{Name: "service", Values: []string{"checkout"}}},
			OnExpanded: func(text string) { expanded = text },
		}, w)
		if err != nil || len(frames) != 1 {
			t.Fatalf("frames = %+v, %v", frames, err)
		}
		f := frames[0]
		want := []string{"Timestamp", "ServiceName", "LogAttributes", "dec", "flag", "id", "ip", "day", "nums", "nothing", "pair", "wide", "TimeNs"}
		if got := names(f); !slices.Equal(got, want) && !slices.Equal(got, want[:len(want)-1]) {
			t.Errorf("columns = %v", got)
		}
		row := map[string]any{}
		for _, field := range f.Fields {
			row[field.Name] = field.Values[0]
		}
		if row["ServiceName"] != "checkout" || row["dec"] != 1.5 || row["flag"] != true || row["id"] != "00000000-0000-0000-0000-000000000001" ||
			row["ip"] != "10.0.0.1" || row["nums"] != "[1,2]" || row["nothing"] != nil || row["wide"] != 5.0 || row["LogAttributes"] != `{"region":"eu","user":"u1"}` {
			t.Errorf("row = %+v", row)
		}
		if at, ok := row["Timestamp"].(time.Time); !ok || !at.Equal(s.base.Add(time.Second)) {
			t.Errorf("timestamp = %v", row["Timestamp"])
		}
		if strings.Contains(expanded, "$") || strings.HasSuffix(expanded, ";") || !strings.Contains(expanded, "'checkout'") {
			t.Errorf("expanded = %q", expanded)
		}
	})

	t.Run("values beyond 2^53 are kept as strings with a warning", func(t *testing.T) {
		frames, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT Huge FROM big_numbers WHERE $__timeFilter(Timestamp) ORDER BY Timestamp"}, w)
		if err != nil || !slices.Equal(column(t, frames[0], "Huge"), []any{"18446744073709551615", "7"}) {
			t.Errorf("table = %+v, %v", frames, err)
		}
		frames, err = d.QueryRange(t.Context(), datasource.Query{Text: "SELECT Timestamp AS t, Label, Huge FROM big_numbers WHERE $__timeFilter(Timestamp) ORDER BY t"}, w, time.Minute)
		if err != nil || len(frames) != 1 || frames[0].Meta == nil || !strings.Contains(frames[0].Meta.Warning, "2^53") {
			t.Errorf("series = %+v, %v", frames, err)
		}
	})

	t.Run("variable values come from the first column without repeats", func(t *testing.T) {
		values, err := d.VariableValues(t.Context(), datasource.Query{Text: "SELECT ServiceName FROM otel_logs WHERE $__timeFilter(Timestamp) ORDER BY ServiceName"}, w)
		if err != nil || !slices.Equal(values, []string{"cart", "checkout", "frontend"}) {
			t.Errorf("values = %v, %v", values, err)
		}
		values, err = d.VariableValues(t.Context(), datasource.Query{Text: "SELECT min(Timestamp) FROM otel_logs WHERE $__timeFilter(Timestamp) UNION ALL SELECT NULL"}, w)
		if err != nil || len(values) != 1 || !strings.HasSuffix(values[0], "Z") {
			t.Errorf("times = %v, %v", values, err)
		}
	})

	t.Run("statements other than one SELECT are refused before they run", func(t *testing.T) {
		for query, kind := range map[string]error{
			"INSERT INTO otel_logs (Body) VALUES ('x')": datasource.ErrForbiddenQuery,
			"SELEC 1":            datasource.ErrInvalidQuery,
			"SELECT 1; SELECT 2": datasource.ErrForbiddenQuery,
			"SELECT * FROM url('http://example.com', CSV)":           datasource.ErrForbiddenQuery,
			"SELECT 1 SETTINGS readonly = 0":                         datasource.ErrForbiddenQuery,
			"SELECT * FROM system.tables INTO OUTFILE 'x'":           datasource.ErrForbiddenQuery,
			"SELECT * FROM format(JSONEachRow, '{\"a\":1}')":         datasource.ErrForbiddenQuery,
			"SELECT * FROM dead_logs WHERE $__timeFilter(Timestamp)": datasource.ErrUnavailable,
			"SELECT * FROM missing_table":                            datasource.ErrInvalidQuery,
			"SELECT ${":                                              datasource.ErrInvalidQuery,
		} {
			if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: query}, w); !errors.Is(err, kind) {
				t.Errorf("%q: err = %v", query, err)
			}
		}
		if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT 1"}, datasource.TimeRange{}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("no range = %v", err)
		}
		if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT format('{}', 'x')"}, w); err != nil {
			t.Errorf("format as a scalar = %v", err)
		}
	})

	t.Run("an explore query must read the time range", func(t *testing.T) {
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT count() FROM otel_logs", Explore: true}, w)
		if !errors.Is(err, datasource.ErrInvalidQuery) || !strings.Contains(err.Error(), "add $__timeFilter(Timestamp) to the WHERE clause") {
			t.Errorf("logs = %v", err)
		}
		_, err = d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT count() FROM big_numbers", Explore: true}, w)
		if !errors.Is(err, datasource.ErrInvalidQuery) || !strings.Contains(err.Error(), "naming the table's time column") {
			t.Errorf("other = %v", err)
		}
		if _, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT count() FROM otel_metrics_sum WHERE $__timeFilter(TimeUnix)", Explore: true}, w); err != nil {
			t.Errorf("with a range = %v", err)
		}
	})

	t.Run("a syntax error names the line and column of the user's text", func(t *testing.T) {
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT count(\nFROM otel_logs WHERE $__timeFilter(Timestamp) AND"}, w)
		if !errors.Is(err, datasource.ErrInvalidQuery) || !strings.Contains(err.Error(), "failed at") || strings.Contains(err.Error(), "toDateTime64") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("a slow query times out", func(t *testing.T) {
		_, err := d.QueryInstant(t.Context(), datasource.Query{Text: "SELECT sleepEachRow(1) FROM numbers(3)", Limits: datasource.Limits{Timeout: time.Second}}, w)
		if !errors.Is(err, datasource.ErrTimeout) {
			t.Errorf("err = %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := d.QueryInstant(ctx, datasource.Query{Text: "SELECT 1"}, w); err == nil {
			t.Error("a cancelled query ran")
		}
	})

	t.Run("ad hoc filters apply to tables that have the column", func(t *testing.T) {
		frames, err := d.QueryInstant(t.Context(), datasource.Query{
			Text:    "SELECT Body FROM otel_logs WHERE $__timeFilter(Timestamp) ORDER BY Timestamp",
			Filters: []datasource.AdhocFilter{{Key: "ServiceName", Op: "=", Value: "cart"}, {Key: "otel_logs.SeverityText", Op: "!=", Value: "info"}, {Key: "pod", Op: "=", Value: "x"}},
		}, w)
		if err != nil || !slices.Equal(column(t, frames[0], "Body"), []any{"item added", "item added"}) {
			t.Fatalf("frames = %+v, %v", frames, err)
		}
		if meta := frames[0].Meta; meta == nil || !slices.Equal(meta.UnappliedFilters, []string{"pod"}) {
			t.Errorf("meta = %+v", meta)
		}
		frames, err = d.QueryInstant(t.Context(), datasource.Query{
			Text:    "SELECT Body FROM otel.otel_logs WHERE $__timeFilter(Timestamp)",
			Filters: []datasource.AdhocFilter{{Key: "otel.otel_logs.Body", Op: "=~", Value: "slow.*"}},
		}, w)
		if err != nil || !slices.Equal(column(t, frames[0], "Body"), []any{"slow render"}) {
			t.Errorf("regex = %+v, %v", frames, err)
		}
	})

	t.Run("lines read the newest rows first and mark a cut", func(t *testing.T) {
		q := datasource.Query{Text: "SELECT Timestamp, Body FROM otel_logs WHERE ServiceName != '' ORDER BY Body"}
		frames, err := d.Lines(t.Context(), datasource.LinesRequest{Query: q, Range: w, Limit: 2})
		if err != nil || len(frames) != 1 || !slices.Equal(column(t, frames[0], "Body"), []any{"slow render", "item removed"}) || frames[0].Meta == nil || !frames[0].Meta.Truncated {
			t.Fatalf("lines = %+v, %v", frames, err)
		}
		frames, err = d.Lines(t.Context(), datasource.LinesRequest{Query: q, Range: w, Limit: 10, Direction: datasource.Forward})
		if err != nil || len(column(t, frames[0], "Body")) != 6 || column(t, frames[0], "Body")[0] != "payment declined" || frames[0].Meta != nil {
			t.Errorf("forward = %+v, %v", frames, err)
		}
		if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: "SELECT Body FROM otel_logs"}, Range: w, Limit: 2}); !errors.Is(err, datasource.ErrInvalidQuery) || !strings.Contains(err.Error(), "the query must select Timestamp") {
			t.Errorf("no timestamp = %v", err)
		}
		if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: "SELECT Timestamp FROM otel_logs WHERE"}, Range: w, Limit: 2}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("a syntax error = %v", err)
		}
		if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: "SELECT Timestamp FROM otel_logs LIMIT 1 BY Body UNION ALL SELECT Timestamp FROM otel_logs"}, Range: w, Limit: 2}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("a set operation = %v", err)
		}
	})

	t.Run("pages are read by offset with an exact total", func(t *testing.T) {
		q := datasource.Query{Text: "SELECT Timestamp, ServiceName, Body FROM otel_logs"}
		frames, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: w, Page: 2, PageSize: 4})
		if err != nil || info.Total != 6 || info.HasNext || info.Page != 2 || info.Plain || len(column(t, frames[0], "Body")) != 2 {
			t.Errorf("page = %+v, %+v, %v", frames, info, err)
		}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: w, PageSize: 2, Sort: &datasource.PageSort{Column: "ServiceName", Descending: true}})
		if err != nil || !info.HasNext || info.Next == nil || info.Next.Page != 2 || !slices.Equal(column(t, frames[0], "ServiceName"), []any{"frontend", "checkout"}) {
			t.Errorf("sorted = %+v, %+v, %v", frames, info, err)
		}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: w, Page: 2, PageSize: 4, Sort: &datasource.PageSort{Column: "Timestamp"}})
		if err != nil || info.Total != 6 || len(column(t, frames[0], "Body")) != 2 || column(t, frames[0], "Body")[1] != "slow render" {
			t.Errorf("oldest first = %+v, %+v, %v", frames, info, err)
		}
		limited := datasource.Query{Text: q.Text + " ORDER BY Timestamp ASC LIMIT 3"}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: limited, Range: w, Page: 1, PageSize: 2, Sort: &datasource.PageSort{Column: "ServiceName"}})
		if err != nil || info.Total != 3 || !info.HasNext || len(column(t, frames[0], "Body")) != 2 {
			t.Errorf("limited = %+v, %+v, %v", frames, info, err)
		}
		for text, total := range map[string]int64{
			"SELECT Timestamp, Body FROM otel_logs l WHERE $__timeFilter(Timestamp) ORDER BY l.SeverityText, l.Timestamp LIMIT 2":                      2,
			"SELECT Timestamp, count() AS n FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY Timestamp ORDER BY count() DESC, Timestamp LIMIT 3": 3,
			"SELECT Timestamp, Body FROM otel_logs l ORDER BY l.SeverityText LIMIT 2":                                                                  6,
		} {
			_, info, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: text}, Range: w, Page: 1, PageSize: 10, Sort: &datasource.PageSort{Column: "Timestamp"}})
			if err != nil || info.Total != total {
				t.Errorf("%s: %+v, %v", text, info, err)
			}
			if _, err := d.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: text}, Range: w, Limit: 10}); err != nil {
				t.Errorf("%s: lines %v", text, err)
			}
		}
		if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: q, Range: w, PageSize: 2, Sort: &datasource.PageSort{Column: "Pod"}}); !errors.Is(err, datasource.ErrInvalidQuery) || !strings.Contains(err.Error(), "the columns are Timestamp, ServiceName, Body") {
			t.Errorf("a missing sort column = %v", err)
		}
		plain := datasource.Query{Text: "SELECT ServiceName, count() AS n FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY ServiceName"}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: plain, Range: w, Page: 1, PageSize: 2, Sort: &datasource.PageSort{Column: "Timestamp"}})
		if err != nil || !info.Plain || info.Total != 3 || !slices.Equal(column(t, frames[0], "ServiceName"), []any{"cart", "checkout"}) {
			t.Errorf("plain = %+v, %+v, %v", frames, info, err)
		}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: plain.Text + " ORDER BY n DESC"}, Range: w, PageSize: 1, Sort: &datasource.PageSort{Column: "n"}})
		if err != nil || !info.Plain || column(t, frames[0], "n")[0] != 1.0 {
			t.Errorf("plain sorted = %+v, %+v, %v", frames, info, err)
		}
		frames, info, err = d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp) ORDER BY Body"}, Range: w, PageSize: 1, AsWritten: true})
		if err != nil || !info.Plain || column(t, frames[0], "Body")[0] != "item added" {
			t.Errorf("as written = %+v, %+v, %v", frames, info, err)
		}
		if _, _, err := d.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: "SELECT ServiceName FROM otel_logs"}, Range: w, PageSize: 1}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("a plain query without a range = %v", err)
		}
	})

	t.Run("discovery lists tables, columns, metrics, labels, values and samples", func(t *testing.T) {
		ctx := t.Context()
		cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Search: "OTEL_"})
		var kinds []string
		for _, table := range cat.Tables {
			kinds = append(kinds, table.Name+":"+table.Kind)
		}
		if err != nil || !slices.Equal(kinds, []string{"otel_logs:logs", "otel_metrics_gauge:metrics_gauge", "otel_metrics_sum:metrics_sum", "otel_traces:traces"}) {
			t.Errorf("tables = %v, %v", kinds, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverColumns, Table: "otel_logs", Search: "attr"})
		if err != nil || !slices.Equal(cat.Columns, []datasource.Column{{Name: "ResourceAttributes", Type: "Map(LowCardinality(String), String)"}, {Name: "LogAttributes", Type: "Map(LowCardinality(String), String)"}}) {
			t.Errorf("columns = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics})
		if err != nil || !slices.Equal(cat.Metrics, []datasource.Metric{
			{Name: "cpu_usage", Type: "gauge", Help: "CPU in use", Unit: "1", Table: "otel_metrics_gauge"},
			{Name: "requests_total", Type: "sum", Help: "Requests", Unit: "{request}", Table: "otel_metrics_sum"},
		}) {
			t.Errorf("metrics = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: "cpu_usage"})
		if err != nil || !slices.Equal(cat.Labels, []string{"ServiceName", "MetricName", "MetricDescription", "MetricUnit", "ResourceAttributes['host']", "Attributes['core']"}) {
			t.Errorf("labels = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Table: "otel_logs", Search: "re"})
		if err != nil || !slices.Equal(cat.Labels, []string{"LogAttributes['region']"}) {
			t.Errorf("searched labels = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Metric: "cpu_usage", Label: "Attributes['core']"})
		if err != nil || !slices.Equal(cat.Values, []string{"0", "1"}) {
			t.Errorf("map values = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Table: "otel_logs", Label: "ServiceName", Search: "C"})
		if err != nil || !slices.Equal(cat.Values, []string{"cart", "checkout"}) {
			t.Errorf("values = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: "otel_traces", Limit: 50})
		if err != nil || cat.Sample == nil || len(column(t, *cat.Sample, "SpanName")) != 3 {
			t.Errorf("sample = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: "big_numbers"})
		if err != nil || len(column(t, *cat.Sample, "Huge")) != 2 {
			t.Errorf("sample without a known time column = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory})
		if err != nil || cat.FamiliesTotal != 6 || cat.Families[0].Name != "big_numbers" || cat.Families[0].Series != 2 {
			t.Errorf("inventory = %+v, %v", cat, err)
		}
		cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: "otel_logs"})
		if err != nil || len(cat.Families) != 1 || cat.Families[0].Type != "logs" || cat.Families[0].Series != 6 || !slices.Contains(cat.Families[0].Labels, "Body") {
			t.Errorf("scoped inventory = %+v, %v", cat, err)
		}
		for name, tc := range map[string]struct {
			req  datasource.DiscoverRequest
			kind error
		}{
			"kind":           {datasource.DiscoverRequest{Kind: "everything"}, datasource.ErrInvalidQuery},
			"no table":       {datasource.DiscoverRequest{Kind: datasource.DiscoverColumns}, datasource.ErrInvalidQuery},
			"missing table":  {datasource.DiscoverRequest{Kind: datasource.DiscoverColumns, Table: "nope"}, datasource.ErrNotFound},
			"missing metric": {datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: "nope"}, datasource.ErrNotFound},
			"no label":       {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Table: "otel_logs"}, datasource.ErrInvalidQuery},
			"bad label":      {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Table: "otel_logs", Label: "Pod"}, datasource.ErrInvalidQuery},
			"not a map":      {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Table: "otel_logs", Label: "Body['x']"}, datasource.ErrInvalidQuery},
			"value metric":   {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Metric: "nope", Label: "x"}, datasource.ErrNotFound},
			"sample table":   {datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: "nope"}, datasource.ErrNotFound},
			"labels table":   {datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Table: "nope"}, datasource.ErrNotFound},
			"values table":   {datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Table: "nope", Label: "x"}, datasource.ErrNotFound},
			"scope":          {datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: "nope"}, datasource.ErrNotFound},
		} {
			if _, err := d.Discover(ctx, tc.req); !errors.Is(err, tc.kind) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})

	t.Run("services come from the logs or traces table", func(t *testing.T) {
		logs, err := d.Services(t.Context(), datasource.ServiceRequest{Range: w, Limit: 2})
		if err != nil || !slices.Equal(logs.Values, []string{"cart", "checkout"}) || logs.Field != clickhouse.ServiceColumn || logs.Signal != telemetry.Logs {
			t.Errorf("logs = %+v, %v", logs, err)
		}
		traces, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Traces, Range: w, Limit: 10})
		if err != nil || !slices.Equal(traces.Values, []string{"checkout", "frontend", "payments"}) {
			t.Errorf("traces = %+v, %v", traces, err)
		}
		if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: "profiles"}); err == nil {
			t.Error("an unknown signal was read")
		}
	})

	t.Run("dependencies pair the services of a span and its parent", func(t *testing.T) {
		got, err := d.Dependencies(t.Context(), w)
		if want := []datasource.ServiceDependency{{Parent: "checkout", Child: "payments", Calls: 1}}; err != nil || !slices.Equal(got, want) {
			t.Errorf("dependencies = %+v, %v", got, err)
		}
		if _, err := d.Dependencies(t.Context(), datasource.TimeRange{}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("no range = %v", err)
		}
	})
	t.Run("a trace reads its spans with events and links", func(t *testing.T) {
		f, err := d.Trace(t.Context(), rootTrace, w, 10)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(column(t, f, "SpanName"), []any{"POST /checkout", "charge"}) || !slices.Equal(column(t, f, "SpanKind"), []any{"Server", "Client"}) ||
			!slices.Equal(column(t, f, "Duration"), []any{8e7, 3e7}) || column(t, f, "SpanAttributes")[1] != `{"card":"visa","http.method":"POST"}` {
			t.Errorf("spans = %+v", f.Fields)
		}
		events := column(t, f, "SpanEvents")
		if events[0] != "[]" || !strings.Contains(events[1].(string), `"name":"retry"`) || !strings.Contains(events[1].(string), `"attempt":"2"`) {
			t.Errorf("events = %v", events)
		}
		links := column(t, f, "SpanLinks")
		if links[0] != "[]" || !strings.Contains(links[1].(string), `"trace_id":"`+otherTrace+`"`) || !strings.Contains(links[1].(string), `"why":"follow"`) {
			t.Errorf("links = %v", links)
		}
		f, err = d.Trace(t.Context(), rootTrace, w, 1)
		if err != nil || f.Meta == nil || !f.Meta.Truncated || f.Meta.RowsTotal != 2 {
			t.Errorf("cut = %+v, %v", f.Meta, err)
		}
		if _, err := d.Trace(t.Context(), "00000000000000000000000000000abc", w, 10); !errors.Is(err, datasource.ErrNotFound) {
			t.Errorf("missing = %v", err)
		}
	})

	t.Run("traces are listed newest first with their root", func(t *testing.T) {
		list, err := d.ListTraces(t.Context(), datasource.TraceListRequest{Range: w})
		if err != nil || !list.Complete || len(list.Traces) != 2 || list.Traces[0].ID != otherTrace || list.Traces[1].RootService != "checkout" || list.Traces[1].Route != "POST /checkout" || list.Traces[1].Duration != 80*time.Millisecond {
			t.Errorf("list = %+v, %v", list, err)
		}
		list, err = d.ListTraces(t.Context(), datasource.TraceListRequest{Range: w, Errors: true, Filter: datasource.TraceFilter{Service: "payments", Operation: "charge", Route: "POST /checkout"}, MinDuration: time.Millisecond, Limit: 1})
		if err != nil || len(list.Traces) != 1 || list.Traces[0].ID != rootTrace || list.Complete {
			t.Errorf("filtered = %+v, %v", list, err)
		}
		if _, err := d.ListTraces(t.Context(), datasource.TraceListRequest{}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("no range = %v", err)
		}
	})

	t.Run("trace logs read the lines of a trace or span", func(t *testing.T) {
		frames, err := d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: rootTrace, Range: w, Limit: 1})
		if err != nil || len(frames) != 1 || frames[0].Meta == nil || !frames[0].Meta.Truncated || column(t, frames[0], "SpanId")[0] != childSpan {
			t.Errorf("trace = %+v, %v", frames, err)
		}
		frames, err = d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: rootTrace, SpanID: rootSpan, Range: w, Limit: 5})
		if err != nil || len(column(t, frames[0], "Body")) != 1 {
			t.Errorf("span = %+v, %v", frames, err)
		}
		if _, err := d.TraceLogs(t.Context(), datasource.TraceLogsRequest{TraceID: "x", Range: w, Limit: 5}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("bad id = %v", err)
		}
	})

	t.Run("trace stats bucket spans, errors and durations", func(t *testing.T) {
		stats, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "Duration > 1000000", Range: w, Step: time.Minute})
		if err != nil || stats.Spans != 3 || stats.Errors != 1 || len(stats.Buckets) != 5 || stats.Buckets[0].Spans != 2 || stats.Buckets[0].P50 == nil || len(stats.Histogram) != 3 {
			t.Fatalf("stats = %+v, %v", stats, err)
		}
		_, err = d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "NoSuchColumn = 1", Range: w, Step: time.Minute})
		if !errors.Is(err, datasource.ErrInvalidQuery) || !strings.HasSuffix(err.Error(), "the query is a condition over otel_traces, such as ServiceName = 'checkout' AND Duration > 1000000") || strings.Contains(err.Error(), "toStartOfInterval") {
			t.Errorf("unknown column = %v", err)
		}
		for name, query := range map[string]string{
			"select":    "SELECT 1",
			"comment":   "Duration > 1 -- x",
			"statement": "Duration > 1; SELECT 1",
			"close":     "Duration > 1)",
			"open":      "(Duration > 1",
			"literal":   "Duration > 'x",
			"wrap":      "a) OR (b",
			"forbidden": "ServiceName IN (SELECT * FROM url('http://x', CSV))",
		} {
			if _, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: query, Range: w, Step: time.Minute}); err == nil {
				t.Errorf("%s: no error", name)
			}
		}
		if _, err := d.TraceStats(t.Context(), datasource.TraceStatsRequest{Query: "1", Step: time.Minute}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("no range = %v", err)
		}
	})

	t.Run("trace durations give exact quantiles per group", func(t *testing.T) {
		out, err := d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "", GroupBy: "resource.service.name", Range: w})
		if err != nil || !out.Exact || out.Window.Spans != 3 || out.Window.Errors != 1 || len(out.Groups) != 3 || out.Groups[0].Value != "checkout" && out.Groups[0].Spans != 1 {
			t.Fatalf("durations = %+v, %v", out, err)
		}
		out, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Query: "ServiceName != 'frontend'", GroupBy: "span.card", Range: w})
		if err != nil || len(out.Groups) != 1 || out.Groups[0].Value != "visa" || out.Groups[0].P50 != 30 {
			t.Errorf("by attribute = %+v, %v", out, err)
		}
		out, err = d.TraceDurations(t.Context(), datasource.TraceDurationRequest{Range: w})
		if err != nil || out.Groups != nil || out.Window.P99 != 80 {
			t.Errorf("window = %+v, %v", out, err)
		}
		for name, req := range map[string]datasource.TraceDurationRequest{
			"group":  {GroupBy: "1bad", Range: w},
			"select": {Query: "SELECT 1", Range: w},
			"wrap":   {Query: "a) OR (b", Range: w},
			"range":  {},
			"column": {Query: "Nope = 1", Range: w},
		} {
			if _, err := d.TraceDurations(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})

	t.Run("trace attributes are gathered per trace", func(t *testing.T) {
		sets, err := d.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{rootTrace, otherTrace, "00000000000000000000000000000abc"}, Range: w, MaxSpans: 10})
		if err != nil || len(sets) != 2 || sets[0].ID != rootTrace {
			t.Fatalf("sets = %+v, %v", sets, err)
		}
		for _, want := range []datasource.TraceAttribute{{Key: "kind", Value: "Client"}, {Key: "status", Value: "Error"}, {Key: "span.card", Value: "visa"}, {Key: "resource.host", Value: "p"}, {Key: "name", Value: "charge"}} {
			if !slices.Contains(sets[0].Attributes, want) {
				t.Errorf("missing %+v in %+v", want, sets[0].Attributes)
			}
		}
		if _, err := d.TraceAttributes(t.Context(), datasource.TraceAttributesRequest{IDs: []string{rootTrace}}); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("no range = %v", err)
		}
	})

	t.Run("log facets count every column and log attribute", func(t *testing.T) {
		q := datasource.Query{Text: "SELECT * FROM otel_logs"}
		facets, err := d.LogFacets(t.Context(), datasource.FacetRequest{Query: q, Range: w, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]datasource.FacetField{}
		for _, field := range facets.Fields {
			byName[field.Name] = field
		}
		if f := byName["ServiceName"]; f.Kind != datasource.FacetKindColumn || !f.Exact || f.Cardinality != 3 || !f.Truncated || f.Values[0] != (datasource.FacetValue{Value: "cart", Count: 3}) {
			t.Errorf("service = %+v", f)
		}
		if f := byName["LogAttributes.region"]; f.Cardinality != 3 || !slices.Contains(f.Values, datasource.FacetValue{Value: "eu", Count: 2}) {
			t.Errorf("region = %+v", f)
		}
		if _, found := byName["Body"]; found {
			t.Error("the body was faceted")
		}
		facets, err = d.LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: "SELECT ServiceName FROM otel_logs WHERE $__timeFilter(Timestamp) ORDER BY ServiceName LIMIT 100"}, Range: w, Limit: 5, Fields: []string{"ServiceName", "ServiceName"}})
		if err != nil || len(facets.Fields) != 1 || facets.Fields[0].Cardinality != 3 {
			t.Errorf("requested = %+v, %v", facets, err)
		}
		facets, err = d.LogFacets(t.Context(), datasource.FacetRequest{Query: q, Range: w, Limit: 5, Fields: []string{"LogAttributes.user"}})
		if err != nil || len(facets.Fields) != 1 || len(facets.Fields[0].Values) != 2 {
			t.Errorf("an attribute = %+v, %v", facets, err)
		}
		for name, req := range map[string]datasource.FacetRequest{
			"field":   {Query: q, Range: w, Fields: []string{"Pod"}},
			"range":   {Query: datasource.Query{Text: "SELECT ServiceName FROM otel_logs"}, Range: w},
			"no time": {Query: q},
			"union":   {Query: datasource.Query{Text: "SELECT * FROM otel_logs UNION ALL SELECT * FROM otel_logs"}, Range: w},
			"guard":   {Query: datasource.Query{Text: "DROP TABLE otel_logs"}, Range: w},
			"macro":   {Query: datasource.Query{Text: "SELECT ${"}, Range: w},
			"column":  {Query: datasource.Query{Text: "SELECT Nope FROM otel_logs"}, Range: w},
		} {
			if _, err := d.LogFacets(t.Context(), req); err == nil {
				t.Errorf("%s: no error", name)
			}
		}
	})

	t.Run("lint finds syntax errors and unknown names", func(t *testing.T) {
		for query, want := range map[string]datasource.Diagnostic{
			"SELECT count() FROM otel_logs WHERE $__timeFilter(Timestamp)":      {},
			"SELECT count( FROM otel_logs":                                      {Severity: datasource.SeverityError, Message: `Syntax error: failed at line 1, column 13 of the query, near "("`, Start: 12, End: 28},
			"SELECT nope FROM otel_logs":                                        {Severity: datasource.SeverityError, Message: "Unknown expression identifier `nope`"},
			"INSERT INTO otel_logs VALUES (1)":                                  {Severity: datasource.SeverityError, Message: "only a single SELECT statement is allowed"},
			"SELECT ${":                                                         {Severity: datasource.SeverityError, Message: `unterminated "${" at offset 7`},
			"SELECT count(\nFROM otel_logs\nWHERE ServiceName = '$service' AND": {Severity: datasource.SeverityError, Message: `Syntax error: failed at line 1, column 13 of the query, near "("`, Start: 12, End: 63},
			"SELECT 1 FROM otel_logs\nWHERE ServiceName = '$service' AND (":     {Severity: datasource.SeverityError, Message: `Syntax error: failed at line 2, column 36 of the query, near "("`, Start: 59, End: 60},
		} {
			diags, err := d.Lint(t.Context(), query)
			if err != nil || want == (datasource.Diagnostic{}) && len(diags) != 0 || want != (datasource.Diagnostic{}) && (len(diags) != 1 || diags[0] != want) {
				t.Errorf("%q: %+v, %v", query, diags, err)
			}
		}
		writer := s.open(t, "writer", "writer")
		diags, err := writer.Lint(t.Context(), "SELECT 1")
		if err != nil || len(diags) != 1 || diags[0].Severity != datasource.SeverityWarning || !strings.HasPrefix(diags[0].Message, "could not lint: ") {
			t.Errorf("an unsafe user = %+v, %v", diags, err)
		}
		closed := s.open(t, readerUser, readerPassword, func(o *clickhouse.Options) { o.Addr = "127.0.0.1:1" })
		if _, err := closed.Lint(t.Context(), "SELECT 1"); !errors.Is(err, datasource.ErrUnavailable) {
			t.Errorf("unreachable = %v", err)
		}
	})
}
