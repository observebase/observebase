package clickhouse

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/ttlcache"
)

type answer struct {
	rows [][]any
	err  error
}

type fakeConn struct {
	driver.Conn
	mu      sync.Mutex
	answers map[string]answer
	asked   []string
}

func (c *fakeConn) reply(query string) answer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, query)
	best := ""
	for prefix := range c.answers {
		if strings.HasPrefix(query, prefix) && len(prefix) > len(best) {
			best = prefix
		}
	}
	if best == "" {
		return answer{rows: [][]any{{uint8(0)}}}
	}
	a := c.answers[best]
	if more, ok := c.answers[best+"#2"]; ok {
		c.answers[best] = more
		delete(c.answers, best+"#2")
	}
	return a
}

func (c *fakeConn) count(prefix string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, q := range c.asked {
		if strings.HasPrefix(q, prefix) {
			n++
		}
	}
	return n
}

func (c *fakeConn) Ping(context.Context) error { return c.reply("PING").err }

func (c *fakeConn) Close() error { return nil }

func (c *fakeConn) QueryRow(_ context.Context, query string, _ ...any) driver.Row {
	return fakeRows{answer: c.reply(query), at: -1}.first()
}

func (c *fakeConn) Query(_ context.Context, query string, _ ...any) (driver.Rows, error) {
	a := c.reply(query)
	if a.err != nil {
		return nil, a.err
	}
	return &fakeRows{answer: a, at: -1}, nil
}

type fakeRows struct {
	driver.Rows
	answer
	at int
}

func (r fakeRows) first() driver.Row {
	if r.err == nil && len(r.rows) > 0 {
		r.at = 0
	}
	return &r
}

func (r *fakeRows) Err() error { return r.err }

func (r *fakeRows) Next() bool {
	r.at++
	return r.at < len(r.rows)
}

func (r *fakeRows) Close() error { return nil }

func (r *fakeRows) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if r.at < 0 || r.at >= len(r.rows) {
		return ch.ErrConnectionClosed
	}
	row := r.rows[r.at]
	if len(row) != len(dest) {
		return &ch.Exception{Code: 0, Message: "scan mismatch"}
	}
	for i, v := range row {
		target := reflect.ValueOf(dest[i]).Elem()
		target.Set(reflect.ValueOf(v).Convert(target.Type()))
	}
	return nil
}

func fakeSource(answers map[string]answer) (*Datasource, *fakeConn) {
	conn := &fakeConn{answers: answers}
	return &Datasource{conn: conn, limits: datasource.DefaultLimits, database: defaultDatabase, columns: ttlcache.New[tableName, []string]("clickhouse_columns", columnCacheTTL, columnCacheCost)}, conn
}

const settingsQuery = "SELECT toUInt64(getSetting('readonly'))"

func readOnlyAnswer(level uint64, maxSeconds float64) answer {
	return answer{rows: [][]any{{level, maxSeconds}}}
}

func exception(code int32, message string) error {
	return &ch.Exception{Code: code, Message: message}
}

func TestTheReadOnlyCheckRetriesWithoutLimitsWhenAProfileConstraintRefusesThem(t *testing.T) {
	t.Parallel()
	d, conn := fakeSource(map[string]answer{
		settingsQuery:              {err: exception(452, "Setting max_execution_time shouldn't be greater than 3")},
		settingsQuery + "#2":       readOnlyAnswer(2, 3),
		"SELECT name, lower(name)": {rows: [][]any{{"url", false}, {"format", true}, {"numbers", false}, {"mystery", false}, {"lookup", true}}},
	})
	if err := d.CheckHealth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := conn.count(settingsQuery); n != 2 {
		t.Errorf("settings were read %d times", n)
	}
	if got := d.clampTimeout(readOnlyTimeout); got != minQueryTimeout {
		t.Errorf("clamped = %v", got)
	}
	if got := d.clampTimeout(30 * time.Second); got != minQueryTimeout {
		t.Errorf("clamped = %v", got)
	}
	if err := d.readOnly(t.Context()); err != nil || conn.count(settingsQuery) != 2 {
		t.Errorf("a cached check asked again: %v", err)
	}
	for query, refused := range map[string]bool{
		"SELECT * FROM mystery()":             true,
		"SELECT * FROM lookup('x')":           true,
		"SELECT lookup('x')":                  false,
		"SELECT * FROM numbers(3)":            false,
		"SELECT mystery FROM t":               false,
		"SELECT * FROM t JOIN mystery() AS m": true,
	} {
		if _, err := d.guard(query); (err != nil) != refused {
			t.Errorf("%q: err = %v", query, err)
		}
	}
	if n := conn.count("CHECK GRANT"); n != 2+2*len(sourceObjects) {
		t.Errorf("grant checks = %d", n)
	}
}

func TestAServerWithoutSourceObjectsIsCheckedForLegacyGrants(t *testing.T) {
	t.Parallel()
	syntax := exception(62, "Syntax error")
	d, conn := fakeSource(map[string]answer{
		settingsQuery:              readOnlyAnswer(2, 0),
		"CHECK GRANT READ ON URL":  {err: syntax},
		"CHECK GRANT FILE ON *.*":  {rows: [][]any{{uint8(1)}}},
		"SELECT name, lower(name)": {err: exception(60, "no table")},
	})
	err := d.CheckHealth(t.Context())
	if !isKind(err, datasource.ErrUnsafeGrant) || !strings.Contains(err.Error(), "holds the FILE grant") {
		t.Errorf("err = %v", err)
	}
	if conn.count("CHECK GRANT FILE ON *.*") != 1 || conn.count("CHECK GRANT URL ON *.*") != 2 {
		t.Errorf("asked = %v", conn.asked)
	}
	if d.readOnlyUntil.Load() != 0 {
		t.Error("an unsafe user was cached as safe")
	}

	d, _ = fakeSource(map[string]answer{
		settingsQuery:              readOnlyAnswer(2, 0),
		"CHECK GRANT READ ON URL":  {err: syntax},
		"SELECT name, lower(name)": {rows: [][]any{{"url"}}},
	})
	if err := d.CheckHealth(t.Context()); err != nil || d.tableFunctions.Load() != nil {
		t.Errorf("legacy and safe = %v", err)
	}
}

func TestReadOnlyCheckFailuresAreMappedToErrorKinds(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		answers map[string]answer
		kind    error
	}{
		"ping":              {map[string]answer{"PING": {err: ch.ErrAcquireConnTimeout}}, datasource.ErrUnavailable},
		"auth":              {map[string]answer{settingsQuery: {err: exception(516, "wrong password for user reader")}}, datasource.ErrAuthFailed},
		"read-only refused": {map[string]answer{settingsQuery: {err: exception(164, "readonly")}}, datasource.ErrNotReadOnly},
		"writable":          {map[string]answer{settingsQuery: readOnlyAnswer(0, 0)}, datasource.ErrNotReadOnly},
		"first grant":       {map[string]answer{settingsQuery: readOnlyAnswer(2, 0), "CHECK GRANT READ ON URL": {err: exception(497, "denied")}}, datasource.ErrForbiddenQuery},
		"legacy grant":      {map[string]answer{settingsQuery: readOnlyAnswer(2, 0), "CHECK GRANT READ ON URL": {err: exception(62, "Syntax error")}, "CHECK GRANT URL ON *.*": {err: exception(62, "Syntax error")}}, datasource.ErrInvalidQuery},
		"a later grant":     {map[string]answer{settingsQuery: readOnlyAnswer(2, 0), "CHECK GRANT WRITE ON S3": {err: exception(209, "socket timeout")}}, datasource.ErrUnavailable},
	} {
		d, _ := fakeSource(tc.answers)
		if err := d.CheckHealth(t.Context()); !isKind(err, tc.kind) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestTableFunctionsAreLeftUnknownWhenTheyCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, a := range map[string]answer{
		"error": {err: exception(60, "missing")},
		"scan":  {rows: [][]any{{"url"}}},
		"empty": {rows: [][]any{}},
	} {
		d, _ := fakeSource(map[string]answer{settingsQuery: readOnlyAnswer(2, 0), "SELECT name, lower(name)": a})
		if err := d.CheckHealth(t.Context()); err != nil || d.tableFunctions.Load() != nil {
			t.Errorf("%s: %v, %v", name, err, d.tableFunctions.Load())
		}
	}
}

func isKind(err, kind error) bool {
	return err != nil && errors.Is(err, kind)
}
