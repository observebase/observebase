package secretkeys

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestEverySealedPurposeIsResealed(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "../sealed/sealed.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	purposes := map[string]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if i >= len(spec.Values) {
				break
			}
			if lit, ok := spec.Values[i].(*ast.BasicLit); ok && strings.HasPrefix(name.Name, "Purpose") {
				purposes[name.Name], _ = strconv.Unquote(lit.Value)
			}
		}
		return true
	})
	if len(purposes) == 0 {
		t.Fatal("no sealed purposes found")
	}
	resealed := make([]string, 0, len(columns))
	for _, col := range columns {
		resealed = append(resealed, col.purpose)
	}
	for name, purpose := range purposes {
		if !slices.Contains(resealed, purpose) {
			t.Errorf("sealed.%s has no entry in columns in reseal.go, so a rotation would leave its values under the old key", name)
		}
	}
}
