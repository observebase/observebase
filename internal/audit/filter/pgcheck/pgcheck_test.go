package pgcheck

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

const bobby = "Robert'); DROP TABLE canary; --"

var payloads = []string{"DROP", "canary", "pg_sleep", "O'Brien", "Robert", `back\slash`, "Zoë", "100%", "ada@example", "IT'S", "Asia/"}

type seed struct {
	tag, actor, action, outcome, reason, kind, ip, origin, tool, targetKind, targetID, targetName, datasource string
	status, duration                                                                                          int
	actorID                                                                                                   uuid.UUID
}

type checker struct {
	t      *testing.T
	sql    *sql.DB
	window filter.Window
	seeds  []seed
}

func newChecker(t *testing.T) *checker {
	t.Helper()
	d := dbtest.New(t)
	ada := uuid.New()
	d.Exec(t, `WITH u AS (INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'iss', 'ada', 'ada@example.com', 'Ada') RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'editor' FROM u`, ada)
	d.Exec(t, `CREATE TABLE canary (id int)`)
	now := time.Now().UTC()
	c := &checker{t: t, sql: d.SQLDB(t), window: filter.Window{From: now.Add(-time.Hour), To: now.Add(time.Minute)}, seeds: []seed{
		{tag: "ada", actor: "Ada", actorID: ada, action: "dashboard.update", outcome: "success", status: 200, duration: 12, ip: "10.4.0.7", origin: "web",
			targetKind: "dashboard", targetID: "d1", targetName: "Checkout latency"},
		{tag: "obrien", actor: "O'Brien", action: "dashboard.view", outcome: "denied", reason: "forbidden_role", status: 403, duration: 3, ip: "2001:db8::1", origin: "cli",
			targetKind: "dashboard", targetID: "d2", targetName: "It's 100%_done"},
		{tag: "bobby", actor: bobby, action: "auth.login_failed", outcome: "failed", status: 500, origin: "mcp", tool: "$1; SELECT pg_sleep(10)",
			targetKind: "folder", targetID: "f1", targetName: `back\slash "quoted"`},
		{tag: "zoe", actor: "Zoë ✓", action: "query.run", outcome: "success", status: 200, duration: 900, origin: "agent", targetName: "a_b", datasource: "prom"},
		{tag: "system", kind: "system", action: "job.run", outcome: "unknown", origin: "job", targetName: "axb"},
	}}
	for i, s := range c.seeds {
		d.Exec(t, `INSERT INTO audit_events (workspace_id, id, occurred_at, category, action, outcome, reason, status, duration_ms, actor_kind, actor_id, actor_name, initiator,
origin, tool, client_ip, credential_id, target_kind, target_id, target_name, datasource_uid, data, server_id, server_version)
VALUES ($19, $1, $2, 'content', $3, $4, nullif($5, ''), nullif($6, 0), nullif($7, 0), coalesce(nullif($8, ''), 'user'), $9, nullif($10, ''), 'user',
$11, nullif($12, ''), nullif($13, '')::inet, $14, nullif($15, ''), nullif($16, ''), $17, nullif($18, ''), '{"query":"rate(http_requests_total[5m])"}', 'test', 'test')`,
			uuid.New(), now.Add(-time.Duration(i+1)*time.Minute), s.action, s.outcome, s.reason, s.status, s.duration, s.kind,
			uuid.NullUUID{UUID: s.actorID, Valid: s.actorID != uuid.Nil}, s.actor, s.origin, s.tool, s.ip, s.tag, s.targetKind, s.targetID, s.targetName, s.datasource, workspace.DefaultID)
	}
	return c
}

func (c *checker) aggregation(what string) func(filter.Aggregation, error) [][]any {
	return func(a filter.Aggregation, err error) [][]any {
		c.t.Helper()
		return c.run(what)(filter.Compiled{SQL: a.SQL, Args: a.Args}, err)
	}
}

func (c *checker) run(what string) func(filter.Compiled, error) [][]any {
	return func(compiled filter.Compiled, err error) [][]any {
		c.t.Helper()
		return c.query(what, compiled, err)
	}
}

func (c *checker) query(what string, compiled filter.Compiled, err error) [][]any {
	c.t.Helper()
	if err != nil {
		c.t.Fatalf("%s did not compile: %v", what, err)
	}
	for _, p := range payloads {
		if strings.Contains(compiled.SQL, p) {
			c.t.Fatalf("%s: the SQL holds the caller's text %q:\n%s", what, p, compiled.SQL)
		}
	}
	rows, err := c.sql.QueryContext(c.t.Context(), compiled.SQL, compiled.Args...)
	if err != nil {
		c.t.Fatalf("%s failed in Postgres: %v\n%s\n%v", what, err, compiled.SQL, compiled.Args)
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	var out [][]any
	for rows.Next() {
		row := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range row {
			ptrs[i] = &row[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			c.t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		c.t.Fatalf("%s failed in Postgres: %v", what, err)
	}
	return out
}

func (c *checker) tags(rows [][]any, column int) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, asText(r[column]))
	}
	slices.Sort(out)
	return out
}

func asText(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	}
	return ""
}

func cell(v any) any {
	if f, ok := v.(float64); ok {
		return int64(f)
	}
	if s := asText(v); s != "" {
		return s
	}
	return v
}

func asInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	case []byte:
		var out int64
		for _, b := range n {
			out = out*10 + int64(b-'0')
		}
		return out
	}
	return -1
}

func (c *checker) checkTableIntact() {
	c.t.Helper()
	var n int
	if err := c.sql.QueryRowContext(c.t.Context(), `SELECT (SELECT count(*) FROM canary) + (SELECT count(*) FROM audit_events)`).Scan(&n); err != nil || n != len(c.seeds) {
		c.t.Fatalf("after the queries the canary table and the trail = %d, %v", n, err)
	}
}

func TestEveryFilterRunsInPostgresWithTheCallersTextOnlyInArguments(t *testing.T) {
	c := newChecker(t)
	credential := slices.Index(eventColumns(t), "credential_id")
	for _, tc := range []struct {
		text string
		want []string
	}{
		{``, []string{"ada", "bobby", "obrien", "system", "zoe"}},
		{`actor:"O'Brien"`, []string{"obrien"}},
		{`actor_name:"Robert'); DROP TABLE canary; --"`, []string{"bobby"}},
		{`target_name:"back\\slash \"quoted\""`, []string{"bobby"}},
		{`target_name:back\\slash*`, []string{"bobby"}},
		{`target_name:a_*`, []string{"zoe"}},
		{`target_name:*100%_*`, []string{"obrien"}},
		{`tool:"$1; SELECT pg_sleep(10)"`, []string{"bobby"}},
		{`status >= 400 and not outcome:denied`, []string{"bobby"}},
		{`ip:10.4.0.0/16 or ip:"2001:db8::1"`, []string{"ada", "obrien"}},
		{`actor:ada@example.com`, []string{"ada"}},
		{`actor_email:ADA@EXAMPLE.COM`, []string{"ada"}},
		{`actor_email:ada@*`, []string{"ada"}},
		{`duration_ms > 10`, []string{"ada", "zoe"}},
		{`target:dashboard/d1`, []string{"ada"}},
		{`target:dashboard`, []string{"ada", "obrien"}},
		{`not actor_name:*`, []string{"system"}},
		{`"Zoë"`, []string{"zoe"}},
		{`checkout`, []string{"ada"}},
		{`checko*`, []string{"ada"}},
		{`rate*`, []string{"ada", "bobby", "obrien", "system", "zoe"}},
		{`action:dashboard.*`, []string{"ada", "obrien"}},
		{`DROP* TABLE`, []string{"bobby"}},
		{`occurred_at >= "2000-01-01" and category:content`, []string{"ada", "bobby", "obrien", "system", "zoe"}},
		{`lucene:actor_name:"O'Brien" AND status:[400 TO 499]`, []string{"obrien"}},
		{`lucene:+outcome:failed -status:200`, []string{"bobby"}},
		{`lucene:target_name:back\\slash*`, []string{"bobby"}},
		{`lucene:actor_name:Robert\'\)*`, []string{"bobby"}},
		{`{"query":{"term":{"actor_name":"Robert'); DROP TABLE canary; --"}}}`, []string{"bobby"}},
		{`{"query":{"wildcard":{"target_name":{"value":"IT'S*","case_insensitive":true}}}}`, []string{"obrien"}},
		{`{"query":{"bool":{"should":[{"term":{"status":403}},{"term":{"status":500}}],"minimum_should_match":1}}}`, []string{"bobby", "obrien"}},
		{`{"query":{"terms":{"actor_name":["Ada","O'Brien"]}}}`, []string{"ada", "obrien"}},
		{`{"query":{"range":{"duration_ms":{"gte":3,"lt":900}}}}`, []string{"ada", "obrien"}},
		{`{"query":{"query_string":{"query":"Robert*","fields":["actor_name"]}}}`, []string{"bobby"}},
		{`{"query":{"exists":{"field":"datasource*"}}}`, []string{"zoe"}},
		{`{"query":{"multi_match":{"query":"prom","fields":["datasource_uid","tool"]}}}`, []string{"zoe"}},
		{`{"query":{"match_phrase":{"actor_name":"Zoë ✓"}}}`, []string{"zoe"}},
		{`{"query":{"bool":{"must_not":[{"match_all":{}}]}}}`, nil},
	} {
		q, err := filter.Parse(tc.text)
		if err != nil {
			t.Errorf("%s did not parse: %v", tc.text, err)
			continue
		}
		want := tc.want
		if want == nil {
			want = []string{}
		}
		rows := c.run(tc.text)(q.Rows(c.window, filter.Page{Limit: filter.MaxRows}))
		if got := c.tags(rows, credential); !slices.Equal(got, want) {
			t.Errorf("%s matched %v, want %v", tc.text, got, want)
		}
		if n := c.run(tc.text + " count")(q.Count(c.window, 0)); asInt(n[0][0]) != int64(len(want)) {
			t.Errorf("%s counted %v, want %d", tc.text, n[0][0], len(want))
		}
		if got := c.tags(c.run(tc.text+" follow")(q.Follow(c.window, filter.Position{}, filter.MaxRows)), credential); !slices.Equal(got, want) {
			t.Errorf("%s followed %v, want %v", tc.text, got, want)
		}
		var total int64
		for _, r := range c.run(tc.text + " facets")(q.Facets(c.window, "origin", filter.MaxFacets)) {
			total += asInt(r[1])
		}
		var buckets int64
		for _, r := range c.aggregation(tc.text + " histogram")(q.Histogram(c.window, time.Minute)) {
			buckets += asInt(r[1])
		}
		if total != int64(len(want)) || buckets != int64(len(want)) {
			t.Errorf("%s facets %d and histogram %d, want %d", tc.text, total, buckets, len(want))
		}
	}
	c.checkTableIntact()
}

func eventColumns(t *testing.T) []string {
	t.Helper()
	compiled, err := filter.Query{}.Rows(filter.Window{From: time.Unix(0, 0), To: time.Unix(1, 0)}, filter.Page{})
	if err != nil {
		t.Fatal(err)
	}
	return compiled.Columns
}

func TestEveryAggregationRunsInPostgres(t *testing.T) {
	c := newChecker(t)
	for _, tc := range []struct {
		text string
		want []string
	}{
		{`{"aggs":{"o":{"terms":{"field":"outcome","order":{"_key":"asc"}}}}}`, []string{"denied 1", "failed 1", "success 2", "unknown 1"}},
		{`{"aggs":{"o":{"terms":{"field":"actor_name","size":2,"order":{"_count":"desc"}}}}}`, []string{"Ada 1", "O'Brien 1"}},
		{`{"query":{"term":{"actor_name":"Robert'); DROP TABLE canary; --"}},"aggs":{"x\"; DROP TABLE canary; --":{"terms":{"field":"target_kind"}}}}`, []string{"folder 1"}},
		{`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1h","time_zone":"Asia/Kolkata"},
			"aggs":{"a":{"terms":{"field":"action","order":{"_key":"desc"}},"aggs":{"ip":{"terms":{"field":"client_ip"},
				"aggs":{"p":{"percentiles":{"field":"duration_ms","percents":[50,99.9]}},
					"c":{"cardinality":{"field":"actor_name"}},"v":{"value_count":{"field":"status"}},"s":{"sum":{"field":"duration_ms"}},
					"lo":{"min":{"field":"status"}},"hi":{"max":{"field":"status"}},"m":{"avg":{"field":"duration_ms"}}}}}}}}}}`, nil},
		{`{"aggs":{"d":{"date_histogram":{"field":"occurred_at","calendar_interval":"day","time_zone":"America/Argentina/Buenos_Aires"}}}}`, nil},
		{`{"aggs":{"d":{"date_histogram":{"field":"occurred_at","fixed_interval":"30s","time_zone":"Etc/GMT-14"}}}}`, nil},
		{`{"query":{"wildcard":{"target_name":"*%*"}},"aggs":{"n":{"count":{"field":"id"}},"x":{"max":{"field":"status"}}}}`, []string{"1 1"}},
	} {
		q, err := filter.Parse(tc.text)
		if err != nil {
			t.Errorf("%s did not parse: %v", tc.text, err)
			continue
		}
		rows := c.aggregation(tc.text)(q.Aggregate(c.window))
		if tc.want == nil {
			continue
		}
		var got []string
		for _, r := range rows {
			got = append(got, fmt.Sprint(cell(r[0]), " ", cell(r[1])))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.text, got, tc.want)
		}
	}
	c.checkTableIntact()
}

func TestEveryZoneGoAcceptsIsAZonePostgresKnows(t *testing.T) {
	c := newChecker(t)
	for _, zone := range []string{"Europe/Berlin", "US/Pacific", "EST5EDT", "Etc/GMT+12", "Asia/Kathmandu", "America/Indiana/Indianapolis", "GMT0", "Zulu", "Etc/UTC"} {
		if _, err := filter.NamedZone(zone); err != nil {
			continue
		}
		q, err := filter.Parse(`{"aggs":{"d":{"date_histogram":{"field":"occurred_at","fixed_interval":"1d","time_zone":"` + zone + `"}}}}`)
		if err != nil {
			t.Errorf("%s: %v", zone, err)
			continue
		}
		c.aggregation(zone)(q.Aggregate(c.window))
	}
}

func TestAdversarialInputIsRefusedBeforeAnySQLIsBuilt(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		`{"query":{"term":{"actor_name; DROP TABLE canary":"x"}}}`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1h","time_zone":"UTC'; DROP TABLE canary; --"}}}}`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1h","time_zone":"../../etc/passwd"}}}}`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at; DROP TABLE canary","fixed_interval":"1h"}}}}`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1h; DROP TABLE canary"}}}}`,
		`{"aggs":{"t":{"terms":{"field":"actor_name","order":{"_key":"asc; DROP TABLE canary"}}}}}`,
		`{"aggs":{"t":{"terms":{"field":"actor_name","size":"1; DROP TABLE canary"}}}}`,
		`{"aggs":{"p":{"percentiles":{"field":"duration_ms","percents":["50); DROP TABLE canary; --"]}}}}`,
		`{"query":{"exists":{"field":"*; DROP TABLE canary"}}}`,
		`{"query":{"range":{"status":{"gte":"1; DROP TABLE canary"}}}}`,
		`{"query":{"term":{"id":"x'::uuid; DROP TABLE canary; --"}}}`,
		`{"query":{"term":{"client_ip":"10.0.0.1'; DROP TABLE canary; --"}}}`,
		`{"query":{"query_string":{"query":"a' OR '1'='1"}}}`,
		`status:"1 OR 1=1"`,
		`occurred_at > "now(); DROP TABLE canary"`,
		`run:"'; DROP TABLE canary; --"`,
		`category:"content' OR 'x'='x"`,
		`lucene:status:[1 TO "2; DROP TABLE canary"]`,
		strings.Repeat("a", 64*1024+1),
	} {
		var parse *filter.Error
		if _, err := filter.Parse(text); !errors.As(err, &parse) {
			t.Errorf("%.80s = %v, want a parse error", text, err)
		}
	}
}
