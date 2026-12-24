package queryterms

import (
	"regexp"

	"github.com/observebase/observebase/internal/datasource/jaeger"
	"github.com/observebase/observebase/internal/datasource/macros"
	"github.com/observebase/observebase/pkg/spec"
)

const spanKey = "span"

const traceQLString = `("(?:[^"\\]|\\.)*"|` + "`[^`]*`" + `)`

var (
	traceQLService = regexp.MustCompile(`\.service\.name\s*=\s*` + traceQLString)
	traceQLSpan    = regexp.MustCompile(`(?:^|[^\w.])name\s*=\s*` + traceQLString)
)

func (c *collector) traceQL(text string) bool {
	exp, err := macros.ExpandForLint(macros.TraceQL, text)
	if err != nil {
		return false
	}
	groups := braceGroups(exp.Text)
	for _, g := range groups {
		body := exp.Text[g.start:g.end]
		for _, hit := range traceQLService.FindAllStringSubmatchIndex(body, -1) {
			if value, ok := fixedValue(exp, body, g.start, hit); ok {
				c.add(services, value)
			}
		}
		for _, hit := range traceQLSpan.FindAllStringSubmatchIndex(body, -1) {
			if value, ok := fixedValue(exp, body, g.start, hit); ok {
				c.pair(spanKey, value)
			}
		}
	}
	return len(groups) > 0
}

func fixedValue(exp macros.Expansion, body string, offset int, hit []int) (string, bool) {
	start, end := hit[2], hit[3]
	if _, _, inVariable := exp.Locate(offset+start, offset+end); inVariable {
		return "", false
	}
	return unquote(body[start:end])
}

func (c *collector) jaeger(text string) bool {
	exp, err := macros.ExpandForLint(macros.Jaeger, text)
	if err != nil {
		return false
	}
	service, operation, ok := jaeger.SearchService(exp.Text)
	if !ok {
		return false
	}
	rawService, rawOperation, rawOK := jaeger.SearchService(text)
	refs, _ := spec.ScanQuery(text)
	hasReferences := len(refs) > 0
	if hasReferences && !rawOK {
		return true
	}
	if !hasReferences || rawService == service {
		c.add(services, service)
	}
	if !hasReferences || rawOperation == operation {
		c.pair(spanKey, operation)
	}
	return true
}
