package kql

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func FuzzKQLParse(f *testing.F) {
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		f.Fatal(err)
	}
	var cases []struct{ Text string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		f.Fatal(err)
	}
	for _, c := range cases {
		f.Add(c.Text)
	}
	fields := Fields{"message": Text, "host": Keyword, "service.name": Keyword, "service.name.keyword": Keyword, "latency": Number}
	f.Fuzz(func(t *testing.T, text string) {
		root, diags := Parse(text)
		checkDiagnostics(t, text, diags)
		if root != nil {
			if len(diags) != 0 {
				t.Fatalf("Parse(%q) returned a tree and %+v", text, diags)
			}
			if nodes := checkSpans(t, text, root); nodes > 2*len(text) {
				t.Fatalf("Parse(%q) built %d nodes from %d bytes", text, nodes, len(text))
			}
			checkPartsParseAlone(t, text, root)
		}
		compiled, err := Compile(text, fields)
		if (err != nil) != (len(diags) != 0) || (compiled.Query != nil) != (root != nil) {
			t.Fatalf("Compile(%q) = %+v, %v after Parse gave %v, %+v", text, compiled, err, root, diags)
		}
		checkDiagnostics(t, text, compiled.Diagnostics)
		if _, err := json.Marshal(compiled.Query); err != nil {
			t.Fatalf("the query of %q does not encode: %v", text, err)
		}
	})
}

func checkDiagnostics(t *testing.T, text string, diags []Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Message == "" || d.Start < 0 || d.Start > d.End || d.End > len(text) {
			t.Fatalf("a diagnostic of %q points outside it: %+v", text, d)
		}
	}
}

func checkSpans(t *testing.T, text string, n *Node) int {
	t.Helper()
	if n.Start < 0 || n.Start >= n.End || n.End > len(text) {
		t.Fatalf("a node of %q has the span %d:%d", text, n.Start, n.End)
	}
	nodes, from := 1, n.Start
	for _, child := range n.Children {
		if child.Start < from || child.End > n.End {
			t.Fatalf("the child %d:%d of %d:%d in %q is out of place", child.Start, child.End, n.Start, n.End, text)
		}
		from = child.End
		nodes += checkSpans(t, text, child)
	}
	return nodes
}

func checkPartsParseAlone(t *testing.T, text string, root *Node) {
	t.Helper()
	parts := []*Node{root}
	if isValueList := root.Kind == Group && root.Field != ""; !isValueList {
		parts = append(parts, root.Children...)
	}
	for _, part := range parts {
		alone, diags := Parse(text[part.Start:part.End])
		if diags != nil {
			t.Fatalf("%q parses but its part %q does not: %+v", text, text[part.Start:part.End], diags)
		}
		shift(alone, part.Start)
		if !reflect.DeepEqual(alone, part) {
			t.Fatalf("the part %q of %q parses alone to\n%s\nwant\n%s", text[part.Start:part.End], text, render(alone), render(part))
		}
	}
}

func shift(n *Node, by int) {
	n.Start += by
	n.End += by
	if n.fieldEnd > 0 {
		n.fieldStart += by
		n.fieldEnd += by
	}
	for _, child := range n.Children {
		shift(child, by)
	}
}
