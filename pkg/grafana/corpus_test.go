package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

var update = flag.Bool("update", false, "rewrite the goldens and optionmap.json")

var testDatasources = []Datasource{
	{UID: "prom", Type: kindPrometheus},
	{UID: "ch", Type: kindClickHouse},
	{UID: "loki", Type: kindLoki},
	{UID: "tempo", Type: kindTempo},
	{UID: "es", Type: kindElastic},
	{UID: "os", Type: kindOpenSearch},
}

type golden struct {
	InputError  *InputError        `json:"input_error"`
	Summary     Summary            `json:"summary"`
	Datasources []SourceDatasource `json:"datasources"`
	Report      Report             `json:"report"`
	Blocks      []string           `json:"blocks"`
	Spec        *spec.Dashboard    `json:"spec"`
}

var outcomeOrder = []Outcome{outcomeMapped, outcomeExcluded, outcomeReported, outcomeDefault, outcomeNoEffect, outcomeBookkeeping}

func blockLines(blocks []Block) []string {
	var out []string
	walkBlocks(blocks, func(b *Block) {
		if b.Kind != blockDashboard && b.Kind != blockPanel {
			return
		}
		parts := []string{string(b.Kind)}
		if b.Path != "" {
			parts = append(parts, b.Path)
		}
		if b.Outcome != nil {
			parts = append(parts, "outcome="+string(*b.Outcome))
		}
		counts := map[Outcome]int{}
		walkBlocks([]Block{*b}, func(d *Block) {
			for _, o := range d.Options {
				counts[o.Outcome]++
			}
		})
		for _, o := range outcomeOrder {
			if counts[o] > 0 {
				parts = append(parts, fmt.Sprintf("%s=%d", o, counts[o]))
			}
		}
		kinds := map[string]int{}
		for _, child := range b.Blocks {
			kinds[string(child.Kind)]++
		}
		for _, kind := range slices.Sorted(maps.Keys(kinds)) {
			parts = append(parts, fmt.Sprintf("%s:%d", kind, kinds[kind]))
		}
		out = append(out, strings.Join(parts, " "))
	})
	return out
}

func goldenOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	g := golden{}
	result, err := Convert(raw, Options{Datasources: testDatasources})
	switch {
	case err != nil:
		var ie *InputError
		if !errors.As(err, &ie) {
			t.Fatalf("Convert: %v", err)
		}
		g.InputError = ie
	default:
		g.Summary, g.Datasources, g.Report, g.Spec = result.Summary, result.Datasources, result.Report, result.Spec
		g.Blocks = blockLines(result.Report.Blocks)
		g.Report.Blocks = nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(g); err != nil {
		t.Fatal(err)
	}
	return bytes.Replace(buf.Bytes(), fmt.Appendf(nil, `"importer_version": %d`, ImporterVersion), []byte(`"importer_version": "<version>"`), 1)
}

func TestCorpusGoldens(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("testdata/corpus/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus: %v", err)
	}
	for _, file := range files {
		rel, _ := filepath.Rel("testdata/corpus", file)
		t.Run(rel, func(t *testing.T) {
			t.Parallel()
			raw, err := fs.ReadFile(os.DirFS("."), file)
			if err != nil {
				t.Fatal(err)
			}
			got := goldenOf(t, raw)
			path := filepath.Join("testdata/golden", rel)
			if *update {
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v; run make golden", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from its golden; run make golden and read the diff:\n%s", rel, firstDifference(want, got))
			}
		})
	}
	goldens, _ := filepath.Glob("testdata/golden/*/*.json")
	for _, g := range goldens {
		rel, _ := filepath.Rel("testdata/golden", g)
		if !slices.Contains(files, filepath.Join("testdata/corpus", rel)) {
			t.Errorf("golden %s has no corpus file", rel)
		}
	}
}

func firstDifference(want, got []byte) string {
	w, g := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			return fmt.Sprintf("line %d:\n- %s\n+ %s", i+1, w[i], g[i])
		}
	}
	return fmt.Sprintf("lengths %d and %d lines", len(w), len(g))
}

type catalogued struct {
	tokens []string
	value  any
	covers bool
}

func optionTokens(rel string) []string {
	var out []string
	for part := range strings.SplitSeq(normalizePath(rel), ".") {
		if part == "" {
			continue
		}
		key, brackets, _ := strings.Cut(part, "[]")
		out = append(out, key)
		if brackets != "" || strings.HasSuffix(part, "[]") {
			for range strings.Count(part, "[]") {
				out = append(out, "[]")
			}
		}
	}
	return out
}

var userDataKeys = map[optionScope][]string{
	"panel:graph":                  {"aliasColors"},
	"transform:organize":           {"options.renameByName", "options.indexByName", "options.excludeByName", "options.includeByName"},
	"transform:groupBy":            {"options.fields"},
	"transform:groupToNestedTable": {"options.fields"},
	"transform:timeSeriesTable":    {"options"},
}

func starUserData(scope optionScope, tokens []string) []string {
	tokens = slices.Clone(tokens)
	for _, prefix := range userDataKeys[scope] {
		head := strings.Split(prefix, ".")
		if len(tokens) > len(head) && slices.Equal(tokens[:len(head)], head) {
			tokens[len(head)] = "*"
		}
	}
	return tokens
}

func genericScope(s optionScope) optionScope {
	if s.kind() == "panel" {
		return anyPanelScope
	}
	return s
}

func catalogIndex(t *testing.T) map[optionScope][]catalogued {
	t.Helper()
	index := map[optionScope][]catalogued{}
	for _, r := range conformance(t) {
		if r.scope.scope == "" {
			t.Fatalf("%s/%s has no scope", r.area, r.entry.ID)
		}
		scope := r.scope.scope
		if r.area == "panel" || r.area == "fieldconfig" {
			scope = genericScope(scope)
		}
		e := r.entry.expect()
		index[scope] = append(index[scope], catalogued{
			tokens: starUserData(r.scope.scope, optionTokens(r.scope.rel)),
			value:  r.entry.Value,
			covers: e == expectExcluded || e == expectBookkeeping,
		})
	}
	return index
}

type corpusOption struct {
	scope  optionScope
	tokens []string
	steps  []any
}

func discriminator(object map[string]any, key string) (string, bool) {
	if key == "datasource" {
		return "", false
	}
	for _, k := range []string{"id", "type"} {
		if s, ok := object[k].(string); ok {
			return k + ":" + s, true
		}
	}
	return "", false
}

func holds(value any, tokens []string, steps []any, key string) bool {
	if object, ok := steps[0].(map[string]any); ok && (len(tokens) == 0 || tokens[0] != "*") {
		if want, ok := discriminator(object, key); ok {
			got, isObject := value.(map[string]any)
			if have, _ := discriminator(got, key); !isObject || have != want {
				return false
			}
		}
	}
	if len(tokens) == 0 {
		return true
	}
	switch v := value.(type) {
	case map[string]any:
		if tokens[0] == "*" {
			for k, next := range v {
				if holds(next, tokens[1:], steps[1:], k) {
					return true
				}
			}
			return false
		}
		next, ok := v[tokens[0]]
		return ok && holds(next, tokens[1:], steps[1:], tokens[0])
	case []any:
		return tokens[0] == "[]" && slices.ContainsFunc(v, func(item any) bool { return holds(item, tokens[1:], steps[1:], key) })
	}
	return false
}

func (o corpusOption) coveredBy(entries []catalogued) bool {
	for _, e := range entries {
		n := len(e.tokens)
		if n > len(o.tokens) || !slices.Equal(e.tokens, o.tokens[:n]) {
			continue
		}
		if n == len(o.tokens) || e.covers || holds(e.value, o.tokens[n:], o.steps[n:], lastKey(o.tokens[:n])) {
			return true
		}
	}
	return false
}

func lastKey(tokens []string) string {
	for i := len(tokens) - 1; i >= 0; i-- {
		if tokens[i] != "[]" {
			return tokens[i]
		}
	}
	return ""
}

func corpusOptions(t *testing.T, raw []byte) []corpusOption {
	t.Helper()
	src, err := load(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := newRegistry(src).resolve(Options{Datasources: testDatasources}); err != nil {
		t.Fatal(err)
	}
	skipped := slices.Concat(src.clones, []string{"__inputs", "__requires", "__elements"})
	var out []corpusOption
	var walk func(path string, tokens []string, trail []any)
	walk = func(path string, tokens []string, trail []any) {
		if slices.ContainsFunc(skipped, func(s string) bool { return isUnder(path, s) }) {
			return
		}
		switch x := trail[len(trail)-1].(type) {
		case map[string]any:
			for _, k := range sortedKeys(x) {
				walk(joinPath(path, k), append(slices.Clip(tokens), k), append(slices.Clip(trail), x[k]))
			}
			return
		case []any:
			for i, item := range x {
				walk(indexedPath(path, i), append(slices.Clip(tokens), "[]"), append(slices.Clip(trail), item))
			}
			return
		case nil:
			return
		case string:
			if x == "" {
				return
			}
		}
		p := src.scopeOf(path)
		depth := len(optionTokens(p.root))
		rel := tokens[depth:]
		if slices.Equal(rel, []string{"type"}) && (p.scope.kind() == "panel" || p.scope.kind() == "variable") ||
			slices.Equal(rel, []string{"id"}) && p.scope.kind() == "transform" {
			return
		}
		out = append(out, corpusOption{scope: p.scope, tokens: starUserData(p.scope, rel), steps: trail[depth:]})
	}
	walk("", nil, []any{src.dash})
	return out
}

func TestCorpusOptionsAreCatalogued(t *testing.T) {
	t.Parallel()
	index := catalogIndex(t)
	files, _ := filepath.Glob("testdata/corpus/*/*.json")
	missing := map[string]bool{}
	for _, file := range files {
		raw, err := fs.ReadFile(os.DirFS("."), file)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range corpusOptions(t, raw) {
			entries := slices.Concat(index[o.scope], index[genericScope(o.scope)])
			if !o.coveredBy(entries) {
				missing[fmt.Sprintf("%s: %s", o.scope, strings.Join(o.tokens, "."))] = true
			}
		}
	}
	for _, m := range slices.Sorted(maps.Keys(missing)) {
		t.Errorf("%s is not catalogued; add a catalog entry", m)
	}
}
