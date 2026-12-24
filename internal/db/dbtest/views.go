package dbtest

import (
	"slices"
	"strings"
	"testing"
)

const workspaceFilter = ".workspace_id = (current_setting('observebase.workspace_id'::text))::uuid"

var (
	notAnAlias        = []string{"cross", "except", "fetch", "full", "group", "having", "inner", "intersect", "join", "lateral", "left", "limit", "natural", "offset", "on", "order", "right", "tablesample", "union", "using", "where", "window"}
	endsAQuery        = []string{";", "except", "fetch", "group", "having", "intersect", "limit", "offset", "order", "union", "window"}
	endsAnOnClause    = append([]string{",", "cross", "full", "inner", "join", "left", "natural", "right", "where"}, endsAQuery...)
	keepsTheOtherSide = []string{"cross", "full", "natural", "right"}
	bringsARelation   = []string{"from", "join", ","}
)

type viewFacts struct {
	name       string
	invoker    bool
	definition string
	reads      []string
}

func (v viewFacts) isolated(converted map[string]bool) bool {
	if v.invoker {
		return true
	}
	ts := tokenize(v.definition)
	for _, table := range v.reads {
		if !converted[table] {
			continue
		}
		uses := ts.usesOf(table)
		if len(uses) == 0 {
			return false
		}
		for _, u := range uses {
			if !ts.filtered(v.definition, u) {
				return false
			}
		}
	}
	return true
}

type token struct {
	text   string
	start  int
	depth  int
	parent int
	match  int
}

type tokens []token

func (ts tokens) text(i int) string {
	if i < 0 || i >= len(ts) {
		return ""
	}
	return ts[i].text
}

func tokenize(sql string) tokens {
	var ts tokens
	var opens []int
	for i := 0; i < len(sql); {
		start := i
		i = tokenEnd(sql, i)
		if strings.TrimSpace(sql[start:i]) == "" {
			continue
		}
		t := token{text: strings.ToLower(sql[start:i]), start: start, depth: len(opens), parent: -1, match: -1}
		if len(opens) > 0 {
			t.parent = opens[len(opens)-1]
		}
		switch {
		case t.text == "(":
			opens = append(opens, len(ts))
		case t.text == ")" && len(opens) > 0:
			open := opens[len(opens)-1]
			opens = opens[:len(opens)-1]
			t.depth, t.parent, t.match = ts[open].depth, ts[open].parent, open
			ts[open].match = len(ts)
		}
		ts = append(ts, t)
	}
	return ts
}

func tokenEnd(sql string, i int) int {
	c := sql[i]
	switch {
	case c == '\'' || c == '"':
		i++
		for i < len(sql) && (sql[i] != c || i+1 < len(sql) && sql[i+1] == c) {
			if sql[i] == c {
				i++
			}
			i++
		}
		return min(i+1, len(sql))
	case isWordByte(c):
		for i < len(sql) && isWordByte(sql[i]) {
			i++
		}
		return i
	}
	return i + 1
}

func isWordByte(c byte) bool {
	return c == '_' || c == '.' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

type use struct {
	introducer int
	afterAlias int
	alias      string
}

func (ts tokens) usesOf(table string) []use {
	var uses []use
	for i := range ts {
		if !slices.Contains(bringsARelation, ts[i].text) {
			continue
		}
		j := i + 1
		for ts.text(j) == "(" || ts.text(j) == "only" {
			j++
		}
		if name := ts.text(j); name == table || name == "public."+table {
			uses = append(uses, ts.useAt(i, j+1, table))
		}
	}
	return uses
}

func (ts tokens) useAt(introducer, next int, table string) use {
	u := use{introducer: introducer, afterAlias: next, alias: table}
	if ts.text(u.afterAlias) == "as" {
		u.afterAlias++
	}
	if alias := ts.text(u.afterAlias); alias != "" && isWordByte(alias[0]) && !slices.Contains(notAnAlias, alias) {
		u.alias = alias
		u.afterAlias++
	}
	return u
}

func (ts tokens) filtered(sql string, u use) bool {
	forms := []string{"(" + u.alias + workspaceFilter + ")", "(" + workspaceFilter[1:] + ")"}
	for _, c := range ts.clausesOf(u) {
		for k := c.start; k < c.end; k++ {
			if ts[k].text == "(" && ts[k].match > k && slices.Contains(forms, sql[ts[k].start:ts[ts[k].match].start+1]) && ts.conjunct(k, c) {
				return true
			}
		}
	}
	return false
}

type clause struct {
	start, end, depth int
}

func (ts tokens) clausesOf(u use) []clause {
	var clauses []clause
	if c, ok := ts.onClause(u); ok {
		clauses = append(clauses, c)
	}
	if c, ok := ts.whereClause(u); ok {
		clauses = append(clauses, c)
	}
	return clauses
}

func (ts tokens) clauseFrom(start, depth int, stops []string) clause {
	end := start
	for end < len(ts) && (ts[end].depth > depth || ts[end].depth == depth && !slices.Contains(stops, ts[end].text)) {
		end++
	}
	return clause{start, end, depth}
}

func (ts tokens) onClause(u use) (clause, bool) {
	if ts.text(u.introducer) != "join" || ts.text(u.afterAlias) != "on" {
		return clause{}, false
	}
	join := ts.text(u.introducer - 1)
	if join == "outer" {
		join = ts.text(u.introducer - 2)
	}
	if slices.Contains(keepsTheOtherSide, join) {
		return clause{}, false
	}
	return ts.clauseFrom(u.afterAlias+1, ts[u.introducer].depth, endsAnOnClause), true
}

func (ts tokens) whereClause(u use) (clause, bool) {
	from := u.introducer
	for from >= 0 && (ts[from].text != "from" || ts[from].depth > ts[u.introducer].depth) {
		from--
	}
	if from < 0 {
		return clause{}, false
	}
	depth := ts[from].depth
	searched := ts.clauseFrom(u.afterAlias, depth, endsAQuery)
	for w := searched.start; w < searched.end; w++ {
		if ts[w].depth == depth && ts[w].text == "where" {
			return ts.clauseFrom(w+1, depth, endsAQuery), true
		}
	}
	return clause{}, false
}

func (ts tokens) conjunct(group int, c clause) bool {
	for {
		before, after := group-1, ts[group].match+1
		if before >= c.start && ts[before].text != "(" && ts[before].text != "and" {
			return false
		}
		if after < c.end && ts[after].text != ")" && ts[after].text != "and" {
			return false
		}
		siblings := [2]int{c.start, c.end}
		if ts[group].depth > c.depth {
			siblings = [2]int{ts[group].parent + 1, ts[ts[group].parent].match}
		}
		for s := siblings[0]; s < siblings[1]; s++ {
			if ts[s].depth == ts[group].depth && ts[s].text == "or" {
				return false
			}
		}
		if ts[group].depth == c.depth {
			return true
		}
		group = ts[group].parent
	}
}

func publicViews(t testing.TB, d *Database) []viewFacts {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT c.relname,
		       EXISTS (SELECT 1 FROM unnest(coalesce(c.reloptions, '{}')) o WHERE lower(o) IN ('security_invoker=true', 'security_invoker=on', 'security_invoker=1')),
		       pg_get_viewdef(c.oid),
		       coalesce((SELECT string_agg(DISTINCT t.relname, ',')
		                 FROM pg_rewrite r JOIN pg_depend dep ON dep.classid = 'pg_rewrite'::regclass AND dep.objid = r.oid
		                 JOIN pg_class t ON t.oid = dep.refobjid AND dep.refclassid = 'pg_class'::regclass
		                 WHERE r.ev_class = c.oid AND t.oid <> c.oid), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('v', 'm')
		ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var views []viewFacts
	for rows.Next() {
		var v viewFacts
		var reads string
		if err := rows.Scan(&v.name, &v.invoker, &v.definition, &reads); err != nil {
			t.Fatal(err)
		}
		if reads != "" {
			v.reads = strings.Split(reads, ",")
		}
		views = append(views, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return views
}

func ownerRightsFunctions(t testing.TB, d *Database) []string {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `
		SELECT p.oid::regprocedure::text
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.prosecdef
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}
