package search

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/observebase/observebase/internal/queryterms"
)

type Grade string

const (
	GradeNone    Grade = "none"
	GradeRelated Grade = "related"
	GradeSame    Grade = "same"
)

const (
	MaxAskWords      = 12
	maxMetricLength  = 128
	minMetricShape   = 5
	sameMetricShare  = 0.6
	relatedMetricMin = 0.25
	relatedBodyShare = 2.0 / 3
)

var metricShape = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

var stopWords = toSet(
	"a", "an", "the", "and", "or", "of", "for", "to", "in", "on", "at", "by", "with", "from", "about", "into", "over", "is", "are", "was",
	"be", "it", "its", "this", "that", "these", "those", "my", "our", "your", "their", "me", "us", "we", "i", "you", "can", "could", "would",
	"should", "will", "some", "any", "all", "as", "so", "if", "than", "then", "do", "does", "how", "what", "which", "who", "where", "when",
	"create", "build", "make", "add", "new", "show", "want", "need", "give", "please", "get", "set", "up",
	"dashboard", "dashboards", "board", "boards", "panel", "panels", "view", "views", "chart", "charts", "graph", "graphs", "page", "overview",
)

func toSet(words ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		out[w] = struct{}{}
	}
	return out
}

type Ask struct {
	Words          []string
	Metrics        []string
	Services       []string
	Selectors      []string
	DatasourceUIDs []string
	Types          []string
}

type AskInput struct {
	Text            string
	MetricNames     []string
	Selectors       []string
	Services        []string
	DatasourceUIDs  []string
	DatasourceTypes []string
}

func NewAsk(in AskInput) Ask {
	words, shaped := contentWords(in.Text)
	metrics := normalizedUnique(append(slices.Clone(in.MetricNames), shaped...), queryterms.NormalizeMetric)
	services := slices.Clone(in.Services)
	var pairs []string
	for _, text := range in.Selectors {
		p, s := queryterms.SelectorTerms(text)
		pairs = append(pairs, p...)
		services = append(services, s...)
	}
	return Ask{
		Words:          words,
		Metrics:        metrics,
		Services:       unique(services),
		Selectors:      unique(pairs),
		DatasourceUIDs: unique(in.DatasourceUIDs),
		Types:          unique(in.DatasourceTypes),
	}
}

func (a Ask) Empty() bool {
	return len(a.Words) == 0 && len(a.Metrics) == 0 && len(a.Services) == 0 && len(a.Selectors) == 0
}

func contentWords(text string) (words, metrics []string) {
	tokens := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' && r != ':' })
	for _, token := range tokens {
		if len(token) >= minMetricShape && len(token) <= maxMetricLength && strings.Contains(token, "_") && metricShape.MatchString(token) {
			metrics = append(metrics, token)
			continue
		}
		for _, part := range strings.FieldsFunc(token, func(r rune) bool { return r == '_' || r == ':' }) {
			word := strings.ToLower(part)
			if _, stop := stopWords[word]; stop || len([]rune(word)) < 2 {
				continue
			}
			words = append(words, word)
		}
	}
	words = unique(words)
	if len(words) > MaxAskWords {
		words = words[:MaxAskWords]
	}
	return words, metrics
}

func normalizedUnique(values []string, normalize func(string) string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, normalize(v))
		}
	}
	return unique(out)
}

func unique(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

type Candidate struct {
	Kind             Kind
	DataPanels       int
	TitleWords       []string
	BodyWords        []string
	MatchedMetrics   []string
	MatchedServices  []string
	MatchedSelectors []string
	MetricTotal      int
	MetricPrefixes   []string
	PrefixCounts     []int
	Types            []string
	DatasourceUIDs   []string
}

type Why struct {
	Signal    string   `json:"signal"`
	Words     []string `json:"words,omitempty"`
	Metrics   []string `json:"metrics,omitempty"`
	Services  []string `json:"services,omitempty"`
	Selectors []string `json:"selectors,omitempty"`
	UIDs      []string `json:"uids,omitempty"`
	Prefix    string   `json:"prefix,omitempty"`
	Share     float64  `json:"share,omitempty"`
}

type Verdict struct {
	Grade Grade
	Score float64
	Why   []Why
}

type measures struct {
	titleCov, bodyCov, metricCov, serviceCov, prefixShare float64
	prefix                                                string
	selectorHit, conflict                                 bool
}

func ratio(n, of int) float64 {
	if of == 0 {
		return 0
	}
	return float64(n) / float64(of)
}

func (a Ask) measure(c Candidate) measures {
	m := measures{
		titleCov:   ratio(len(c.TitleWords), len(a.Words)),
		bodyCov:    ratio(max(len(c.BodyWords), len(c.TitleWords)), len(a.Words)),
		metricCov:  ratio(len(c.MatchedMetrics), len(a.Metrics)),
		serviceCov: ratio(len(c.MatchedServices), len(a.Services)),
	}
	m.selectorHit = len(c.MatchedSelectors) > 0
	m.conflict = len(a.Types) > 0 && len(c.Types) > 0 && !slices.ContainsFunc(a.Types, func(t string) bool { return slices.Contains(c.Types, t) })
	for i, word := range a.Words {
		if i >= len(c.PrefixCounts) || !slices.Contains(c.MetricPrefixes, word) {
			continue
		}
		if share := ratio(c.PrefixCounts[i], c.MetricTotal); share > m.prefixShare {
			m.prefixShare, m.prefix = share, word
		}
	}
	return m
}

func (a Ask) sameRules(c Candidate, m measures) bool {
	return a.sameByMetrics(m) || a.sameByWords(c, m)
}

func (a Ask) sameByMetrics(m measures) bool {
	nMetrics := len(a.Metrics)
	switch {
	case nMetrics >= 3:
		return m.metricCov >= sameMetricShare
	case nMetrics >= 1:
		return m.metricCov == 1 && (m.titleCov >= 0.5 || m.serviceCov == 1)
	}
	return false
}

func (a Ask) sameByWords(c Candidate, m measures) bool {
	nWords, nServices := len(a.Words), len(a.Services)
	switch {
	case nWords >= 2 && m.titleCov == 1 && c.DataPanels >= 4:
		return true
	case nWords >= 1 && m.titleCov == 1 && (m.prefixShare >= 0.5 || m.serviceCov == 1):
		return true
	case nServices >= 1 && m.serviceCov == 1 && m.titleCov >= 0.5:
		return true
	}
	return false
}

func (a Ask) relatedRules(c Candidate, m measures) bool {
	return m.metricCov >= relatedMetricMin ||
		len(c.MatchedMetrics) >= 2 ||
		m.titleCov >= 0.5 ||
		(len(a.Words) >= 2 && m.bodyCov >= relatedBodyShare) ||
		m.prefixShare >= 0.5 ||
		m.serviceCov > 0 ||
		m.selectorHit
}

func (a Ask) Grade(c Candidate) Verdict {
	m := a.measure(c)
	same := c.DataPanels >= 1 && !m.conflict && a.sameRules(c, m)
	grade := GradeNone
	switch {
	case same:
		grade = GradeSame
	case a.relatedRules(c, m):
		grade = GradeRelated
	}
	if grade == GradeNone {
		return Verdict{Grade: GradeNone}
	}
	score := 3*m.metricCov + 2*m.titleCov + m.serviceCov + 0.5*m.bodyCov + 0.5*m.prefixShare
	if m.selectorHit {
		score++
	}
	return Verdict{Grade: grade, Score: score, Why: a.why(c, m)}
}

func (a Ask) why(c Candidate, m measures) []Why {
	var out []Why
	if len(c.TitleWords) > 0 {
		out = append(out, Why{Signal: "title", Words: c.TitleWords})
	}
	if text := withoutAny(c.BodyWords, c.TitleWords); len(text) > 0 {
		out = append(out, Why{Signal: "text", Words: text})
	}
	if len(c.MatchedMetrics) > 0 {
		out = append(out, Why{Signal: "metrics", Metrics: c.MatchedMetrics})
	}
	if m.prefix != "" {
		out = append(out, Why{Signal: "metric_prefix", Prefix: m.prefix, Share: roundShare(m.prefixShare)})
	}
	if len(c.MatchedServices) > 0 {
		out = append(out, Why{Signal: "service", Services: c.MatchedServices})
	}
	if len(c.MatchedSelectors) > 0 {
		out = append(out, Why{Signal: "selector", Selectors: c.MatchedSelectors})
	}
	if shared := sharedValues(a.DatasourceUIDs, c.DatasourceUIDs); len(shared) > 0 {
		out = append(out, Why{Signal: "datasource", UIDs: shared})
	}
	return out
}

func roundShare(share float64) float64 {
	return float64(int(share*100+0.5)) / 100
}

func withoutAny(values, drop []string) []string {
	return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return slices.Contains(drop, v) })
}

func sharedValues(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(v string) bool { return !slices.Contains(b, v) })
}
