package surface

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const maxSourceLines = 800

var generatedGo = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

var longSourceFiles = map[string]int{
	"harness/src/guard/guard.ts":            1175,
	"harness/src/run.ts":                    885,
	"harness/src/triage/sweep.ts":           965,
	"internal/agent/tools/build.go":         1189,
	"internal/agent/tools/dashboards.go":    930,
	"internal/agent/tools/discovery.go":     900,
	"internal/agent/tools/observation.go":   1021,
	"internal/agent/tools/query.go":         881,
	"internal/agent/tools/registry.go":      1078,
	"internal/auth/serviceaccounts.go":      809,
	"internal/config/config.go":             1211,
	"internal/dashboards/build.go":          837,
	"internal/dashboards/service.go":        967,
	"internal/dashboards/store.go":          979,
	"internal/imports/service.go":           863,
	"internal/observations/http.go":         960,
	"internal/queryproxy/proxyhttp/http.go": 910,
	"internal/queryproxy/variables.go":      834,
	"internal/server/mcp/mcp.go":            801,
	"internal/studio/a2a.go":                803,
	"pkg/grafana/dashboard.go":              870,
	"pkg/grafana/display.go":                1193,
	"pkg/grafana/fieldprops.go":             1785,
	"pkg/grafana/legacy.go":                 1145,
	"pkg/grafana/panels.go":                 814,
	"pkg/grafana/queries.go":                1109,
	"pkg/grafana/variables.go":              928,
	"pkg/spec/semantic.go":                  832,
	"pkg/spec/spec.go":                      1113,
}

func sourceLengths(t *testing.T) map[string]int {
	t.Helper()
	repo := os.DirFS("../..")
	lengths := map[string]int{}
	err := fs.WalkDir(repo, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			base := entry.Name()
			if name != "." && strings.HasPrefix(base, ".") || slices.Contains([]string{"node_modules", "testdata"}, base) {
				return fs.SkipDir
			}
			return nil
		}
		goSource := path.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go")
		harnessSource := strings.HasPrefix(name, "harness/src/") && path.Ext(name) == ".ts" && !strings.HasSuffix(name, ".test.ts")
		if !goSource && !harnessSource {
			return nil
		}
		body, err := fs.ReadFile(repo, name)
		if err != nil {
			return err
		}
		if !generatedGo.Match(body) {
			lengths[name] = bytes.Count(body, []byte("\n"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return lengths
}

func lengthProblems(lengths, listed map[string]int) []string {
	var problems []string
	for name, lines := range lengths {
		if limit, long := listed[name]; !long && lines > maxSourceLines {
			problems = append(problems, fmt.Sprintf("%s has %d lines, over the budget of %d: split it by responsibility", name, lines, maxSourceLines))
		} else if long && lines > limit {
			problems = append(problems, fmt.Sprintf("%s grew from %d to %d lines: a listed file may only shrink, so put the new code in another file", name, limit, lines))
		}
	}
	for name, limit := range listed {
		switch lines := lengths[name]; {
		case lines <= maxSourceLines:
			problems = append(problems, fmt.Sprintf("%s is gone or within the budget of %d lines: remove it from longSourceFiles", name, maxSourceLines))
		case lines < limit:
			problems = append(problems, fmt.Sprintf("%s shrank from %d to %d lines: lower its entry in longSourceFiles", name, limit, lines))
		}
	}
	slices.Sort(problems)
	return problems
}

func TestNoSourceFileGrowsPastTheLineBudget(t *testing.T) {
	t.Parallel()
	for _, problem := range lengthProblems(sourceLengths(t), longSourceFiles) {
		t.Error(problem)
	}
}

func TestAListedFileMayOnlyShrinkAndItsEntryFollows(t *testing.T) {
	t.Parallel()
	const long = maxSourceLines + 100
	listed := map[string]int{"listed.go": long}
	for name, c := range map[string]struct {
		lengths map[string]int
		want    string
	}{
		"as listed":                 {map[string]int{"listed.go": long, "short.go": maxSourceLines}, ""},
		"a new long file":           {map[string]int{"listed.go": long, "new.go": maxSourceLines + 1}, "new.go has"},
		"a listed file grew":        {map[string]int{"listed.go": long + 1}, "listed.go grew"},
		"a listed file shrank":      {map[string]int{"listed.go": long - 1}, "listed.go shrank"},
		"a listed file fits now":    {map[string]int{"listed.go": maxSourceLines}, "listed.go is gone or within"},
		"a listed file was deleted": {map[string]int{}, "listed.go is gone or within"},
	} {
		got := lengthProblems(c.lengths, listed)
		if c.want == "" && len(got) == 0 {
			continue
		}
		if c.want == "" || len(got) != 1 || !strings.HasPrefix(got[0], c.want) {
			t.Errorf("%s: got %q, want one problem that starts with %q", name, got, c.want)
		}
	}
}
