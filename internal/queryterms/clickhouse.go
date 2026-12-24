package queryterms

import (
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/datasource/macros"
)

var (
	metricColumns  = []string{"MetricName", "metric_name"}
	serviceColumns = []string{"ServiceName", "service_name"}
)

const (
	attributesColumn = "ResourceAttributes"
	serviceAttribute = "service.name"
)

type chQuery struct {
	text string
	exp  macros.Expansion
	sig  []macros.Token
}

func (c *collector) clickHouse(text string) bool {
	exp, err := macros.ExpandForLint(macros.ClickHouse, text)
	if err != nil {
		return false
	}
	tokens, err := macros.TokenizeClickHouse(exp.Text)
	if err != nil {
		return false
	}
	q := chQuery{text: exp.Text, exp: exp}
	for _, t := range tokens {
		if t.Kind != macros.TokenWhitespace && t.Kind != macros.TokenComment {
			q.sig = append(q.sig, t)
		}
	}
	variableNames := q.variableNames()
	for _, table := range macros.ClickHouseTables(exp.Text) {
		if !slices.ContainsFunc(strings.Split(table, "."), func(part string) bool { _, hit := variableNames[part]; return hit }) {
			c.add(tables, table)
		}
	}
	for i := range q.sig {
		kind, next, ok := q.column(i)
		if !ok {
			continue
		}
		for _, value := range q.comparedValues(next) {
			if kind == metrics {
				c.metric(value)
			} else {
				c.add(kind, value)
			}
		}
	}
	return true
}

func (q chQuery) raw(i int) string {
	return q.text[q.sig[i].Start:q.sig[i].End]
}

func (q chQuery) kind(i int) macros.TokenKind {
	if i < 0 || i >= len(q.sig) {
		return 0
	}
	return q.sig[i].Kind
}

func (q chQuery) isPunct(i int, texts ...string) bool {
	return q.kind(i) == macros.TokenPunct && slices.Contains(texts, q.raw(i))
}

func (q chQuery) inVariable(i int) bool {
	_, _, in := q.exp.Locate(q.sig[i].Start, q.sig[i].End)
	return in
}

func (q chQuery) variableNames() set {
	out := set{}
	for i, t := range q.sig {
		if t.Kind == macros.TokenWord && q.inVariable(i) {
			out[q.raw(i)] = struct{}{}
		}
	}
	return out
}

func (q chQuery) column(i int) (string, int, bool) {
	if q.kind(i) != macros.TokenWord {
		return "", 0, false
	}
	word := q.raw(i)
	switch {
	case slices.Contains(metricColumns, word):
		return metrics, i + 1, true
	case slices.Contains(serviceColumns, word):
		return services, i + 1, true
	case word == attributesColumn && q.isPunct(i+1, "[") && q.kind(i+2) == macros.TokenString &&
		unquoteClickHouse(q.raw(i+2)) == serviceAttribute && q.isPunct(i+3, "]"):
		return services, i + 4, true
	}
	return "", 0, false
}

func (q chQuery) comparedValues(i int) []string {
	switch {
	case q.isPunct(i, "=", "=="):
		return q.literal(i + 1)
	case q.kind(i) == macros.TokenWord && strings.EqualFold(q.raw(i), "IN") && q.isPunct(i+1, "("):
		return q.literalList(i + 2)
	}
	return nil
}

func (q chQuery) literal(i int) []string {
	if q.kind(i) != macros.TokenString || q.inVariable(i) {
		return nil
	}
	if value := unquoteClickHouse(q.raw(i)); value != "" {
		return []string{value}
	}
	return nil
}

func (q chQuery) literalList(i int) []string {
	var out []string
	for ; q.kind(i) == macros.TokenString; i += 2 {
		out = append(out, q.literal(i)...)
		if !q.isPunct(i+1, ",") {
			break
		}
	}
	return out
}

func unquoteClickHouse(literal string) string {
	if len(literal) < 2 || literal[0] != '\'' {
		return ""
	}
	inner := literal[1 : len(literal)-1]
	inner = strings.ReplaceAll(inner, `''`, `'`)
	inner = strings.ReplaceAll(inner, `\'`, `'`)
	return strings.ReplaceAll(inner, `\\`, `\`)
}
