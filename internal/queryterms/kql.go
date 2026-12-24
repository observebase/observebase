package queryterms

import (
	"slices"

	"github.com/observebase/observebase/internal/datasource/macros"
	"github.com/observebase/observebase/internal/kql"
	"github.com/observebase/observebase/pkg/spec"
)

const maxKQLSelectors = 20

var kqlServiceFields = []string{"service.name", "service", "app", "kubernetes.labels.app"}

func (c *collector) kql(t spec.DatasourceType, text string) bool {
	dialect := macros.Elasticsearch
	if t == spec.OpenSearch {
		dialect = macros.OpenSearch
	}
	exp, err := macros.ExpandForLint(dialect, text)
	if err != nil {
		return false
	}
	root, diagnostics := kql.Parse(exp.Text)
	if root == nil || len(diagnostics) > 0 {
		return false
	}
	pairs := 0
	var walk func(n *kql.Node)
	walk = func(n *kql.Node) {
		switch n.Kind {
		case kql.And, kql.Or, kql.Group:
			for _, child := range n.Children {
				walk(child)
			}
		case kql.Match:
			if n.Field == "" || n.Value == "" || n.Wildcard {
				return
			}
			if _, _, inVariable := exp.Locate(n.Start, n.End); inVariable {
				return
			}
			switch {
			case slices.Contains(kqlServiceFields, n.Field):
				c.add(services, n.Value)
			case pairs < maxKQLSelectors:
				pairs++
				c.pair(n.Field, n.Value)
			}
		}
	}
	walk(root)
	return true
}
