package queryterms

import (
	"slices"
	"strings"

	"github.com/observebase/observebase/pkg/spec"
)

const Version = 1

const (
	maxMetrics       = 1000
	maxSelectors     = 500
	maxServices      = 100
	maxTables        = 50
	minPrefixMetrics = 5
)

type Terms struct {
	DatasourceUIDs  []string
	DatasourceTypes []string
	Metrics         []string
	MetricPrefixes  []string
	Selectors       []string
	Services        []string
	Tables          []string
	DataPanels      int
	Unparsed        int
	Truncated       bool
}

type TypeOf func(uid string) (spec.DatasourceType, bool)

func Of(d *spec.Dashboard, typeOf TypeOf) Terms {
	return OfPanels(d.Panels, d.Variables, typeOf)
}

func OfPanel(p spec.Panel, vars []spec.Variable, typeOf TypeOf) Terms {
	return OfPanels([]spec.Panel{p}, vars, typeOf)
}

func OfPanels(panels []spec.Panel, vars []spec.Variable, typeOf TypeOf) Terms {
	c := &collector{typeOf: typeOf, datasourceVars: map[string]spec.Variable{}, sets: map[string]set{}}
	for _, v := range vars {
		if _, dup := c.datasourceVars[v.Name]; !dup && v.Type == spec.DatasourceVariable {
			c.datasourceVars[v.Name] = v
		}
	}
	for _, p := range panels {
		c.panel(p)
	}
	return c.terms()
}

type set map[string]struct{}

const (
	uids      = "uids"
	types     = "types"
	metrics   = "metrics"
	selectors = "selectors"
	services  = "services"
	tables    = "tables"
)

var serviceKeys = []string{"service_name", "service", "app", "application", "job", "svc", "k8s_deployment_name"}

type collector struct {
	typeOf         TypeOf
	datasourceVars map[string]spec.Variable
	sets           map[string]set
	dataPanels     int
	unparsed       int
}

func (c *collector) add(kind, value string) {
	if value == "" {
		return
	}
	if c.sets[kind] == nil {
		c.sets[kind] = set{}
	}
	c.sets[kind][value] = struct{}{}
}

func (c *collector) panel(p spec.Panel) {
	if p.Type.IsData() && len(p.Queries) > 0 {
		c.dataPanels++
		for _, q := range p.Queries {
			c.query(q, p)
		}
	}
	for _, child := range p.Panels {
		c.panel(child)
	}
}

func (c *collector) query(q spec.Query, p spec.Panel) {
	if q.Expression != nil || q.Source != nil || strings.TrimSpace(q.Query) == "" {
		return
	}
	ref := q.Datasource
	if ref == "" {
		ref = p.Datasource
	}
	t, ok := c.datasource(ref)
	if !ok {
		c.unparsed++
		return
	}
	c.add(types, string(t))
	if !c.extract(t, q.Query) {
		c.unparsed++
	}
}

func (c *collector) datasource(ref string) (spec.DatasourceType, bool) {
	if name, isVariable := spec.DatasourceVariableName(ref); isVariable {
		v, declared := c.datasourceVars[name]
		if !declared || v.DatasourceType == "" {
			return "", false
		}
		if v.Default != nil && len(v.Default.Values) > 0 {
			c.add(uids, v.Default.Values[0])
		}
		return v.DatasourceType, true
	}
	if ref == "" {
		return "", false
	}
	c.add(uids, ref)
	if c.typeOf == nil {
		return "", false
	}
	return c.typeOf(ref)
}

func (c *collector) extract(t spec.DatasourceType, text string) bool {
	switch t {
	case spec.Prometheus:
		return c.promQL(text)
	case spec.Loki:
		return c.logQL(text)
	case spec.ClickHouse:
		return c.clickHouse(text)
	case spec.Elasticsearch, spec.OpenSearch:
		return c.kql(t, text)
	case spec.Tempo:
		return c.traceQL(text)
	case spec.Jaeger:
		return c.jaeger(text)
	}
	return false
}

func (c *collector) terms() Terms {
	out := Terms{DataPanels: c.dataPanels, Unparsed: c.unparsed}
	out.DatasourceUIDs, _ = c.list(uids, 0)
	out.DatasourceTypes, _ = c.list(types, 0)
	out.MetricPrefixes = prefixesOf(c.sets[metrics])
	var cut [4]bool
	out.Metrics, cut[0] = c.list(metrics, maxMetrics)
	out.Selectors, cut[1] = c.list(selectors, maxSelectors)
	out.Services, cut[2] = c.list(services, maxServices)
	out.Tables, cut[3] = c.list(tables, maxTables)
	out.Truncated = slices.Contains(cut[:], true)
	return out
}

func (c *collector) list(kind string, limit int) ([]string, bool) {
	out := make([]string, 0, len(c.sets[kind]))
	for v := range c.sets[kind] {
		out = append(out, v)
	}
	slices.Sort(out)
	if limit > 0 && len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

func prefixesOf(names set) []string {
	count := map[string]int{}
	for name := range names {
		if prefix, _, found := strings.Cut(name, "_"); found && prefix != "" {
			count[prefix]++
		}
	}
	out := []string{}
	for prefix, n := range count {
		if n >= minPrefixMetrics {
			out = append(out, prefix)
		}
	}
	slices.Sort(out)
	return out
}

func NormalizeMetric(name string) string {
	for _, suffix := range []string{"_bucket", "_sum", "_count"} {
		if trimmed, found := strings.CutSuffix(name, suffix); found && trimmed != "" {
			return trimmed
		}
	}
	return name
}

func (c *collector) metric(name string) {
	c.add(metrics, NormalizeMetric(name))
}

func (c *collector) pair(key, value string) {
	if key == "" || value == "" {
		return
	}
	c.add(selectors, key+"="+value)
	if slices.Contains(serviceKeys, key) {
		c.add(services, value)
	}
}
