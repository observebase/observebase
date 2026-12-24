package grafana

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

const basePanel = `{"id":1,"type":"stat","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}`

func overlay(t *testing.T, base, fields string) map[string]any {
	t.Helper()
	var out, over map[string]any
	if err := json.Unmarshal([]byte(base), &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(fields), &over); err != nil {
		t.Fatalf("%v in %s", err, fields)
	}
	for k, v := range over {
		if v == nil {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}

func dashboardWith(t *testing.T, fields string) []byte {
	t.Helper()
	raw, err := json.Marshal(overlay(t, `{"title":"D","panels":[`+basePanel+`]}`, fields))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func panelWith(t *testing.T, fields string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"title": "D", "panels": []any{overlay(t, basePanel, fields)}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func convertOK(t *testing.T, raw []byte) *Result {
	t.Helper()
	r, err := Convert(raw, Options{Datasources: testDatasources})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	return r
}

func noteLines(r *Result) []string {
	var out []string
	for _, n := range r.Report.Notes {
		out = append(out, fmt.Sprintf("%s: %s %v", n.Subject, n.Reason, n.Paths))
	}
	return out
}

func panelLines(r *Result) []string {
	var out []string
	for _, p := range r.Report.Panels {
		line := fmt.Sprintf("%s %s %s", p.GrafanaPath, p.Type, p.Status)
		if len(p.Reasons) > 0 {
			line += ": " + strings.Join(p.Reasons, " | ")
		}
		if len(p.Paths) > 0 {
			line += fmt.Sprintf(" %v", p.Paths)
		}
		out = append(out, line)
	}
	return out
}

func specValue(t *testing.T, r *Result, pointer string) string {
	t.Helper()
	if r.Spec == nil {
		t.Fatal("no spec")
	}
	raw, err := json.Marshal(r.Spec)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, token := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		if token == "" {
			break
		}
		switch x := doc.(type) {
		case map[string]any:
			doc = x[token]
		case []any:
			var i int
			if _, err := fmt.Sscan(token, &i); err != nil || i >= len(x) {
				return "<missing>"
			}
			doc = x[i]
		default:
			return "<missing>"
		}
	}
	if doc == nil {
		return "<missing>"
	}
	out, _ := json.Marshal(doc)
	return string(out)
}

type importCase struct {
	name    string
	raw     []byte
	notes   []string
	lines   []string
	queries []string
	at      map[string]string
}

func queryLines(r *Result) []string {
	var out []string
	for _, p := range r.Report.Panels {
		for _, q := range p.Queries {
			line := q.RefID
			if q.Dropped != nil {
				line += " dropped: " + *q.Dropped
			}
			if len(q.Rewrites) > 0 {
				line += " rewrites: " + strings.Join(q.Rewrites, "; ")
			}
			out = append(out, line)
		}
	}
	return out
}

func (c importCase) run(t *testing.T) {
	t.Helper()
	r := convertOK(t, c.raw)
	if got := noteLines(r); !slices.Equal(got, c.notes) {
		t.Errorf("notes:\n got %q\nwant %q", got, c.notes)
	}
	if c.lines != nil {
		if got := panelLines(r); !slices.Equal(got, c.lines) {
			t.Errorf("panels:\n got %q\nwant %q", got, c.lines)
		}
	}
	if c.queries != nil {
		if got := queryLines(r); !slices.Equal(got, c.queries) {
			t.Errorf("queries:\n got %q\nwant %q", got, c.queries)
		}
	}
	for _, pointer := range slices.Sorted(maps.Keys(c.at)) {
		if got := specValue(t, r, pointer); got != c.at[pointer] {
			t.Errorf("%s = %s, want %s", pointer, got, c.at[pointer])
		}
	}
}

func runImports(t *testing.T, cases []importCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}
