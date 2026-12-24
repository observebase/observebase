package grafana

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

const (
	optionMapFile   = "optionmap.json"
	maxOptionFields = 4
)

var blockTail = regexp.MustCompile(`\.(targets|transformations)\[[0-9]+\]$`)

func specTree(d *spec.Dashboard) any {
	data, _ := json.Marshal(d)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	_ = dec.Decode(&tree)
	return tree
}

func atPointer(tree any, tokens []string) any {
	for _, t := range tokens {
		switch node := tree.(type) {
		case map[string]any:
			tree = node[t]
		case []any:
			i, _ := strconv.Atoi(t)
			if i >= len(node) {
				return nil
			}
			tree = node[i]
		default:
			return nil
		}
	}
	return tree
}

func withoutPointer(tree any, tokens []string) any {
	if len(tokens) == 0 {
		return nil
	}
	switch node := tree.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, v := range node {
			out[k] = v
		}
		if v, ok := node[tokens[0]]; ok {
			out[tokens[0]] = withoutPointer(v, tokens[1:])
		}
		return out
	case []any:
		out := slices.Clone(node)
		if i, _ := strconv.Atoi(tokens[0]); i < len(node) {
			out[i] = withoutPointer(node[i], tokens[1:])
		}
		return out
	}
	return tree
}

func flatten(v any, path string, out map[string]any) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			out[path] = x
		}
		for k, item := range x {
			flatten(item, strings.TrimPrefix(path+"."+k, "."), out)
		}
	case []any:
		if len(x) == 0 {
			out[path] = x
		}
		for i, item := range x {
			flatten(item, indexedPath(path, i), out)
		}
	case nil:
	default:
		out[path] = x
	}
}

func leafDiff(from, to any, prefix string) []string {
	a, b := map[string]any{}, map[string]any{}
	flatten(from, "", a)
	flatten(to, "", b)
	var out []string
	for k, v := range a {
		if w, ok := b[k]; !ok || !sameJSON(v, w) {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	for i, k := range out {
		out[i] = prefix + strings.TrimPrefix(strings.TrimPrefix(normalizePath(k), "[]"), ".")
	}
	return out
}

func capFields(fields []string) []string {
	slices.Sort(fields)
	fields = slices.Compact(fields)
	if len(fields) <= maxOptionFields {
		return fields
	}
	common := strings.Split(fields[0], ".")
	for _, f := range fields[1:] {
		parts := strings.Split(f, ".")
		n := 0
		for n < len(common) && n < len(parts) && common[n] == parts[n] {
			n++
		}
		common = common[:n]
	}
	if len(common) > 0 {
		return []string{strings.Join(common, ".")}
	}
	return fields[:maxOptionFields]
}

func (c checked) anchor() []string {
	switch c.scope.scope.kind() {
	case "dashboard":
		return nil
	case "variable":
		return []string{"variables"}
	}
	panel, member := c.scope.root, ""
	if m := blockTail.FindStringSubmatch(panel); m != nil {
		panel, member = strings.TrimSuffix(panel, m[0]), map[string]string{"targets": "queries", "transformations": "transform"}[m[1]]
	}
	var id string
	walkBlocks(c.result.Report.Blocks, func(b *Block) {
		if b.Path == panel && b.PanelID != nil {
			id = *b.PanelID
		}
	})
	entry, _ := c.result.Spec.FindPanel(id)
	tokens := strings.Split(strings.TrimPrefix(entry.Pointer, "/"), "/")
	if member == "" {
		return tokens[:len(tokens)-1]
	}
	return append(tokens, member)
}

func (c checked) specFields() []string {
	from, to := specTree(c.baseline.Spec), specTree(c.result.Spec)
	anchor := c.anchor()
	fields := leafDiff(atPointer(from, anchor), atPointer(to, anchor), "")
	if len(anchor) > 0 {
		fields = append(fields, leafDiff(withoutPointer(from, anchor), withoutPointer(to, anchor), "dashboard.")...)
	}
	return capFields(fields)
}

func buildOptionMap(results []checkedEntry) optionMap {
	m := optionMap{}
	for _, r := range results {
		if r.err != nil || r.entry.expect() != expectConvert && r.entry.expect() != expectNoted {
			continue
		}
		fields := r.specFields()
		if m[r.scope.scope] == nil {
			m[r.scope.scope] = map[string]optionFields{}
		}
		key := normalizePath(r.scope.rel)
		entry := m[r.scope.scope][key]
		entry.Fields = unionSorted(entry.Fields, fields)
		if vk := valueKey(r.entry.Value); vk != "" {
			if entry.Values == nil {
				entry.Values = map[string][]string{}
			}
			entry.Values[vk] = unionSorted(entry.Values[vk], fields)
		}
		m[r.scope.scope][key] = entry
	}
	return m
}

func TestOptionMapIsCurrent(t *testing.T) {
	t.Parallel()
	data, err := json.MarshalIndent(buildOptionMap(conformance(t)), "", " ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *update {
		if err := os.WriteFile(optionMapFile, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	committed, err := os.ReadFile(optionMapFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, data) {
		t.Errorf("%s is not current; run make golden:\n%s", optionMapFile, firstDifference(committed, data))
	}
}

func TestANumberPastTheFloatRangeIsMappedByItsPathAlone(t *testing.T) {
	t.Parallel()
	r := convertOK(t, []byte(`{"title":"D","templating":{"list":[{"name":"v","type":"custom","query":"a","hide":1e400}]},"panels":[`+basePanel+`]}`))
	var got []string
	walkBlocks(r.Report.Blocks, func(b *Block) {
		if b.Kind != blockVariable {
			return
		}
		for _, o := range b.Options {
			if o.Path == "hide" {
				got = append(got, string(o.Outcome)+" "+strings.Join(o.Spec, ","))
			}
		}
	})
	if want := []string{"mapped hide"}; !slices.Equal(got, want) {
		t.Errorf("hide options = %q, want %q", got, want)
	}
}
