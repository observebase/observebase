package filter

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func where(t *testing.T, text string) (Query, string, []any) {
	t.Helper()
	q, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}
	if q.Clause == nil {
		return q, "", nil
	}
	b := &builder{}
	sql, err := compileClause(b, q.Clause)
	if err != nil {
		t.Fatalf("compile %q: %v", text, err)
	}
	return q, sql, b.args
}

func day(d, h int) time.Time { return time.Date(2026, 11, d, h, 0, 0, 0, time.UTC) }

const (
	fts      = "(search @@ plainto_tsquery('simple', $%d))"
	byEmail  = "actor_id IN (SELECT id FROM users WHERE lower(email) = lower($%d))"
	likeTail = " ESCAPE '\\'"
)

func sqlf(format string, n ...int) string {
	for _, i := range n {
		format = strings.Replace(format, "%d", strconv.Itoa(i), 1)
	}
	return format
}

func TestParseCompilesEveryFormToParameterisedSQL(t *testing.T) {
	t.Parallel()
	actorOr := func(n int) string { return sqlf("COALESCE(((actor_name = $%d OR "+byEmail+")), false)", n, n) }
	cases := []struct {
		query    string
		form     Form
		sql      string
		args     []any
		warnings []string
	}{
		{``, FormKQL, "", nil, nil},
		{`outcome:denied`, FormKQL, "COALESCE((outcome = $1), false)", []any{"denied"}, nil},
		{`  kql: denied`, FormKQL, sqlf(fts, 1), []any{"denied"}, nil},
		{`status >= 400 and status < 500`, FormKQL, "(COALESCE((status >= $1), false) AND COALESCE((status < $2), false))", []any{int32(400), int32(500)}, nil},
		{`action:dashboard.*`, FormKQL, "COALESCE(action ILIKE $1" + likeTail + ", false)", []any{"dashboard.%"}, nil},
		{`status:4*`, FormKQL, "COALESCE(status::text ILIKE $1" + likeTail + ", false)", []any{"4%"}, nil},
		{`ip:10.4.1.0/16`, FormKQL, "COALESCE((client_ip <<= $1::inet), false)", []any{"10.4.0.0/16"}, nil},
		{`ip:"fe80::1"`, FormKQL, "COALESCE((client_ip = $1::inet), false)", []any{"fe80::1"}, nil},
		{`actor:ana`, FormKQL, actorOr(1), []any{"ana"}, nil},
		{`actor_email:ana@x.io`, FormKQL, sqlf("COALESCE(("+byEmail+"), false)", 1), []any{"ana@x.io"}, nil},
		{`actor_email:*@x.io`, FormKQL, "COALESCE(actor_id IN (SELECT id FROM users WHERE email ILIKE $1" + likeTail + "), false)", []any{"%@x.io"}, nil},
		{`target:dashboard/8f3c`, FormKQL, "COALESCE((target_kind = $1 AND target_id = $2), false)", []any{"dashboard", "8f3c"}, nil},
		{`target:dashboard`, FormKQL, "COALESCE((target_kind = $1), false)", []any{"dashboard"}, nil},
		{`request:*`, FormKQL, "(request_id IS NOT NULL)", nil, nil},
		{`occurred_at >= 2026-11-01`, FormKQL, "COALESCE((occurred_at >= $1), false)", []any{day(1, 0)}, nil},
		{`not category:auth or check*`, FormKQL, "(((NOT COALESCE((category = $1), false)) OR (search @@ to_tsquery('simple', $2))))", []any{"auth", "'check':*"}, nil},
		{`a andd b`, FormKQL, "(" + sqlf(fts, 1) + " AND " + sqlf(fts, 2) + " AND " + sqlf(fts, 3) + ")", []any{"a", "andd", "b"}, []string{`"andd" is searched as text; did you mean "and"?`}},
		{`a or b nto c`, FormKQL, "((" + sqlf(fts, 1) + " OR (" + sqlf(fts, 2) + " AND " + sqlf(fts, 3) + " AND " + sqlf(fts, 4) + ")))", []any{"a", "b", "nto", "c"}, []string{`"nto" is searched as text; did you mean "not"?`}},

		{`lucene:outcome:denied AND -category:auth`, FormLucene, "(COALESCE((outcome = $1), false) AND NOT COALESCE((category = $2), false))", []any{"denied", "auth"}, nil},
		{`LUCENE:status:[400 TO 499}`, FormLucene, "COALESCE((status >= $1 AND status < $2), false)", []any{int32(400), int32(499)}, nil},
		{`lucene:status:{"1" TO "2"]`, FormLucene, "COALESCE((status > $1 AND status <= $2), false)", []any{int32(1), int32(2)}, nil},
		{`lucene:status:[500 TO *]`, FormLucene, "COALESCE((status >= $1), false)", []any{int32(500)}, nil},
		{`lucene:status:[* TO *]`, FormLucene, "(status IS NOT NULL)", nil, nil},
		{`lucene:status:>=500`, FormLucene, "COALESCE((status >= $1), false)", []any{int32(500)}, nil},
		{`lucene:status:<"5"`, FormLucene, "COALESCE((status < $1), false)", []any{int32(5)}, nil},
		{`lucene:"two words"`, FormLucene, "(search @@ phraseto_tsquery('simple', $1))", []any{"two words"}, nil},
		{`lucene:action:"a b"`, FormLucene, "COALESCE((action = $1), false)", []any{"a b"}, nil},
		{`lucene:act*:x`, FormLucene, "(COALESCE((action = $1), false) OR COALESCE((actor_name = $2), false) OR " + sqlf("COALESCE(("+byEmail+"), false)", 3) + " OR COALESCE((actor_role = $4), false))", []any{"x", "x", "x", "x"}, nil},
		{`lucene:act*:"x y"`, FormLucene, "(COALESCE((action = $1), false) OR COALESCE((actor_name = $2), false) OR " + sqlf("COALESCE(("+byEmail+"), false)", 3) + " OR COALESCE((actor_role = $4), false))", []any{"x y", "x y", "x y", "x y"}, nil},
		{`lucene:agent*:da?h`, FormLucene, "(COALESCE(agent_id::text ILIKE $1" + likeTail + ", false) OR COALESCE(agent_name ILIKE $2" + likeTail + ", false))", []any{"da_h", "da_h"}, nil},
		{`lucene:agent*:dash*`, FormLucene, "(COALESCE(agent_id::text ILIKE $1" + likeTail + ", false) OR COALESCE(agent_name ILIKE $2" + likeTail + ", false))", []any{"dash%", "dash%"}, nil},
		{`lucene:action:dash\*?`, FormLucene, "COALESCE(action ILIKE $1" + likeTail + ", false)", []any{"dash*_"}, nil},
		{`lucene:_exists_:agent_id`, FormLucene, "(agent_id IS NOT NULL)", nil, nil},
		{`lucene:agent_id:*`, FormLucene, "(agent_id IS NOT NULL)", nil, nil},
		{`lucene:*:*`, FormLucene, "true", nil, nil},
		{`lucene:check*`, FormLucene, "(search @@ to_tsquery('simple', $1))", []any{"'check':*"}, nil},
		{`lucene:it\'s*`, FormLucene, "(search @@ to_tsquery('simple', $1))", []any{"'it''s':*"}, nil},
		{`lucene:+a +b`, FormLucene, "(" + sqlf(fts, 1) + " AND " + sqlf(fts, 2) + ")", []any{"a", "b"}, nil},
		{`lucene:!a`, FormLucene, "(NOT " + sqlf(fts, 1) + ")", []any{"a"}, nil},
		{`lucene:(a OR b) AND NOT c`, FormLucene, "(((" + sqlf(fts, 1) + " OR " + sqlf(fts, 2) + ")) AND NOT " + sqlf(fts, 3) + ")", []any{"a", "b", "c"}, nil},
		{`lucene:a && b || c`, FormLucene, "(((" + sqlf(fts, 1) + " AND " + sqlf(fts, 2) + ") OR " + sqlf(fts, 3) + "))", []any{"a", "b", "c"}, nil},
		{`lucene:actor:(ana OR bo)`, FormLucene, "((" + actorOr(1) + " OR " + actorOr(2) + "))", []any{"ana", "bo"}, nil},
		{`lucene:a and b`, FormLucene, "((" + sqlf(fts, 1) + " OR " + sqlf(fts, 2) + " OR " + sqlf(fts, 3) + "))", []any{"a", "and", "b"}, []string{`"and" is searched as text; did you mean "AND"?`}},
		{`lucene:+a`, FormLucene, sqlf(fts, 1), []any{"a"}, nil},
		{`lucene:a b c`, FormLucene, "((" + sqlf(fts, 1) + " OR " + sqlf(fts, 2) + " OR " + sqlf(fts, 3) + "))", []any{"a", "b", "c"}, nil},
		{`lucene:action:[a\ b TO c]`, FormLucene, "COALESCE((action >= $1 AND action <= $2), false)", []any{"a b", "c"}, nil},
		{`lucene:action:dash*`, FormLucene, "COALESCE(action ILIKE $1" + likeTail + ", false)", []any{"dash%"}, nil},
		{`lucene:check\-it*`, FormLucene, "(search @@ to_tsquery('simple', $1))", []any{"'check-it':*"}, nil},
		{`lucene:_exists_:agent_*`, FormLucene, "(agent_id IS NOT NULL OR agent_name IS NOT NULL)", nil, nil},
		{`lucene:a ORR b OR c`, FormLucene, "((" + sqlf(fts, 1) + " OR " + sqlf(fts, 2) + " OR " + sqlf(fts, 3) + " OR " + sqlf(fts, 4) + "))", []any{"a", "ORR", "b", "c"}, []string{`"ORR" is searched as text; did you mean "OR"?`}},

		{`{"query":{"term":{"status":404}}}`, FormDSL, "COALESCE((status = $1), false)", []any{int32(404)}, nil},
		{`{"query":{"term":{"status":{"value":"404"}}},"size":0}`, FormDSL, "COALESCE((status = $1), false)", []any{int32(404)}, nil},
		{`{"query":{"terms":{"outcome":["denied","failed"]}}}`, FormDSL, "(COALESCE((outcome = $1), false) OR COALESCE((outcome = $2), false))", []any{"denied", "failed"}, nil},
		{`{"query":{"match":{"actor":{"query":"ana"}}}}`, FormDSL, actorOr(1), []any{"ana"}, nil},
		{`{"query":{"match_phrase":{"action":true}}}`, FormDSL, "COALESCE((action = $1), false)", []any{"true"}, nil},
		{`{"query":{"term":{"id":"6F1B9C3E-0000-4000-8000-000000000001"}}}`, FormDSL, "COALESCE((id = $1::uuid), false)", []any{"6f1b9c3e-0000-4000-8000-000000000001"}, nil},
		{`{"query":{"range":{"occurred_at":{"gt":"2026-11-01","lte":"2026-11-02T10:00:00Z"}}}}`, FormDSL, "COALESCE((occurred_at >= $1 AND occurred_at <= $2), false)", []any{day(2, 0), day(2, 10)}, nil},
		{`{"query":{"range":{"occurred_at":{"lt":"2026-11-01 10:00:00","gte":"2026-11-01T09:00:00"}}}}`, FormDSL, "COALESCE((occurred_at >= $1 AND occurred_at < $2), false)", []any{day(1, 9), day(1, 10)}, nil},
		{`{"query":{"range":{"occurred_at":{"lte":"2026-11-01"}}}}`, FormDSL, "COALESCE((occurred_at < $1), false)", []any{day(2, 0)}, nil},
		{`{"query":{"range":{"occurred_at":{"lt":"2026-11-01"}}}}`, FormDSL, "COALESCE((occurred_at < $1), false)", []any{day(1, 0)}, nil},
		{`{"query":{"range":{"action":{"gte":"a"}}}}`, FormDSL, "COALESCE((action >= $1), false)", []any{"a"}, nil},
		{`{"query":{"wildcard":{"actor":"a_%"}}}`, FormDSL, "COALESCE((actor_name LIKE $1" + likeTail + " OR actor_id IN (SELECT id FROM users WHERE email ILIKE $1" + likeTail + ")), false)", []any{`a\_\%`}, nil},
		{`{"query":{"wildcard":{"target":{"value":"dash*","case_insensitive":true}}}}`, FormDSL, "COALESCE(concat(target_kind, chr(47) || target_id) ILIKE $1" + likeTail + ", false)", []any{"dash%"}, nil},
		{`{"query":{"wildcard":{"client_ip":"10.*"}}}`, FormDSL, "COALESCE(host(client_ip) LIKE $1" + likeTail + ", false)", []any{"10.%"}, nil},
		{`{"query":{"exists":{"field":"target"}}}`, FormDSL, "(target_kind IS NOT NULL)", nil, nil},
		{`{"query":{"exists":{"field":"agent_*"}}}`, FormDSL, "(agent_id IS NOT NULL OR agent_name IS NOT NULL)", nil, nil},
		{`{"query":{"bool":{"should":[{"term":{"status":1}},{"term":{"status":2}},{"term":{"status":3}}],"minimum_should_match":2}}}`, FormDSL,
			"(((COALESCE((status = $1), false))::int + (COALESCE((status = $2), false))::int + (COALESCE((status = $3), false))::int >= 2))", []any{int32(1), int32(2), int32(3)}, nil},
		{`{"query":{"bool":{"filter":{"term":{"status":1}},"should":[{"term":{"status":2}}]}}}`, FormDSL, "(COALESCE((status = $1), false))", []any{int32(1)}, nil},
		{`{"query":{"bool":{"should":[{"term":{"status":2}}],"minimum_should_match":"3"}}}`, FormDSL, "(false)", []any{}, nil},
		{`{"query":{"bool":{"must_not":[{"match_none":{}}]}}}`, FormDSL, "(NOT false)", nil, nil},
		{`{"query":{"bool":{}}}`, FormDSL, "true", nil, nil},
		{`{"query":{}}`, FormDSL, "", nil, nil},
		{`{"query":{"multi_match":{"query":"x y","type":"phrase"}}}`, FormDSL, "(search @@ phraseto_tsquery('simple', $1))", []any{"x y"}, nil},
		{`{"query":{"multi_match":{"query":"x","fields":["status"],"lenient":true}}}`, FormDSL, "false", nil, nil},
		{`{"query":{"term":{"occurred_at":"2026-11-01"}}}`, FormDSL, "COALESCE((occurred_at >= $1 AND occurred_at < $2), false)", []any{day(1, 0), day(2, 0)}, nil},
		{`{"query":{"multi_match":{"query":"x","fields":["action","action"]}}}`, FormDSL, "(COALESCE((action = $1), false))", []any{"x"}, nil},
		{`{"query":{"query_string":{"query":"abc"}}}`, FormDSL, sqlf(fts, 1), []any{"abc"}, nil},
		{`{"query":{"query_string":{"query":"*"}}}`, FormDSL, "true", nil, nil},
		{`{"query":{"query_string":{"query":"dash\\.b*","fields":["action","action"]}}}`, FormDSL, "(COALESCE(action ILIKE $1" + likeTail + ", false))", []any{"dash.b%"}, nil},
	}
	for _, c := range cases {
		q, sql, args := where(t, c.query)
		if q.Form != c.form || sql != c.sql || !reflect.DeepEqual(args, c.args) || !reflect.DeepEqual(q.Warnings, c.warnings) {
			t.Errorf("Parse(%s) =\n%s %s %#v %q\nwant\n%s %s %#v %q", c.query, q.Form, sql, args, q.Warnings, c.form, c.sql, c.args, c.warnings)
		}
	}
}

func TestParseNamesTheBytesOfWhatIsWrong(t *testing.T) {
	t.Parallel()
	statusList := "kql:status:(" + strings.TrimSuffix(strings.Repeat("1 or ", maxClauses+1), " or ") + ")"
	words := "lucene:" + strings.TrimSpace(strings.Repeat("a ", maxClauses+1))
	cases := []struct {
		query    string
		pos, end int
		msg      string
	}{
		{`outcome:denid`, 0, 13, `bad value "denid" for outcome: did you mean "denied"?`},
		{`kql:status:1 or status:x`, 16, 24, `bad value "x" for status: a whole number is expected`},
		{`kql:status:(1 or x)`, 17, 18, `bad value "x" for status: a whole number is expected`},
		{`kql:  outcome:nope`, 6, 18, `bad value "nope" for outcome: use one of: success, denied, failed, unknown`},
		{`a and status:abc`, 6, 16, `bad value "abc" for status: a whole number is expected`},
		{`foo:bar`, 0, 7, `unknown field "foo"; did you mean "tool"?`},
		{`stauts:500`, 0, 10, `unknown field "stauts"; did you mean "status"?`},
		{`actor.nmae:x`, 0, 12, `unknown field "actor.nmae"; did you mean "actor.name"?`},
		{`run:nothex`, 0, 10, `bad value "nothex" for run_id: a UUID is expected`},
		{`*ing`, 0, 4, `a wildcard in free text must be at the end of a word, as in check*; use field:*value to match inside a field`},
		{`status >`, 7, 8, `expected a value after ">"`},
		{`(a`, 0, 1, `expected ")"`},
		{"  lucene:  status:x", 11, 19, `bad value "x" for status: a whole number is expected`},
		{`lucene:*mid*`, 7, 12, `a wildcard in free text must be at the end of a word, as in check*; use field:*value to match inside a field`},
		{`lucene:status:"5\"0"`, 7, 20, `bad value "5\"0" for status: a whole number is expected`},
		{`lucene:a~2`, 8, 10, `fuzzy searches (term~n) are not supported`},
		{`lucene:"a b"~2`, 12, 14, `proximity searches ("a b"~n) are not supported`},
		{`lucene:a^2`, 8, 10, `boosts (^n) are not supported`},
		{`lucene:/re/`, 7, 11, `regular expressions (/.../) are not supported`},
		{`lucene:status:/re`, 14, 17, `regular expressions (/.../) are not supported`},
		{`lucene:)`, 7, 8, `unmatched )`},
		{`lucene:(a`, 7, 8, `missing ) for this (`},
		{`lucene:()`, 7, 9, `empty group`},
		{`lucene:a OR`, 9, 11, `OR needs a clause after it`},
		{`lucene:a AND )`, 9, 12, `AND needs a clause after it`},
		{`lucene:AND a`, 7, 10, `AND needs a clause before it`},
		{`lucene:- a`, 7, 8, `a - must touch the clause it applies to`},
		{`lucene:NOT`, 7, 10, `NOT needs a clause after it`},
		{`lucene:"open`, 7, 12, `missing the closing quote`},
		{`lucene:status:`, 13, 14, `expected a value after the :`},
		{`lucene:status:[1 TO 2`, 14, 21, `a range is written [a TO b] or {a TO b}`},
		{`lucene:status:[1 2]`, 14, 17, `a range is written [a TO b] or {a TO b}`},
		{`lucene:status:[1 TO`, 19, 19, `a range is written [a TO b] or {a TO b}`},
		{`lucene:[1 TO 2]`, 7, 8, `a range needs a field, as in status:[400 TO 499]`},
		{`lucene:a?:b`, 7, 9, `a field name can use * but not ?`},
		{`lucene::b`, 7, 8, `unexpected ':'`},
		{`lucene:a\`, 8, 9, `a backslash needs a character after it`},
		{`lucene:status:>`, 14, 15, `a comparison needs a value`},
		{`lucene:status:>a*`, 15, 17, `a comparison cannot use wildcards in its value`},
		{`lucene:status:)`, 14, 15, `unexpected ')'`},
		{statusList, 4, len(statusList), `query too complex`},
		{words, 7, len(words), `query too complex`},
		{`lucene:a status:x`, 9, 17, `bad value "x" for status: a whole number is expected`},
		{`lucene:da?h`, 7, 11, `a wildcard in free text must be at the end of a word, as in check*; use field:*value to match inside a field`},
		{`lucene:a AND /re/`, 13, 17, `regular expressions (/.../) are not supported`},
		{`lucene:/a\/b/`, 7, 13, `regular expressions (/.../) are not supported`},
		{`lucene:status:a\`, 15, 16, `a backslash needs a character after it`},
		{`lucene:status:>a\`, 16, 17, `a backslash needs a character after it`},
		{`lucene:status:["open TO 2]`, 15, 26, `missing the closing quote`},
		{`lucene:_exists_:a?`, 7, 18, `unknown field "a?"; did you mean "id" or "ip"?`},
		{`lucene:mid*dle`, 7, 14, `a wildcard in free text must be at the end of a word, as in check*; use field:*value to match inside a field`},

		{`lucene:status:(1 OR x)`, 20, 21, `bad value "x" for status: a whole number is expected`},
		{`lucene:status:1 OR status:x OR status:x`, 19, 27, `bad value "x" for status: a whole number is expected`},
		{`{"query":{"bool":{"should":[{"term":{"status":1}},{"term":{"status":"x"}}]}}}`, 59, 67, `bad value "x" for status: a whole number is expected`},
		{`{"query":{"term":{"status":"99999999999"}}}`, 18, 26, `bad value "99999999999" for status: a whole number is expected`},
		{`{"query":{"term":{"outcome":"zzzzzz"}}}`, 18, 27, `bad value "zzzzzz" for outcome: use one of: success, denied, failed, unknown`},
		{`{"query":{"term":{"ip":"fe80::1%eth0"}}}`, 18, 22, `bad value "fe80::1%eth0" for client_ip: an IP address or a CIDR such as 10.4.0.0/16 is expected`},
		{`{"query":{"term":{"ip":"10.0.0.0/33"}}}`, 18, 22, `bad value "10.0.0.0/33" for client_ip: an IP address or a CIDR such as 10.4.0.0/16 is expected`},
		{`{"query":{"term":{"target":"/x"}}}`, 18, 26, `target needs a kind, as in dashboard/<id>`},
		{`{"query":{"term":{"target":"dashboard/"}}}`, 18, 26, `target is missing an id after the /`},
		{`{"query":{"term":{"occurred_at":"yesterday"}}}`, 18, 31, `bad value "yesterday" for occurred_at: a time such as 2026-11-01T10:00:00Z or a date such as 2026-11-01 is expected`},
		{`{"query":{"` + strings.Repeat("k", 70) + `":{}}}`, 0, 87, `unsupported query clause "` + strings.Repeat("k", 60) + `..."; supported: ` + supportedClauses},
		{`{"query":{"bool":{"must_not":{"term":{"status":"x"}}}}}`, 38, 46, `bad value "x" for status: a whole number is expected`},
		{`{"query":{"terms":{"status":["x"]}}}`, 19, 27, `bad value "x" for status: a whole number is expected`},
		{`{"query":{"match":{"action":{"x":1}}}}`, 29, 32, `unsupported key "x" in match on action; supported: query`},
		{`{"query":{"term":1}}`, 0, 20, `term takes an object`},
		{`{"query":{"terms":1}}`, 0, 21, `terms takes an object`},
		{`{"query":{"range":1}}`, 0, 21, `range takes an object`},
		{`{"query":{"wildcard":1}}`, 0, 24, `wildcard takes an object`},
		{`{"query":{"bool":1}}`, 0, 20, `bool takes an object`},
		{`{"query":{"multi_match":1}}`, 0, 27, `multi_match takes an object`},
		{`{"a\/b":1}`, 0, 10, `unsupported key "a/b" in the query body; supported: query, aggs, aggregations, size`},
		{`{"query":{"nope":{}}}`, 0, 21, `unsupported query clause "nope"; supported: ` + supportedClauses},
		{`{"query":{"term":{"a":1},"terms":{}}}`, 0, 37, `a clause is an object with exactly one query type, such as bool or term`},
		{`{"query":{"term":{"status":[1]}}}`, 18, 26, `term on status needs a text or number value`},
		{`{"query":{"term":{"status":{"value":1,"boost":2}}}}`, 38, 45, `unsupported key "boost" in term on status; supported: value`},
		{`{"query":{"term":{"status":{}}}}`, 18, 26, `term on status needs "value"`},
		{`{"query":{"term":{"act*":"x"}}}`, 18, 24, `unknown field "act*"; did you mean "actor"?`},
		{`{"query":{"terms":{"status":[]}}}`, 19, 27, `terms on status needs a list of 1 to 1000 values`},
		{`{"query":{"terms":{"status":[{}]}}}`, 19, 27, `terms on status needs text or number values`},
		{`{"query":{"terms":{"zz":[1]}}}`, 19, 23, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"range":{"status":{"from":1}}}}`, 29, 35, `unsupported key "from" in range on status; supported: gt, gte, lt, lte`},
		{`{"query":{"range":{"status":{}}}}`, 19, 27, `range on status needs gt, gte, lt or lte`},
		{`{"query":{"range":{"id":{"gt":"x"}}}}`, 19, 23, `range is not supported on uuid fields such as id`},
		{`{"query":{"range":{"actor_email":{"gt":"x"}}}}`, 19, 32, `range is not supported on actor_email, which is matched by equality or a wildcard`},
		{`{"query":{"range":{"status":{"gt":[1]}}}}`, 19, 27, `range on status needs text or number bounds`},
		{`{"query":{"range":{"status":5}}}`, 0, 32, `range on status takes an object`},
		{`{"query":{"range":{"zz":{"gt":1}}}}`, 19, 23, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"wildcard":{"action":1}}}`, 22, 30, `wildcard on action needs a text pattern`},
		{`{"query":{"wildcard":{"action":{"value":"x","boost":1}}}}`, 44, 51, `unsupported key "boost" in wildcard on action; supported: value, case_insensitive`},
		{`{"query":{"wildcard":{"zz":"x"}}}`, 22, 26, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"exists":{"field":1}}}`, 0, 32, `exists needs a field name`},
		{`{"query":{"exists":{"field":"zz*"}}}`, 28, 33, `no field matches "zz*"`},
		{`{"query":{"exists":{"field":"x","boost":1}}}`, 32, 39, `unsupported key "boost" in exists; supported: field`},
		{`{"query":{"exists":[]}}`, 0, 23, `exists takes an object`},
		{`{"query":{"bool":{"must_not":[1]}}}`, 0, 35, `a clause is an object with exactly one query type, such as bool or term`},
		{`{"query":{"bool":{"should":[1]}}}`, 0, 33, `a clause is an object with exactly one query type, such as bool or term`},
		{`{"query":{"bool":{"boost":1}}}`, 18, 25, `unsupported key "boost" in bool; supported: must, filter, should, must_not, minimum_should_match`},
		{`{"query":{"bool":{"should":[{"match_all":{}}],"minimum_should_match":"50%"}}}`, 0, 77, `minimum_should_match must be a whole number; percentages are not supported`},
		{`{"query":{"bool":{"should":[{"match_all":{}}],"minimum_should_match":[]}}}`, 0, 74, `minimum_should_match must be a whole number`},
		{`{"query":{"match_all":{"boost":1}}}`, 0, 35, `match_all takes an empty object`},
		{`{"query":{"multi_match":{}}}`, 0, 28, `multi_match needs a query`},
		{`{"query":{"multi_match":{"query":"x","type":"cross_fields"}}}`, 0, 61, `multi_match supports the types best_fields and phrase`},
		{`{"query":{"multi_match":{"query":"x","fields":"action"}}}`, 0, 57, `fields must be a list of field names`},
		{`{"query":{"multi_match":{"query":"x","fields":["action^2"]}}}`, 0, 61, `fields must be a list of plain field names; boosts are not supported`},
		{`{"query":{"multi_match":{"query":"x","type":"best_fields","fields":["status"]}}}`, 68, 76, `bad value "x" for status: a whole number is expected`},
		{`{"query":{"multi_match":{"query":"x","fields":["zz"]}}}`, 47, 51, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"multi_match":{"query":"x","boost":1}}}`, 37, 44, `unsupported key "boost" in multi_match; supported: query, fields, type, lenient`},
		{`{"query":{"query_string":{"query":1}}}`, 0, 38, `query_string needs a query`},
		{`{"query":{"query_string":{"query":"a OR b"}}}`, 0, 45, `query_string accepts only words and the * and ? wildcards here; operators and other special characters are not supported`},
		{`{"query":{"query_string":{"query":"a","fields":[1]}}}`, 0, 53, `fields must be a list of plain field names; boosts are not supported`},
		{`{"query":{"query_string":{"query":"a","fields":["zz"]}}}`, 48, 52, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"query_string":{"query":"a","x":1}}}`, 38, 41, `unsupported key "x" in query_string; supported: query, fields, lenient, analyze_wildcard`},
		{`{"query":{"query_string":1}}`, 0, 28, `query_string takes an object`},
		{`{"query":{"match":{"status":[1]}}}`, 19, 27, `match on status needs a text or number value`},
		{`{"query":{"match":{"zz":"1"}}}`, 19, 23, `unknown field "zz"; did you mean "id" or "ip"?`},
		{`{"query":{"match":{"a":1,"b":2}}}`, 0, 33, `match takes exactly one field`},
		{`{"query":[]}`, 1, 8, `query must be an object`},
		{`{"size":-1}`, 1, 7, `size must be a whole number from 0 to 1000`},
		{`{"size":"5"}`, 1, 7, `size must be a whole number from 0 to 1000`},
		{`{"size":1001}`, 1, 7, `size must be a whole number from 0 to 1000`},
		{`{"from":1}`, 1, 7, `unsupported key "from" in the query body; supported: query, aggs, aggregations, size`},
		{`{"aggs":{},"aggregations":{}}`, 11, 25, `use aggs or aggregations, not both`},
		{`{"aggs":1}`, 1, 7, `aggs must be an object`},
		{`{"a" 1}`, 6, 6, `invalid JSON: invalid character '1' after object key`},
		{`{"a":1} x`, 0, 9, `invalid JSON: unexpected text after the JSON body`},
		{`{"a":`, 0, 5, `invalid JSON: unexpected EOF`},
		{` {"a":"x"`, 1, 9, `invalid JSON: unexpected EOF`},
	}
	for _, c := range cases {
		_, err := Parse(c.query)
		var got *Error
		if !errors.As(err, &got) || *got != (Error{Pos: c.pos, End: c.end, Msg: c.msg}) {
			t.Errorf("Parse(%s) = %#v, want %d-%d %s", c.query, err, c.pos, c.end, c.msg)
		}
	}
}

func TestParseRefusesAQueryOver64KiBAndClausesNestedTooDeep(t *testing.T) {
	t.Parallel()
	_, err := Parse(strings.Repeat("a", maxQueryBytes+1))
	if err == nil || err.Error() != "at byte 0: query is longer than 65536 bytes" {
		t.Errorf("long query = %v", err)
	}
	deep := strings.Repeat(`{"bool":{"must":`, maxClauseDepth+1) + `{"match_all":{}}` + strings.Repeat("}}", maxClauseDepth+1)
	if _, err := Parse(`{"query":` + deep + `}`); err == nil || !strings.HasSuffix(err.Error(), "query too complex") {
		t.Errorf("deep query = %v", err)
	}
	wide := `{"query":{"bool":{"should":[` + strings.TrimSuffix(strings.Repeat(`{"match_all":{}},`, maxClauses), ",") + `]}}}`
	if _, err := Parse(wide); err == nil || !strings.HasSuffix(err.Error(), "query too complex") {
		t.Errorf("wide query = %v", err)
	}
	if _, err := Parse(`lucene:` + strings.Repeat("(", maxGroupDepth+1) + "a" + strings.Repeat(")", maxGroupDepth+1)); err == nil || !strings.HasSuffix(err.Error(), "groups are nested more than 50 deep") {
		t.Errorf("deep lucene = %v", err)
	}
	if _, err := Parse(`{"query":{"terms":{"status":[` + strings.TrimSuffix(strings.Repeat("1,", maxTermsValues+1), ",") + `]}}}`); err == nil {
		t.Errorf("a terms list over 1000 values was accepted")
	}
}
