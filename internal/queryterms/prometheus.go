package queryterms

import (
	"strings"

	"github.com/prometheus/prometheus/promql/parser"

	"github.com/observebase/observebase/internal/datasource/macros"
)

const metricNameLabel = "__name__"

var promParser = parser.NewParser(parser.Options{})

func (c *collector) promQL(text string) bool {
	exp, err := macros.ExpandForLint(macros.PromQL, text)
	if err != nil {
		return false
	}
	expr, err := promParser.ParseExpr(exp.Text)
	if err != nil {
		return false
	}
	parser.Inspect(expr, func(node parser.Node, _ []parser.Node) error {
		if vs, ok := node.(*parser.VectorSelector); ok {
			c.vectorSelector(exp, vs)
		}
		return nil
	})
	return true
}

func (c *collector) vectorSelector(exp macros.Expansion, vs *parser.VectorSelector) {
	pos := vs.PositionRange()
	start := min(max(int(pos.Start), 0), len(exp.Text))
	end := min(max(int(pos.End), start), len(exp.Text))
	var found []matcher
	if open := strings.IndexByte(exp.Text[start:end], '{'); open >= 0 {
		found = scanMatchers(exp.Text, start+open)
	}
	name, nameInVariable := vs.Name, false
	if name != "" {
		_, _, nameInVariable = exp.Locate(start, start+len(name))
	} else {
		for _, m := range found {
			if m.name == metricNameLabel && m.op == "=" {
				name = m.value
				_, _, nameInVariable = exp.Locate(m.valueStart, m.valueEnd)
			}
		}
	}
	if name != "" && !nameInVariable {
		c.metric(name)
	}
	c.matcherPairs(exp, found)
}

func (c *collector) matcherPairs(exp macros.Expansion, found []matcher) {
	for _, m := range found {
		if m.op != "=" || m.name == metricNameLabel {
			continue
		}
		if _, _, inVariable := exp.Locate(m.valueStart, m.valueEnd); !inVariable {
			c.pair(m.name, m.value)
		}
	}
}

func (c *collector) logQL(text string) bool {
	exp, err := macros.ExpandForLint(macros.LogQL, text)
	if err != nil {
		return false
	}
	parsedAny := false
	for _, g := range braceGroups(exp.Text) {
		if _, err := promParser.ParseMetricSelector(exp.Text[g.start:g.end]); err != nil {
			continue
		}
		parsedAny = true
		c.matcherPairs(exp, scanMatchers(exp.Text, g.start))
	}
	return parsedAny
}
