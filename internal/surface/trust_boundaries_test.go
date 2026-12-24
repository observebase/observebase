package surface

import (
	"encoding/json"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type trustBoundary struct {
	Boundary string       `json:"boundary"`
	Tests    []pinnedTest `json:"tests"`
}

type pinnedTest struct {
	In   string `json:"in"`
	Name string `json:"name"`
}

func (p pinnedTest) exists(t *testing.T) bool {
	t.Helper()
	repo := os.DirFS("../..")
	if strings.HasSuffix(p.In, ".test.ts") || strings.HasSuffix(p.In, ".test.tsx") {
		body, err := fs.ReadFile(repo, p.In)
		return err == nil && strings.Contains(string(body), `it("`+p.Name+`"`)
	}
	declared := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(p.Name) + `\(t \*testing\.T\)`)
	files, err := fs.Glob(repo, p.In+"/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(files, func(file string) bool {
		body, err := fs.ReadFile(repo, file)
		if err != nil {
			t.Fatal(err)
		}
		return declared.Match(body)
	})
}

func trustBoundaries(t *testing.T) []trustBoundary {
	t.Helper()
	body, err := os.ReadFile("testdata/trust-boundaries.json")
	if err != nil {
		t.Fatal(err)
	}
	var boundaries []trustBoundary
	if err := json.Unmarshal(body, &boundaries); err != nil {
		t.Fatal(err)
	}
	if len(boundaries) == 0 {
		t.Fatal("no trust boundary is listed")
	}
	return boundaries
}

func TestEveryBoundaryNamesARealTest(t *testing.T) {
	t.Parallel()
	for _, b := range trustBoundaries(t) {
		if b.Boundary == "" || len(b.Tests) == 0 {
			t.Errorf("boundary %q names no test", b.Boundary)
		}
		for _, pinned := range b.Tests {
			if !pinned.exists(t) {
				t.Errorf("%s: no test %q in %s; name the test that holds this boundary now", b.Boundary, pinned.Name, pinned.In)
			}
		}
	}
}
