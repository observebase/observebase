package opaquetoken

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func declaredPrefixes(t *testing.T) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "prefixes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixes := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			value, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			prefixes[spec.Names[0].Name] = value
		}
		return true
	})
	return prefixes
}

func TestFailureDumpsHideEveryTokenPrefix(t *testing.T) {
	t.Parallel()
	prefixes := declaredPrefixes(t)
	if prefixes["ServiceAccountKeyPrefix"] != ServiceAccountKeyPrefix {
		t.Fatalf("read %v from prefixes.go", prefixes)
	}
	for name, prefix := range prefixes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plain, _, err := New(prefix)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", ". ../../scripts/redact.sh; redact")
			cmd.Stdin = strings.NewReader("sent " + plain + " to the server\n")
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if want := "sent " + prefix + "[redacted] to the server\n"; string(out) != want {
				t.Errorf("the filter printed %q, want %q", out, want)
			}
		})
	}
}
